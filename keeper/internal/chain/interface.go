package chain

import (
	"context"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// PoolVersion identifies a Uniswap protocol version.
type PoolVersion string

const (
	VersionV2 PoolVersion = "v2"
	VersionV3 PoolVersion = "v3"
	VersionV4 PoolVersion = "v4"
)

// PoolPrice holds price information for a single pool.
type PoolPrice struct {
	PoolAddress common.Address
	Version     PoolVersion
	Token0      common.Address
	Token1      common.Address
	Price0Per1  *big.Float // how many token1 for 1 token0
	Price1Per0  *big.Float // how many token0 for 1 token1
	BlockNumber uint64
}

// SwapQuote represents the result of a quote simulation.
type SwapQuote struct {
	AmountIn    *big.Int
	AmountOut   *big.Int
	TokenIn     common.Address
	TokenOut    common.Address
	PriceImpact *big.Float
	// MarginalPriceOutPerIn is the pool's marginal price immediately after
	// the quoted swap — dAmountOut/dAmountIn at AmountIn, in tokenOut per
	// tokenIn. This is the price the pool LANDS on, unlike the effective
	// price AmountOut/AmountIn, which for an AMM curve is the average over
	// the swap (issue #37: matching the average to the target lands the pool
	// at target²/p). Nil when the quoter cannot determine it (V2
	// getAmountsOut, or a V4 quote whose ε-probe failed or pinned). The
	// deviation estimate then falls back to the effective price, but the
	// search never accepts a nil-marginal quote: it reports no candidate
	// rather than execute a swap whose landing price is unverified.
	MarginalPriceOutPerIn *big.Float
}

// PoolQuerier reads pool state and simulates swaps.
type PoolQuerier interface {
	// GetPoolPrice returns the current price of the pool.
	GetPoolPrice(ctx context.Context, poolAddress common.Address) (*PoolPrice, error)

	// QuoteSwap simulates a swap and returns the expected output amount.
	QuoteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int) (*SwapQuote, error)
}

// PoolTrader executes swaps on chain.
type PoolTrader interface {
	// ExecuteSwap sends a swap transaction to the chain.
	// minAmountOut is the slippage protection: the transaction will revert
	// if the output is less than this amount.
	ExecuteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int, minAmountOut *big.Int) (*types.Transaction, error)
}

// ChainClient combines query and trade capabilities for a single pool version.
type ChainClient interface {
	PoolQuerier
	PoolTrader
	// PoolVersion returns which Uniswap version this client handles.
	PoolVersion() PoolVersion
}

// Reserves holds a pool's current per-side token amounts, aligned with
// PoolPrice's Token0/Token1 orientation (Reserve0 belongs to Token0).
type Reserves struct {
	Reserve0 *big.Int
	Reserve1 *big.Int
}

// ReserveReader is an optional ChainClient capability exposing a pool's live
// per-side depth. The keeper caps each correction at a fraction of the input
// side's reserve (SearchConfig.ReserveLimitFraction, issue #38), so no single
// correction can drain a pool side even if the search mis-sizes it.
//
// Per-version source of truth: V2 — the pair's getReserves(); V3 — virtual
// depth derived from slot0.sqrtPriceX96 + liquidity() when in range (this
// repo seeds V3 pools with a ±20% concentrated position, so balanceOf(pool)
// holds only the in-range inventory and understates swap depth ~11.6×), with
// an out-of-range balanceOf(pool) fallback when liquidity() == 0 (issue #63;
// see V3Client.GetReserves); V4 — liquidity-derived full-range amounts (all
// V4 pools share one PoolManager, so per-currency balances conflate pools;
// see V4Client.GetReserves).
type ReserveReader interface {
	// GetReserves returns the pool's current per-side token amounts.
	GetReserves(ctx context.Context, poolAddress common.Address) (*Reserves, error)
}

// LiquidityReader is an optional ChainClient capability. V4 clients implement
// it because the draft-era Sepolia PoolManager exposes no getLiquidity view
// and liquidity must be read via extsload (see V4Client.GetLiquidity).
// poolIDAddress is the low 160 bits of the pool's keccak256 poolId, as
// produced by deriveV4PoolID — NOT the canonical 32-byte poolId and NOT a
// contract address; V4 pools have no contract.
// GetLiquidity returns a non-nil value with a nil error on success; an
// unseeded pool is reported as 0.
type LiquidityReader interface {
	GetLiquidity(ctx context.Context, poolIDAddress common.Address) (*big.Int, error)
}
