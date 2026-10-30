package chain

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"log"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

// V2Client implements ChainClient for Uniswap V2 pools.
type V2Client struct {
	rpc     *ethclient.Client
	factory common.Address
	router  common.Address
	tx      transactorConfig
}

// V2Client also implements the optional ReserveReader capability.
var _ ReserveReader = (*V2Client)(nil)

// NewV2Client creates a new Uniswap V2 client.
func NewV2Client(rpc *ethclient.Client, factory, router common.Address) *V2Client {
	return &V2Client{rpc: rpc, factory: factory, router: router}
}

// ConfigureTransactor wires the signer used for swap execution.
func (c *V2Client) ConfigureTransactor(privateKey *ecdsa.PrivateKey, chainID *big.Int) {
	c.tx.configure(privateKey, chainID)
}

// PoolVersion returns "v2".
func (c *V2Client) PoolVersion() PoolVersion {
	return VersionV2
}

// GetPoolPrice reads the current token price from a V2 pair.
func (c *V2Client) GetPoolPrice(ctx context.Context, poolAddress common.Address) (*PoolPrice, error) {
	pairABI, err := abi.JSON(strings.NewReader(v2PairABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V2 pair ABI: %w", err)
	}

	var result struct {
		Reserve0           *big.Int
		Reserve1           *big.Int
		BlockTimestampLast uint32
	}
	err = c.callContract(ctx, poolAddress, pairABI, "getReserves", &result)
	if err != nil {
		return nil, fmt.Errorf("failed to get reserves for pool %s: %w", poolAddress.Hex(), err)
	}

	token0, err := c.getToken(ctx, poolAddress, pairABI, "token0")
	if err != nil {
		return nil, fmt.Errorf("failed to get token0: %w", err)
	}
	token1, err := c.getToken(ctx, poolAddress, pairABI, "token1")
	if err != nil {
		return nil, fmt.Errorf("failed to get token1: %w", err)
	}

	log.Printf("V2 GetPoolPrice: pool=%s token0=%s token1=%s reserve0=%s reserve1=%s",
		poolAddress.Hex(), token0.Hex(), token1.Hex(),
		result.Reserve0.String(), result.Reserve1.String())

	r0 := new(big.Float).SetInt(result.Reserve0)
	r1 := new(big.Float).SetInt(result.Reserve1)

	price0Per1 := new(big.Float).Quo(r1, r0)
	price1Per0 := new(big.Float).Quo(r0, r1)

	p0f, _ := price0Per1.Float64()
	p1f, _ := price1Per0.Float64()
	log.Printf("V2 GetPoolPrice: pool=%s price0Per1=%.10f price1Per0=%.10f", poolAddress.Hex(), p0f, p1f)

	price := &PoolPrice{
		PoolAddress: poolAddress,
		Version:     VersionV2,
		Token0:      token0,
		Token1:      token1,
		Price0Per1:  price0Per1,
		Price1Per0:  price1Per0,
	}

	return price, nil
}

// GetReserves returns the pair's getReserves() values, aligned with the
// token0/token1 orientation GetPoolPrice reports.
func (c *V2Client) GetReserves(ctx context.Context, poolAddress common.Address) (*Reserves, error) {
	pairABI, err := abi.JSON(strings.NewReader(v2PairABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V2 pair ABI: %w", err)
	}

	var result struct {
		Reserve0           *big.Int
		Reserve1           *big.Int
		BlockTimestampLast uint32
	}
	if err := c.callContract(ctx, poolAddress, pairABI, "getReserves", &result); err != nil {
		return nil, fmt.Errorf("failed to get reserves for pool %s: %w", poolAddress.Hex(), err)
	}

	log.Printf("V2 GetReserves: pool=%s reserve0=%s reserve1=%s",
		poolAddress.Hex(), result.Reserve0.String(), result.Reserve1.String())

	return &Reserves{Reserve0: result.Reserve0, Reserve1: result.Reserve1}, nil
}

// QuoteSwap simulates a swap through the V2 router.
func (c *V2Client) QuoteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int) (*SwapQuote, error) {
	routerABI, err := abi.JSON(strings.NewReader(v2RouterABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V2 router ABI: %w", err)
	}

	tokenOut, err := c.pairTokenOut(ctx, poolAddress, tokenIn)
	if err != nil {
		return nil, fmt.Errorf("failed to determine token out: %w", err)
	}

	path := []common.Address{tokenIn, tokenOut}

	var amounts []*big.Int
	err = c.callContract(ctx, c.router, routerABI, "getAmountsOut", &amounts, amountIn, path)
	if err != nil {
		return nil, fmt.Errorf("failed to quote swap: %w", err)
	}
	if len(amounts) < 2 {
		return nil, fmt.Errorf("getAmountsOut returned fewer than 2 elements")
	}

	return &SwapQuote{
		AmountIn:  amountIn,
		AmountOut: amounts[1],
		TokenIn:   tokenIn,
		TokenOut:  tokenOut,
	}, nil
}

// ExecuteSwap sends a swap transaction through the V2 router.
func (c *V2Client) ExecuteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int, minAmountOut *big.Int) (*types.Transaction, error) {
	tokenOut, err := c.pairTokenOut(ctx, poolAddress, tokenIn)
	if err != nil {
		return nil, fmt.Errorf("failed to determine token out: %w", err)
	}

	routerABI, err := abi.JSON(strings.NewReader(v2RouterABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V2 router ABI: %w", err)
	}

	path := []common.Address{tokenIn, tokenOut}
	deadline := new(big.Int).SetUint64(0xFFFFFFFFFFFFFFFF)
	recipient := c.tx.fromAddr

	inputData, err := routerABI.Pack("swapExactTokensForTokens",
		amountIn, minAmountOut, path, recipient, deadline,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to pack swapExactTokensForTokens: %w", err)
	}

	msg := ethereum.CallMsg{
		From: c.tx.fromAddr,
		To:   &c.router,
		Data: inputData,
	}

	gasLimit, err := c.rpc.EstimateGas(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf("failed to estimate gas: %w", err)
	}

	return c.tx.sendTransaction(ctx, c.rpc, c.router, inputData, gasLimit)
}

// GetPairAddress returns the V2 pair address for two tokens.
func (c *V2Client) GetPairAddress(ctx context.Context, tokenA, tokenB common.Address) (common.Address, error) {
	factoryABI, err := abi.JSON(strings.NewReader(v2FactoryABI))
	if err != nil {
		return common.Address{}, fmt.Errorf("failed to parse factory ABI: %w", err)
	}

	var pairAddr common.Address
	err = c.callContract(ctx, c.factory, factoryABI, "getPair", &pairAddr, tokenA, tokenB)
	if err != nil {
		return common.Address{}, fmt.Errorf("failed to get pair address: %w", err)
	}
	return pairAddr, nil
}

// callContract performs an eth_call for a view function.
func (c *V2Client) callContract(ctx context.Context, contractAddr common.Address, parsed abi.ABI, method string, result any, args ...any) error {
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

// getToken calls a token0/token1 view on the pair contract.
func (c *V2Client) getToken(ctx context.Context, pairAddr common.Address, pairABI abi.ABI, method string) (common.Address, error) {
	var tokenAddr common.Address
	if err := c.callContract(ctx, pairAddr, pairABI, method, &tokenAddr); err != nil {
		return common.Address{}, err
	}
	return tokenAddr, nil
}

// pairTokenOut determines which token is the output given the input token.
func (c *V2Client) pairTokenOut(ctx context.Context, pairAddr, tokenIn common.Address) (common.Address, error) {
	pairABI, err := abi.JSON(strings.NewReader(v2PairABI))
	if err != nil {
		return common.Address{}, fmt.Errorf("failed to parse pair ABI: %w", err)
	}

	token0, err := c.getToken(ctx, pairAddr, pairABI, "token0")
	if err != nil {
		return common.Address{}, err
	}
	token1, err := c.getToken(ctx, pairAddr, pairABI, "token1")
	if err != nil {
		return common.Address{}, err
	}

	if tokenIn == token0 {
		return token1, nil
	}
	if tokenIn == token1 {
		return token0, nil
	}
	return common.Address{}, fmt.Errorf("token %s is not part of pair %s", tokenIn.Hex(), pairAddr.Hex())
}

// V2SwapEventSignature is the Keccak256 hash of the V2 Swap event.
var V2SwapEventSignature = crypto.Keccak256Hash([]byte("Swap(address,uint256,uint256,uint256,uint256,address)"))

const v2PairABI = `[
	{"constant":true,"inputs":[],"name":"getReserves","outputs":[{"internalType":"uint112","name":"_reserve0","type":"uint112"},{"internalType":"uint112","name":"_reserve1","type":"uint112"},{"internalType":"uint32","name":"_blockTimestampLast","type":"uint32"}],"type":"function"},
	{"constant":true,"inputs":[],"name":"token0","outputs":[{"internalType":"address","name":"","type":"address"}],"type":"function"},
	{"constant":true,"inputs":[],"name":"token1","outputs":[{"internalType":"address","name":"","type":"address"}],"type":"function"}
]`

const v2FactoryABI = `[
	{"constant":true,"inputs":[{"internalType":"address","name":"tokenA","type":"address"},{"internalType":"address","name":"tokenB","type":"address"}],"name":"getPair","outputs":[{"internalType":"address","name":"pair","type":"address"}],"type":"function"}
]`

const v2RouterABI = `[
	{"constant":true,"inputs":[{"internalType":"uint256","name":"amountIn","type":"uint256"},{"internalType":"address[]","name":"path","type":"address[]"}],"name":"getAmountsOut","outputs":[{"internalType":"uint256[]","name":"amounts","type":"uint256[]"}],"type":"function"},
	{"constant":false,"inputs":[{"internalType":"uint256","name":"amountIn","type":"uint256"},{"internalType":"uint256","name":"amountOutMin","type":"uint256"},{"internalType":"address[]","name":"path","type":"address[]"},{"internalType":"address","name":"to","type":"address"},{"internalType":"uint256","name":"deadline","type":"uint256"}],"name":"swapExactTokensForTokens","outputs":[{"internalType":"uint256[]","name":"amounts","type":"uint256[]"}],"type":"function"}
]`
