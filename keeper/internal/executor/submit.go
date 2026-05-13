package executor

import (
	"context"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"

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

// SubmitLoop serialises transaction submission through a single goroutine.
// It reads from a channel and sends transactions one at a time, using
// eth_getTransactionCount for nonce management.
type SubmitLoop struct {
	ch     chan *CorrectionTask
	errs   chan error
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc

	store *db.Store
}

// NewSubmitLoop creates a new submit loop for serialised transaction sending.
func NewSubmitLoop(store *db.Store) *SubmitLoop {
	ctx, cancel := context.WithCancel(context.Background())
	return &SubmitLoop{
		ch:     make(chan *CorrectionTask, 16),
		errs:   make(chan error, 8),
		ctx:    ctx,
		cancel: cancel,
		store:  store,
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
func (s *SubmitLoop) Submit(task *CorrectionTask) error {
	select {
	case s.ch <- task:
		return nil
	default:
		return fmt.Errorf("submission channel full, dropping correction for pool %s", task.PoolAddress.Hex())
	}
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

	s.logCorrection(task, tx.Hash().Hex(), true, "")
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
