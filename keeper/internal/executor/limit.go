package executor

import (
	"math/big"
)

// CalculateSqrtPriceLimitX96 computes the sqrtPriceLimitX96 for a V3/V4 swap
// to prevent overshooting the target price.
//
// For isSellBase=true (pushing price down), the limit is set below the current
// sqrt price to cap how far the price can fall.
// For isSellBase=false (pushing price up), the limit is set above.
//
// Formula: sqrtPriceX96 = sqrt(price) * 2^96
func CalculateSqrtPriceLimitX96(targetPrice float64, isSellBase bool) *big.Int {
	if targetPrice <= 0 {
		return big.NewInt(0)
	}

	// sqrt(price) * 2^96
	q96 := new(big.Float).SetInt(new(big.Int).Lsh(big.NewInt(1), 96))
	sqrtPrice := new(big.Float).Sqrt(big.NewFloat(targetPrice))
	result := new(big.Float).Mul(sqrtPrice, q96)

	limit, _ := result.Int(nil)
	return limit
}