package e2e

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"dex-cex-sync/keeper/internal/chain"
)

func TestParseEnvFile(t *testing.T) {
	content := "# deploy/.env\n" +
		"SEPOLIA_RPC_URL=https://ethereum-sepolia-rpc.publicnode.com\n" +
		"\n" +
		"SEPOLIA_WS_URL=wss://ethereum-sepolia-rpc.publicnode.com\n" +
		"PRIVATE_KEY=0xabc123\n" +
		"not-a-pair-line\n"
	got := parseEnvFile(content)
	want := map[string]string{
		"SEPOLIA_RPC_URL": "https://ethereum-sepolia-rpc.publicnode.com",
		"SEPOLIA_WS_URL":  "wss://ethereum-sepolia-rpc.publicnode.com",
		"PRIVATE_KEY":     "0xabc123",
	}
	if len(got) != len(want) {
		t.Fatalf("parseEnvFile returned %d keys (%v), want %d", len(got), got, len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("parseEnvFile[%q] = %q, want %q", k, got[k], v)
		}
	}
}

func TestDeriveWSURL(t *testing.T) {
	tests := []struct {
		name, rpcURL, want string
	}{
		{"publicnode is a plain scheme swap", "https://ethereum-sepolia-rpc.publicnode.com", "wss://ethereum-sepolia-rpc.publicnode.com"},
		{"alchemy is a plain scheme swap", "https://eth-sepolia.g.alchemy.com/v2/KEY", "wss://eth-sepolia.g.alchemy.com/v2/KEY"},
		{"infura inserts /ws before /v3", "https://sepolia.infura.io/v3/KEY", "wss://sepolia.infura.io/ws/v3/KEY"},
		{"already-wss URL passes through", "wss://example.com/ws", "wss://example.com/ws"},
		{"empty stays empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := deriveWSURL(tt.rpcURL); got != tt.want {
				t.Fatalf("deriveWSURL(%q) = %q, want %q", tt.rpcURL, got, tt.want)
			}
		})
	}
}

func TestRenderPhaseSummary(t *testing.T) {
	results := []phaseResult{
		{Pool: "v3_btc_usdt", Dir: "down", Factor: 0.90, Passed: true, PassOffset: 3, Window: 15, FinalDev: 0.0012},
		{Pool: "v3_btc_usdt", Dir: "up", Factor: 1.15, Passed: false, PassOffset: 0, Window: 15, FinalDev: 0.098, Err: "deviation never returned to band"},
	}
	got := renderPhaseSummary(results)
	want := "PASS v3_btc_usdt down (x0.90): in band at block +3/15, dev 0.12%\n" +
		"FAIL v3_btc_usdt up (x1.15): dev 9.80% after 15/15 blocks: deviation never returned to band\n"
	if got != want {
		t.Fatalf("renderPhaseSummary:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestWindowMultiplier pins the 2026-11-02 decision that every phase monitors
// a 5N-block window (the issue's 2N failed by one block against the keeper's
// measured ~84s correction latency). If this fails, someone changed the
// window — that must be a deliberate act, made together with the RUNBOOK's
// "Why 5N" note, not a silent drift back to 2N.
func TestWindowMultiplier(t *testing.T) {
	if windowMultiplier != 5 {
		t.Fatalf("windowMultiplier = %d, want 5 (the 5N window is a settled decision; see RUNBOOK)", windowMultiplier)
	}
	// runPhase computes window := windowMultiplier * poolInterval; the real
	// N values from deploy/config.json must land on 5N.
	for n, want := range map[int]int{2: 10, 3: 15, 4: 20} {
		if got := windowMultiplier * n; got != want {
			t.Errorf("window for N=%d = %d, want %d", n, got, want)
		}
	}
}

// TestBasePrice pins the price-reading orientation every deviation assertion
// goes through: quote-per-base, whichever side of the pair the base token is
// (V4 GetPoolPrice sorts token0/token1 by address, so both orientations
// occur across the four monitored pools).
func TestBasePrice(t *testing.T) {
	base := common.HexToAddress("0xbase")
	quote := common.HexToAddress("0xquote")
	pool := poolSpec{Base: base, Quote: quote}

	// token0 == base → price0Per1 is already quote-per-base.
	got := basePrice(&chain.PoolPrice{
		Token0:     base,
		Token1:     quote,
		Price0Per1: big.NewFloat(77792.27),
		Price1Per0: big.NewFloat(0.0000128),
	}, pool)
	if got != 77792.27 {
		t.Fatalf("basePrice with token0==base = %v, want 77792.27", got)
	}

	// token0 == quote → must flip to price1Per0.
	got = basePrice(&chain.PoolPrice{
		Token0:     quote,
		Token1:     base,
		Price0Per1: big.NewFloat(0.0000128),
		Price1Per0: big.NewFloat(0.029378),
	}, pool)
	if got != 0.029378 {
		t.Fatalf("basePrice with token0==quote = %v, want 0.029378", got)
	}
}
