package monitor

import (
	"math"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestDerivedPrice(t *testing.T) {
	btcAddr := common.HexToAddress("0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B")
	ethAddr := common.HexToAddress("0x6406e1F75E487bDb1bCE15AB5274DAA4c1f9Eb14")

	tests := []struct {
		name        string
		ethUSDT     float64
		btcUSDT     float64
		token0      common.Address
		token1      common.Address
		baseToken   common.Address
		quoteToken  common.Address
		wantDerived float64
		wantErr     bool
	}{
		{
			name:        "eth_btc pair: base=ETH, quote=BTC → returns ethUSDT/btcUSDT ≈ 0.05",
			ethUSDT:     3500.0,
			btcUSDT:     70000.0,
			token0:      btcAddr,
			token1:      ethAddr,
			baseToken:   ethAddr,
			quoteToken:  btcAddr,
			wantDerived: 3500.0 / 70000.0,
			wantErr:     false,
		},
		{
			name:        "eth_btc pair: base=BTC, quote=ETH → returns btcUSDT/ethUSDT ≈ 20",
			ethUSDT:     3500.0,
			btcUSDT:     70000.0,
			token0:      btcAddr,
			token1:      ethAddr,
			baseToken:   btcAddr,
			quoteToken:  ethAddr,
			wantDerived: 70000.0 / 3500.0,
			wantErr:     false,
		},
		{
			name:        "zero BTC price returns error",
			ethUSDT:     3500.0,
			btcUSDT:     0,
			token0:      btcAddr,
			token1:      ethAddr,
			baseToken:   ethAddr,
			quoteToken:  btcAddr,
			wantErr:     true,
		},
		{
			name:        "zero ETH price returns error",
			ethUSDT:     0,
			btcUSDT:     70000.0,
			token0:      btcAddr,
			token1:      ethAddr,
			baseToken:   ethAddr,
			quoteToken:  btcAddr,
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DerivedPrice(tt.ethUSDT, tt.btcUSDT, tt.token0, tt.token1, tt.baseToken, tt.quoteToken)
			if (err != nil) != tt.wantErr {
				t.Errorf("DerivedPrice() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && math.Abs(got-tt.wantDerived) > 0.0001*tt.wantDerived {
				t.Errorf("DerivedPrice() = %v, want %v", got, tt.wantDerived)
			}
		})
	}
}

func TestDerivedPricePrecision(t *testing.T) {
	ethUSDT := 3500.123456
	btcUSDT := 70000.654321

	btcAddr := common.HexToAddress("0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B")
	ethAddr := common.HexToAddress("0x6406e1F75E487bDb1bCE15AB5274DAA4c1f9Eb14")

	// base=ETH, quote=BTC → returns ethUSDT/btcUSDT
	want := ethUSDT / btcUSDT

	got, err := DerivedPrice(ethUSDT, btcUSDT, btcAddr, ethAddr, ethAddr, btcAddr)
	if err != nil {
		t.Fatalf("DerivedPrice() error = %v", err)
	}

	if math.Abs(got-want) > want*0.0001 {
		t.Errorf("DerivedPrice() = %v, want approximately %v (tolerance 0.01%%)", got, want)
	}
}