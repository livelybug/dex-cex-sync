package executor

// Regression guard for issue #34 root cause 1: the doubling ladder started at
// 1e18 (one whole token), but the seeded V4 pools hold only ~0.01 BTC / ~0.1
// ETH of depth and their ±1% windows sit at 1e13–1e17 wei — below the first
// rung. The search must bracket and find sub-token windows.

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

// TestSearchOptimalAmountFindsSubTokenWindow runs the search against a shallow
// constant-product pool whose ±1% window sits far below one whole token — the
// shape of the seeded V4 pools (issue #34).
//
// Reserves: 0.05 base + 4300 quote → marginal price 86000 vs target 83333
// (+3.2%, sell side). The acceptance criterion is the post-swap marginal price
// 86000·(x/(x+a))² (issue #37), which crosses the target at a ≈ 7.94e14 wei
// and enters the ±1% window [82499.67, 84166.33] for a ∈ [5.42e14, 1.05e15]
// wei (constant-product closed form), i.e. ~0.0005–0.001 tokens. A ladder
// floored at 1e18 never samples inside that window: one whole token already
// overshoots to −95% deviation.
func TestSearchOptimalAmountFindsSubTokenWindow(t *testing.T) {
	quoter := &cpQuoter{
		reserveBase:  new(big.Int).Mul(big.NewInt(5), big.NewInt(1e16)),   // 0.05 tokens
		reserveQuote: new(big.Int).Mul(big.NewInt(4300), big.NewInt(1e18)), // 4300 tokens
	}
	reserveLimit := new(big.Int).Mul(big.NewInt(10), big.NewInt(1e18)) // 10 tokens — the old 1e18-floor ladder ran 1e18…8e18 and missed

	result, err := SearchOptimalAmount(
		context.Background(), quoter, common.Address{}, mockBase, true,
		83333, reserveLimit, DefaultSearchConfig(),
	)
	if err != nil {
		t.Fatalf("search must find the sub-token window: %v", err)
	}
	if result == nil || result.AmountIn.Sign() <= 0 {
		t.Fatalf("expected positive amountIn, got %+v", result)
	}
	lo, hi := big.NewInt(5e14), big.NewInt(1.1e15)
	if result.AmountIn.Cmp(lo) < 0 || result.AmountIn.Cmp(hi) > 0 {
		t.Errorf("amountIn = %s wei, want within the ±1%% window [%s, %s]", result.AmountIn, lo, hi)
	}
}
