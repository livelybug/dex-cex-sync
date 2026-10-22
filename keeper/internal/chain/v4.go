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

// V4PoolKey mirrors the Uniswap V4 PoolKey struct for ABI encoding.
type V4PoolKey struct {
	Currency0   common.Address
	Currency1   common.Address
	Fee         *big.Int
	TickSpacing *big.Int
	Hooks       common.Address
}

// PoolID computes the full 32-byte pool identifier: keccak256(abi.encode(PoolKey)).
func (k V4PoolKey) PoolID() [32]byte {
	data := make([]byte, 0, 32*5)
	data = append(data, common.LeftPadBytes(k.Currency0.Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(k.Currency1.Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(k.Fee.Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(k.TickSpacing.Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(k.Hooks.Bytes(), 32)...)
	return crypto.Keccak256Hash(data)
}

// V4Client implements ChainClient for Uniswap V4 pools.
type V4Client struct {
	rpc         *ethclient.Client
	poolManager common.Address
	quoter      common.Address
	swapRouter  common.Address // V4SwapRouter contract address (for unlock/settle/take)
	poolKeys    map[common.Address]V4PoolKey
	tx          transactorConfig
}

// V4Client also implements the optional LiquidityReader capability.
var _ LiquidityReader = (*V4Client)(nil)

// V4PoolStateLiquiditySlotOffset is the word offset of Pool.State.liquidity
// within a pool's storage region: the draft-era PoolManager layout is
// {slot0, feeGrowthGlobal0X128, feeGrowthGlobal1X128, liquidity, ...} so
// liquidity lives at base + 3. It is pinned by the contracts anvil-fork
// E2E harness (issue #16).
const V4PoolStateLiquiditySlotOffset uint = 3

// NewV4Client creates a new Uniswap V4 client.
// poolKeys maps pool IDs (addresses derived from keccak256(PoolKey)) to their PoolKey structs.
// swapRouter is the V4SwapRouter contract address that implements unlock/settle/take.
func NewV4Client(rpc *ethclient.Client, poolManager, quoter, swapRouter common.Address, poolKeys map[common.Address]V4PoolKey) *V4Client {
	return &V4Client{
		rpc:         rpc,
		poolManager: poolManager,
		quoter:      quoter,
		swapRouter:  swapRouter,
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

// GetPoolPrice reads slot0 from the V4 PoolManager via extsload.
// Uniswap V4 does not expose getSlot0 as a view function. Instead, state is read
// through extsload by computing the storage slot: keccak256(poolId || POOLS_SLOT).
// The slot0 word packs: [232 bits unused | lpFee:24 | protocolFee:24 | tick:24 | sqrtPriceX96:160].
func (c *V4Client) GetPoolPrice(ctx context.Context, poolAddress common.Address) (*PoolPrice, error) {
	poolKey, ok := c.poolKeys[poolAddress]
	if !ok {
		return nil, fmt.Errorf("V4 GetPoolPrice: no pool key for %s", poolAddress.Hex())
	}

	log.Printf("V4 GetPoolPrice: pool=%s currency0=%s currency1=%s fee=%d tickSpacing=%d hooks=%s",
		poolAddress.Hex(), poolKey.Currency0.Hex(), poolKey.Currency1.Hex(),
		poolKey.Fee.Int64(), poolKey.TickSpacing.Int64(), poolKey.Hooks.Hex())

	slot0Data, err := c.readPoolStateSlot(ctx, poolKey, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to read slot0 for pool %s: %w", poolAddress.Hex(), err)
	}

	// Unpack slot0: bits [0:160]=sqrtPriceX96, [160:184]=tick, [184:208]=protocolFee, [208:232]=lpFee
	// All values are packed into a single 256-bit word.
	data := new(big.Int).SetBytes(slot0Data)

	log.Printf("V4 GetPoolPrice: pool=%s rawSlot0=0x%x", poolAddress.Hex(), data)

	mask160 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 160), big.NewInt(1))
	mask24 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 24), big.NewInt(1))

	sqrtPriceX96 := new(big.Int).And(data, mask160)
	// tick is int24 (signed) in bits 160-183
	tickU := new(big.Int).And(new(big.Int).Rsh(data, 160), mask24)
	// Sign-extend int24: if bit 23 is set, fill upper bits with 1s
	tick := signExtend24Bit(tickU)
	protocolFee := new(big.Int).And(new(big.Int).Rsh(data, 184), mask24)
	lpFee := new(big.Int).And(new(big.Int).Rsh(data, 208), mask24)

	log.Printf("V4 GetPoolPrice: pool=%s sqrtPriceX96=%s tick=%d protocolFee=%d lpFee=%d",
		poolAddress.Hex(), sqrtPriceX96.String(), tick.Int64(), protocolFee.Int64(), lpFee.Int64())

	if sqrtPriceX96.Sign() == 0 {
		log.Printf("V4 GetPoolPrice: WARN pool=%s sqrtPriceX96 is ZERO — pool may not be initialized or slot computation is wrong", poolAddress.Hex())
	}

	sqrtPriceX96Float := new(big.Float).SetInt(sqrtPriceX96)
	q96 := new(big.Float).SetInt(new(big.Int).Lsh(big.NewInt(1), 96))

	ratio := new(big.Float).Quo(sqrtPriceX96Float, q96)
	price0Per1 := new(big.Float).Mul(ratio, ratio)

	var price1Per0 *big.Float
	if price0Per1.Cmp(big.NewFloat(0)) > 0 {
		price1Per0 = new(big.Float).Quo(big.NewFloat(1), price0Per1)
	} else {
		price1Per0 = big.NewFloat(0)
	}

	sorted0, sorted1 := poolKey.Currency0, poolKey.Currency1
	if sorted0.Hex() > sorted1.Hex() {
		sorted0, sorted1 = sorted1, sorted0
	}

	p0Str, _ := price0Per1.Float64()
	p1Str, _ := price1Per0.Float64()
	log.Printf("V4 GetPoolPrice: pool=%s price0Per1=%.10f price1Per0=%.10f (token0=%s token1=%s)",
		poolAddress.Hex(), p0Str, p1Str, sorted0.Hex(), sorted1.Hex())

	return &PoolPrice{
		PoolAddress: poolAddress,
		Version:     VersionV4,
		Token0:      sorted0,
		Token1:      sorted1,
		Price0Per1:  price0Per1,
		Price1Per0:  price1Per0,
	}, nil
}

// signExtend24Bit sign-extends a 24-bit unsigned value to a signed big.Int.
func signExtend24Bit(val *big.Int) *big.Int {
	// If bit 23 is set (value >= 2^23), the int24 is negative
	bit23 := new(big.Int).Lsh(big.NewInt(1), 23)
	if val.Cmp(bit23) >= 0 {
		// Subtract 2^24 to get the negative value
		return new(big.Int).Sub(val, new(big.Int).Lsh(big.NewInt(1), 24))
	}
	return new(big.Int).Set(val)
}

// GetLiquidity returns the pool's active in-range liquidity via the
// LiquidityReader capability. The draft-era Sepolia PoolManager exposes no
// getLiquidity(bytes32) view, so the liquidity word is read with extsload at
// poolStateSlot + V4PoolStateLiquiditySlotOffset.
func (c *V4Client) GetLiquidity(ctx context.Context, poolIDAddress common.Address) (*big.Int, error) {
	poolKey, ok := c.poolKeys[poolIDAddress]
	if !ok {
		return nil, fmt.Errorf("V4 GetLiquidity: no pool key for %s", poolIDAddress.Hex())
	}

	word, err := c.readPoolStateSlot(ctx, poolKey, V4PoolStateLiquiditySlotOffset)
	if err != nil {
		return nil, fmt.Errorf("failed to read liquidity slot for pool %s: %w", poolIDAddress.Hex(), err)
	}

	liquidity := liquidityFromStateWord(word)
	log.Printf("V4 GetLiquidity: pool=%s liquidity=%s", poolIDAddress.Hex(), liquidity.String())
	return liquidity, nil
}

// liquidityFromStateWord extracts the uint128 pool liquidity from a raw
// 32-byte Pool.State storage word. Liquidity is a uint128 occupying the low
// 128 bits of the word, so the value is masked to the low 128 bits — this
// enforces the type width and keeps any stray upper bits from inflating it.
func liquidityFromStateWord(word []byte) *big.Int {
	mask128 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))
	return new(big.Int).And(new(big.Int).SetBytes(word), mask128)
}

// readPoolStateSlot reads one 32-byte word of a V4 pool's Pool.State storage
// region from the PoolManager via extsload, at poolStateSlot(poolId, offset).
// It computes: poolId = keccak256(abi.encode(poolKey))
// then: stateSlot = keccak256(abi.encodePacked(poolId, POOLS_SLOT)) + offset
// then calls extsload(stateSlot) on the PoolManager contract.
func (c *V4Client) readPoolStateSlot(ctx context.Context, poolKey V4PoolKey, offset uint) ([]byte, error) {
	// Step 1: Compute poolId = keccak256(abi.encode(poolKey))
	poolId := computePoolID(poolKey)
	log.Printf("V4 extsload: poolId=%s (c0=%s c1=%s fee=%s ts=%s hooks=%s)",
		poolId.Hex(), poolKey.Currency0.Hex(), poolKey.Currency1.Hex(),
		poolKey.Fee.String(), poolKey.TickSpacing.String(), poolKey.Hooks.Hex())

	// Step 2: Compute stateSlot = keccak256(abi.encodePacked(poolId, POOLS_SLOT)) + offset
	// POOLS_SLOT = bytes32(uint256(6))
	stateSlot := poolStateSlot(poolId, offset)
	log.Printf("V4 extsload: poolsSlot=%s stateSlot=%s offset=%d", v4PoolsSlot.Hex(), stateSlot.Hex(), offset)

	// Step 3: Call extsload(stateSlot) on PoolManager
	extsloadABI := `[{"inputs":[{"internalType":"bytes32","name":"slot","type":"bytes32"}],"name":"extsload","outputs":[{"internalType":"bytes32","name":"","type":"bytes32"}],"stateMutability":"view","type":"function"}]`

	parsed, err := abi.JSON(strings.NewReader(extsloadABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse extsload ABI: %w", err)
	}

	data, err := parsed.Pack("extsload", stateSlot)
	if err != nil {
		return nil, fmt.Errorf("failed to pack extsload: %w", err)
	}

	msg := ethereum.CallMsg{
		To:   &c.poolManager,
		Data: data,
	}

	result, err := c.rpc.CallContract(ctx, msg, nil)
	if err != nil {
		return nil, fmt.Errorf("eth_call extsload failed: %w", err)
	}

	if len(result) < 32 {
		return nil, fmt.Errorf("extsload returned insufficient data: %d bytes", len(result))
	}

	return result[:32], nil
}

// v4PoolsSlot is the PoolManager storage slot of the pools mapping in the
// deployed draft-era bytecode: bytes32(uint256(6)).
var v4PoolsSlot = common.BytesToHash(common.LeftPadBytes(big.NewInt(6).Bytes(), 32))

// poolStateSlot computes the storage slot of a pool state word:
// keccak256(abi.encodePacked(poolId, POOLS_SLOT)) + offset, where offset 0
// addresses slot0 and V4PoolStateLiquiditySlotOffset addresses liquidity.
func poolStateSlot(poolId common.Hash, offset uint) common.Hash {
	base := crypto.Keccak256Hash(append(poolId.Bytes(), v4PoolsSlot.Bytes()...))
	if offset == 0 {
		return base
	}
	return common.BigToHash(new(big.Int).Add(base.Big(), big.NewInt(int64(offset))))
}

// computePoolID computes the V4 pool ID as keccak256(abi.encode(poolKey)).
// PoolKey ABI-encodes into 5 32-byte words: currency0, currency1, fee, tickSpacing, hooks.
func computePoolID(poolKey V4PoolKey) common.Hash {
	uint24ABI, _ := abi.NewType("uint24", "", nil)
	int24ABI, _ := abi.NewType("int24", "", nil)
	addressABI, _ := abi.NewType("address", "", nil)

	args := abi.Arguments{
		{Type: addressABI},
		{Type: addressABI},
		{Type: uint24ABI},
		{Type: int24ABI},
		{Type: addressABI},
	}

	encoded, err := args.Pack(
		poolKey.Currency0,
		poolKey.Currency1,
		poolKey.Fee,
		poolKey.TickSpacing,
		poolKey.Hooks,
	)
	if err != nil {
		panic(fmt.Sprintf("failed to ABI-encode pool key: %v", err))
	}

	return crypto.Keccak256Hash(encoded)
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

	amountOut, err := c.quoteExactInput(ctx, poolKey, zeroForOne, amountIn)
	if err != nil {
		return nil, err
	}

	// Marginal-price probe (issue #37): the draft-era V4Quoter returns only
	// (amountOut, gasEstimate) — no post-swap state — so estimate the price
	// the pool LANDS on with a second ε-larger quote:
	// MarginalPriceOutPerIn ≈ (out(X+ε) − out(X)) / ε. ε = max(1, X>>12)
	// (~X/4096) keeps the forward-difference bias ≈ ε/(2·post-swap
	// in-reserve) ≈ 0.02% at incident scale (issue #37: X≈9.5e15 wei,
	// in-reserve ≈9.8e15) — 50× inside the search's ±1% acceptance window —
	// while Δout = marginal·ε stays ≥ ~10³ wei for the pools in scope, so
	// floor rounding stays ≤ ~0.05%. A failed or degenerate probe leaves the
	// marginal nil and never fails the main quote.
	epsilon := new(big.Int).Rsh(amountIn, 12)
	if epsilon.Sign() == 0 {
		epsilon = big.NewInt(1)
	}
	var marginal *big.Float
	probeIn := new(big.Int).Add(amountIn, epsilon)
	if probeOut, err := c.quoteExactInput(ctx, poolKey, zeroForOne, probeIn); err != nil {
		log.Printf("V4 QuoteSwap: marginal probe quote failed for pool %s, leaving MarginalPriceOutPerIn nil: %v", poolAddress.Hex(), err)
	} else if delta := new(big.Int).Sub(probeOut, amountOut); delta.Sign() <= 0 {
		log.Printf("V4 QuoteSwap: marginal probe deltaOut=%s <= 0 for pool %s, leaving MarginalPriceOutPerIn nil", delta.String(), poolAddress.Hex())
	} else {
		marginal = new(big.Float).Quo(new(big.Float).SetInt(delta), new(big.Float).SetInt(epsilon))
	}

	return &SwapQuote{
		AmountIn:              amountIn,
		AmountOut:             amountOut,
		TokenIn:               tokenIn,
		TokenOut:              tokenOut,
		MarginalPriceOutPerIn: marginal,
	}, nil
}

// quoteExactInput calls quoteExactInputSingle on the V4 Quoter for an
// exact-input amount and returns amountOut.
func (c *V4Client) quoteExactInput(ctx context.Context, poolKey V4PoolKey, zeroForOne bool, amountIn *big.Int) (*big.Int, error) {
	quoterABI, err := abi.JSON(strings.NewReader(v4QuoterABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V4 Quoter ABI: %w", err)
	}

	quoteParams := struct {
		PoolKey     V4PoolKey
		ZeroForOne  bool
		ExactAmount *big.Int
		HookData    []byte
	}{
		PoolKey:     poolKey,
		ZeroForOne:  zeroForOne,
		ExactAmount: amountIn,
		HookData:    []byte{},
	}

	var out struct {
		AmountOut   *big.Int
		GasEstimate *big.Int
	}
	err = c.callContract(ctx, c.quoter, quoterABI, "quoteExactInputSingle", &out, quoteParams)
	if err != nil {
		return nil, fmt.Errorf("failed to quote swap via Quoter: %w", err)
	}
	return out.AmountOut, nil
}

func (c *V4Client) ExecuteSwap(ctx context.Context, poolAddress common.Address, tokenIn common.Address, amountIn *big.Int, minAmountOut *big.Int) (*types.Transaction, error) {
	poolKey, ok := c.poolKeys[poolAddress]
	if !ok {
		return nil, fmt.Errorf("V4 ExecuteSwap: no pool key for %s", poolAddress.Hex())
	}

	_, zeroForOne, err := c.poolTokenOutAndDirection(poolKey, tokenIn)
	if err != nil {
		return nil, fmt.Errorf("V4 ExecuteSwap: %w", err)
	}

	sqrtPriceLimitX96 := big.NewInt(MinSqrtRatioPlusOne)
	if !zeroForOne {
		sqrtPriceLimitX96 = maxSqrtRatioMinusOne()
	}

	amountOutMin := big.NewInt(0)
	if minAmountOut != nil {
		amountOutMin = minAmountOut
	}

	routerABI, err := abi.JSON(strings.NewReader(v4SwapRouterABI))
	if err != nil {
		return nil, fmt.Errorf("failed to parse V4SwapRouter ABI: %w", err)
	}

	// The deployed draft-era Sepolia PoolManager treats a NEGATIVE
	// amountSpecified as exact-INPUT and a POSITIVE one as exact-OUTPUT
	// (fork-measured on the real bytecode; see
	// contracts/scripts/e2e-fork-v4-swap.ts and issue #16). amountIn comes
	// from quoteExactInputSingle, i.e. it is an exact-input quantity, so it
	// is packed negated to execute an exact-input swap.
	amountSpecified := new(big.Int).Neg(amountIn)

	inputData, err := routerABI.Pack("executeSwap",
		poolKey,
		zeroForOne,
		amountSpecified,
		sqrtPriceLimitX96,
		amountOutMin,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to pack executeSwap: %w", err)
	}

	msg := ethereum.CallMsg{
		From: c.tx.fromAddr,
		To:   &c.swapRouter,
		Data: inputData,
	}

	gasLimit, err := c.rpc.EstimateGas(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf("failed to estimate gas for V4 swap: %w", err)
	}

	return c.tx.sendTransaction(ctx, c.rpc, c.swapRouter, inputData, gasLimit)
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

const v4SwapRouterABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"currency0","type":"address"},{"internalType":"address","name":"currency1","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"int24","name":"tickSpacing","type":"int24"},{"internalType":"address","name":"hooks","type":"address"}],"internalType":"struct IV4PoolManager.PoolKey","name":"key","type":"tuple"},{"internalType":"bool","name":"zeroForOne","type":"bool"},{"internalType":"int256","name":"amountSpecified","type":"int256"},{"internalType":"uint160","name":"sqrtPriceLimitX96","type":"uint160"},{"internalType":"uint256","name":"amountOutMinimum","type":"uint256"}],"name":"executeSwap","outputs":[{"internalType":"int256","name":"delta","type":"int256"}],"stateMutability":"nonpayable","type":"function"}
]`

const v4PoolManagerFullABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"currency0","type":"address"},{"internalType":"address","name":"currency1","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"int24","name":"tickSpacing","type":"int24"},{"internalType":"address","name":"hooks","type":"address"}],"internalType":"struct PoolKey","name":"key","type":"tuple"},{"components":[{"internalType":"bool","name":"zeroForOne","type":"bool"},{"internalType":"int256","name":"amountSpecified","type":"int256"},{"internalType":"uint160","name":"sqrtPriceLimitX96","type":"uint160"}],"internalType":"struct IPoolManager.SwapParams","name":"params","type":"tuple"},{"internalType":"bytes","name":"hookData","type":"bytes"}],"name":"swap","outputs":[{"internalType":"int256","name":"delta","type":"int256"}],"stateMutability":"payable","type":"function"}
]`

// v4QuoterABI matches the V4Quoter deployed on Sepolia (etherscan-verified):
// quoteExactInputSingle takes a single QuoteExactSingleParams tuple
// (selector 0xaa9d21cb; the older flat-params selector 0x6501a3ce reverts) and
// returns (amountOut, gasEstimate).
const v4QuoterABI = `[
	{"inputs":[{"components":[{"components":[{"internalType":"address","name":"currency0","type":"address"},{"internalType":"address","name":"currency1","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"int24","name":"tickSpacing","type":"int24"},{"internalType":"address","name":"hooks","type":"address"}],"internalType":"struct V4PoolManager.PoolKey","name":"poolKey","type":"tuple"},{"internalType":"bool","name":"zeroForOne","type":"bool"},{"internalType":"uint128","name":"exactAmount","type":"uint128"},{"internalType":"bytes","name":"hookData","type":"bytes"}],"internalType":"struct V4Quoter.QuoteExactSingleParams","name":"params","type":"tuple"}],"name":"quoteExactInputSingle","outputs":[{"internalType":"uint256","name":"amountOut","type":"uint256"},{"internalType":"uint256","name":"gasEstimate","type":"uint256"}],"stateMutability":"nonpayable","type":"function"}
]`

// V4SwapEventSignature is the Keccak256 hash of the V4 Swap event.
var V4SwapEventSignature = crypto.Keccak256Hash([]byte("Swap(bytes32,address,int256,int256,uint160,uint128,int24,uint24)"))