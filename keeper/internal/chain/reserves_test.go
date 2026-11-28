package chain

// Tests for the ReserveReader capability (issue #38): each client exposes the
// pool's live per-side depth so the keeper can cap a single correction at a
// fraction of it instead of the fixed 1M-quote-token budget.
//
// Per-version source of truth:
//   - V2: the pair's getReserves() — V2 pairs are per-pool contracts.
//   - V3: liquidity-derived virtual depth (slot0.sqrtPriceX96 + liquidity())
//     — the repo seeds V3 pools with a ±20% concentrated position, so
//     balanceOf(pool) holds only the in-range inventory and understates swap
//     depth ~11.6× (issue #48). Out of range (liquidity() = 0) the fallback
//     is balanceOf(pool) — V3 pools custody their own funds, so that IS the
//     position's one-sided inventory (issue #63). See v3.go GetReserves.
//   - V4: liquidity-derived full-range amounts — all pools share one
//     PoolManager, so balanceOf(PoolManager) per currency conflates every pool
//     using that currency (in this deployment BTC, ETH and USDT are each used
//     by two V4 pools). See v4.go GetReserves.

import (
	"context"
	"fmt"
	"math/big"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
)

// erc20BalanceOfABI (v3.go) is the minimal ERC20 slice the reserves fake
// dispatches on. The V3 in-range test uses it to assert balanceOf is never
// consulted (depth is liquidity-derived, issue #48); the out-of-range test
// uses it to assert the balanceOf fallback (issue #63).

// reservesRPC answers eth_call by selector: getReserves (V2 pair), token0/
// token1 (V2 pair or V3 pool), slot0/liquidity (V3 pool) and balanceOf (ERC20,
// dispatched on the call's target address so each token reports a distinct
// balance).
type reservesRPC struct {
	t        *testing.T
	token0   common.Address
	token1   common.Address
	reserve0 *big.Int
	reserve1 *big.Int

	// balances maps token address → balance returned for balanceOf.
	balances map[common.Address]*big.Int
	// balanceOfCalls records the accounts asked about, per token.
	balanceOfCalls map[common.Address][]common.Address

	// V3 concentrated-liquidity state (issue #48): when set, the fake answers
	// the pool's slot0/liquidity, so a test can fake a concentrated position
	// whose ERC20 balances understate its swap depth.
	sqrtPriceX96 *big.Int
	tick         *big.Int
	liquidity    *big.Int
}

func (r *reservesRPC) Call(_ context.Context, call map[string]any, _ string) (hexutil.Bytes, error) {
	r.t.Helper()

	dataHex, ok := call["data"].(string)
	if !ok {
		dataHex, ok = call["input"].(string)
	}
	if !ok {
		return nil, fmt.Errorf("eth_call missing data field")
	}

	data, err := hexutil.Decode(dataHex)
	if err != nil {
		return nil, fmt.Errorf("decode eth_call data: %w", err)
	}
	if len(data) < 4 {
		return nil, fmt.Errorf("eth_call data too short")
	}

	selector := hexutil.Encode(data[:4])
	switch selector {
	case hexutil.Encode(methodID(r.t, v2PairABI, "token0")), hexutil.Encode(methodID(r.t, v3PoolABI, "token0")):
		return packMethodOutputs(r.t, v2PairABI, "token0", r.token0), nil
	case hexutil.Encode(methodID(r.t, v2PairABI, "token1")), hexutil.Encode(methodID(r.t, v3PoolABI, "token1")):
		return packMethodOutputs(r.t, v2PairABI, "token1", r.token1), nil
	case hexutil.Encode(methodID(r.t, v2PairABI, "getReserves")):
		return packMethodOutputs(r.t, v2PairABI, "getReserves", r.reserve0, r.reserve1, uint32(0)), nil
	case hexutil.Encode(methodID(r.t, v3PoolABI, "slot0")):
		if r.sqrtPriceX96 == nil {
			return nil, fmt.Errorf("slot0 eth_call but fake has no sqrtPriceX96 configured")
		}
		tick := r.tick
		if tick == nil {
			tick = big.NewInt(0)
		}
		return packMethodOutputs(r.t, v3PoolABI, "slot0", r.sqrtPriceX96, tick, uint16(0), uint16(0), uint16(0), uint8(0), true), nil
	case hexutil.Encode(methodID(r.t, v3PoolABI, "liquidity")):
		if r.liquidity == nil {
			return nil, fmt.Errorf("liquidity eth_call but fake has no liquidity configured")
		}
		return packMethodOutputs(r.t, v3PoolABI, "liquidity", r.liquidity), nil
	default:
		if selector == hexutil.Encode(methodID(r.t, erc20BalanceOfABI, "balanceOf")) {
			to := common.HexToAddress(call["to"].(string))
			parsed := mustParseABI(r.t, erc20BalanceOfABI)
			unpacked, err := parsed.Methods["balanceOf"].Inputs.Unpack(data[4:])
			if err != nil {
				return nil, fmt.Errorf("unpack balanceOf arg: %w", err)
			}
			account, ok := unpacked[0].(common.Address)
			if !ok {
				return nil, fmt.Errorf("balanceOf arg type = %T, want address", unpacked[0])
			}
			if r.balanceOfCalls == nil {
				r.balanceOfCalls = make(map[common.Address][]common.Address)
			}
			r.balanceOfCalls[to] = append(r.balanceOfCalls[to], account)
			return packMethodOutputs(r.t, erc20BalanceOfABI, "balanceOf", r.balances[to]), nil
		}
		return nil, fmt.Errorf("unexpected eth_call selector %s", selector)
	}
}

// newReservesEthClient mirrors newRPCBackedEthClient (execute_test.go) for the
// reserves fake.
func newReservesEthClient(t *testing.T, api *reservesRPC) *ethclient.Client {
	t.Helper()

	server := rpc.NewServer()
	if err := server.RegisterName("eth", api); err != nil {
		t.Fatalf("register rpc service: %v", err)
	}

	httpServer := httptest.NewServer(server)
	t.Cleanup(httpServer.Close)

	client, err := ethclient.Dial(httpServer.URL)
	if err != nil {
		t.Fatalf("dial test rpc: %v", err)
	}
	t.Cleanup(client.Close)

	return client
}

// TestV2GetReservesReadsPairReserves pins the V2 source of truth: the pair's
// getReserves(), with Reserve0 aligned to token0. The reserves are the values
// the keeper's depth cap multiplies by its fraction.
func TestV2GetReservesReadsPairReserves(t *testing.T) {
	pair := common.HexToAddress("0x00000000000000000000000000000000000000a1")
	token0 := common.HexToAddress("0x00000000000000000000000000000000000000b2")
	token1 := common.HexToAddress("0x00000000000000000000000000000000000000c3")
	reserve0 := tokenAmount(11) // 11 whole tokens on the token0 side
	reserve1 := tokenAmount(22)

	rpcAPI := &reservesRPC{t: t, token0: token0, token1: token1, reserve0: reserve0, reserve1: reserve1}
	client := NewV2Client(newReservesEthClient(t, rpcAPI), common.Address{}, common.Address{})

	reserves, err := client.GetReserves(context.Background(), pair)
	if err != nil {
		t.Fatalf("GetReserves() error = %v", err)
	}
	if reserves.Reserve0.Cmp(reserve0) != 0 {
		t.Errorf("Reserve0 = %s, want pair getReserves() _reserve0 %s", reserves.Reserve0, reserve0)
	}
	if reserves.Reserve1.Cmp(reserve1) != 0 {
		t.Errorf("Reserve1 = %s, want pair getReserves() _reserve1 %s", reserves.Reserve1, reserve1)
	}
}

// TestV3GetReservesDerivesLiquidityDepth pins the V3 arm of issue #48: this
// repo seeds V3 pools with a ±20% concentrated position (deploy-pools.ts,
// tickRange = ln(1.2)/ln(1.0001)), so the pool's ERC20 balance holds only the
// in-range inventory — ~8.7% of the virtual depth on the token0 side at the
// incident price — and balanceOf understates the swap depth ~11.6×. The
// keeper caps each correction at a fraction of GetReserves
// (keeper.poolDepthLimit), so a balance-sourced reserve makes that cap ~12×
// too small and SearchOptimalAmount can never land the pool inside ±1%.
//
// GetReserves must instead derive each side's depth from the pool's live
// liquidity() and slot0.sqrtPriceX96 — the virtual reserves L/√P and L·√P
// that set a concentrated pool's in-range price impact — with the same
// integer math V4's GetReserves applies (fullRangeReserves, v4.go).
//
// Every input below is captured from the incident pool on Sepolia
// (2026-10-30 10:37, pool 0xe2F57390C759065159DA0fe8391C0c88964C8085), so
// this test doubles as incident documentation.
func TestV3GetReservesDerivesLiquidityDepth(t *testing.T) {
	pool := common.HexToAddress("0xe2F57390C759065159DA0fe8391C0c88964C8085")
	token0 := common.HexToAddress("0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B")
	token1 := common.HexToAddress("0x921368666E8BeaD92fE8548C1F95004e3f1AF07e")

	// The misleading balances balanceOf(pool) reports for this position.
	balance0, _ := new(big.Int).SetString("59935653240621829", 10)
	balance1, _ := new(big.Int).SetString("4977321479631808949050", 10)

	sqrtPriceX96, _ := new(big.Int).SetString("22555092311281839211222119369379", 10) // tick 113033
	liquidity, _ := new(big.Int).SetString("197359337574699549102", 10)

	rpcAPI := &reservesRPC{
		t:            t,
		token0:       token0,
		token1:       token1,
		balances:     map[common.Address]*big.Int{token0: balance0, token1: balance1},
		sqrtPriceX96: sqrtPriceX96,
		tick:         big.NewInt(113033),
		liquidity:    liquidity,
	}
	client := NewV3Client(newReservesEthClient(t, rpcAPI), common.Address{}, common.Address{}, common.Address{})

	reserves, err := client.GetReserves(context.Background(), pool)
	if err != nil {
		t.Fatalf("GetReserves() error = %v", err)
	}

	// Expected depth is fullRangeReserves(liquidity, sqrtPriceX96) — computed
	// offline with the exact integer operations v4.go applies (truncating
	// division, full-range bounds), so the literals match the production
	// formula bit-for-bit:
	//
	//	reserve0 = L·2^96·(Smax−s)/(s·Smax) = 693254430320139577  ≈ 11.57× balance0
	//	reserve1 = L·(s−Smin)/2^96          = 56185299977004221212976  ≈ 11.29× balance1
	//
	// (the naive L·2^96/s would give 693254430320139588 — the Smax bound
	// fullRangeReserves applies shaves 11 wei off, which exact matching sees).
	want0, _ := new(big.Int).SetString("693254430320139577", 10)
	want1, _ := new(big.Int).SetString("56185299977004221212976", 10)
	if reserves.Reserve0.Cmp(want0) != 0 {
		t.Errorf("Reserve0 = %s, want liquidity-derived depth %s (11.57x balanceOf(pool) %s)", reserves.Reserve0, want0, balance0)
	}
	if reserves.Reserve1.Cmp(want1) != 0 {
		t.Errorf("Reserve1 = %s, want liquidity-derived depth %s (11.29x balanceOf(pool) %s)", reserves.Reserve1, want1, balance1)
	}

	// balanceOf must not be consulted at all: on a concentrated position the
	// balances are exactly the misleading figures asserted against above.
	for _, token := range []common.Address{token0, token1} {
		if calls := rpcAPI.balanceOfCalls[token]; len(calls) > 0 {
			t.Errorf("balanceOf consulted on token %s for %v; V3 depth must be liquidity-derived, not balance-sourced", token.Hex(), calls)
		}
	}
}

// TestV3GetReservesFallsBackToBalancesWhenOutOfRange pins the V3 arm of issue
// #63: a ±20%-seeded pool whose price drifted below every position's range
// reports liquidity() = 0, and GetReserves used to error on that —
// poolDepthLimit then skipped every correction, so the btc_usdt pool sat at
// −100% deviation with no way to self-heal. Out of range, a V3 pool custody
// its own funds and holds the position's full one-sided inventory, so
// balanceOf(pool) is the real deliverable depth and must become the fallback.
// It only sets the search ceiling: the quoter landing check and the ±1%
// target check still bound the actual swap size.
//
// Every input below is captured from the stuck pool on Sepolia (2026-11-28,
// pool 0xe2F57390C759065159DA0fe8391C0c88964C8085, btc_usdt) — sqrtPriceX96
// pinned at the protocol floor (TickMath.MIN_SQRT_RATIO + 1), tick at the
// bottom-most tick — so this test doubles as incident documentation.
func TestV3GetReservesFallsBackToBalancesWhenOutOfRange(t *testing.T) {
	pool := common.HexToAddress("0xe2F57390C759065159DA0fe8391C0c88964C8085")
	token0 := common.HexToAddress("0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B")
	token1 := common.HexToAddress("0x921368666E8BeaD92fE8548C1F95004e3f1AF07e")

	// Pool-side balances captured live: the position's one-sided base
	// inventory plus idle quote sitting in the pool.
	balance0, _ := new(big.Int).SetString("129467729068880495", 10)
	balance1, _ := new(big.Int).SetString("162332590080000000016", 10)

	rpcAPI := &reservesRPC{
		t:            t,
		token0:       token0,
		token1:       token1,
		balances:     map[common.Address]*big.Int{token0: balance0, token1: balance1},
		sqrtPriceX96: big.NewInt(4295128740), // TickMath.MIN_SQRT_RATIO + 1
		tick:         big.NewInt(-887272),
		liquidity:    big.NewInt(0),
	}
	client := NewV3Client(newReservesEthClient(t, rpcAPI), common.Address{}, common.Address{}, common.Address{})

	reserves, err := client.GetReserves(context.Background(), pool)
	if err != nil {
		t.Fatalf("GetReserves() error = %v, want balanceOf fallback on zero-liquidity pool", err)
	}
	if reserves.Reserve0.Cmp(balance0) != 0 {
		t.Errorf("Reserve0 = %s, want balanceOf(pool) %s", reserves.Reserve0, balance0)
	}
	if reserves.Reserve1.Cmp(balance1) != 0 {
		t.Errorf("Reserve1 = %s, want balanceOf(pool) %s", reserves.Reserve1, balance1)
	}

	// The fallback must have asked both tokens about the pool's account.
	for _, token := range []common.Address{token0, token1} {
		asked := false
		for _, account := range rpcAPI.balanceOfCalls[token] {
			if account == pool {
				asked = true
			}
		}
		if !asked {
			t.Errorf("balanceOf on token %s never asked about pool %s; out-of-range depth must fall back to pool balances", token.Hex(), pool.Hex())
		}
	}
}

// slotWordRPC answers extsload(slot) calls from a fixed slot→word map. Any
// other selector — ERC20 balanceOf in particular — errors: V4 reserves must
// stay liquidity-derived, never PoolManager token balances (the issue-#38
// design decision this file locks).
type slotWordRPC struct {
	t           *testing.T
	poolManager common.Address
	words       map[common.Hash]common.Hash
	callTargets []common.Address
}

func (r *slotWordRPC) Call(_ context.Context, call map[string]any, _ string) (hexutil.Bytes, error) {
	r.t.Helper()

	dataHex, ok := call["data"].(string)
	if !ok {
		dataHex, ok = call["input"].(string)
	}
	if !ok {
		return nil, fmt.Errorf("eth_call missing data field")
	}

	data, err := hexutil.Decode(dataHex)
	if err != nil {
		return nil, fmt.Errorf("decode eth_call data: %w", err)
	}
	if len(data) < 4 {
		return nil, fmt.Errorf("eth_call data too short")
	}
	if to, ok := call["to"].(string); ok {
		r.callTargets = append(r.callTargets, common.HexToAddress(to))
	}

	parsed, err := abi.JSON(strings.NewReader(extsloadABIJSON))
	if err != nil {
		return nil, fmt.Errorf("parse extsload ABI: %w", err)
	}
	if string(data[:4]) != string(parsed.Methods["extsload"].ID) {
		return nil, fmt.Errorf("unexpected eth_call selector %s: V4 reserves must read PoolManager storage, not token balances", hexutil.Encode(data[:4]))
	}

	unpacked, err := parsed.Methods["extsload"].Inputs.Unpack(data[4:])
	if err != nil {
		return nil, fmt.Errorf("unpack extsload slot arg: %w", err)
	}
	slot, ok := unpacked[0].([32]byte)
	if !ok {
		return nil, fmt.Errorf("extsload arg type = %T, want [32]byte", unpacked[0])
	}

	word, ok := r.words[common.Hash(slot)]
	if !ok {
		return nil, fmt.Errorf("unexpected extsload slot %s: V4 reserves read exactly slot0 and the liquidity word", common.Hash(slot).Hex())
	}
	return word[:], nil
}

// TestV4GetReservesDerivesFullRangeDepth pins the V4 arm of the design
// decision (issue #38): all V4 pools share one PoolManager and every currency
// in this deployment backs two pools, so per-currency balanceOf can never
// attribute depth to one pool. GetReserves must instead derive each side's
// in-range amount from the pool's live liquidity word and slot0 price,
// assuming the single full-range position the seeder writes (ticks ±887220).
//
// The pool is the seeded btc_usdt shape: 0.01 BTC (currency0) / 2000 USDT
// (currency1). Expected amounts are the seed figures themselves — derived
// independently of the implementation via the constant-product identity
// (L ≈ √(x·y), s = √(y/x)·2^96), not via the formula under test.
func TestV4GetReservesDerivesFullRangeDepth(t *testing.T) {
	poolManager := common.HexToAddress("0x00000000000000000000000000000000000000e8")
	poolAddr := common.HexToAddress("0x00000000000000000000000000000000000000f0")
	poolKey := V4PoolKey{
		Currency0:   common.HexToAddress("0x00000000000000000000000000000000000000b1"), // BTC-like, sorts low
		Currency1:   common.HexToAddress("0x00000000000000000000000000000000000000c2"), // USDT-like
		Fee:         big.NewInt(3000),
		TickSpacing: big.NewInt(60),
		Hooks:       common.Address{},
	}

	// Seed figures: x = 0.01e18 currency0, y = 2000e18 currency1.
	seed0 := big.NewInt(1e16)
	seed1 := tokenAmount(2000)

	// Independent inputs: s = √(y/x)·2^96 (integer), L = ⌊√(x·y)⌋.
	sq := new(big.Int).Lsh(seed1, 192)
	sq.Div(sq, seed0)
	sqrtPriceX96 := new(big.Int).Sqrt(sq)
	liquidity := new(big.Int).Sqrt(new(big.Int).Mul(seed0, seed1))

	// slot0 word: sqrtPriceX96 in the low 160 bits, junk tick above it (the
	// reserve path must mask the price out like GetPoolPrice does).
	slot0Word := new(big.Int).Or(sqrtPriceX96, new(big.Int).Lsh(big.NewInt(42), 160))
	// Liquidity word: junk in the high 128 bits (uint128 masking must hold).
	liquidityWord := new(big.Int).Or(liquidity, new(big.Int).Lsh(big.NewInt(0xdead), 128))

	poolId := computePoolID(poolKey)
	words := map[common.Hash]common.Hash{
		poolStateSlot(poolId, 0):                              common.BigToHash(slot0Word),
		poolStateSlot(poolId, V4PoolStateLiquiditySlotOffset): common.BigToHash(liquidityWord),
	}

	rpcAPI := &slotWordRPC{t: t, poolManager: poolManager, words: words}
	client := NewV4Client(newSlotWordEthClient(t, rpcAPI), poolManager, common.Address{}, common.Address{},
		map[common.Address]V4PoolKey{poolAddr: poolKey})

	reserves, err := client.GetReserves(context.Background(), poolAddr)
	if err != nil {
		t.Fatalf("GetReserves() error = %v", err)
	}

	// Relative tolerance 1e-12: integer truncation and the full-range bound
	// corrections sit below 1e-15, while any side swap or formula error moves
	// a side by √P ≈ 264×.
	relErr := func(got, want *big.Int) float64 {
		diff := new(big.Float).Abs(new(big.Float).Sub(new(big.Float).SetInt(got), new(big.Float).SetInt(want)))
		rel, _ := new(big.Float).Quo(diff, new(big.Float).SetInt(want)).Float64()
		return rel
	}
	if rel := relErr(reserves.Reserve0, seed0); rel > 1e-12 {
		t.Errorf("Reserve0 = %s, want ≈ currency0 seed %s (rel err %g)", reserves.Reserve0, seed0, rel)
	}
	if rel := relErr(reserves.Reserve1, seed1); rel > 1e-12 {
		t.Errorf("Reserve1 = %s, want ≈ currency1 seed %s (rel err %g)", reserves.Reserve1, seed1, rel)
	}

	for _, target := range rpcAPI.callTargets {
		if target != poolManager {
			t.Errorf("eth_call targeted %s; V4 reserves must only read the PoolManager %s", target.Hex(), poolManager.Hex())
		}
	}

	// An unseeded pool (zero liquidity) reports no depth on either side — the
	// keeper's cap then blocks corrections instead of guessing a size.
	words[poolStateSlot(poolId, V4PoolStateLiquiditySlotOffset)] = common.BigToHash(big.NewInt(0))
	reserves, err = client.GetReserves(context.Background(), poolAddr)
	if err != nil {
		t.Fatalf("GetReserves() on unseeded pool error = %v", err)
	}
	if reserves.Reserve0.Sign() != 0 || reserves.Reserve1.Sign() != 0 {
		t.Errorf("unseeded pool reserves = (%s, %s), want (0, 0)", reserves.Reserve0, reserves.Reserve1)
	}
}

// newSlotWordEthClient mirrors newExtsloadEthClient (v4_liquidity_test.go)
// for the slot→word fake.
func newSlotWordEthClient(t *testing.T, api *slotWordRPC) *ethclient.Client {
	t.Helper()

	server := rpc.NewServer()
	if err := server.RegisterName("eth", api); err != nil {
		t.Fatalf("register rpc service: %v", err)
	}

	httpServer := httptest.NewServer(server)
	t.Cleanup(httpServer.Close)

	client, err := ethclient.Dial(httpServer.URL)
	if err != nil {
		t.Fatalf("dial test rpc: %v", err)
	}
	t.Cleanup(client.Close)

	return client
}
