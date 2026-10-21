package executor

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"dex-cex-sync/keeper/internal/chain"
)

var errQuoteBoom = errors.New("quoter unreachable")

type mockQuerier struct {
	quotes map[string]*chain.SwapQuote
	err    error
}

func (m *mockQuerier) GetPoolPrice(ctx context.Context, poolAddress common.Address) (*chain.PoolPrice, error) {
	return nil, nil
}

func (m *mockQuerier) QuoteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int) (*chain.SwapQuote, error) {
	if m.err != nil {
		return nil, m.err
	}
	key := tokenIn.Hex() + ":" + amountIn.String()
	if q, ok := m.quotes[key]; ok {
		return q, nil
	}

	amountOut := new(big.Int).Div(amountIn, big.NewInt(70000))
	return &chain.SwapQuote{
		AmountIn:  amountIn,
		AmountOut: amountOut,
		TokenIn:   tokenIn,
		TokenOut:  common.HexToAddress("0xUSDT"),
	}, nil
}

func TestSearchOptimalAmountFindsValid(t *testing.T) {
	// Deep pool (10M quote tokens) at marginal price 72500 vs target 70000
	// (+3.57%, sell side). Selling a base tokens moves the average execution
	// price y/(x+a) = 1e25/(1.37931e20+a) across the target at a ≈ 4.93e18 wei
	// (~4.9 tokens). The ±1% window [69300, 70700] maps to a ∈ [3.51e18, 6.37e18]
	// (constant-product closed form) — entirely above one whole token, so this
	// pins the deep-pool case while the ladder starts below 1e18 (issue #34).
	quoter := newCPQuoter(72500)
	reserveLimit := new(big.Int).Mul(big.NewInt(10), big.NewInt(1e18))

	result, err := SearchOptimalAmount(context.Background(), quoter, common.HexToAddress("0xpool"), mockBase, true, 70000.0, reserveLimit, DefaultSearchConfig())
	if err != nil {
		t.Fatalf("SearchOptimalAmount() error = %v", err)
	}
	if result == nil {
		t.Fatal("SearchOptimalAmount() returned nil result")
	}
	lo := new(big.Int).Mul(big.NewInt(35), big.NewInt(1e17))
	hi := new(big.Int).Mul(big.NewInt(64), big.NewInt(1e17))
	if result.AmountIn.Cmp(lo) < 0 || result.AmountIn.Cmp(hi) > 0 {
		t.Errorf("AmountIn = %s wei, want within the ±1%% window [%s, %s]", result.AmountIn, lo, hi)
	}
}

func TestSearchOptimalAmountNoSolution(t *testing.T) {
	poolAddr := common.HexToAddress("0xpool")
	tokenIn := common.HexToAddress("0xBTC")
	reserveLimit := big.NewInt(1e18)

	// All quotes give terrible prices (slippage makes deviation worse)
	quoter := &mockQuerier{
		quotes: map[string]*chain.SwapQuote{
			// Price = 1e18 / (1e18 * 100) = 0.01, target = 70000 → huge deviation
			tokenIn.Hex() + ":1000000000000000000": {
				AmountIn:  big.NewInt(1e18),
				AmountOut: big.NewInt(1e16),
				TokenIn:   tokenIn,
				TokenOut:  common.HexToAddress("0xUSDT"),
			},
		},
	}

	_, err := SearchOptimalAmount(context.Background(), quoter, poolAddr, tokenIn, true, 70000.0, reserveLimit, DefaultSearchConfig())
	if err == nil {
		t.Fatal("SearchOptimalAmount() expected error when no solution exists")
	}
	// Issue #34 side finding: quotes that succeed but land outside the ±1%
	// window (e.g. the draft-era V4 quoter pinning output at pool contents when
	// a swap exceeds liquidity) must not be reported as quote failures.
	if !strings.Contains(err.Error(), "outside the window") {
		t.Errorf("error should say the quotes landed outside the window, got: %v", err)
	}
}

func TestSearchOptimalAmountZeroReserveLimit(t *testing.T) {
	quoter := &mockQuerier{}
	_, err := SearchOptimalAmount(context.Background(), quoter, common.Address{}, common.Address{}, true, 100.0, big.NewInt(0), DefaultSearchConfig())
	if err == nil {
		t.Error("expected error for zero reserve limit")
	}
}

func TestSearchOptimalAmountNilReserveLimit(t *testing.T) {
	quoter := &mockQuerier{}
	_, err := SearchOptimalAmount(context.Background(), quoter, common.Address{}, common.Address{}, true, 100.0, nil, DefaultSearchConfig())
	if err == nil {
		t.Error("expected error for nil reserve limit")
	}
}

func TestSearchOptimalAmountAllQuotesFail(t *testing.T) {
	// Every quote errors: the search must blame the quotes (and wrap the
	// underlying error), not claim "no swap amount found" — that message
	// hid defect 1 (dead quoter addresses) for weeks.
	quoter := &mockQuerier{err: errQuoteBoom}
	_, err := SearchOptimalAmount(
		context.Background(), quoter, common.HexToAddress("0xpool"), common.HexToAddress("0xBTC"),
		true, 70000.0, big.NewInt(1e18), DefaultSearchConfig(),
	)
	if err == nil {
		t.Fatal("expected error when every quote fails")
	}
	if !errors.Is(err, errQuoteBoom) {
		t.Errorf("error should wrap the quote error, got: %v", err)
	}
	if strings.Contains(err.Error(), "no swap amount found") {
		t.Errorf("error should blame quote failures, not report no candidate: %v", err)
	}
}