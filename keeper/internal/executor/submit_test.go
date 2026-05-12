package executor

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"dex-cex-sync/keeper/internal/db"
)

func TestSubmitLoopCreation(t *testing.T) {
	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(privateKey, big.NewInt(11155111), nil, store)
	if loop == nil {
		t.Fatal("NewSubmitLoop returned nil")
	}

	expectedAddr := crypto.PubkeyToAddress(privateKey.PublicKey)
	if loop.fromAddr != expectedAddr {
		t.Errorf("fromAddr = %v, want %v", loop.fromAddr, expectedAddr)
	}
}

func TestSubmitLoopChannelFull(t *testing.T) {
	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(privateKey, big.NewInt(11155111), nil, store)

	// Fill the channel
	for i := 0; i < 16; i++ {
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
	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer store.Close()

	loop := NewSubmitLoop(privateKey, big.NewInt(11155111), nil, store)
	// Don't start the goroutine since rpc is nil — just test Stop() works.
	loop.Stop()

	// After stop, the context should be cancelled
	select {
	case <-loop.ctx.Done():
	default:
		t.Error("expected context to be cancelled after Stop()")
	}
}