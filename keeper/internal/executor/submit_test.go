package executor

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"dex-cex-sync/keeper/internal/db"
)

type traderCall struct {
	poolAddress  common.Address
	tokenIn      common.Address
	amountIn     *big.Int
	minAmountOut *big.Int
}

type stubPoolTrader struct {
	tx    *types.Transaction
	err   error
	calls chan traderCall
}

func (s *stubPoolTrader) ExecuteSwap(_ context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int, minAmountOut *big.Int) (*types.Transaction, error) {
	if s.calls != nil {
		s.calls <- traderCall{
			poolAddress:  poolAddress,
			tokenIn:      tokenIn,
			amountIn:     new(big.Int).Set(amountIn),
			minAmountOut: new(big.Int).Set(minAmountOut),
		}
	}
	return s.tx, s.err
}

// stubReceiptReader returns a canned receipt. While receipt and err are both
// nil it answers ethereum.NotFound, ethclient's "still pending" reply. seq
// errors are returned (in order) before the receipt, modelling transient RPC
// failures. block, if set, must be closed before any receipt is returned.
type stubReceiptReader struct {
	receipt *types.Receipt
	err     error
	seq     []error
	block   chan struct{}
	calls   chan common.Hash
	idx     int
}

func (s *stubReceiptReader) TransactionReceipt(ctx context.Context, txHash common.Hash) (*types.Receipt, error) {
	if s.calls != nil {
		s.calls <- txHash
	}
	if s.block != nil {
		select { // ctx.Done lets Stop() return if a test fails before close(block)
		case <-s.block:
		case <-ctx.Done():
		}
	}
	if s.idx < len(s.seq) {
		err := s.seq[s.idx]
		s.idx++
		return nil, err
	}
	if s.receipt == nil && s.err == nil {
		return nil, ethereum.NotFound
	}
	return s.receipt, s.err
}

func TestSubmitLoopCreation(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, nil)
	if loop == nil {
		t.Fatal("NewSubmitLoop returned nil")
	}
	if loop.store != store {
		t.Fatal("submit loop store was not retained")
	}
}

func TestSubmitLoopChannelFull(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, nil)

	// Fill the channel
	for i := range 16 {
		err := loop.Submit(&CorrectionTask{
			PoolAddress: common.HexToAddress("0xpool"),
			AmountIn:    big.NewInt(int64(i + 1)),
		})
		if err != nil {
			t.Fatalf("Submit(%d) unexpected error: %v", i, err)
		}
	}

	// The 17th should fail because channel is full
	err = loop.Submit(&CorrectionTask{
		PoolAddress: common.HexToAddress("0xpool"),
		AmountIn:    big.NewInt(17),
	})
	if err == nil {
		t.Error("expected channel-full error, got nil")
	}
}

func TestSubmitLoopStop(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, nil)
	// Don't start the goroutine since rpc is nil — just test Stop() works.
	loop.Stop()

	// After stop, the context should be cancelled
	select {
	case <-loop.ctx.Done():
	default:
		t.Error("expected context to be cancelled after Stop()")
	}
}

func TestSubmitLoopExecutesSwapViaTrader(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, &stubReceiptReader{receipt: &types.Receipt{Status: 1}})
	loop.Start()
	defer loop.Stop()

	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000a1")
	tokenIn := common.HexToAddress("0x00000000000000000000000000000000000000b2")
	tx := types.NewTransaction(7, common.HexToAddress("0x00000000000000000000000000000000000000c3"), big.NewInt(0), 21000, big.NewInt(1), []byte{0x01})
	trader := &stubPoolTrader{tx: tx, calls: make(chan traderCall, 1)}

	if err := loop.Submit(&CorrectionTask{
		PoolAddress:  poolAddress,
		PoolVersion:  "v3",
		TokenIn:      tokenIn,
		AmountIn:     big.NewInt(123),
		MinAmountOut: big.NewInt(456),
		Trader:       trader,
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	select {
	case call := <-trader.calls:
		if call.poolAddress != poolAddress {
			t.Fatalf("poolAddress = %s, want %s", call.poolAddress.Hex(), poolAddress.Hex())
		}
		if call.tokenIn != tokenIn {
			t.Fatalf("tokenIn = %s, want %s", call.tokenIn.Hex(), tokenIn.Hex())
		}
		if call.amountIn.Cmp(big.NewInt(123)) != 0 {
			t.Fatalf("amountIn = %s, want 123", call.amountIn.String())
		}
		if call.minAmountOut.Cmp(big.NewInt(456)) != 0 {
			t.Fatalf("minAmountOut = %s, want 456", call.minAmountOut.String())
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for trader execution")
	}

	waitForCorrectionLog(t, store, poolAddress.Hex(), true, tx.Hash().Hex(), "")

	select {
	case err := <-loop.Errors():
		t.Fatalf("unexpected async error: %v", err)
	default:
	}
}

func TestSubmitLoopReportsTraderError(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, nil)
	loop.Start()
	defer loop.Stop()

	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000d4")
	trader := &stubPoolTrader{err: fmt.Errorf("swap failed"), calls: make(chan traderCall, 1)}

	if err := loop.Submit(&CorrectionTask{
		PoolAddress:  poolAddress,
		PoolVersion:  "v2",
		TokenIn:      common.HexToAddress("0x00000000000000000000000000000000000000e5"),
		AmountIn:     big.NewInt(50),
		MinAmountOut: big.NewInt(75),
		Trader:       trader,
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	select {
	case err := <-loop.Errors():
		if err == nil || err.Error() != "execute swap: swap failed" {
			t.Fatalf("error = %v, want execute swap: swap failed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for async error")
	}

	waitForCorrectionLog(t, store, poolAddress.Hex(), false, "", "swap failed")
}

// TestSubmitLoopLogsSuccessAfterReceipt pins the issue-#48 fix: the success
// flag comes from the receipt (status 1), not from mempool acceptance.
func TestSubmitLoopLogsSuccessAfterReceipt(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, &stubReceiptReader{receipt: &types.Receipt{Status: 1}})
	loop.Start()
	defer loop.Stop()

	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000f1")
	tx := types.NewTransaction(1, common.HexToAddress("0x00000000000000000000000000000000000000f2"), big.NewInt(0), 21000, big.NewInt(1), []byte{0x01})
	trader := &stubPoolTrader{tx: tx}

	if err := loop.Submit(&CorrectionTask{
		PoolAddress: poolAddress,
		PoolVersion: "v3",
		Trader:      trader,
		Deviation:   0.02,
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	waitForCorrectionLog(t, store, poolAddress.Hex(), true, tx.Hash().Hex(), "")
	waitForInFlightCleared(t, loop, poolAddress)

	select {
	case err := <-loop.Errors():
		t.Fatalf("unexpected async error: %v", err)
	default:
	}
}

// TestSubmitLoopLogsRevertAfterReceipt pins the incident's blind spot: a
// mined-but-reverted tx must land as success=0 with the real hash and must
// not reach Errors() — Run treats that channel as fatal.
func TestSubmitLoopLogsRevertAfterReceipt(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, &stubReceiptReader{receipt: &types.Receipt{Status: 0}})
	loop.Start()
	defer loop.Stop()

	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000f3")
	tx := types.NewTransaction(2, common.HexToAddress("0x00000000000000000000000000000000000000f4"), big.NewInt(0), 71526, big.NewInt(1), []byte{0x01})
	trader := &stubPoolTrader{tx: tx}

	if err := loop.Submit(&CorrectionTask{
		PoolAddress: poolAddress,
		PoolVersion: "v4",
		Trader:      trader,
		Deviation:   0.02,
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	waitForCorrectionLog(t, store, poolAddress.Hex(), false, tx.Hash().Hex(), "reverted on-chain (status 0)")
	waitForInFlightCleared(t, loop, poolAddress)

	select {
	case err := <-loop.Errors():
		t.Fatalf("revert must not be fatal, got async error: %v", err)
	default:
	}
}

// TestSubmitLoopReceiptTimeoutLogsUnmined: a tx that never mines is recorded
// success=0 with its hash, and the pool's in-flight guard clears so the next
// block can retry with a fresh quote.
func TestSubmitLoopReceiptTimeoutLogsUnmined(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, &stubReceiptReader{})
	loop.poll = 10 * time.Millisecond
	loop.wait = 60 * time.Millisecond
	loop.Start()
	defer loop.Stop()

	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000f5")
	tx := types.NewTransaction(3, common.HexToAddress("0x00000000000000000000000000000000000000f6"), big.NewInt(0), 21000, big.NewInt(1), []byte{0x01})
	trader := &stubPoolTrader{tx: tx}

	if err := loop.Submit(&CorrectionTask{
		PoolAddress: poolAddress,
		PoolVersion: "v4",
		Trader:      trader,
		Deviation:   0.02,
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	waitForCorrectionLog(t, store, poolAddress.Hex(), false, tx.Hash().Hex(), "no receipt within 60ms")
	waitForInFlightCleared(t, loop, poolAddress)
}

// TestSubmitLoopRetriesTransientReceiptErrors: transient RPC failures during
// the receipt poll are logged and retried; they do not abort the wait.
func TestSubmitLoopRetriesTransientReceiptErrors(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	reader := &stubReceiptReader{
		receipt: &types.Receipt{Status: 1},
		seq:     []error{errors.New("rpc flake one"), errors.New("rpc flake two")},
	}
	loop := NewSubmitLoop(store, reader)
	loop.poll = 10 * time.Millisecond
	loop.Start()
	defer loop.Stop()

	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000f7")
	tx := types.NewTransaction(4, common.HexToAddress("0x00000000000000000000000000000000000000f8"), big.NewInt(0), 21000, big.NewInt(1), []byte{0x01})
	trader := &stubPoolTrader{tx: tx}

	if err := loop.Submit(&CorrectionTask{
		PoolAddress: poolAddress,
		PoolVersion: "v3",
		Trader:      trader,
		Deviation:   0.02,
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	waitForCorrectionLog(t, store, poolAddress.Hex(), true, tx.Hash().Hex(), "")
}

// TestSubmitLoopStopDoesNotWaitForReceipt: Stop() must not block on the
// receipt wait (its wg.Wait would otherwise hang for the full deadline).
func TestSubmitLoopStopDoesNotWaitForReceipt(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, &stubReceiptReader{}) // always "pending", real 2s/3m consts
	loop.Start()

	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000f9")
	tx := types.NewTransaction(5, common.HexToAddress("0x00000000000000000000000000000000000000fa"), big.NewInt(0), 21000, big.NewInt(1), []byte{0x01})

	if err := loop.Submit(&CorrectionTask{
		PoolAddress: poolAddress,
		PoolVersion: "v4",
		Trader:      &stubPoolTrader{tx: tx},
		Deviation:   0.02,
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	stopped := make(chan struct{})
	go func() {
		loop.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() blocked past 2s; the receipt wait ignores ctx cancellation")
	}
}

// TestSubmitMarksInFlightBeforeReceiptSettles pins the guard's lifetime: the
// flag is set at Submit time and stays up while the receipt is pending.
func TestSubmitMarksInFlightBeforeReceiptSettles(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	block := make(chan struct{})
	reader := &stubReceiptReader{receipt: &types.Receipt{Status: 1}, block: block, calls: make(chan common.Hash, 1)}
	loop := NewSubmitLoop(store, reader)
	loop.Start()
	defer loop.Stop()

	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000fb")
	tx := types.NewTransaction(6, common.HexToAddress("0x00000000000000000000000000000000000000fc"), big.NewInt(0), 21000, big.NewInt(1), []byte{0x01})

	if err := loop.Submit(&CorrectionTask{
		PoolAddress: poolAddress,
		PoolVersion: "v4",
		Trader:      &stubPoolTrader{tx: tx},
		Deviation:   0.02,
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}
	if !loop.IsInFlight(poolAddress) {
		t.Fatal("pool must be in flight immediately after Submit()")
	}

	<-reader.calls // worker is inside the reader: receipt pending, flag must hold
	if !loop.IsInFlight(poolAddress) {
		t.Fatal("pool must stay in flight while the receipt is pending")
	}

	close(block)
	waitForCorrectionLog(t, store, poolAddress.Hex(), true, tx.Hash().Hex(), "")
	waitForInFlightCleared(t, loop, poolAddress)
}

// TestSubmitChannelFullDoesNotMarkInFlight: a dropped task leaves no ghost
// guard behind — only an enqueued task may mark its pool in-flight.
func TestSubmitChannelFullDoesNotMarkInFlight(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store, nil)
	enqueued := common.HexToAddress("0x00000000000000000000000000000000000000fd")
	dropped := common.HexToAddress("0x00000000000000000000000000000000000000fe")

	for i := range 16 {
		if err := loop.Submit(&CorrectionTask{PoolAddress: enqueued}); err != nil {
			t.Fatalf("Submit(%d) unexpected error: %v", i, err)
		}
	}
	if err := loop.Submit(&CorrectionTask{PoolAddress: dropped}); err == nil {
		t.Fatal("expected channel-full error, got nil")
	}

	if !loop.IsInFlight(enqueued) {
		t.Error("enqueued task's pool must be marked in-flight")
	}
	if loop.IsInFlight(dropped) {
		t.Error("dropped task must not mark its pool in-flight")
	}
}

func waitForInFlightCleared(t *testing.T, loop *SubmitLoop, poolAddress common.Address) {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if !loop.IsInFlight(poolAddress) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("pool %s still in flight after the correction settled", poolAddress.Hex())
}

func waitForCorrectionLog(t *testing.T, store *db.Store, poolAddress string, wantSuccess bool, wantTxHash string, wantErrPart string) {
	t.Helper()

	deadline := time.After(time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for correction log for pool %s", poolAddress)
		case <-ticker.C:
			var txHash string
			var success bool
			var errMsg string
			err := store.DB().QueryRow(
				`SELECT tx_hash, success, error_msg FROM correction_logs WHERE pool_address = ? ORDER BY id DESC LIMIT 1`,
				poolAddress,
			).Scan(&txHash, &success, &errMsg)
			if err != nil {
				continue
			}
			if success != wantSuccess || txHash != wantTxHash {
				continue
			}
			if wantErrPart != "" && errMsg != wantErrPart {
				continue
			}
			if wantErrPart == "" && errMsg != "" {
				continue
			}
			return
		}
	}
}
