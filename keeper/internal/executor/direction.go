package executor

import "github.com/ethereum/go-ethereum/common"

// DetermineDirection decides which token to swap in and whether we're
// selling the base token, based on the sign of the price deviation.
//
// Chain price above Binance (deviation > 0): sell base token (push price down).
// Chain price below Binance (deviation < 0): buy base token with quote (push price up).
func DetermineDirection(deviation float64, baseToken, quoteToken common.Address) (tokenIn common.Address, isSellBase bool) {
	if deviation >= 0 {
		return baseToken, true
	}
	return quoteToken, false
}