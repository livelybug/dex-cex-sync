package monitor

import (
	"bytes"
	"context"
	"log"
	"math"
	"math/big"
	"os"
	"strings"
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
			Pair:       "BTCUSDT",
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
	if pair != "BTCUSDT" {
		t.Errorf("pair = %s, want BTCUSDT", pair)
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
			Price0Per1:  big.NewFloat(0.05),
			Price1Per0:  big.NewFloat(20.0),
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
			Pair:        "ETHBTC",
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

// invertedPoolFixture builds a derived eth_btc pool seeded with an inverted
// price: 1 ETH = 34.472243 in-pool BTC while the Binance-implied reference is
// 2950/100000 = 0.0295 BTC/ETH — the shape observed live in issue #36.
func invertedPoolFixture(poolAddr string) (map[string]*chain.PoolPrice, map[string]float64, []PoolConfig) {
	ethAddr := common.HexToAddress("0xeeee")
	btcAddr := common.HexToAddress("0xbbbb")

	poolPrices := map[string]*chain.PoolPrice{
		poolAddr: {
			PoolAddress: common.HexToAddress(poolAddr),
			Version:     chain.VersionV4,
			Token0:      ethAddr, // base == token0 → chainPrice = Price0Per1
			Token1:      btcAddr,
			Price0Per1:  big.NewFloat(34.472243),
			Price1Per0:  big.NewFloat(0.029009),
		},
	}

	binancePrices := map[string]float64{
		"ETHUSDT": 2950.0,
		"BTCUSDT": 100000.0,
	}

	configs := []PoolConfig{
		{
			Address:     poolAddr,
			Version:     "v4",
			Pair:        "eth_btc",
			BaseToken:   ethAddr,
			QuoteToken:  btcAddr,
			IsDerived:   true,
			DerivedFrom: "ETHUSDT,BTCUSDT",
		},
	}

	return poolPrices, binancePrices, configs
}

// TestWriteSnapshotsDerivedInvertedKeepsRawDeviation pins issue #36: an
// inverted pool must store the raw quote-per-base deviation (≈ +116755%),
// never the unit-mismatched flipped one (≈ -1.66%).
func TestWriteSnapshotsDerivedInvertedKeepsRawDeviation(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	poolPrices, binancePrices, configs := invertedPoolFixture("0xinv")

	if err := WriteSnapshots(context.Background(), store, poolPrices, binancePrices, configs, 12347); err != nil {
		t.Fatalf("WriteSnapshots() error = %v", err)
	}

	var chainPrice, binancePrice, deviation float64
	err := store.DB().QueryRow(
		"SELECT chain_price, binance_price, deviation FROM price_snapshots WHERE pool_address = ?",
		"0xinv",
	).Scan(&chainPrice, &binancePrice, &deviation)
	if err != nil {
		t.Fatalf("query snapshot: %v", err)
	}

	if binancePrice != 0.0295 {
		t.Errorf("binance_price = %v, want 0.0295", binancePrice)
	}
	if math.Abs(chainPrice-34.472243) > 1e-6 {
		t.Errorf("chain_price = %v, want raw 34.472243 (not flipped 0.029009)", chainPrice)
	}
	wantDeviation := (34.472243 - 0.0295) / 0.0295 // ≈ 1167.55
	if math.Abs(deviation-wantDeviation) > 0.01 {
		t.Errorf("deviation = %v, want raw %v (not flipped ≈ -0.0166)", deviation, wantDeviation)
	}
}

// TestWriteSnapshotsInvertedWarnsOncePerRun pins issue #36: the snapshot path
// warns about a price-inverted pool at most once per run and never emits the
// old flip log lines.
func TestWriteSnapshotsInvertedWarnsOncePerRun(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	poolPrices, binancePrices, configs := invertedPoolFixture("0xinv-once")

	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	for i := 0; i < 2; i++ {
		if err := WriteSnapshots(context.Background(), store, poolPrices, binancePrices, configs, uint64(12348+i)); err != nil {
			t.Fatalf("WriteSnapshots() call %d error = %v", i+1, err)
		}
	}

	output := buf.String()
	if n := strings.Count(output, "price-inverted"); n != 1 {
		t.Errorf("price-inverted warning count = %d, want 1 (once per run)\nlog:\n%s", n, output)
	}
	if strings.Contains(output, "trying opposite price direction") {
		t.Errorf("old flip log line still present:\n%s", output)
	}
	if strings.Contains(output, "adjusted chainPrice") {
		t.Errorf("old adjusted-chainPrice log line still present:\n%s", output)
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