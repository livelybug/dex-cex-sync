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
	"github.com/ethereum/go-ethereum/ethclient"
)

// V3Client implements ChainClient for Uniswap V3 pools.
type V3Client struct {
	rpc        *ethclient.Client
	factory    common.Address
	quoterV2   common.Address
	swapRouter common.Address
	tx         transactorConfig
}

// V3Client also implements the optional ReserveReader capability.
var _ ReserveReader = (*V3Client)(nil)

// NewV3Client creates a new Uniswap V3 client.
func NewV3Client(rpc *ethclient.Client, factory, quoterV2, swapRouter common.Address) *V3Client {
	return &V3Client{
		rpc:        rpc,
		factory:    factory,
		quoterV2:   quoterV2,
		swapRouter: swapRouter,
	}
}

// ConfigureTransactor wires the signer used for swap execution.
func (c *V3Client) ConfigureTransactor(privateKey *ecdsa.PrivateKey, chainID *big.Int) {
	c.tx.configure(privateKey, chainID)
}

// PoolVersion returns "v3".
func (c *V3Client) PoolVersion() PoolVersion {
	return VersionV3
}

// GetPoolPrice reads the current sqrtPriceX96 from slot0 and computes the price.
func (c *V3Client) GetPoolPrice(ctx context.Context, poolAddress common.Address) (*PoolPrice, error) {
	poolABI, err := abi.JSON(strings.NewReader(v3PoolABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V3 pool ABI: %w", err)
	}

	var slot0Result struct {
		SqrtPriceX96               *big.Int `abi:"sqrtPriceX96"`
		Tick                       *big.Int `abi:"tick"`
		ObservationIndex           uint16   `abi:"observationIndex"`
		ObservationCardinality     uint16   `abi:"observationCardinality"`
		ObservationCardinalityNext uint16   `abi:"observationCardinalityNext"`
		FeeProtocol                uint8    `abi:"feeProtocol"`
		Unlocked                   bool     `abi:"unlocked"`
	}
	err = c.callContract(ctx, poolAddress, poolABI, "slot0", &slot0Result)
	if err != nil {
		return nil, fmt.Errorf("failed to get slot0 for pool %s: %w", poolAddress.Hex(), err)
	}

	var token0Addr, token1Addr common.Address
	if err := c.callContract(ctx, poolAddress, poolABI, "token0", &token0Addr); err != nil {
		return nil, fmt.Errorf("failed to get token0: %w", err)
	}
	if err := c.callContract(ctx, poolAddress, poolABI, "token1", &token1Addr); err != nil {
		return nil, fmt.Errorf("failed to get token1: %w", err)
	}

	log.Printf("V3 GetPoolPrice: pool=%s sqrtPriceX96=%s tick=%d token0=%s token1=%s",
		poolAddress.Hex(), slot0Result.SqrtPriceX96.String(), slot0Result.Tick.Int64(),
		token0Addr.Hex(), token1Addr.Hex())

	// V3 price = (sqrtPriceX96 / 2^96)^2, token1 per token0.
	price0Per1 := sqrtX96ToPrice(slot0Result.SqrtPriceX96)

	var price1Per0 *big.Float
	if price0Per1.Cmp(big.NewFloat(0)) > 0 {
		price1Per0 = new(big.Float).Quo(big.NewFloat(1), price0Per1)
	} else {
		price1Per0 = big.NewFloat(0)
	}

	p0f, _ := price0Per1.Float64()
	p1f, _ := price1Per0.Float64()
	log.Printf("V3 GetPoolPrice: pool=%s price0Per1=%.10f price1Per0=%.10f", poolAddress.Hex(), p0f, p1f)

	return &PoolPrice{
		PoolAddress: poolAddress,
		Version:     VersionV3,
		Token0:      token0Addr,
		Token1:      token1Addr,
		Price0Per1:  price0Per1,
		Price1Per0:  price1Per0,
	}, nil
}

// sqrtX96ToPrice converts a pool's sqrtPriceX96 to its price in token1 per
// token0: (sqrtPriceX96 / 2^96)^2.
func sqrtX96ToPrice(sqrtPriceX96 *big.Int) *big.Float {
	q96 := new(big.Float).SetInt(new(big.Int).Lsh(big.NewInt(1), 96))
	ratio := new(big.Float).Quo(new(big.Float).SetInt(sqrtPriceX96), q96)
	return new(big.Float).Mul(ratio, ratio)
}

// QuoteSwap simulates a swap using V3 QuoterV2.
func (c *V3Client) QuoteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int) (*SwapQuote, error) {
	poolABI, err := abi.JSON(strings.NewReader(v3PoolABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V3 pool ABI: %w", err)
	}

	tokenOut, token0Addr, fee, err := c.poolTokenOutAndFee(ctx, poolAddress, tokenIn, poolABI)
	if err != nil {
		return nil, fmt.Errorf("failed to determine token out + fee: %w", err)
	}

	quoterABI, err := abi.JSON(strings.NewReader(v3QuoterV2ABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse QuoterV2 ABI: %w", err)
	}

	quoteParams := struct {
		TokenIn           common.Address
		TokenOut          common.Address
		AmountIn          *big.Int
		Fee               *big.Int
		SqrtPriceLimitX96 *big.Int
	}{
		TokenIn:           tokenIn,
		TokenOut:          tokenOut,
		AmountIn:          amountIn,
		Fee:               big.NewInt(int64(fee)),
		SqrtPriceLimitX96: big.NewInt(0),
	}

	var quoteResult struct {
		AmountOut               *big.Int `abi:"amountOut"`
		SqrtPriceX96After       *big.Int `abi:"sqrtPriceX96After"`
		InitializedTicksCrossed uint32   `abi:"initializedTicksCrossed"`
		GasEstimate             *big.Int `abi:"gasEstimate"`
	}
	err = c.callContract(ctx, c.quoterV2, quoterABI, "quoteExactInputSingle", &quoteResult, quoteParams)
	if err != nil {
		return nil, fmt.Errorf("failed to quote swap via QuoterV2: %w", err)
	}

	// Post-swap pool price = (sqrtPriceX96After / 2^96)^2, token1 per token0
	// (sqrtX96ToPrice — same math as GetPoolPrice). tokenIn == token0 means
	// that is already tokenOut-per-tokenIn; otherwise use the reciprocal.
	marginal := sqrtX96ToPrice(quoteResult.SqrtPriceX96After)
	if tokenIn != token0Addr {
		marginal = new(big.Float).Quo(big.NewFloat(1), marginal)
	}

	return &SwapQuote{
		AmountIn:              amountIn,
		AmountOut:             quoteResult.AmountOut,
		TokenIn:               tokenIn,
		TokenOut:              tokenOut,
		MarginalPriceOutPerIn: marginal,
	}, nil
}

// Uniswap sqrt price limit constants. TickMath bounds are identical in
// v3-core and v4-core: MIN_SQRT_RATIO = 4295128739,
// MAX_SQRT_RATIO = 1461446703485210103287273052203988822378723970342.
// sqrtPriceLimitX96=0 always reverts. Use MIN+1 for zeroForOne, MAX-1 for
// !zeroForOne; pools reject limits outside (MIN, MAX) — v3 with 'SPL', v4
// with PriceLimitOutOfBounds.
const MinSqrtRatioPlusOne = 4295128740 // TickMath.MIN_SQRT_RATIO + 1

// maxSqrtRatioMinusOne returns TickMath.MAX_SQRT_RATIO - 1 as a big.Int.
// MAX_SQRT_RATIO is sqrt(2^128)*2^96 ≈ 1.4614e48, NOT 2^160-1 — a 2^160-2
// limit here reverted every !zeroForOne swap with 'SPL'.
func maxSqrtRatioMinusOne() *big.Int {
	maxSqrtRatio, _ := new(big.Int).SetString("1461446703485210103287273052203988822378723970342", 10)
	return new(big.Int).Sub(maxSqrtRatio, big.NewInt(1))
}

// ExecuteSwap sends a swap transaction through the V3 SwapRouter.
func (c *V3Client) ExecuteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int, minAmountOut *big.Int) (*types.Transaction, error) {
	poolABI, err := abi.JSON(strings.NewReader(v3PoolABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V3 pool ABI: %w", err)
	}

	tokenOut, token0Addr, fee, err := c.poolTokenOutAndFee(ctx, poolAddress, tokenIn, poolABI)
	if err != nil {
		return nil, fmt.Errorf("failed to determine token out + fee: %w", err)
	}

	routerABI, err := abi.JSON(strings.NewReader(v3SwapRouterABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse SwapRouter ABI: %w", err)
	}

	var sqrtPriceLimitX96 *big.Int
	if tokenIn == token0Addr {
		sqrtPriceLimitX96 = big.NewInt(MinSqrtRatioPlusOne)
	} else {
		sqrtPriceLimitX96 = maxSqrtRatioMinusOne()
	}

	swapParams := struct {
		TokenIn           common.Address
		TokenOut          common.Address
		Fee               *big.Int
		Recipient         common.Address
		AmountIn          *big.Int
		AmountOutMinimum  *big.Int
		SqrtPriceLimitX96 *big.Int
	}{
		TokenIn:           tokenIn,
		TokenOut:          tokenOut,
		Fee:               big.NewInt(int64(fee)),
		Recipient:         c.tx.fromAddr,
		AmountIn:          amountIn,
		AmountOutMinimum:  minAmountOut,
		SqrtPriceLimitX96: sqrtPriceLimitX96,
	}

	inputData, err := routerABI.Pack("exactInputSingle", swapParams)
	if err != nil {
		return nil, fmt.Errorf("failed to pack exactInputSingle: %w", err)
	}

	msg := ethereum.CallMsg{
		From: c.tx.fromAddr,
		To:   &c.swapRouter,
		Data: inputData,
	}

	gasLimit, err := c.rpc.EstimateGas(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf("failed to estimate gas: %w", err)
	}

	return c.tx.sendTransaction(ctx, c.rpc, c.swapRouter, inputData, gasLimit)
}

// poolTokenOutAndFee returns the counter-token for tokenIn, the pool's token0,
// and the pool's fee tier.
func (c *V3Client) poolTokenOutAndFee(ctx context.Context, poolAddr, tokenIn common.Address, poolABI abi.ABI) (common.Address, common.Address, uint32, error) {
	var token0Addr, token1Addr common.Address
	if err := c.callContract(ctx, poolAddr, poolABI, "token0", &token0Addr); err != nil {
		return common.Address{}, common.Address{}, 0, fmt.Errorf("failed to get token0: %w", err)
	}
	if err := c.callContract(ctx, poolAddr, poolABI, "token1", &token1Addr); err != nil {
		return common.Address{}, common.Address{}, 0, fmt.Errorf("failed to get token1: %w", err)
	}

	type feeResult struct {
		Fee *big.Int
	}
	var fr feeResult
	if err := c.callContract(ctx, poolAddr, poolABI, "fee", &fr); err != nil {
		return common.Address{}, common.Address{}, 0, fmt.Errorf("failed to get fee: %w", err)
	}

	var fee uint32
	if fr.Fee != nil {
		fee = uint32(fr.Fee.Uint64())
	}

	if tokenIn == token0Addr {
		return token1Addr, token0Addr, fee, nil
	}
	if tokenIn == token1Addr {
		return token0Addr, token0Addr, fee, nil
	}
	return common.Address{}, common.Address{}, 0, fmt.Errorf("token %s is not part of pool %s", tokenIn.Hex(), poolAddr.Hex())
}

// GetReserves returns the pool's per-side swap depth derived from its live
// liquidity() and slot0.sqrtPriceX96 via fullRangeReserves (the same integer
// math V4's GetReserves applies): the virtual reserves L/√P and L·√P that set
// a concentrated pool's in-range price impact, aligned with the token0/token1
// orientation GetPoolPrice reports.
//
// ERC20.balanceOf(pool) is NOT the depth here: this repo seeds V3 pools with a
// ±20% concentrated position (deploy-pools.ts), so the pool's token balances
// hold only the in-range inventory and understate the effective swap depth
// ~11.6× — on 2026-10-30 (pool 0xe2F57390C759065159DA0fe8391C0c88964C8085,
// btc_usdt) that made the keeper's poolDepthLimit cap ~12× too small and
// SearchOptimalAmount could never land the pool inside ±1% (issue #48).
//
// A pool with zero active liquidity (price outside every position's range)
// falls back to ERC20.balanceOf(pool) on both sides (issue #63): V3 pools
// custody their own funds — unlike V4's shared vault — so out of range the
// balance IS the position's full one-sided inventory, the real deliverable
// depth. Pre-#63 this case errored, poolDepthLimit skipped every correction,
// and a pool that drifted out of its seeded band (btc_usdt, −100% deviation)
// could never self-heal. The balance only sets the search ceiling; the actual
// swap size stays bounded by the quoter landing check and the ±1% target
// check.
//
// Note for cap readers: the in-range figures are virtual depth, not
// inventory — a cap set as a fraction of them bounds price impact, not how
// much of the position's real token holdings a correction can draw. The
// out-of-range fallback figures are real balances.
func (c *V3Client) GetReserves(ctx context.Context, poolAddress common.Address) (*Reserves, error) {
	poolABI, err := abi.JSON(strings.NewReader(v3PoolABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V3 pool ABI: %w", err)
	}

	var token0Addr, token1Addr common.Address
	if err := c.callContract(ctx, poolAddress, poolABI, "token0", &token0Addr); err != nil {
		return nil, fmt.Errorf("failed to get token0: %w", err)
	}
	if err := c.callContract(ctx, poolAddress, poolABI, "token1", &token1Addr); err != nil {
		return nil, fmt.Errorf("failed to get token1: %w", err)
	}

	var slot0Result struct {
		SqrtPriceX96               *big.Int `abi:"sqrtPriceX96"`
		Tick                       *big.Int `abi:"tick"`
		ObservationIndex           uint16   `abi:"observationIndex"`
		ObservationCardinality     uint16   `abi:"observationCardinality"`
		ObservationCardinalityNext uint16   `abi:"observationCardinalityNext"`
		FeeProtocol                uint8    `abi:"feeProtocol"`
		Unlocked                   bool     `abi:"unlocked"`
	}
	if err := c.callContract(ctx, poolAddress, poolABI, "slot0", &slot0Result); err != nil {
		return nil, fmt.Errorf("failed to get slot0 for pool %s: %w", poolAddress.Hex(), err)
	}

	var liquidity *big.Int
	if err := c.callContract(ctx, poolAddress, poolABI, "liquidity", &liquidity); err != nil {
		return nil, fmt.Errorf("failed to get liquidity for pool %s: %w", poolAddress.Hex(), err)
	}

	var reserve0, reserve1 *big.Int
	if liquidity != nil && liquidity.Sign() > 0 {
		reserve0, reserve1 = fullRangeReserves(liquidity, slot0Result.SqrtPriceX96)
	} else {
		// Out of range (issue #63): the pool holds the position's full
		// one-sided inventory, so the ERC20 balances are the depth.
		var err error
		reserve0, err = c.erc20BalanceOf(ctx, token0Addr, poolAddress)
		if err != nil {
			return nil, fmt.Errorf("failed to get token0 balance of pool %s: %w", poolAddress.Hex(), err)
		}
		reserve1, err = c.erc20BalanceOf(ctx, token1Addr, poolAddress)
		if err != nil {
			return nil, fmt.Errorf("failed to get token1 balance of pool %s: %w", poolAddress.Hex(), err)
		}
		log.Printf("V3 GetReserves: pool=%s out of range (liquidity=0); using pool ERC20 balances as depth", poolAddress.Hex())
	}

	log.Printf("V3 GetReserves: pool=%s token0=%s token1=%s reserve0=%s reserve1=%s",
		poolAddress.Hex(), token0Addr.Hex(), token1Addr.Hex(), reserve0.String(), reserve1.String())

	return &Reserves{Reserve0: reserve0, Reserve1: reserve1}, nil
}

// erc20BalanceOf reads an ERC20's balanceOf via eth_call.
func (c *V3Client) erc20BalanceOf(ctx context.Context, token, account common.Address) (*big.Int, error) {
	parsed, err := abi.JSON(strings.NewReader(erc20BalanceOfABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse ERC20 balanceOf ABI: %w", err)
	}
	var balance *big.Int
	if err := c.callContract(ctx, token, parsed, "balanceOf", &balance, account); err != nil {
		return nil, fmt.Errorf("eth_call balanceOf on %s failed: %w", token.Hex(), err)
	}
	return balance, nil
}

func (c *V3Client) callContract(ctx context.Context, contractAddr common.Address, parsed abi.ABI, method string, result any, args ...any) error {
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

const v3PoolABI = `[
	{"inputs":[],"name":"slot0","outputs":[{"internalType":"uint160","name":"sqrtPriceX96","type":"uint160"},{"internalType":"int24","name":"tick","type":"int24"},{"internalType":"uint16","name":"observationIndex","type":"uint16"},{"internalType":"uint16","name":"observationCardinality","type":"uint16"},{"internalType":"uint16","name":"observationCardinalityNext","type":"uint16"},{"internalType":"uint8","name":"feeProtocol","type":"uint8"},{"internalType":"bool","name":"unlocked","type":"bool"}],"stateMutability":"view","type":"function"},
	{"inputs":[],"name":"token0","outputs":[{"internalType":"address","name":"","type":"address"}],"stateMutability":"view","type":"function"},
	{"inputs":[],"name":"token1","outputs":[{"internalType":"address","name":"","type":"address"}],"stateMutability":"view","type":"function"},
	{"inputs":[],"name":"fee","outputs":[{"internalType":"uint24","name":"","type":"uint24"}],"stateMutability":"view","type":"function"},
	{"inputs":[],"name":"liquidity","outputs":[{"internalType":"uint128","name":"","type":"uint128"}],"stateMutability":"view","type":"function"}
]`

// erc20BalanceOfABI is the minimal ERC20 slice the out-of-range reserves
// fallback reads pool inventory with (issue #63); the reserves tests fake it.
const erc20BalanceOfABI = `[
	{"inputs":[{"internalType":"address","name":"account","type":"address"}],"name":"balanceOf","outputs":[{"internalType":"uint256","name":"","type":"uint256"}],"stateMutability":"view","type":"function"}
]`

const v3QuoterV2ABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"tokenIn","type":"address"},{"internalType":"address","name":"tokenOut","type":"address"},{"internalType":"uint256","name":"amountIn","type":"uint256"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"uint160","name":"sqrtPriceLimitX96","type":"uint160"}],"internalType":"struct IQuoterV2.QuoteExactInputSingleParams","name":"params","type":"tuple"}],"name":"quoteExactInputSingle","outputs":[{"internalType":"uint256","name":"amountOut","type":"uint256"},{"internalType":"uint160","name":"sqrtPriceX96After","type":"uint160"},{"internalType":"uint32","name":"initializedTicksCrossed","type":"uint32"},{"internalType":"uint256","name":"gasEstimate","type":"uint256"}],"stateMutability":"nonpayable","type":"function"}
]`

const v3SwapRouterABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"tokenIn","type":"address"},{"internalType":"address","name":"tokenOut","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"address","name":"recipient","type":"address"},{"internalType":"uint256","name":"amountIn","type":"uint256"},{"internalType":"uint256","name":"amountOutMinimum","type":"uint256"},{"internalType":"uint160","name":"sqrtPriceLimitX96","type":"uint160"}],"internalType":"struct ISwapRouter.ExactInputSingleParams","name":"params","type":"tuple"}],"name":"exactInputSingle","outputs":[{"internalType":"uint256","name":"amountOut","type":"uint256"}],"stateMutability":"payable","type":"function"}
]`

// V3SwapEventSignature is the Keccak256 hash of the V3 Swap event.
var V3SwapEventSignature = common.HexToHash("0xc42079f94a6350d7e6235f29174924f928cc2ac818eb64fed8004e115fbcca67")
