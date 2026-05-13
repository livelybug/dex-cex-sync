package monitor

import (
	"math"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestDerivedPrice(t *testing.T) {
	btcAddr := common.HexToAddress("0x1111")
	ethAddr := common.HexToAddress("0x2222")

	lowerAddr, higherAddr := sortAddresses(btcAddr, ethAddr)

	tests := []struct {
		name        string
		ethUSDT     float64
		btcUSDT     float64
		token0      common.Address
		token1      common.Address
		wantDerived float64
		wantErr     bool
	}{
		{
			name:        "ETH/BTC derived price, token0 < token1",
			ethUSDT:     3500.0,
			btcUSDT:     70000.0,
			token0:      lowerAddr,
			token1:      higherAddr,
			wantDerived: 20.0,
			wantErr:     false,
		},
		{
			name:        "ETH/BTC derived price, token0 > token1",
			ethUSDT:     3500.0,
			btcUSDT:     70000.0,
			token0:      higherAddr,
			token1:      lowerAddr,
			wantDerived: 0.05,
			wantErr:     false,
		},
		{
			name:        "zero BTC price returns error",
			ethUSDT:     3500.0,
			btcUSDT:     0,
			token0:      btcAddr,
			token1:      ethAddr,
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DerivedPrice(tt.ethUSDT, tt.btcUSDT, tt.token0, tt.token1)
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

	derived := btcUSDT / ethUSDT

	addr0 := common.HexToAddress("0x0000000000000000000000000000000000000001")
	addr1 := common.HexToAddress("0x0000000000000000000000000000000000000002")

	got, err := DerivedPrice(ethUSDT, btcUSDT, addr0, addr1)
	if err != nil {
		t.Fatalf("DerivedPrice() error = %v", err)
	}

	if math.Abs(got-derived) > derived*0.0001 {
		t.Errorf("DerivedPrice() = %v, want approximately %v (tolerance 0.01%%)", got, derived)
	}
}

// sortAddresses returns addresses sorted by hex value.
func sortAddresses(a, b common.Address) (lower, higher common.Address) {
	if a.Hex() < b.Hex() {
		return a, b
	}
	return b, a
}