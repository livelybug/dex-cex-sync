package executor

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/db"
)

// CorrectionTask represents a swap correction to be submitted on-chain.
type CorrectionTask struct {
	PoolAddress  common.Address
	PoolVersion  string
	TokenIn      common.Address
	AmountIn     *big.Int
	MinAmountOut *big.Int
	DetectedPrice float64
	TargetPrice   float64
	Deviation     float64
}

// SubmitLoop serialises transaction submission through a single goroutine.
// It reads from a channel and sends transactions one at a time, using
// eth_getTransactionCount for nonce management.
type SubmitLoop struct {
	privateKey *ecdsa.PrivateKey
	chainID    *big.Int
	rpc        *ethclient.Client
	fromAddr   common.Address
	gasTipCap  *big.Int

	ch    chan *CorrectionTask
	errs  chan error
	wg    sync.WaitGroup
	ctx   context.Context
	cancel context.CancelFunc

	store *db.Store
}

// NewSubmitLoop creates a new submit loop for serialised transaction sending.
func NewSubmitLoop(privateKey *ecdsa.PrivateKey, chainID *big.Int, rpc *ethclient.Client, store *db.Store) *SubmitLoop {
	fromAddr := crypto.PubkeyToAddress(privateKey.PublicKey)
	ctx, cancel := context.WithCancel(context.Background())
	return &SubmitLoop{
		privateKey: privateKey,
		chainID:    chainID,
		rpc:        rpc,
		fromAddr:   fromAddr,
		gasTipCap:  big.NewInt(2e9), // 2 Gwei
		ch:         make(chan *CorrectionTask, 16),
		errs:       make(chan error, 8),
		ctx:        ctx,
		cancel:     cancel,
		store:      store,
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
	nonce, err := s.rpc.PendingNonceAt(s.ctx, s.fromAddr)
	if err != nil {
		s.logCorrection(task, 0, "", false, fmt.Sprintf("nonce error: %v", err))
		s.sendError(fmt.Errorf("nonce error: %w", err))
		return
	}

	gasPrice, err := s.rpc.SuggestGasPrice(s.ctx)
	if err != nil {
		s.logCorrection(task, 0, "", false, fmt.Sprintf("gas price error: %v", err))
		s.sendError(fmt.Errorf("gas price error: %w", err))
		return
	}

	// Build a simple value-transfer tx as placeholder.
	// The actual swap logic is handled by ChainClient.ExecuteSwap.
	tx := types.NewTransaction(nonce, task.PoolAddress, task.AmountIn, 200000, gasPrice, nil)

	signedTx, err := types.SignTx(tx, types.NewEIP155Signer(s.chainID), s.privateKey)
	if err != nil {
		s.logCorrection(task, nonce, "", false, fmt.Sprintf("sign error: %v", err))
		s.sendError(fmt.Errorf("sign tx: %w", err))
		return
	}

	err = s.rpc.SendTransaction(s.ctx, signedTx)
	txHash := signedTx.Hash().Hex()
	if err != nil {
		s.logCorrection(task, nonce, txHash, false, fmt.Sprintf("send error: %v", err))
		s.sendError(fmt.Errorf("send tx: %w", err))
		return
	}

	s.logCorrection(task, nonce, txHash, true, "")
}

func (s *SubmitLoop) logCorrection(task *CorrectionTask, nonce uint64, txHash string, success bool, errMsg string) {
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