package chain

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

// V4PoolKey mirrors the Uniswap V4 PoolKey struct for ABI encoding.
type V4PoolKey struct {
	Currency0   common.Address
	Currency1   common.Address
	Fee         *big.Int
	TickSpacing *big.Int
	Hooks       common.Address
}

// V4Client implements ChainClient for Uniswap V4 pools.
type V4Client struct {
	rpc         *ethclient.Client
	poolManager common.Address
	quoter      common.Address
	poolKeys    map[common.Address]V4PoolKey
	tx          transactorConfig
}

// NewV4Client creates a new Uniswap V4 client.
// poolKeys maps pool IDs (addresses derived from keccak256(PoolKey)) to their PoolKey structs.
func NewV4Client(rpc *ethclient.Client, poolManager, quoter common.Address, poolKeys map[common.Address]V4PoolKey) *V4Client {
	return &V4Client{
		rpc:         rpc,
		poolManager: poolManager,
		quoter:      quoter,
		poolKeys:    poolKeys,
	}
}

// ConfigureTransactor wires the signer used for swap execution.
func (c *V4Client) ConfigureTransactor(privateKey *ecdsa.PrivateKey, chainID *big.Int) {
	c.tx.configure(privateKey, chainID)
}

// PoolVersion returns "v4".
func (c *V4Client) PoolVersion() PoolVersion {
	return VersionV4
}

// GetPoolPrice reads slot0 from the V4 PoolManager.
func (c *V4Client) GetPoolPrice(ctx context.Context, poolAddress common.Address) (*PoolPrice, error) {
	poolKey, ok := c.poolKeys[poolAddress]
	if !ok {
		return nil, fmt.Errorf("V4 GetPoolPrice: no pool key for %s", poolAddress.Hex())
	}

	pmABI, err := abi.JSON(strings.NewReader(v4PoolManagerABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V4 PoolManager ABI: %w", err)
	}

	var slot0 struct {
		SqrtPriceX96 *big.Int
		Tick         *big.Int
		ProtocolFee  *big.Int
		LpFee        *big.Int
	}
	err = c.callContract(ctx, c.poolManager, pmABI, "getSlot0", &slot0, poolKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get slot0 for pool %s: %w", poolAddress.Hex(), err)
	}

	sqrtPriceX96 := new(big.Float).SetInt(slot0.SqrtPriceX96)
	q96 := new(big.Float).SetInt(new(big.Int).Lsh(big.NewInt(1), 96))

	ratio := new(big.Float).Quo(sqrtPriceX96, q96)
	price0Per1 := new(big.Float).Mul(ratio, ratio)

	var price1Per0 *big.Float
	if price0Per1.Cmp(big.NewFloat(0)) > 0 {
		price1Per0 = new(big.Float).Quo(big.NewFloat(1), price0Per1)
	} else {
		price1Per0 = big.NewFloat(0)
	}

	return &PoolPrice{
		PoolAddress: poolAddress,
		Version:     VersionV4,
		Token0:      poolKey.Currency0,
		Token1:      poolKey.Currency1,
		Price0Per1:  price0Per1,
		Price1Per0:  price1Per0,
	}, nil
}

// QuoteSwap simulates a swap using the V4 Quoter contract.
func (c *V4Client) QuoteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int) (*SwapQuote, error) {
	poolKey, ok := c.poolKeys[poolAddress]
	if !ok {
		return nil, fmt.Errorf("V4 QuoteSwap: no pool key for %s", poolAddress.Hex())
	}

	tokenOut, zeroForOne, err := c.poolTokenOutAndDirection(poolKey, tokenIn)
	if err != nil {
		return nil, fmt.Errorf("V4 QuoteSwap: %w", err)
	}

	quoterABI, err := abi.JSON(strings.NewReader(v4QuoterABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V4 Quoter ABI: %w", err)
	}

	var amountOut *big.Int
	err = c.callContract(ctx, c.quoter, quoterABI, "quoteExactInputSingle", &amountOut,
		poolKey,
		zeroForOne,
		amountIn,
		[]byte{},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to quote swap via Quoter: %w", err)
	}

	return &SwapQuote{
		AmountIn:  amountIn,
		AmountOut: amountOut,
		TokenIn:   tokenIn,
		TokenOut:  tokenOut,
	}, nil
}

// ExecuteSwap sends a swap transaction through the V4 PoolManager.
func (c *V4Client) ExecuteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int, minAmountOut *big.Int) (*types.Transaction, error) {
	poolKey, ok := c.poolKeys[poolAddress]
	if !ok {
		return nil, fmt.Errorf("V4 ExecuteSwap: no pool key for %s", poolAddress.Hex())
	}

	_, zeroForOne, err := c.poolTokenOutAndDirection(poolKey, tokenIn)
	if err != nil {
		return nil, fmt.Errorf("V4 ExecuteSwap: %w", err)
	}

	pmABI, err := abi.JSON(strings.NewReader(v4PoolManagerFullABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V4 PoolManager ABI: %w", err)
	}

	swapParams := struct {
		ZeroForOne        bool
		AmountSpecified   *big.Int
		SqrtPriceLimitX96 *big.Int
	}{
		ZeroForOne:        zeroForOne,
		AmountSpecified:   new(big.Int).Set(amountIn),
		SqrtPriceLimitX96: big.NewInt(0),
	}

	inputData, err := pmABI.Pack("swap", poolKey, swapParams, []byte{})
	if err != nil {
		return nil, fmt.Errorf("failed to pack swap: %w", err)
	}

	msg := ethereum.CallMsg{
		From: c.tx.fromAddr,
		To:   &c.poolManager,
		Data: inputData,
	}

	gasLimit, err := c.rpc.EstimateGas(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf("failed to estimate gas: %w", err)
	}

	return c.tx.sendTransaction(ctx, c.rpc, c.poolManager, inputData, gasLimit)
}

func (c *V4Client) poolTokenOutAndDirection(poolKey V4PoolKey, tokenIn common.Address) (common.Address, bool, error) {
	if tokenIn == poolKey.Currency0 {
		return poolKey.Currency1, true, nil
	}
	if tokenIn == poolKey.Currency1 {
		return poolKey.Currency0, false, nil
	}
	return common.Address{}, false, fmt.Errorf("token %s is not part of pool", tokenIn.Hex())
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

const v4PoolManagerFullABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"currency0","type":"address"},{"internalType":"address","name":"currency1","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"int24","name":"tickSpacing","type":"int24"},{"internalType":"address","name":"hooks","type":"address"}],"internalType":"struct PoolKey","name":"key","type":"tuple"},{"components":[{"internalType":"bool","name":"zeroForOne","type":"bool"},{"internalType":"int256","name":"amountSpecified","type":"int256"},{"internalType":"uint160","name":"sqrtPriceLimitX96","type":"uint160"}],"internalType":"struct IPoolManager.SwapParams","name":"params","type":"tuple"},{"internalType":"bytes","name":"hookData","type":"bytes"}],"name":"swap","outputs":[{"internalType":"int256","name":"delta","type":"int256"}],"stateMutability":"payable","type":"function"},
	{"inputs":[{"components":[{"internalType":"address","name":"currency0","type":"address"},{"internalType":"address","name":"currency1","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"int24","name":"tickSpacing","type":"int24"},{"internalType":"address","name":"hooks","type":"address"}],"internalType":"struct PoolKey","name":"key","type":"tuple"}],"name":"getSlot0","outputs":[{"internalType":"uint160","name":"sqrtPriceX96","type":"uint160"},{"internalType":"int24","name":"tick","type":"int24"},{"internalType":"uint24","name":"protocolFee","type":"uint24"},{"internalType":"uint24","name":"lpFee","type":"uint24"}],"stateMutability":"view","type":"function"}
]`

const v4QuoterABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"currency0","type":"address"},{"internalType":"address","name":"currency1","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"int24","name":"tickSpacing","type":"int24"},{"internalType":"address","name":"hooks","type":"address"}],"internalType":"struct PoolKey","name":"key","type":"tuple"},{"internalType":"bool","name":"zeroForOne","type":"bool"},{"internalType":"uint128","name":"exactAmount","type":"uint128"},{"internalType":"bytes","name":"hookData","type":"bytes"}],"name":"quoteExactInputSingle","outputs":[{"internalType":"uint256","name":"amountOut","type":"uint256"}],"stateMutability":"nonpayable","type":"function"}
]`

// V4SwapEventSignature is the Keccak256 hash of the V4 Swap event.
var V4SwapEventSignature = crypto.Keccak256Hash([]byte("Swap(bytes32,address,int256,int256,uint160,uint128,int24,uint24)"))
