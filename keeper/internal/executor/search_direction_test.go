package executor

// Regression guard for issue #15 defect 3: estimateDeviationAfterSwap computed
// out/in regardless of direction, so buy-base corrections (deviation < 0) compared
// base-per-quote against a quote-per-base target and rejected every candidate.

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"dex-cex-sync/keeper/internal/chain"
)

var (
	mockBase  = common.HexToAddress("0x1")
	mockQuote = common.HexToAddress("0x2")
)

// cpQuoter is a constant-product AMM quoter. Reserves mirror the btc_usdt
// seeding: 10M quote tokens and a base reserve priced at the marginal price.
type cpQuoter struct {
	reserveBase  *big.Int
	reserveQuote *big.Int
}

func newCPQuoter(marginalPrice float64) *cpQuoter {
	quote := new(big.Int).Exp(big.NewInt(10), big.NewInt(25), nil) // 10M tokens in 1e18 units
	baseF := new(big.Float).Quo(new(big.Float).SetInt(quote), big.NewFloat(marginalPrice))
	base, _ := baseF.Int(nil)
	return &cpQuoter{reserveBase: base, reserveQuote: quote}
}

func (q *cpQuoter) GetPoolPrice(_ context.Context, _ common.Address) (*chain.PoolPrice, error) {
	return nil, nil // not used by SearchOptimalAmount; satisfies chain.PoolQuerier
}

func (q *cpQuoter) QuoteSwap(_ context.Context, _ common.Address, tokenIn common.Address, amountIn *big.Int) (*chain.SwapQuote, error) {
	var x, y *big.Int
	var tokenOut common.Address
	if tokenIn == mockQuote { // buy base: quote in, base out
		x, y, tokenOut = q.reserveQuote, q.reserveBase, mockBase
	} else { // sell base: base in, quote out
		x, y, tokenOut = q.reserveBase, q.reserveQuote, mockQuote
	}
	out := new(big.Int).Div(new(big.Int).Mul(y, amountIn), new(big.Int).Add(x, amountIn))
	// Post-swap marginal price, out-token per in-token = reserveOut'/reserveIn'
	// (for constant product xy/(x+amountIn)², i.e. exactly where the pool lands).
	postIn := new(big.Int).Add(x, amountIn)
	postOut := new(big.Int).Sub(y, out)
	marginal := new(big.Float).Quo(
		new(big.Float).SetInt(postOut),
		new(big.Float).SetInt(postIn),
	)
	return &chain.SwapQuote{
		AmountIn: amountIn, AmountOut: out, TokenIn: tokenIn, TokenOut: tokenOut,
		MarginalPriceOutPerIn: marginal,
	}, nil
}

func TestSearchOptimalAmountBuyBaseFindsCandidate(t *testing.T) {
	// Chain at 81000 vs Binance 83333 (-2.8%): keeper buys base with quote.
	// 10% of quote reserves is ample to close the gap, so the search must
	// find a candidate.
	quoter := newCPQuoter(81000)
	tokenIn, isSellBase := DetermineDirection(-0.028, mockBase, mockQuote)
	if tokenIn != mockQuote || isSellBase {
		t.Fatalf("expected buy direction, got tokenIn=%s isSellBase=%v", tokenIn, isSellBase)
	}
	reserveLimit := new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)

	result, err := SearchOptimalAmount(
		context.Background(), quoter, common.Address{}, tokenIn, isSellBase,
		83333, reserveLimit, DefaultSearchConfig(),
	)
	if err != nil {
		t.Fatalf("buy-base search should find a candidate: %v", err)
	}
	if result == nil || result.AmountIn.Sign() <= 0 {
		t.Fatalf("expected positive amountIn, got %+v", result)
	}
}

func TestSearchOptimalAmountSellBaseFindsCandidate(t *testing.T) {
	// Chain at 86000 vs Binance 83333 (+3.2%): keeper sells base.
	quoter := newCPQuoter(86000)
	tokenIn, isSellBase := DetermineDirection(0.032, mockBase, mockQuote)
	if tokenIn != mockBase || !isSellBase {
		t.Fatalf("expected sell direction, got tokenIn=%s isSellBase=%v", tokenIn, isSellBase)
	}
	limitF := new(big.Float).Quo(big.NewFloat(1e24), big.NewFloat(86000))
	reserveLimit, _ := limitF.Int(nil)

	result, err := SearchOptimalAmount(
		context.Background(), quoter, common.Address{}, tokenIn, isSellBase,
		83333, reserveLimit, DefaultSearchConfig(),
	)
	if err != nil {
		t.Fatalf("sell-base search should find a candidate: %v", err)
	}
	if result == nil || result.AmountIn.Sign() <= 0 {
		t.Fatalf("expected positive amountIn, got %+v", result)
	}
}
