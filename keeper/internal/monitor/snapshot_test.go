package monitor

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/db"
)

func TestWriteSnapshots(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	btcAddr := common.HexToAddress("0x1111")
	usdtAddr := common.HexToAddress("0x2222")

	poolPrices := map[string]*chain.PoolPrice{
		"0xpool1": {
			PoolAddress: common.HexToAddress("0xpool1"),
			Version:     chain.VersionV3,
			Token0:      btcAddr,
			Token1:      usdtAddr,
			Price0Per1:  big.NewFloat(70000.0),
			Price1Per0:  big.NewFloat(1.0 / 70000.0),
		},
	}

	binancePrices := map[string]float64{
		"BTCUSDT": 69000.0,
	}

	configs := []PoolConfig{
		{
			Address:    "0xpool1",
			Version:    "v3",
			Pair:       "btc_usdt",
			BaseToken:  btcAddr,
			QuoteToken: usdtAddr,
			IsDerived:  false,
		},
	}

	err := WriteSnapshots(context.Background(), store, poolPrices, binancePrices, configs, 12345)
	if err != nil {
		t.Fatalf("WriteSnapshots() error = %v", err)
	}

	var count int
	err = store.DB().QueryRow("SELECT COUNT(*) FROM price_snapshots").Scan(&count)
	if err != nil {
		t.Fatalf("query count: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 snapshot row, got %d", count)
	}

	var pair, poolVersion string
	var chainPrice, binancePrice, deviation float64
	var blockNumber uint64
	err = store.DB().QueryRow(
		"SELECT pool_version, pair, chain_price, binance_price, deviation, block_number FROM price_snapshots WHERE pool_address = ?",
		"0xpool1",
	).Scan(&poolVersion, &pair, &chainPrice, &binancePrice, &deviation, &blockNumber)
	if err != nil {
		t.Fatalf("query snapshot: %v", err)
	}

	if poolVersion != "v3" {
		t.Errorf("pool_version = %s, want v3", poolVersion)
	}
	if pair != "btc_usdt" {
		t.Errorf("pair = %s, want btc_usdt", pair)
	}
	if chainPrice != 70000.0 {
		t.Errorf("chain_price = %v, want 70000", chainPrice)
	}
	if binancePrice != 69000.0 {
		t.Errorf("binance_price = %v, want 69000", binancePrice)
	}
	if blockNumber != 12345 {
		t.Errorf("block_number = %d, want 12345", blockNumber)
	}
}

func TestWriteSnapshotsDerived(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ethAddr := common.HexToAddress("0xaaaa")
	btcAddr := common.HexToAddress("0xbbbb")

	var lower, higher common.Address
	if ethAddr.Hex() < btcAddr.Hex() {
		lower, higher = ethAddr, btcAddr
	} else {
		lower, higher = btcAddr, ethAddr
	}

	poolPrices := map[string]*chain.PoolPrice{
		"0xpool2": {
			PoolAddress: common.HexToAddress("0xpool2"),
			Version:     chain.VersionV4,
			Token0:      lower,
			Token1:      higher,
			Price0Per1:  big.NewFloat(20.0),
			Price1Per0:  big.NewFloat(0.05),
		},
	}

	binancePrices := map[string]float64{
		"ETHUSDT": 3500.0,
		"BTCUSDT": 70000.0,
	}

	configs := []PoolConfig{
		{
			Address:     "0xpool2",
			Version:     "v4",
			Pair:        "eth_btc",
			BaseToken:   ethAddr,
			QuoteToken:  btcAddr,
			IsDerived:   true,
			DerivedFrom: "ETHUSDT,BTCUSDT",
		},
	}

	err := WriteSnapshots(context.Background(), store, poolPrices, binancePrices, configs, 12346)
	if err != nil {
		t.Fatalf("WriteSnapshots() error = %v", err)
	}

	var count int
	err = store.DB().QueryRow("SELECT COUNT(*) FROM price_snapshots").Scan(&count)
	if err != nil {
		t.Fatalf("query count: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 snapshot row, got %d", count)
	}
}

func setupTestDB(t *testing.T) (*db.Store, func()) {
	t.Helper()
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create test db: %v", err)
	}
	return store, func() { store.Close() }
}