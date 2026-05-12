package monitor

import (
	"math"
	"testing"
)

func TestCalculateDeviation(t *testing.T) {
	tests := []struct {
		name        string
		chainPrice  float64
		binancePrice float64
		want        float64
	}{
		{
			name:        "chain above binance by 1.5%",
			chainPrice:  101500,
			binancePrice: 100000,
			want:        0.015,
		},
		{
			name:        "chain below binance by 2%",
			chainPrice:  98000,
			binancePrice: 100000,
			want:        -0.02,
		},
		{
			name:        "zero deviation",
			chainPrice:  100000,
			binancePrice: 100000,
			want:        0,
		},
		{
			name:        "extreme positive deviation",
			chainPrice:  200000,
			binancePrice: 100000,
			want:        1.0,
		},
		{
			name:        "extreme negative deviation",
			chainPrice:  50000,
			binancePrice: 100000,
			want:        -0.5,
		},
		{
			name:        "zero binance price returns zero",
			chainPrice:  100000,
			binancePrice: 0,
			want:        0,
		},
		{
			name:        "small positive deviation",
			chainPrice:  10010,
			binancePrice: 10000,
			want:        0.001,
		},
		{
			name:        "small negative deviation",
			chainPrice:  9990,
			binancePrice: 10000,
			want:        -0.001,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CalculateDeviation(tt.chainPrice, tt.binancePrice)
			if math.Abs(got-tt.want) > 1e-10 {
				t.Errorf("CalculateDeviation(%v, %v) = %v, want %v", tt.chainPrice, tt.binancePrice, got, tt.want)
			}
		})
	}
}

func TestIsOverThreshold(t *testing.T) {
	tests := []struct {
		name      string
		deviation float64
		want      bool
	}{
		{
			name:      "exactly 1% triggers threshold",
			deviation: 0.01,
			want:      true,
		},
		{
			name:      "negative exactly 1% triggers threshold",
			deviation: -0.01,
			want:      true,
		},
		{
			name:      "0.99% is within threshold",
			deviation: 0.0099,
			want:      false,
		},
		{
			name:      "0% is within threshold",
			deviation: 0,
			want:      false,
		},
		{
			name:      "0.99% is within threshold",
			deviation: 0.0099,
			want:      false,
		},
		{
			name:      "5% exceeds threshold",
			deviation: 0.05,
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsOverThreshold(tt.deviation)
			if got != tt.want {
				t.Errorf("IsOverThreshold(%v) = %v, want %v", tt.deviation, got, tt.want)
			}
		})
	}
}