package monitor

import (
	"fmt"

	"github.com/ethereum/go-ethereum/common"
)

// DerivedPrice computes the ETH/BTC cross price from Binance USD pairs.
// The result depends on token0/token1 ordering in the pool:
//   - If token0 < token1 (lexicographic): returns ethUSDT/btcUSDT (ETH priced in BTC)
//   - If token0 > token1: returns btcUSDT/ethUSDT (BTC priced in ETH)
//
// This matches the on-chain price convention where the pool stores
// price1Per0 or price0Per1 depending on which token sorts first.
func DerivedPrice(ethUSDT, btcUSDT float64, token0, token1 common.Address) (float64, error) {
	if btcUSDT == 0 {
		return 0, fmt.Errorf("derived price: btcUSDT is zero")
	}

	ratio := ethUSDT / btcUSDT

	// If token0 sorts before token1, the pool price is "how much token1 per token0"
	// For ETH-BTC pool: token0 is the lower address, token1 is the higher.
	// The price the keeper needs depends on which side it's checking.
	if token0.Hex() <= token1.Hex() {
		return ratio, nil
	}
	return 1 / ratio, nil
}