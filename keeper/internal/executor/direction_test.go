package executor

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestDetermineDirection(t *testing.T) {
	baseToken := common.HexToAddress("0xBTC")
	quoteToken := common.HexToAddress("0xUSDT")

	tests := []struct {
		name       string
		deviation  float64
		baseToken  common.Address
		quoteToken common.Address
		wantIn     common.Address
		wantSell   bool
	}{
		{
			name:       "chain price high → sell base token",
			deviation:  0.02,
			baseToken:  baseToken,
			quoteToken: quoteToken,
			wantIn:     baseToken,
			wantSell:   true,
		},
		{
			name:       "chain price low → buy base token",
			deviation:  -0.02,
			baseToken:  baseToken,
			quoteToken: quoteToken,
			wantIn:     quoteToken,
			wantSell:   false,
		},
		{
			name:       "zero deviation → sell base (default, won't actually execute)",
			deviation:  0,
			baseToken:  baseToken,
			quoteToken: quoteToken,
			wantIn:     baseToken,
			wantSell:   true,
		},
		{
			name:       "large positive deviation → sell base",
			deviation:  0.1,
			baseToken:  baseToken,
			quoteToken: quoteToken,
			wantIn:     baseToken,
			wantSell:   true,
		},
		{
			name:       "small negative deviation → buy base",
			deviation:  -0.0102,
			baseToken:  baseToken,
			quoteToken: quoteToken,
			wantIn:     quoteToken,
			wantSell:   false,
		},
		{
			// Issue #34 root cause 2: v4 eth_btc was seeded price-inverted —
			// in-pool 1 ETH = 35.3 BTC vs derived target 0.0295 BTC/ETH. The
			// raw quote-per-base deviation (+119500%) correctly says the base is
			// overpriced; the keeper must sell it, never flip the price
			// orientation before deciding direction.
			name:       "price-inverted pool (+119500%) → sell the overpriced base",
			deviation:  (35.3 - 0.0295) / 0.0295,
			baseToken:  baseToken,
			quoteToken: quoteToken,
			wantIn:     baseToken,
			wantSell:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokenIn, isSellBase := DetermineDirection(tt.deviation, tt.baseToken, tt.quoteToken)
			if tokenIn != tt.wantIn {
				t.Errorf("DetermineDirection() tokenIn = %v, want %v", tokenIn, tt.wantIn)
			}
			if isSellBase != tt.wantSell {
				t.Errorf("DetermineDirection() isSellBase = %v, want %v", isSellBase, tt.wantSell)
			}
		})
	}
}