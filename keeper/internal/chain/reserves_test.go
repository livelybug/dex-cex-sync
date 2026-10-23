package chain

// Tests for the ReserveReader capability (issue #38): each client exposes the
// pool's live per-side depth so the keeper can cap a single correction at a
// fraction of it instead of the fixed 1M-quote-token budget.
//
// Per-version source of truth:
//   - V2: the pair's getReserves() — V2 pairs are per-pool contracts.
//   - V3: ERC20 balanceOf(pool) — V3 pools are per-pool contracts that hold
//     their own inventory.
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

// reservesRPC answers eth_call by selector: getReserves (V2 pair), token0/
// token1 (V2 pair or V3 pool), and balanceOf (ERC20, dispatched on the call's
// target address so each token reports a distinct balance).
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

// TestV3GetReservesReadsPoolTokenBalances pins the V3 source of truth: the
// pool contract's ERC20 balances — V3 pools are per-pool contracts holding
// their own inventory — with Reserve0 aligned to token0, and balanceOf asked
// about the pool address (not the keeper or any other account).
func TestV3GetReservesReadsPoolTokenBalances(t *testing.T) {
	pool := common.HexToAddress("0x00000000000000000000000000000000000000a2")
	token0 := common.HexToAddress("0x00000000000000000000000000000000000000b2")
	token1 := common.HexToAddress("0x00000000000000000000000000000000000000c3")
	balance0 := tokenAmount(11)
	balance1 := tokenAmount(22)

	rpcAPI := &reservesRPC{
		t:      t,
		token0: token0, token1: token1,
		balances: map[common.Address]*big.Int{token0: balance0, token1: balance1},
	}
	client := NewV3Client(newReservesEthClient(t, rpcAPI), common.Address{}, common.Address{}, common.Address{})

	reserves, err := client.GetReserves(context.Background(), pool)
	if err != nil {
		t.Fatalf("GetReserves() error = %v", err)
	}
	if reserves.Reserve0.Cmp(balance0) != 0 {
		t.Errorf("Reserve0 = %s, want token0 balanceOf(pool) %s", reserves.Reserve0, balance0)
	}
	if reserves.Reserve1.Cmp(balance1) != 0 {
		t.Errorf("Reserve1 = %s, want token1 balanceOf(pool) %s", reserves.Reserve1, balance1)
	}
	for _, token := range []common.Address{token0, token1} {
		calls := rpcAPI.balanceOfCalls[token]
		if len(calls) != 1 || calls[0] != pool {
			t.Errorf("balanceOf calls on token %s = %v, want exactly one asking about the pool %s", token.Hex(), calls, pool.Hex())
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
