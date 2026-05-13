package monitor

import (
	"fmt"

	"github.com/ethereum/go-ethereum/common"
)

// DerivedPrice returns "quote per unit of base" to match poolPriceToFloat's convention.
// For eth_btc (base=ETH, quote=BTC): returns ethUSDT/btcUSDT ≈ 0.05 (BTC per ETH).
func DerivedPrice(ethUSDT, btcUSDT float64, token0, token1, baseToken, quoteToken common.Address) (float64, error) {
	if btcUSDT == 0 || ethUSDT == 0 {
		return 0, fmt.Errorf("derived price: ethUSDT=%.2f btcUSDT=%.2f", ethUSDT, btcUSDT)
	}

	if baseToken == common.HexToAddress("") || quoteToken == common.HexToAddress("") {
		ratio := ethUSDT / btcUSDT
		if token0.Hex() <= token1.Hex() {
			return ratio, nil
		}
		return 1 / ratio, nil
	}

	baseUSDT, quoteUSDT := ethUSDT, btcUSDT
	if isBTCAddress(baseToken) {
		baseUSDT, quoteUSDT = btcUSDT, ethUSDT
	}

	return baseUSDT / quoteUSDT, nil
}

var btcBetaAddress = common.HexToAddress("0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B")

func isBTCAddress(addr common.Address) bool {
	return addr == btcBetaAddress
}

	if baseToken == common.HexToAddress("") || quoteToken == common.HexToAddress("") {
		ratio := ethUSDT / btcUSDT
		if token0.Hex() <= token1.Hex() {
			return ratio, nil
		}
		return 1 / ratio, nil
	}

	baseUSDT, quoteUSDT := ethUSDT, btcUSDT
	if isBTCAddress(baseToken) {
		baseUSDT, quoteUSDT = btcUSDT, ethUSDT
	}

	return quoteUSDT / baseUSDT, nil
}

var btcBetaAddress = common.HexToAddress("0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B")

func isBTCAddress(addr common.Address) bool {
	return addr == btcBetaAddress
}