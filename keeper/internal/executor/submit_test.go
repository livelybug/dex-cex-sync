package executor

import (
	"context"
	"fmt"
	"math/big"
	"testing"
	"time"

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

func TestSubmitLoopCreation(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(store)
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

	loop := NewSubmitLoop(store)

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

	loop := NewSubmitLoop(store)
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

	loop := NewSubmitLoop(store)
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

	loop := NewSubmitLoop(store)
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
