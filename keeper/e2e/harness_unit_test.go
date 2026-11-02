package e2e

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"dex-cex-sync/keeper/internal/chain"
)

func TestParseEnvFile(t *testing.T) {
	content := "# deploy/.env\n" +
		"SEPOLIA_RPC_URL=https://ethereum-sepolia-rpc.publicnode.com\n" +
		"\n" +
		"SEPOLIA_WS_URL=wss://ethereum-sepolia-rpc.publicnode.com\n" +
		"PRIVATE_KEY=0xabc123\n" +
		"not-a-pair-line\n"
	got := parseEnvFile(content)
	want := map[string]string{
		"SEPOLIA_RPC_URL": "https://ethereum-sepolia-rpc.publicnode.com",
		"SEPOLIA_WS_URL":  "wss://ethereum-sepolia-rpc.publicnode.com",
		"PRIVATE_KEY":     "0xabc123",
	}
	if len(got) != len(want) {
		t.Fatalf("parseEnvFile returned %d keys (%v), want %d", len(got), got, len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("parseEnvFile[%q] = %q, want %q", k, got[k], v)
		}
	}
}

func TestDeriveWSURL(t *testing.T) {
	tests := []struct {
		name, rpcURL, want string
	}{
		{"publicnode is a plain scheme swap", "https://ethereum-sepolia-rpc.publicnode.com", "wss://ethereum-sepolia-rpc.publicnode.com"},
		{"alchemy is a plain scheme swap", "https://eth-sepolia.g.alchemy.com/v2/KEY", "wss://eth-sepolia.g.alchemy.com/v2/KEY"},
		{"infura inserts /ws before /v3", "https://sepolia.infura.io/v3/KEY", "wss://sepolia.infura.io/ws/v3/KEY"},
		{"already-wss URL passes through", "wss://example.com/ws", "wss://example.com/ws"},
		{"empty stays empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := deriveWSURL(tt.rpcURL); got != tt.want {
				t.Fatalf("deriveWSURL(%q) = %q, want %q", tt.rpcURL, got, tt.want)
			}
		})
	}
}

func TestRenderPhaseSummary(t *testing.T) {
	results := []phaseResult{
		{Pool: "v3_btc_usdt", Dir: "down", Factor: 0.90, Passed: true, PassOffset: 3, Window: 6, FinalDev: 0.0012},
		{Pool: "v3_btc_usdt", Dir: "up", Factor: 1.15, Passed: false, PassOffset: 0, Window: 6, FinalDev: 0.098, Err: "deviation never returned to band"},
	}
	got := renderPhaseSummary(results)
	want := "PASS v3_btc_usdt down (x0.90): in band at block +3/6, dev 0.12%\n" +
		"FAIL v3_btc_usdt up (x1.15): dev 9.80% after 6/6 blocks: deviation never returned to band\n"
	if got != want {
		t.Fatalf("renderPhaseSummary:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestTickPriceRatio(t *testing.T) {
	// Worked example: 1.0001^60 = e^(60·ln 1.0001) ≈ 1.0060177 (one
	// tickSpacing-60 step ≈ +0.6018% in price).
	tests := []struct {
		name             string
		fromTick, toTick int
		want             float64
	}{
		{"same tick is ratio 1", 12345, 12345, 1},
		{"60 ticks up gains ~0.6018%", 0, 60, 1.0060177},
		{"60 ticks down loses ~0.5964%", 60, 0, 0.9940179},
		{"negative ticks work", -300, -240, 1.0060177},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tickPriceRatio(tt.fromTick, tt.toTick)
			if diff := got - tt.want; diff < -1e-6 || diff > 1e-6 {
				t.Fatalf("tickPriceRatio(%d, %d) = %.7f, want %.7f", tt.fromTick, tt.toTick, got, tt.want)
			}
		})
	}
}

// tickWordWithBits returns a 32-byte big-endian uint256 with the given bit
// positions (0 = LSB) set — the shape Uniswap V3's tickBitmap stores.
func tickWordWithBits(bits ...uint) []byte {
	word := new(big.Int)
	for _, b := range bits {
		word.Or(word, new(big.Int).Lsh(big.NewInt(1), b))
	}
	return common.LeftPadBytes(word.Bytes(), 32)
}

func TestInitializedTicksInWord(t *testing.T) {
	tests := []struct {
		name      string
		word      []byte
		wordIndex int
		want      []int
	}{
		{
			name:      "empty word has no initialized ticks",
			word:      make([]byte, 32),
			wordIndex: 3,
			want:      nil,
		},
		{
			name:      "bit 0 (last byte LSB) at word 5 is tick 1280",
			word:      tickWordWithBits(0),
			wordIndex: 5,
			want:      []int{5*256 + 0},
		},
		{
			name:      "bit 255 (first byte MSB) at word -1 is tick -1",
			word:      tickWordWithBits(255),
			wordIndex: -1,
			want:      []int{-1*256 + 255},
		},
		{
			name:      "several bits map to ascending ticks",
			word:      tickWordWithBits(9, 60, 137),
			wordIndex: 7,
			want:      []int{7*256 + 9, 7*256 + 60, 7*256 + 137},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := initializedTicksInWord(tt.word, tt.wordIndex)
			if len(got) != len(tt.want) {
				t.Fatalf("initializedTicksInWord(%d) returned %v, want %v", tt.wordIndex, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("initializedTicksInWord(%d)[%d] = %d, want %d", tt.wordIndex, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestNearestTickBeyond(t *testing.T) {
	tests := []struct {
		name          string
		ticks         []int
		fromTick, dir int
		want          int
		wantFound     bool
	}{
		{"nearest below skips farther ticks in the same word", []int{-100, -50, 30}, 20, -1, -50, true},
		{"nearest above is the first ascending beyond", []int{-100, -50, 30}, 20, +1, 30, true},
		{"fromTick between two below picks the higher", []int{-100, -50}, 10, -1, -50, true},
		{"nothing below in word", []int{30, 40}, 20, -1, 0, false},
		{"nothing above in word", []int{10, 15}, 20, +1, 0, false},
		{"empty word", nil, 20, -1, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := nearestTickBeyond(tt.ticks, tt.fromTick, tt.dir)
			if found != tt.wantFound || (found && got != tt.want) {
				t.Fatalf("nearestTickBeyond(%v, %d, %d) = (%d, %v), want (%d, %v)",
					tt.ticks, tt.fromTick, tt.dir, got, found, tt.want, tt.wantFound)
			}
		})
	}
}

// TestBasePrice pins the price-reading orientation every deviation assertion
// goes through: quote-per-base, whichever side of the pair the base token is
// (V4 GetPoolPrice sorts token0/token1 by address, so both orientations
// occur across the four monitored pools).
func TestBasePrice(t *testing.T) {
	base := common.HexToAddress("0xbase")
	quote := common.HexToAddress("0xquote")
	pool := poolSpec{Base: base, Quote: quote}

	// token0 == base → price0Per1 is already quote-per-base.
	got := basePrice(&chain.PoolPrice{
		Token0:     base,
		Token1:     quote,
		Price0Per1: big.NewFloat(77792.27),
		Price1Per0: big.NewFloat(0.0000128),
	}, pool)
	if got != 77792.27 {
		t.Fatalf("basePrice with token0==base = %v, want 77792.27", got)
	}

	// token0 == quote → must flip to price1Per0.
	got = basePrice(&chain.PoolPrice{
		Token0:     quote,
		Token1:     base,
		Price0Per1: big.NewFloat(0.0000128),
		Price1Per0: big.NewFloat(0.029378),
	}, pool)
	if got != 0.029378 {
		t.Fatalf("basePrice with token0==quote = %v, want 0.029378", got)
	}
}
