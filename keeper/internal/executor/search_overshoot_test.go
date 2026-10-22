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
