//go:build integration

// Live-Sepolia E2E regression guard for the #46 fix of #37 (issue #59):
// after a manual price shock, the keeper detects the deviation and corrects
// the pool back within ±1% of Binance inside a 5N-block window (N = the
// pool's check_interval override in deploy/config.json).
//
// Env gates: SEPOLIA_RPC_URL and PRIVATE_KEY (env or deploy/.env) select the
// manipulator/keeper EOA; KEEPER_API_URL (default: the Cloudflare
// container) selects the keeper to test against — when that keeper is not
// usable the harness starts one locally from this checkout.
//
// Hermetic `go test ./...` is unaffected: this file only builds with
// -tags integration.

package e2e

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestMain stops a locally started keeper so it never outlives the test run.
func TestMain(m *testing.M) {
	code := m.Run()
	stopLocalKeeper()
	os.Exit(code)
}

// TestE2ECorrectionV3BTCUSDT — issue #59 Task 1: one full cycle on
// v3_btc_usdt, both directions (0.90× down, then 1.15× up).
func TestE2ECorrectionV3BTCUSDT(t *testing.T) {
	h := newHarness(t)
	defer h.rpc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	h.preflight(ctx, minManipulatorETH)
	h.runAndReport(ctx, bothDirections("v3_btc_usdt"))
}

// TestE2ECorrectionV4BTCUSDT — issue #59 Task 2: the same cycle on
// v4_btc_usdt, exercising the draft-era PoolManager swap mechanics through
// the test's own signer.
func TestE2ECorrectionV4BTCUSDT(t *testing.T) {
	h := newHarness(t)
	defer h.rpc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	h.preflight(ctx, minManipulatorETH)
	h.runAndReport(ctx, bothDirections("v4_btc_usdt"))
}

// TestE2ECorrectionFullRun — issue #59 Task 3: all four monitored non-V2
// pools, both directions each, sequentially in the listed order
// (v3_btc_usdt → v4_btc_usdt → v4_eth_usdt → v4_eth_btc), aborting on the
// first failed phase with a per-phase summary. v4_eth_btc judges deviation
// against the derived ETHUSDT/BTCUSDT reference.
func TestE2ECorrectionFullRun(t *testing.T) {
	h := newHarness(t)
	defer h.rpc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()

	h.preflight(ctx, fullRunGasFloor)

	var plans []phasePlan
	for _, key := range monitoredPoolKeys {
		plans = append(plans, bothDirections(key)...)
	}
	h.runAndReport(ctx, plans)
}
