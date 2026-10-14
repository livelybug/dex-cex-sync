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
	poolAddr := common.HexToAddress("0xpool")
	tokenIn := common.HexToAddress("0xBTC")
	reserveLimit := big.NewInt(1e18) // 1 BTC reserve limit (10% of pool)

	// Mock quotes that simulate price correction
	// When swapping 1e18 (1 BTC), quote gives 70000e18 USDT → effective price = 70000
	// Target price = 70000 → deviation = 0 → perfect!
	quoter := &mockQuerier{
		quotes: map[string]*chain.SwapQuote{
			tokenIn.Hex() + ":1000000000000000000": {
				AmountIn:  big.NewInt(1e18),
				AmountOut: new(big.Int).Mul(big.NewInt(70000), big.NewInt(1e18)),
				TokenIn:   tokenIn,
				TokenOut:  common.HexToAddress("0xUSDT"),
			},
		},
	}

	result, err := SearchOptimalAmount(context.Background(), quoter, poolAddr, tokenIn, true, 70000.0, reserveLimit, DefaultSearchConfig())
	if err != nil {
		t.Fatalf("SearchOptimalAmount() error = %v", err)
	}
	if result == nil {
		t.Fatal("SearchOptimalAmount() returned nil result")
	}
	if result.AmountIn.Cmp(big.NewInt(0)) <= 0 {
		t.Errorf("AmountIn = %v, want positive", result.AmountIn)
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
		t.Error("SearchOptimalAmount() expected error when no solution exists")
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