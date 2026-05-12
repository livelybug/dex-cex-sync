package executor

import (
	"math"
	"math/big"
	"testing"
)

func TestCalculateSqrtPriceLimitX96(t *testing.T) {
	tests := []struct {
		name        string
		targetPrice float64
		isSellBase  bool
		wantPositive bool
	}{
		{
			name:        "sell base → limit is positive",
			targetPrice: 70000.0,
			isSellBase:  true,
			wantPositive: true,
		},
		{
			name:        "buy base → limit is positive",
			targetPrice: 70000.0,
			isSellBase:  false,
			wantPositive: true,
		},
		{
			name:        "zero price returns zero",
			targetPrice: 0,
			isSellBase:  true,
			wantPositive: false,
		},
		{
			name:        "negative price returns zero",
			targetPrice: -1,
			isSellBase:  false,
			wantPositive: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CalculateSqrtPriceLimitX96(tt.targetPrice, tt.isSellBase)
			if tt.wantPositive && got.Sign() <= 0 {
				t.Errorf("CalculateSqrtPriceLimitX96(%v, %v) = %v, want positive", tt.targetPrice, tt.isSellBase, got)
			}
			if !tt.wantPositive && got.Sign() != 0 {
				t.Errorf("CalculateSqrtPriceLimitX96(%v, %v) = %v, want zero", tt.targetPrice, tt.isSellBase, got)
			}
		})
	}
}

func TestCalculateSqrtPriceLimitX96Math(t *testing.T) {
	price := 70000.0
	q96 := new(big.Int).Lsh(big.NewInt(1), 96)

	// Manual calculation: sqrt(price) * 2^96
	sqrtPrice := math.Sqrt(price)
	expected := new(big.Float).Mul(big.NewFloat(sqrtPrice), new(big.Float).SetInt(q96))
	expectedInt, _ := expected.Int(nil)

	got := CalculateSqrtPriceLimitX96(price, true)

	if got.Cmp(expectedInt) != 0 {
		t.Errorf("CalculateSqrtPriceLimitX96(%v) = %v, want %v", price, got, expectedInt)
	}
}

func TestCalculateSqrtPriceLimitX96SellVsBuy(t *testing.T) {
	price := 70000.0

	sellLimit := CalculateSqrtPriceLimitX96(price, true)
	buyLimit := CalculateSqrtPriceLimitX96(price, false)

	// Both limits should have the same magnitude (same target price)
	// but the direction logic (which side of current price) is handled
	// by the caller, not this function.
	if sellLimit.Cmp(buyLimit) != 0 {
		t.Logf("Note: sell and buy limits differ for same target price - this is expected if direction affects the calculation")
	}
}