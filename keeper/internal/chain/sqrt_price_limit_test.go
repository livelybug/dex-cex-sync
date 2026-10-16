package chain

import (
	"math/big"
	"testing"
)

// TickMath bounds, identical in v3-core and v4-core (verified against
// v3-core TickMath.sol and v4-core TickMath.sol):
//
//	MIN_SQRT_RATIO = 4295128739
//	MAX_SQRT_RATIO = 1461446703485210103287273052203988822378723970342
//
// Pools enforce MIN < limit < MAX: v3 reverts 'SPL', v4 reverts
// PriceLimitOutOfBounds/PriceLimitAlreadyExceeded.
//
// Regression: maxSqrtRatioMinusOne once returned 2^160-2 (based on the wrong
// belief that MAX_SQRT_RATIO = 2^160-1), which is above the real max — every
// !zeroForOne correction swap reverted at gas estimation and crashed the
// keeper ("submit loop: execute swap: failed to estimate gas: execution
// reverted: SPL"). See keeper/debug/repro-spl for the live-Sephelia repro.
func TestSqrtPriceLimitConstantsWithinTickMathBounds(t *testing.T) {
	minSqrtRatio := big.NewInt(4295128739)
	maxSqrtRatio, _ := new(big.Int).SetString("1461446703485210103287273052203988822378723970342", 10)

	// v4 rejects a limit of exactly MIN_SQRT_PRICE (<= check), so the
	// zeroForOne limit must be strictly greater than MIN.
	if got := big.NewInt(MinSqrtRatioPlusOne); got.Cmp(minSqrtRatio) <= 0 {
		t.Errorf("MinSqrtRatioPlusOne = %s, must be > MIN_SQRT_RATIO %s", got, minSqrtRatio)
	}

	// v3 requires limit < MAX_SQRT_RATIO; v4 rejects limit >= MAX_SQRT_PRICE.
	if got := maxSqrtRatioMinusOne(); got.Cmp(maxSqrtRatio) >= 0 {
		t.Errorf("maxSqrtRatioMinusOne() = %s, must be < MAX_SQRT_RATIO %s", got, maxSqrtRatio)
	}
}
