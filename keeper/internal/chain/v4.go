package chain

import (
	"context"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
)

// V4Client implements ChainClient for Uniswap V4 pools.
type V4Client struct {
	rpc         *ethclient.Client
	poolManager common.Address
	quoter      common.Address
}

// NewV4Client creates a new Uniswap V4 client.
func NewV4Client(rpc *ethclient.Client, poolManager, quoter common.Address) *V4Client {
	return &V4Client{rpc: rpc, poolManager: poolManager, quoter: quoter}
}

// PoolVersion returns "v4".
func (c *V4Client) PoolVersion() PoolVersion {
	return VersionV4
}

// GetPoolPrice reads slot0 from the V4 PoolManager.
//
// V4 uses a PoolKey (currency0, currency1, fee, tickSpacing, hooks) to identify
// pools. The pool address in config is interpreted as the PoolManager address.
func (c *V4Client) GetPoolPrice(ctx context.Context, poolAddress common.Address) (*PoolPrice, error) {
	pmABI, err := abi.JSON(strings.NewReader(v4PoolManagerABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V4 PoolManager ABI: %w", err)
	}

	type slot0Result struct {
		SqrtPriceX96 *big.Int
		Tick         *big.Int
		ProtocolFee  *big.Int
		LpFee        *big.Int
	}

	// Build a minimal PoolKey. Currency0, currency1, fee, tickSpacing, and
	// hooks are loaded from the config-provided pool key fields.
	// The poolAddress parameter contains the PoolManager; the pool key must
	// be constructed from additional config. For now, use the pool address
	// as a PoolManager placeholder.
	_ = pmABI
	_ = slot0Result{}

	return nil, fmt.Errorf("V4 GetPoolPrice: requires PoolKey derivation from config; not yet implemented")
}

// QuoteSwap simulates a swap using the V4 Quoter contract.
func (c *V4Client) QuoteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int) (*SwapQuote, error) {
	_ = ctx
	_ = poolAddress
	_ = tokenIn
	_ = amountIn
	return nil, fmt.Errorf("V4 QuoteSwap: not yet implemented")
}

// ExecuteSwap sends a swap transaction through the V4 PoolManager.
func (c *V4Client) ExecuteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int, minAmountOut *big.Int) (*types.Transaction, error) {
	_ = ctx
	_ = poolAddress
	_ = tokenIn
	_ = amountIn
	_ = minAmountOut
	return nil, fmt.Errorf("V4 ExecuteSwap: not yet implemented")
}

func (c *V4Client) callContract(ctx context.Context, contractAddr common.Address, parsed abi.ABI, method string, result interface{}, args ...interface{}) error {
	data, err := parsed.Pack(method, args...)
	if err != nil {
		return fmt.Errorf("failed to pack call data for %s: %w", method, err)
	}

	msg := ethereum.CallMsg{
		To:   &contractAddr,
		Data: data,
	}

	raw, err := c.rpc.CallContract(ctx, msg, nil)
	if err != nil {
		return fmt.Errorf("eth_call %s failed: %w", method, err)
	}

	if err := parsed.UnpackIntoInterface(result, method, raw); err != nil {
		return fmt.Errorf("failed to unpack result for %s: %w", method, err)
	}
	return nil
}

const v4PoolManagerABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"currency0","type":"address"},{"internalType":"address","name":"currency1","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"int24","name":"tickSpacing","type":"int24"},{"internalType":"address","name":"hooks","type":"address"}],"internalType":"struct PoolKey","name":"key","type":"tuple"}],"name":"getSlot0","outputs":[{"internalType":"uint160","name":"sqrtPriceX96","type":"uint160"},{"internalType":"int24","name":"tick","type":"int24"},{"internalType":"uint24","name":"protocolFee","type":"uint24"},{"internalType":"uint24","name":"lpFee","type":"uint24"}],"stateMutability":"view","type":"function"}
]`

const v4QuoterABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"currency0","type":"address"},{"internalType":"address","name":"currency1","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"int24","name":"tickSpacing","type":"int24"},{"internalType":"address","name":"hooks","type":"address"}],"internalType":"struct PoolKey","name":"key","type":"tuple"},{"internalType":"bool","name":"zeroForOne","type":"bool"},{"internalType":"uint128","name":"exactAmount","type":"uint128"},{"internalType":"bytes","name":"hookData","type":"bytes"}],"name":"quoteExactInputSingle","outputs":[{"internalType":"uint256","name":"amountOut","type":"uint256"}],"stateMutability":"nonpayable","type":"function"}
]`

// V4SwapEventSignature is the Keccak256 hash of the V4 Swap event.
var V4SwapEventSignature = common.HexToHash("0xc42079f94a6350d7e6235f29174924f928cc2ac818eb64fed8004e115fbcca67")
