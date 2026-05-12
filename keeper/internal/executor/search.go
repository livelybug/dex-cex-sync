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

// SearchOptimalAmount searches for the swap amount that minimises loss while
// bringing the pool price back within ±1% of the Binance reference.
//
// Strategy: double the candidate amount (1→2→4→8... units of 1e18) until it
// exceeds reserveLimit (10% of pool reserves). For each candidate, simulate the
// swap via the quoter and check if the resulting price deviation is within ±1%.
// Pick the candidate with minimum loss (minimum tokenIn * price difference).
// If no candidate brings price within threshold, return an error.
func SearchOptimalAmount(
	ctx context.Context,
	quoter chain.PoolQuerier,
	poolAddr common.Address,
	tokenIn common.Address,
	targetPrice float64,
	reserveLimit *big.Int,
	cfg SearchConfig,
) (*SearchResult, error) {
	if reserveLimit == nil || reserveLimit.Sign() <= 0 {
		return nil, fmt.Errorf("reserve limit must be positive")
	}

	unit := big.NewInt(1e18)
	var bestResult *SearchResult
	var bestDeviation float64 = 1e18

	// Exponential search: 1, 2, 4, 8, 16, ...
	for amount := new(big.Int).Set(unit); amount.Cmp(reserveLimit) <= 0; amount.Lsh(amount, 1) {
		quote, err := quoter.QuoteSwap(ctx, poolAddr, tokenIn, amount)
		if err != nil {
			continue
		}

		// Estimate resulting price after swap
		resultingDeviation := estimateDeviationAfterSwap(quote, targetPrice)
		absDeviation := abs(resultingDeviation)

		// Is this within ±1% threshold?
		if absDeviation <= 0.01 && (bestResult == nil || absDeviation < bestDeviation) {
			bestResult = &SearchResult{
				AmountIn: new(big.Int).Set(amount),
				Quote:    quote,
			}
			bestDeviation = absDeviation
		}
	}

	// Also try linear refinement around the best found amount
	if bestResult != nil {
		// Refine by trying amounts between bestResult.AmountIn/2 and bestResult.AmountIn
		refined := refineSearch(ctx, quoter, poolAddr, tokenIn, targetPrice, bestResult, reserveLimit)
		if refined != nil {
			return refined, nil
		}
		return bestResult, nil
	}

	return nil, fmt.Errorf("no swap amount found that brings price within ±1%% of target %.6f", targetPrice)
}

// refineSearch tries amounts between the best found amount and its half
// to find a closer result.
func refineSearch(
	ctx context.Context,
	quoter chain.PoolQuerier,
	poolAddr, tokenIn common.Address,
	targetPrice float64,
	best *SearchResult,
	reserveLimit *big.Int,
) *SearchResult {
	half := new(big.Int).Rsh(best.AmountIn, 1)
	if half.Sign() == 0 {
		return nil
	}

	unit := big.NewInt(1e18)
	for amt := new(big.Int).Set(half); amt.Cmp(best.AmountIn) < 0; amt.Add(amt, unit) {
		if amt.Cmp(reserveLimit) > 0 {
			break
		}
		quote, err := quoter.QuoteSwap(ctx, poolAddr, tokenIn, amt)
		if err != nil {
			continue
		}
		dev := abs(estimateDeviationAfterSwap(quote, targetPrice))
		if dev <= 0.01 {
			return &SearchResult{
				AmountIn: new(big.Int).Set(amt),
				Quote:    quote,
			}
		}
	}

	return nil
}

// estimateDeviationAfterSwap estimates the price deviation after a swap.
// Uses the quote output to compute the expected new price.
func estimateDeviationAfterSwap(quote *chain.SwapQuote, targetPrice float64) float64 {
	if quote == nil || quote.AmountOut == nil || quote.AmountIn == nil || quote.AmountIn.Sign() == 0 {
		return 1e18
	}

	// New price ≈ amountOut / amountIn (the effective price of the swap)
	priceFloat, _ := new(big.Float).Quo(
		new(big.Float).SetInt(quote.AmountOut),
		new(big.Float).SetInt(quote.AmountIn),
	).Float64()

	return (priceFloat - targetPrice) / targetPrice
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}