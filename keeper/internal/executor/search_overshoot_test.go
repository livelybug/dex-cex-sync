package executor

// Incident regression (keeper log 2026-10-21 21:27:42→21:28:03, v4 eth_btc
// pool 0x4d93…102F1, correction_logs 08:59–13:28 UTC): the pool sits ~1120×
// price-inverted (33.1510534128 BTC per ETH vs Binance ≈ 0.0296). The search
// returns a sell whose *average execution price* matches the target, the swap
// executes, and the pool's marginal price lands at target²/p ≈ 2.66e-5 BTC/ETH
// — deviation −99.91%, the exact mirror image of the +111,856% it set out to
// fix. The next block buys back to ~33.15 and the keeper ping-pongs forever.
//
// Root cause under test: estimateDeviationAfterSwap equates the swap's
// effective price out/in — for a constant-product pool exactly
// sqrt(p·p′), the geometric mean of the pre/post marginal prices — with the
// post-swap pool price. Matching effective = target therefore lands the pool
// at p′ = target²/p, not at target. Negligible when the pre-swap deviation is
// ±1–3%; catastrophic on the inverted pool.

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

// Incident figures from the 2026-10-21 keeper log and correction_logs row
// (13:28:00 UTC): pool marginal price, Binance-derived target, and the
// executed swap (0.326912 ETH in → 0.00968281 BTC out).
const (
	incidentPrice  = 33.1510534128   // BTC per ETH, quote-per-base
	incidentTarget = 0.0296107793256 // derivedRef, BTC per ETH
)

// incidentQuoter models the inverted pool as constant product with the
// reserves implied by the incident swap (x = BTC ≈ 0.009694, y = ETH ≈
// 0.000292, x/y = 33.151). Reuses cpQuoter (mockBase = ETH = base,
// mockQuote = BTC = quote).
func incidentQuoter() *cpQuoter {
	return &cpQuoter{
		reserveBase:  big.NewInt(292462000000000),  // 0.000292462 ETH
		reserveQuote: big.NewInt(9694200000000000), // 0.0096942 BTC
	}
}

// executeSell mutates the quoter's reserves by selling amountIn base and
// returns the post-swap marginal price (quote per base).
func executeSell(q *cpQuoter, amountIn *big.Int) float64 {
	out := new(big.Int).Div(
		new(big.Int).Mul(q.reserveQuote, amountIn),
		new(big.Int).Add(q.reserveBase, amountIn),
	)
	q.reserveBase = new(big.Int).Add(q.reserveBase, amountIn)
	q.reserveQuote = new(big.Int).Sub(q.reserveQuote, out)
	price, _ := new(big.Float).Quo(
		new(big.Float).SetInt(q.reserveQuote),
		new(big.Float).SetInt(q.reserveBase),
	).Float64()
	return price
}

// executeBuy mutates the quoter's reserves by spending amountIn quote and
// returns the post-swap marginal price (quote per base).
func executeBuy(q *cpQuoter, amountIn *big.Int) float64 {
	out := new(big.Int).Div(
		new(big.Int).Mul(q.reserveBase, amountIn),
		new(big.Int).Add(q.reserveQuote, amountIn),
	)
	q.reserveQuote = new(big.Int).Add(q.reserveQuote, amountIn)
	q.reserveBase = new(big.Int).Sub(q.reserveBase, out)
	price, _ := new(big.Float).Quo(
		new(big.Float).SetInt(q.reserveQuote),
		new(big.Float).SetInt(q.reserveBase),
	).Float64()
	return price
}

// keeperReserveLimit mirrors keeper.computeReserveLimit for the incident:
// quoteLimit (1e6 tokens) / chainPrice when selling base; the full quoteLimit
// when buying base.
func keeperReserveLimit(price float64) *big.Int {
	limitFloat := new(big.Float).Quo(big.NewFloat(1e24), big.NewFloat(price))
	limit, _ := limitFloat.Int(nil)
	return limit
}

// TestSearchOvershootsOnDeeplyDeviatedPool pins the acceptance criterion the
// search itself claims: the executed swap must bring the *pool's* post-swap
// marginal price within ±1% of the target. On the incident's 1120×-inverted
// pool the current estimator instead lands at target²/p — deviation ≈
// −99.91% — and the follow-up buy bounces the pool back to ~33 BTC/ETH.
func TestSearchOvershootsOnDeeplyDeviatedPool(t *testing.T) {
	ctx := context.Background()

	t.Run("sell overshots to the mirror image", func(t *testing.T) {
		quoter := incidentQuoter()

		result, err := SearchOptimalAmount(
			ctx, quoter, common.Address{}, mockBase, true,
			incidentTarget, keeperReserveLimit(incidentPrice), DefaultSearchConfig(),
		)
		if err != nil {
			t.Fatalf("search found no candidate on the inverted pool: %v", err)
		}

		postPrice := executeSell(quoter, result.AmountIn)
		deviation := (postPrice - incidentTarget) / incidentTarget
		t.Logf("amountIn=%s wei, post-swap pool price=%.10f, deviation=%+.4f%%",
			result.AmountIn, postPrice, deviation*100)

		if abs(deviation) > 0.01 {
			t.Errorf("post-swap pool deviation = %+.4f%%, want within ±1%% of target %.10f (mirror-formula target²/p = %.10f)",
				deviation*100, incidentTarget, incidentTarget*incidentTarget/incidentPrice)
		}
	})

	t.Run("follow-up buy bounces back to the inversion", func(t *testing.T) {
		quoter := incidentQuoter()

		sell, err := SearchOptimalAmount(
			ctx, quoter, common.Address{}, mockBase, true,
			incidentTarget, keeperReserveLimit(incidentPrice), DefaultSearchConfig(),
		)
		if err != nil {
			t.Fatalf("sell search: %v", err)
		}
		executeSell(quoter, sell.AmountIn)

		// Pool now sits at −99.91%; DetermineDirection flips to buy base.
		tokenIn, isSellBase := DetermineDirection(-0.999, mockBase, mockQuote)
		buy, err := SearchOptimalAmount(
			ctx, quoter, common.Address{}, tokenIn, isSellBase,
			incidentTarget, keeperReserveLimit(1), DefaultSearchConfig(),
		)
		if err != nil {
			t.Fatalf("buy search: %v", err)
		}

		postPrice := executeBuy(quoter, buy.AmountIn)
		deviation := (postPrice - incidentTarget) / incidentTarget
		t.Logf("amountIn=%s wei, post-swap pool price=%.10f, deviation=%+.4f%%",
			buy.AmountIn, postPrice, deviation*100)

		if abs(deviation) > 0.01 {
			t.Errorf("post-swap pool deviation = %+.4f%%, want within ±1%% of target %.10f (back near the 33.15 BTC/ETH inversion)",
				deviation*100, incidentTarget)
		}
	})
}

// TestSearchUnderDepthCapCannotDrainThePool locks the issue-#38 guardrail:
// whatever the search would like to propose, the reserve limit fed to it caps
// the input at SearchConfig.ReserveLimitFraction of the pool's input-side
// depth. Under the incident-time 0.00029 ETH side the ±1% target needs
// ≈9.493e15 wei (32.5× that side, constant-product closed form) — far past a
// 10% cap — so the search must report "no swap amount found" instead of
// proposing the 0.326912 ETH drain the old 1M-token budget allowed. Under a
// seeded 0.1 ETH side's 10% cap (1e16 wei) that same amount is in-cap, so
// since the #59 limit-rung fix the search finds it — and the guardrail that
// matters, never exceeding the cap, is asserted on the found candidate.
func TestSearchUnderDepthCapCannotDrainThePool(t *testing.T) {
	ctx := context.Background()
	caps := []struct {
		name        string
		cap         *big.Int
		expectFound bool
	}{
		{"10% of the incident-time ETH side", new(big.Int).Div(incidentQuoter().reserveBase, big.NewInt(10)), false},
		{"10% of the seeded 0.1 ETH side", big.NewInt(1e16), true},
	}

	for _, tc := range caps {
		t.Run(tc.name, func(t *testing.T) {
			result, err := SearchOptimalAmount(
				ctx, incidentQuoter(), common.Address{}, mockBase, true,
				incidentTarget, tc.cap, DefaultSearchConfig(),
			)
			if !tc.expectFound {
				if err == nil {
					t.Fatal("search must not accept a candidate when the depth cap keeps every rung out of the ±1% window")
				}
				if !strings.Contains(err.Error(), "no swap amount found") {
					t.Errorf("error should report no candidate, got: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("search must find the in-cap candidate: %v", err)
			}
			if result.AmountIn.Cmp(tc.cap) > 0 {
				t.Errorf("amountIn %s wei exceeds the depth cap %s wei", result.AmountIn, tc.cap)
			}
		})
	}
}

// TestSearchFindsWindowWithinDepthCap pins the other half of the guardrail:
// the cap must not shrink below the real ±1% windows on the seeded pools. A
// pool at +4% needs only ≈1.98% of the input side (√1.04−1) to land on the
// target — comfortably inside a 10% cap — so the search must find a candidate
// and that candidate must respect the cap.
func TestSearchFindsWindowWithinDepthCap(t *testing.T) {
	// Seeded eth_usdt-shaped pool: 0.1 base tokens against 2000 quote tokens
	// → marginal price 20000; target 20000/1.04 ≈ 19230.77.
	quoter := &cpQuoter{
		reserveBase:  big.NewInt(1e17),
		reserveQuote: new(big.Int).Mul(big.NewInt(2000), big.NewInt(1e18)),
	}
	target := 20000.0 / 1.04
	cap := new(big.Int).Div(quoter.reserveBase, big.NewInt(10)) // 10% of the input side

	result, err := SearchOptimalAmount(
		context.Background(), quoter, common.Address{}, mockBase, true,
		target, cap, DefaultSearchConfig(),
	)
	if err != nil {
		t.Fatalf("search must find the ±1%% window inside the depth cap: %v", err)
	}
	if result.AmountIn.Cmp(cap) > 0 {
		t.Errorf("amountIn %s wei exceeds the depth cap %s wei", result.AmountIn, cap)
	}

	// Closed form: landing on the target needs √(xy/target) − x ≈ 1.98e15 wei;
	// allow the ±1% window's bounds with margin.
	lo, hi := big.NewInt(1e15), big.NewInt(3e15)
	if result.AmountIn.Cmp(lo) < 0 || result.AmountIn.Cmp(hi) > 0 {
		t.Errorf("amountIn = %s wei, want within the ±1%% window ≈ [%s, %s]", result.AmountIn, lo, hi)
	}
}
