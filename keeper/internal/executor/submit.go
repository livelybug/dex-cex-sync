package executor

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/big"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/db"
)

// CorrectionTask represents a swap correction to be submitted on-chain.
type CorrectionTask struct {
	PoolAddress   common.Address
	PoolVersion   string
	TokenIn       common.Address
	AmountIn      *big.Int
	MinAmountOut  *big.Int
	Trader        chain.PoolTrader
	DetectedPrice float64
	TargetPrice   float64
	Deviation     float64
}

// ReceiptReader reads transaction receipts; *ethclient.Client satisfies it
// implicitly. ethclient returns ethereum.NotFound while a tx is unmined.
type ReceiptReader interface {
	TransactionReceipt(ctx context.Context, txHash common.Hash) (*types.Receipt, error)
}

const (
	receiptPollInterval = 2 * time.Second
	receiptRPCTimeout   = 10 * time.Second // per call, so a stalled node cannot wedge Stop()
	receiptWaitTimeout  = 3 * time.Minute  // also the in-flight flag lifetime
)

// SubmitLoop serialises transaction submission through a single goroutine.
// It reads from a channel and sends transactions one at a time, using
// eth_getTransactionCount for nonce management. Each submitted tx is waited
// on for its receipt, so correction_logs records the real on-chain outcome
// and the pool stays marked in-flight until the swap settles (issue #48).
type SubmitLoop struct {
	ch     chan *CorrectionTask
	errs   chan error
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc

	store  *db.Store
	reader ReceiptReader

	// Poll/wait default to the consts above; tests shrink them so the
	// 3-minute deadline is observable in milliseconds.
	poll time.Duration
	wait time.Duration

	inFlight   map[common.Address]bool
	inFlightMu sync.Mutex
}

// NewSubmitLoop creates a new submit loop for serialised transaction sending.
func NewSubmitLoop(store *db.Store, reader ReceiptReader) *SubmitLoop {
	ctx, cancel := context.WithCancel(context.Background())
	return &SubmitLoop{
		ch:       make(chan *CorrectionTask, 16),
		errs:     make(chan error, 8),
		ctx:      ctx,
		cancel:   cancel,
		store:    store,
		reader:   reader,
		poll:     receiptPollInterval,
		wait:     receiptWaitTimeout,
		inFlight: make(map[common.Address]bool),
	}
}

// Start begins the submission goroutine.
func (s *SubmitLoop) Start() {
	s.wg.Add(1)
	go s.run()
}

// Stop cancels the submission goroutine and waits for it to finish.
func (s *SubmitLoop) Stop() {
	s.cancel()
	s.wg.Wait()
	close(s.ch)
	close(s.errs)
}

// Submit sends a correction task to the submission channel.
// It returns immediately; the task is processed asynchronously.
// The pool is marked in-flight BEFORE the hand-off: after the send, the
// worker may fail the task and clear the flag before this goroutine runs
// again, and a clear-then-set would leave a ghost guard up forever.
func (s *SubmitLoop) Submit(task *CorrectionTask) error {
	s.markInFlight(task.PoolAddress)
	select {
	case s.ch <- task:
		return nil
	default:
		s.clearInFlight(task.PoolAddress)
		return fmt.Errorf("submission channel full, dropping correction for pool %s", task.PoolAddress.Hex())
	}
}

// IsInFlight reports whether a correction for the pool has been submitted
// and has not settled yet. Safe to call on a nil SubmitLoop.
func (s *SubmitLoop) IsInFlight(poolAddress common.Address) bool {
	if s == nil {
		return false
	}
	s.inFlightMu.Lock()
	defer s.inFlightMu.Unlock()
	return s.inFlight[poolAddress]
}

func (s *SubmitLoop) markInFlight(poolAddress common.Address) {
	s.inFlightMu.Lock()
	defer s.inFlightMu.Unlock()
	s.inFlight[poolAddress] = true
}

func (s *SubmitLoop) clearInFlight(poolAddress common.Address) {
	s.inFlightMu.Lock()
	defer s.inFlightMu.Unlock()
	delete(s.inFlight, poolAddress)
}

// Errors returns a channel that receives errors from submission attempts.
func (s *SubmitLoop) Errors() <-chan error {
	return s.errs
}

func (s *SubmitLoop) run() {
	defer s.wg.Done()

	for {
		select {
		case <-s.ctx.Done():
			return
		case task, ok := <-s.ch:
			if !ok {
				return
			}
			s.processTask(task)
		}
	}
}

func (s *SubmitLoop) processTask(task *CorrectionTask) {
	// Every exit path ends the pool's in-flight guard: pre-broadcast
	// failures, revert, wait deadline, and Stop() during the wait.
	defer s.clearInFlight(task.PoolAddress)

	if task.Trader == nil {
		err := fmt.Errorf("no trader configured for pool %s", task.PoolAddress.Hex())
		s.logCorrection(task, "", false, err.Error())
		s.sendError(fmt.Errorf("execute swap: %w", err))
		return
	}

	tx, err := task.Trader.ExecuteSwap(s.ctx, task.PoolAddress, task.TokenIn, task.AmountIn, task.MinAmountOut)
	if err != nil {
		s.logCorrection(task, "", false, err.Error())
		s.sendError(fmt.Errorf("execute swap: %w", err))
		return
	}

	if tx == nil {
		err := fmt.Errorf("nil transaction returned for pool %s", task.PoolAddress.Hex())
		s.logCorrection(task, "", false, err.Error())
		s.sendError(fmt.Errorf("execute swap: %w", err))
		return
	}

	// Receipt outcome — not mempool acceptance — decides success. A revert
	// or lost tx is normal life for a keeper, so it must not reach errs:
	// Run treats that channel as fatal and would crash on the first revert.
	receipt, settled := s.waitForReceipt(tx)
	if !settled {
		if s.ctx.Err() == nil { // Stop() during the wait: nothing to record
			s.logCorrection(task, tx.Hash().Hex(), false, fmt.Sprintf("no receipt within %s", s.wait))
		}
		return
	}
	if receipt.Status == 0 {
		s.logCorrection(task, tx.Hash().Hex(), false, "reverted on-chain (status 0)")
		return
	}
	s.logCorrection(task, tx.Hash().Hex(), true, "")
}

// waitForReceipt polls for the tx receipt until it settles or the wait
// deadline passes.
// Input:  a broadcast tx.
// Output: (receipt, true) — tx mined; receipt.Status: 1 success, 0 reverted
//         (nil, false)    — deadline passed or Stop() cancelled the wait.
func (s *SubmitLoop) waitForReceipt(tx *types.Transaction) (*types.Receipt, bool) {
	deadline := time.NewTimer(s.wait)
	defer deadline.Stop()

	for {
		receipt, err := s.readReceipt(tx.Hash())
		if err == nil && receipt != nil {
			return receipt, true
		}
		// ethereum.NotFound is ethclient's "still pending" answer, not an
		// error; other RPC failures are logged and retried until the
		// deadline.
		if err != nil && !errors.Is(err, ethereum.NotFound) {
			log.Printf("WARN: get receipt for %s: %v", tx.Hash().Hex(), err)
		}
		select {
		case <-s.ctx.Done():
			return nil, false
		case <-deadline.C:
			return nil, false
		case <-time.After(s.poll):
		}
	}
}

func (s *SubmitLoop) readReceipt(txHash common.Hash) (*types.Receipt, error) {
	ctx, cancel := context.WithTimeout(s.ctx, receiptRPCTimeout)
	defer cancel()
	return s.reader.TransactionReceipt(ctx, txHash)
}

func (s *SubmitLoop) logCorrection(task *CorrectionTask, txHash string, success bool, errMsg string) {
	action := "buy_base"
	if task.Deviation > 0 {
		action = "sell_base"
	}

	amountIn := "0"
	if task.AmountIn != nil {
		amountIn = task.AmountIn.String()
	}
	amountOut := "0"
	if task.MinAmountOut != nil {
		amountOut = task.MinAmountOut.String()
	}

	_ = s.store.InsertCorrectionLog(
		task.PoolAddress.Hex(),
		task.PoolVersion,
		task.DetectedPrice,
		task.TargetPrice,
		task.Deviation,
		action,
		amountIn,
		amountOut,
		txHash,
		success,
		errMsg,
		time.Now().UTC(),
	)
}

func (s *SubmitLoop) sendError(err error) {
	select {
	case s.errs <- err:
	default:
	}
}
