package executor

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"dex-cex-sync/keeper/internal/chain"
)

// SearchConfig holds parameters for the argmin search.
type SearchConfig struct {
	// ReserveLimitFraction is the maximum fraction of pool reserves to trade
	// in a single correction (e.g., 0.1 = 10%).
	ReserveLimitFraction float64
}

// DefaultSearchConfig returns sensible defaults for the argmin search.
func DefaultSearchConfig() SearchConfig {
	return SearchConfig{
		ReserveLimitFraction: 0.1,
	}
}

// SearchResult holds the result of the optimal amount search.
type SearchResult struct {
	AmountIn *big.Int
	Quote    *chain.SwapQuote
}

// searchFloorWei is the smallest amount the bracketing ladder tries. The old
// ladder started at 1e18 (one whole token), but the seeded V4 pools hold only
// ~0.01 BTC / ~0.1 ETH of depth and their ±1% windows sit at 1e13–1e17 wei —
// below the first rung (issue #34). 1e12 brackets every measured window from
// below while keeping the search a few dozen eth_calls.
const searchFloorWei = 1e12

// maxBisectionSteps bounds the binary refinement between bracketing rungs.
// Each step halves the interval, so 48 steps reach single-wei precision from
// a ×2-wide bracket; the convergence exit usually stops far sooner.
const maxBisectionSteps = 48

// refineTolerance (0.05%) is close enough to the target to stop refining: the
// acceptance window is ±1%, so further quotes buy no additional correctness.
const refineTolerance = 0.0005

// degenerateDeviation is the sentinel estimateDeviationAfterSwap returns for
// quotes it cannot price (nil/zero amounts).
const degenerateDeviation = 1e18

// SearchOptimalAmount searches for the swap amount that brings the pool price
// back within ±1% of the Binance reference, as close to the target as possible.
//
// The post-swap deviation moves monotonically through the target as the swap
// grows (selling base pushes the overpriced pool down, buying base pushes the
// underpriced pool up) and starts on the correction side of zero: positive
// when selling base, negative when buying. Strategy: double the candidate
// amount from searchFloorWei up to reserveLimit — the cap itself is always
// the final rung, even below the floor — until two rungs bracket the
// deviation's sign change, then binary-refine between them toward the zero
// crossing. If no candidate lands within ±1%, return an error saying whether
// quotes reverted or landed outside the window. A quote whose
// MarginalPriceOutPerIn is nil — the quoter could not verify where the swap
// lands — may steer the bracket but is never accepted: the search reports no
// candidate instead of executing an unverifiable swap.
func SearchOptimalAmount(
	ctx context.Context,
	quoter chain.PoolQuerier,
	poolAddr common.Address,
	tokenIn common.Address,
	isSellBase bool,
	targetPrice float64,
	reserveLimit *big.Int,
	cfg SearchConfig,
) (*SearchResult, error) {
	if reserveLimit == nil || reserveLimit.Sign() <= 0 {
		return nil, fmt.Errorf("reserve limit must be positive")
	}

	attempts, failures := 0, 0
	var lastQuoteErr error
	closestDev := degenerateDeviation // smallest-|deviation| successful quote, for the error message

	var best *SearchResult
	bestDev := 1e18

	// probe quotes one candidate amount, tracking the best in-window result.
	probe := func(amount *big.Int) (dev float64, err error) {
		attempts++
		quote, err := quoter.QuoteSwap(ctx, poolAddr, tokenIn, amount)
		if err != nil {
			failures++
			lastQuoteErr = err
			return 0, err
		}
		dev = estimateDeviationAfterSwap(quote, targetPrice, isSellBase)
		if abs(dev) < abs(closestDev) {
			closestDev = dev
		}
		// Accept a candidate only when the quoter verified where the swap
		// LANDS the pool. Without MarginalPriceOutPerIn the estimate is the
		// effective price out/in — the sqrt(p·p′) average that matched the
		// target in the #37 incident while the pool ended up at target²/p —
		// so it may steer the bracket but must not be executed (issue #37:
		// report no candidate instead of swapping unverifiably).
		if quote.MarginalPriceOutPerIn != nil {
			if absDev := abs(dev); absDev <= 0.01 && absDev < bestDev {
				best = &SearchResult{
					AmountIn: new(big.Int).Set(amount),
					Quote:    quote,
				}
				bestDev = absDev
			}
		}
		return dev, nil
	}

	// Virtual lower bracket: the un-swapped pool, whose deviation sits on the
	// correction side of zero. Never probed, only bounds the first interval.
	prevAmount := big.NewInt(1)
	prevDev := 1.0
	if !isSellBase {
		prevDev = -1.0
	}

	// The cap is always the final rung: powers of two alone can leave the
	// interval (last rung, limit] unprobed, hiding corrections sized inside
	// the cap (issue #59: a +14.3% shock needed 6.93% of the input reserve —
	// between the 512e12 rung and the 959e12 cap — and went uncorrected).
	// That includes caps below the floor itself (issue #64: a runaway-price
	// pool's cap was 1.09e10 wei, the ladder came out empty, and the keeper
	// logged "no candidates probed" every cycle) — the cap-sized swap is the
	// largest correction the cap permits, so it is probed too.
	var rungs []*big.Int
	for amount := big.NewInt(searchFloorWei); amount.Cmp(reserveLimit) <= 0; amount.Lsh(amount, 1) {
		rungs = append(rungs, new(big.Int).Set(amount))
	}
	if len(rungs) == 0 || rungs[len(rungs)-1].Cmp(reserveLimit) != 0 {
		rungs = append(rungs, new(big.Int).Set(reserveLimit))
	}
	for _, amount := range rungs {
		dev, err := probe(amount)
		if err != nil {
			continue
		}
		if dev != degenerateDeviation && (prevDev*dev < 0 || dev == 0) {
			refineBetween(prevAmount, amount, isSellBase, probe)
		}
		if best != nil && bestDev <= refineTolerance {
			return best, nil // already at the target; larger rungs cannot improve
		}
		prevAmount, prevDev = new(big.Int).Set(amount), dev
	}

	if best != nil {
		return best, nil
	}
	if failures == attempts {
		return nil, fmt.Errorf("all %d candidate quotes failed; last error: %w", failures, lastQuoteErr)
	}
	return nil, fmt.Errorf(
		"no swap amount found that brings price within ±1%% of target %.6f: %d of %d quotes landed outside the window (closest deviation %+.2f%%), %d quotes failed",
		targetPrice, attempts-failures, attempts, closestDev*100, failures)
}

// refineBetween binary-refines the deviation's sign change between lo (still
// on the correction side) and hi (past the target) toward the zero crossing,
// recording candidates through probe.
func refineBetween(lo, hi *big.Int, isSellBase bool, probe func(*big.Int) (float64, error)) {
	for step := 0; step < maxBisectionSteps; step++ {
		mid := new(big.Int).Add(lo, hi)
		mid.Rsh(mid, 1)
		if mid.Cmp(lo) == 0 || mid.Cmp(hi) == 0 {
			return // bracket collapsed to adjacent wei
		}
		dev, err := probe(mid)
		if err != nil {
			return // cannot maintain the bracket; keep what the ladder found
		}
		if abs(dev) <= refineTolerance {
			return // converged near the target; stop spending quotes
		}
		if (dev >= 0) == isSellBase {
			lo = mid
		} else {
			hi = mid
		}
	}
}

// estimateDeviationAfterSwap estimates the deviation of the pool's post-swap
// marginal price from targetPrice, in quote-per-base units.
//
// The acceptance criterion is where the swap LANDS the pool, i.e. the
// post-swap marginal price (issue #37): sizing a swap so its average
// execution price out/in equals the target lands a constant-product pool at
// p′ = target²/p — the mirror image of the error — because out/in is exactly
// sqrt(p·p′). When the quoter exposes the post-swap marginal price we use it;
// otherwise (V2, legacy quoter mocks) we fall back to the effective price,
// which is a good approximation only for small deviations.
// Selling base: the marginal is already quote-per-base. Buying base: the
// marginal is base-per-quote, so invert it.
func estimateDeviationAfterSwap(quote *chain.SwapQuote, targetPrice float64, isSellBase bool) float64 {
	if quote == nil || quote.AmountOut == nil || quote.AmountIn == nil || quote.AmountIn.Sign() == 0 {
		return degenerateDeviation
	}

	deviation := func(price float64) float64 { return (price - targetPrice) / targetPrice }

	var priceFloat float64
	if quote.MarginalPriceOutPerIn != nil {
		marginal := quote.MarginalPriceOutPerIn
		if !isSellBase {
			marginal = new(big.Float).Quo(big.NewFloat(1), marginal)
		}
		priceFloat, _ = marginal.Float64()
		if !(priceFloat > 0) { // zero, negative, or NaN — not a usable price
			return degenerateDeviation
		}
		return deviation(priceFloat)
	}

	num, den := quote.AmountOut, quote.AmountIn
	if !isSellBase {
		if quote.AmountOut.Sign() == 0 {
			return degenerateDeviation
		}
		num, den = quote.AmountIn, quote.AmountOut
	}

	// Fallback: effective price of the swap ≈ post-swap price for small moves
	priceFloat, _ = new(big.Float).Quo(
		new(big.Float).SetInt(num),
		new(big.Float).SetInt(den),
	).Float64()

	return deviation(priceFloat)
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
