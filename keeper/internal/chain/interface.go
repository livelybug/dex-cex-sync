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
