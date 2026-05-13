package db_test

import (
	"testing"
	"time"

	"dex-cex-sync/keeper/internal/db"
)

func TestQueryPriceHistory(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	if err := store.InsertPriceSnapshot("0xpool-old", "v3", "btc_usdt", 68000, 67900, 0.15, 10, now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("InsertPriceSnapshot() old error = %v", err)
	}
	if err := store.InsertPriceSnapshot("0xpool-a", "v3", "btc_usdt", 69000, 68950, 0.07, 11, now.Add(-50*time.Minute)); err != nil {
		t.Fatalf("InsertPriceSnapshot() pool-a error = %v", err)
	}
	if err := store.InsertPriceSnapshot("0xpool-b", "v4", "eth_usdt", 3500, 3495, 0.14, 12, now.Add(-10*time.Minute)); err != nil {
		t.Fatalf("InsertPriceSnapshot() pool-b error = %v", err)
	}

	tests := []struct {
		name        string
		poolVersion string
		pair        string
		hours       int
		wantPools   []string
	}{
		{
			name:      "default hours returns last hour ordered ascending",
			hours:     0,
			wantPools: []string{"0xpool-a", "0xpool-b"},
		},
		{
			name:        "filters by pool version",
			poolVersion: "v3",
			hours:       1,
			wantPools:   []string{"0xpool-a"},
		},
		{
			name:      "filters by pair",
			pair:      "eth_usdt",
			hours:     1,
			wantPools: []string{"0xpool-b"},
		},
		{
			name:      "pair normalization from frontend format",
			pair:      "ETH-USDT",
			hours:     1,
			wantPools: []string{"0xpool-b"},
		},
		{
			name:      "larger window includes older rows",
			hours:     3,
			wantPools: []string{"0xpool-old", "0xpool-a", "0xpool-b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows, err := store.QueryPriceHistory(tt.poolVersion, tt.pair, tt.hours)
			if err != nil {
				t.Fatalf("QueryPriceHistory() error = %v", err)
			}
			if len(rows) != len(tt.wantPools) {
				t.Fatalf("QueryPriceHistory() len = %d, want %d", len(rows), len(tt.wantPools))
			}
			for i, row := range rows {
				if row.PoolAddress != tt.wantPools[i] {
					t.Errorf("row %d pool_address = %s, want %s", i, row.PoolAddress, tt.wantPools[i])
				}
				if i > 0 && row.Timestamp.Before(rows[i-1].Timestamp) {
					t.Errorf("row %d timestamp %v is before previous timestamp %v", i, row.Timestamp, rows[i-1].Timestamp)
				}
			}
		})
	}
}

func TestQuerySwapEvents(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	if err := store.InsertSwapEvent(100, "0xtx1", 1, "0xpool-a", "0x00000000000000000000000000000000000000aa", "1", "0", "0", "100", now.Add(-3*time.Minute)); err != nil {
		t.Fatalf("InsertSwapEvent() tx1 error = %v", err)
	}
	if err := store.InsertSwapEvent(101, "0xtx2", 0, "0xpool-a", "0x00000000000000000000000000000000000000bb", "2", "0", "0", "200", now.Add(-2*time.Minute)); err != nil {
		t.Fatalf("InsertSwapEvent() tx2 error = %v", err)
	}
	if err := store.InsertSwapEvent(101, "0xtx3", 2, "0xpool-b", "0x00000000000000000000000000000000000000aa", "3", "0", "0", "300", now.Add(-1*time.Minute)); err != nil {
		t.Fatalf("InsertSwapEvent() tx3 error = %v", err)
	}

	tests := []struct {
		name     string
		address  string
		wantTxes []string
	}{
		{
			name:     "returns all events in block and log order",
			wantTxes: []string{"0xtx3", "0xtx2", "0xtx1"},
		},
		{
			name:     "filters by sender",
			address:  "0x00000000000000000000000000000000000000aa",
			wantTxes: []string{"0xtx3", "0xtx1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows, err := store.QuerySwapEvents(tt.address)
			if err != nil {
				t.Fatalf("QuerySwapEvents() error = %v", err)
			}
			if len(rows) != len(tt.wantTxes) {
				t.Fatalf("QuerySwapEvents() len = %d, want %d", len(rows), len(tt.wantTxes))
			}
			for i, row := range rows {
				if row.TxHash != tt.wantTxes[i] {
					t.Errorf("row %d tx_hash = %s, want %s", i, row.TxHash, tt.wantTxes[i])
				}
			}
		})
	}
}

func TestGetUniqueSenders(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	if err := store.InsertSwapEvent(100, "0xtx1", 0, "0xpool-a", "0x00000000000000000000000000000000000000bb", "1", "0", "0", "1", now); err != nil {
		t.Fatalf("InsertSwapEvent() tx1 error = %v", err)
	}
	if err := store.InsertSwapEvent(101, "0xtx2", 1, "0xpool-a", "0x00000000000000000000000000000000000000aa", "1", "0", "0", "1", now); err != nil {
		t.Fatalf("InsertSwapEvent() tx2 error = %v", err)
	}
	if err := store.InsertSwapEvent(102, "0xtx3", 2, "0xpool-a", "0x00000000000000000000000000000000000000bb", "1", "0", "0", "1", now); err != nil {
		t.Fatalf("InsertSwapEvent() tx3 error = %v", err)
	}

	senders, err := store.GetUniqueSenders()
	if err != nil {
		t.Fatalf("GetUniqueSenders() error = %v", err)
	}

	want := []string{
		"0x00000000000000000000000000000000000000aa",
		"0x00000000000000000000000000000000000000bb",
	}
	if len(senders) != len(want) {
		t.Fatalf("GetUniqueSenders() len = %d, want %d", len(senders), len(want))
	}
	for i := range want {
		if senders[i] != want[i] {
			t.Errorf("sender %d = %s, want %s", i, senders[i], want[i])
		}
	}
}

func TestGetLatestPriceSnapshots(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	insertions := []struct {
		poolAddress string
		poolVersion string
		pair        string
		blockNumber uint64
		timestamp   time.Time
	}{
		{"0xpool-a", "v3", "btc_usdt", 10, now.Add(-2 * time.Hour)},
		{"0xpool-a", "v3", "btc_usdt", 20, now.Add(-1 * time.Hour)},
		{"0xpool-a", "v4", "eth_usdt", 30, now.Add(-30 * time.Minute)},
		{"0xpool-b", "v4", "eth_usdt", 40, now.Add(-45 * time.Minute)},
		{"0xpool-b", "v4", "eth_usdt", 50, now.Add(-15 * time.Minute)},
	}

	for _, insertion := range insertions {
		if err := store.InsertPriceSnapshot(insertion.poolAddress, insertion.poolVersion, insertion.pair, 1, 1, 0, insertion.blockNumber, insertion.timestamp); err != nil {
			t.Fatalf("InsertPriceSnapshot(%s, %s) error = %v", insertion.poolAddress, insertion.pair, err)
		}
	}

	rows, err := store.GetLatestPriceSnapshots()
	if err != nil {
		t.Fatalf("GetLatestPriceSnapshots() error = %v", err)
	}

	if len(rows) != 3 {
		t.Fatalf("GetLatestPriceSnapshots() len = %d, want 3", len(rows))
	}

	gotBlocks := map[string]uint64{}
	for _, row := range rows {
		gotBlocks[row.PoolAddress+"|"+row.Pair] = row.BlockNumber
	}

	wantBlocks := map[string]uint64{
		"0xpool-a|btc_usdt": 20,
		"0xpool-a|eth_usdt": 30,
		"0xpool-b|eth_usdt": 50,
	}
	for key, want := range wantBlocks {
		if gotBlocks[key] != want {
			t.Errorf("snapshot %s block_number = %d, want %d", key, gotBlocks[key], want)
		}
	}
}

func TestGetLatestCorrections(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	if err := store.InsertCorrectionLog("0xpool-a", "v3", 100, 101, 1, "buy", "1", "1", "0xtx1", true, "", now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("InsertCorrectionLog() tx1 error = %v", err)
	}
	if err := store.InsertCorrectionLog("0xpool-a", "v3", 100, 101, 1, "buy", "1", "1", "0xtx2", false, "failed", now.Add(-1*time.Hour)); err != nil {
		t.Fatalf("InsertCorrectionLog() tx2 error = %v", err)
	}
	if err := store.InsertCorrectionLog("0xpool-a", "v3", 100, 101, 1, "buy", "1", "1", "0xtx3", true, "", now.Add(-30*time.Minute)); err != nil {
		t.Fatalf("InsertCorrectionLog() tx3 error = %v", err)
	}
	if err := store.InsertCorrectionLog("0xpool-b", "v4", 200, 199, -0.5, "sell", "2", "2", "0xtx4", true, "", now.Add(-45*time.Minute)); err != nil {
		t.Fatalf("InsertCorrectionLog() tx4 error = %v", err)
	}

	latest, err := store.GetLatestCorrections()
	if err != nil {
		t.Fatalf("GetLatestCorrections() error = %v", err)
	}

	if len(latest) != 2 {
		t.Fatalf("GetLatestCorrections() len = %d, want 2", len(latest))
	}
	if !latest["0xpool-a"].Equal(now.Add(-30 * time.Minute)) {
		t.Errorf("pool-a latest = %v, want %v", latest["0xpool-a"], now.Add(-30*time.Minute))
	}
	if !latest["0xpool-b"].Equal(now.Add(-45 * time.Minute)) {
		t.Errorf("pool-b latest = %v, want %v", latest["0xpool-b"], now.Add(-45*time.Minute))
	}
}

func newTestStore(t *testing.T) *db.Store {
	t.Helper()

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	})

	return store
}
