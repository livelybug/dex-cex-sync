package monitor

import "math"

// CalculateDeviation returns the percentage deviation of the chain price
// from the Binance reference price. Positive means chain is above Binance.
// Formula: (chainPrice - binancePrice) / binancePrice
func CalculateDeviation(chainPrice, binancePrice float64) float64 {
	if binancePrice == 0 {
		return 0
	}
	return (chainPrice - binancePrice) / binancePrice
}

// IsOverThreshold checks if the absolute deviation meets or exceeds the ±1%
// correction threshold. The 0.01% tolerance means we trigger at exactly 1%,
// using >= 0.01 rather than strict > to avoid float edge cases.
func IsOverThreshold(deviation float64) bool {
	return math.Abs(deviation) >= 0.01
}