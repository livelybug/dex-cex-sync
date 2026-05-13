//go:build integration

package monitor

import (
	"context"
	"math"
	"os"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/chain"
)

func getMonitorIntegrationRPC(t *testing.T) *ethclient.Client {
	t.Helper()

	rpcURL := os.Getenv("SEPOLIA_RPC_URL")
	if rpcURL == "" {
		rpcURL = "https://rpc.sepolia.org"
	}

	client, err := ethclient.Dial(rpcURL)
	if err != nil {
		t.Skipf("cannot connect to integration RPC: %v", err)
	}

	return client
}

func getMonitorIntegrationPool(t *testing.T) common.Address {
	t.Helper()

	poolAddr := os.Getenv("SEPOLIA_V3_POOL")
	if poolAddr == "" {
		// Point SEPOLIA_RPC_URL at a local fork endpoint to run this against a forked harness.
		t.Skip("SEPOLIA_V3_POOL not set, skipping monitor integration test")
	}

	return common.HexToAddress(poolAddr)
}

func TestIntegrationDeviationDetectionFromLivePoolSnapshot(t *testing.T) {
	rpc := getMonitorIntegrationRPC(t)
	defer rpc.Close()

	poolAddr := getMonitorIntegrationPool(t)
	client := chain.NewV3Client(rpc, common.Address{}, common.Address{}, common.Address{})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	poolPrice, err := client.GetPoolPrice(ctx, poolAddr)
	if err != nil {
		t.Fatalf("GetPoolPrice(%s): %v", poolAddr.Hex(), err)
	}
	if poolPrice.Price0Per1 == nil {
		t.Fatalf("GetPoolPrice(%s) returned nil Price0Per1", poolAddr.Hex())
	}

	liveChainPrice, _ := poolPrice.Price0Per1.Float64()
	if liveChainPrice <= 0 || math.IsNaN(liveChainPrice) || math.IsInf(liveChainPrice, 0) {
		t.Fatalf("invalid live chain price %v for pool %s", liveChainPrice, poolAddr.Hex())
	}

	configs := []PoolConfig{{
		Address:    poolAddr.Hex(),
		Version:    string(chain.VersionV3),
		Pair:       "LIVE",
		BaseToken:  poolPrice.Token0,
		QuoteToken: poolPrice.Token1,
	}}

	tests := []struct {
		name          string
		binancePrice  float64
		wantDeviation float64
		wantOver      bool
	}{
		{
			name:          "positive deviation stays within threshold",
			binancePrice:  liveChainPrice / 1.0099,
			wantDeviation: 0.0099,
			wantOver:      false,
		},
		{
			name:          "positive deviation crosses threshold",
			binancePrice:  liveChainPrice / 1.0101,
			wantDeviation: 0.0101,
			wantOver:      true,
		},
		{
			name:          "negative deviation stays within threshold",
			binancePrice:  liveChainPrice / 0.9901,
			wantDeviation: -0.0099,
			wantOver:      false,
		},
		{
			name:          "negative deviation crosses threshold",
			binancePrice:  liveChainPrice / 0.9899,
			wantDeviation: -0.0101,
			wantOver:      true,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			store, cleanup := setupTestDB(t)
			defer cleanup()

			err := WriteSnapshots(
				ctx,
				store,
				map[string]*chain.PoolPrice{poolAddr.Hex(): poolPrice},
				map[string]float64{"LIVE": tt.binancePrice},
				configs,
				1,
			)
			if err != nil {
				t.Fatalf("WriteSnapshots(): %v", err)
			}

			var storedDeviation float64
			err = store.DB().QueryRow(
				"SELECT deviation FROM price_snapshots WHERE pool_address = ?",
				poolAddr.Hex(),
			).Scan(&storedDeviation)
			if err != nil {
				t.Fatalf("query snapshot deviation: %v", err)
			}

			if math.Abs(storedDeviation-tt.wantDeviation) > 1e-6 {
				t.Fatalf("stored deviation = %v, want %v", storedDeviation, tt.wantDeviation)
			}

			if got := IsOverThreshold(storedDeviation); got != tt.wantOver {
				t.Fatalf("IsOverThreshold(%v) = %v, want %v", storedDeviation, got, tt.wantOver)
			}
		})
	}
}
