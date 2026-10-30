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
	// (+3.57%, sell side). The acceptance criterion is the post-swap marginal
	// price 72500·(x/(x+a))² = xy/(x+a)² (issue #37), which crosses the target
	// at a ≈ 2.44e18 wei (~2.4 tokens). The ±1% window [69300, 70700] maps to
	// a ∈ [1.75e18, 3.15e18] (constant-product closed form) — entirely above one
	// whole token, so this pins the deep-pool case while the ladder starts
	// below 1e18 (issue #34).
	quoter := newCPQuoter(72500)
	reserveLimit := new(big.Int).Mul(big.NewInt(10), big.NewInt(1e18))

	result, err := SearchOptimalAmount(context.Background(), quoter, common.HexToAddress("0xpool"), mockBase, true, 70000.0, reserveLimit, DefaultSearchConfig())
	if err != nil {
		t.Fatalf("SearchOptimalAmount() error = %v", err)
	}
	if result == nil {
		t.Fatal("SearchOptimalAmount() returned nil result")
	}
	lo := new(big.Int).Mul(big.NewInt(17), big.NewInt(1e17))
	hi := new(big.Int).Mul(big.NewInt(32), big.NewInt(1e17))
	if result.AmountIn.Cmp(lo) < 0 || result.AmountIn.Cmp(hi) > 0 {
		t.Errorf("AmountIn = %s wei, want within the ±1%% window [%s, %s]", result.AmountIn, lo, hi)
	}
}

// targetPricedQuoter returns quotes whose effective price out/in is exactly
// the target, but exposes no post-swap marginal price — the shape of a V4
// quote whose ε-probe failed or pinned (issue #37).
type targetPricedQuoter struct{}

func (targetPricedQuoter) GetPoolPrice(context.Context, common.Address) (*chain.PoolPrice, error) {
	return nil, nil
}

func (targetPricedQuoter) QuoteSwap(_ context.Context, _ common.Address, _ common.Address, amountIn *big.Int) (*chain.SwapQuote, error) {
	return &chain.SwapQuote{
		AmountIn:  amountIn,
		AmountOut: new(big.Int).Mul(amountIn, big.NewInt(70000)),
	}, nil
}

// TestSearchOptimalAmountRejectsUnverifiableQuotes pins the honesty rule from
// issue #37: a quote without the post-swap marginal price cannot verify where
// the swap LANDS the pool (out/in is the sqrt(p·p′) average, which matched the
// target in the incident while the pool ended up at target²/p). Effective-price
// estimates may guide the bracket, but must never be accepted as candidates —
// the search reports no candidate instead of executing an unverifiable swap.
func TestSearchOptimalAmountRejectsUnverifiableQuotes(t *testing.T) {
	_, err := SearchOptimalAmount(
		context.Background(), targetPricedQuoter{}, common.HexToAddress("0xpool"),
		common.HexToAddress("0xBTC"), true, 70000.0, big.NewInt(1e18), DefaultSearchConfig(),
	)
	if err == nil {
		t.Fatal("search must not accept a candidate it cannot verify lands within ±1%")
	}
	if !strings.Contains(err.Error(), "no swap amount found") {
		t.Errorf("error should report no candidate, got: %v", err)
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