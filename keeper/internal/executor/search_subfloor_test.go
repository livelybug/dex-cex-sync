package executor

// Regression guard for issue #64: the sizing ladder builds its rungs from the
// 1e12 floor upward and only appended the cap when the last rung differed from
// it, so a cap below the floor left the ladder empty. The live v4_btc_usdt
// pool — input-side cap 10861047243 wei after its price ran away to 6.9e14 —
// logged "reserve limit … below the search floor …; no candidates probed"
// every cycle and could never fire a correction, even though the cap-sized
// swap is exactly the largest correction the cap permits. The cap must be the
// final rung even below the floor, like any other cap (issue #59).

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestSearchOptimalAmountProbesSubFloorCap(t *testing.T) {
	// A tiny pool 21% over target: 9e12 wei of base at price 72600 vs Binance
	// 60000. Selling the full 10% cap divides a constant-product price by
	// 1.1² = 1.21, landing exactly on the target — and the cap (9e11 wei) sits
	// below the 1e12 search floor, exercising the sub-floor cap path.
	quoter := &cpQuoter{
		reserveBase:  mustWei("9000000000000"),
		reserveQuote: mustWei("653400000000000000"), // 72600 * 9e12
	}
	reserveLimit := mustWei("900000000000") // 10% of the base reserve

	result, err := SearchOptimalAmount(
		context.Background(), quoter, common.Address{}, mockBase, true,
		60000, reserveLimit, DefaultSearchConfig(),
	)
	if err != nil {
		t.Fatalf("search must probe the sub-floor cap and find the correction: %v", err)
	}
	if result == nil || result.AmountIn == nil || result.AmountIn.Sign() <= 0 {
		t.Fatalf("expected a positive amountIn, got %+v", result)
	}
	if result.AmountIn.Cmp(reserveLimit) > 0 {
		t.Errorf("AmountIn = %s wei exceeds the reserve limit %s", result.AmountIn, reserveLimit)
	}
	// The landed price (post-swap marginal, quote-per-base when selling base)
	// must sit inside the ±1% acceptance window around 60000 — the spec the
	// search exists to satisfy, checked independently of the ladder mechanics.
	landed, _ := result.Quote.MarginalPriceOutPerIn.Float64()
	if landed < 60000*0.99 || landed > 60000*1.01 {
		t.Errorf("landed price = %f, want within [%.0f, %.0f]", landed, 60000*0.99, 60000*1.01)
	}
}
