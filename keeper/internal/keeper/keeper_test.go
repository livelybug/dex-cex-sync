package keeper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/gorilla/websocket"

	"dex-cex-sync/keeper/internal/binance"
	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/config"
	"dex-cex-sync/keeper/internal/db"
	"dex-cex-sync/keeper/internal/events"
	"dex-cex-sync/keeper/internal/executor"
	"dex-cex-sync/keeper/internal/monitor"
)

type keeperBalanceRPC struct {
	balance *big.Int
}

func (r *keeperBalanceRPC) GetBalance(_ context.Context, _ common.Address, _ string) (*hexutil.Big, error) {
	balance := hexutil.Big(*new(big.Int).Set(r.balance))
	return &balance, nil
}

func (r *keeperBalanceRPC) GetCode(_ context.Context, _ common.Address, _ string) (hexutil.Bytes, error) {
	return hexutil.Bytes{0x60, 0x80}, nil
}

type errorTrader struct {
	err error
}

func (t *errorTrader) ExecuteSwap(context.Context, common.Address, common.Address, *big.Int, *big.Int) (*types.Transaction, error) {
	return nil, t.err
}

func TestRunReturnsSubmitLoopAsyncError(t *testing.T) {
	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	submitLoop := executor.NewSubmitLoop(store, nil)
	if err := submitLoop.Submit(&executor.CorrectionTask{
		PoolAddress: common.HexToAddress("0x00000000000000000000000000000000000000aa"),
		PoolVersion: "v3",
		Trader:      &errorTrader{err: fmt.Errorf("signing required")},
	}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	rpcClient := newBalanceRPCClient(t, big.NewInt(1e18))
	wsClient := monitor.NewWSClient("ws://unused")

	k := &Keeper{
		cfg:        testConfig(),
		store:      store,
		rpc:        rpcClient,
		ws:         wsClient,
		cache:      seededCache(t),
		stream:     binance.NewStream("ws://127.0.0.1:1", binance.NewPriceCache()),
		submitLoop: submitLoop,
		privateKey: privateKey,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	err = k.Run(ctx)
	if err == nil {
		t.Fatal("Run() error = nil, want submit-loop failure")
	}
	if strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("Run() error = %v, want submit-loop failure before context timeout", err)
	}
	if !strings.Contains(err.Error(), "submit loop") {
		t.Fatalf("Run() error = %v, want submit-loop context", err)
	}
}

// TestComputeReserveLimitCapsAtFractionOfDepth pins the issue-#38 guardrail:
// a correction's input cap is SearchConfig.ReserveLimitFraction of the input
// side's live reserve — not the old fixed 1M-quote-token budget that bore no
// relation to the toy pools' ~0.01 BTC / ~0.1 ETH depth.
func TestComputeReserveLimitCapsAtFractionOfDepth(t *testing.T) {
	tests := []struct {
		name      string
		reserveIn *big.Int
		fraction  float64
		want      *big.Int
	}{
		{"10% of the seeded ETH side (0.1 ETH)", big.NewInt(1e17), 0.1, big.NewInt(1e16)},
		// float64(0.1) = 3602879701896397/2^55 is slightly above 1/10, so the
		// floored product picks up +11102 wei (~5.6e-14 relative — immaterial
		// for a guardrail, pinned here so the exact math stays deterministic).
		{"10% of the seeded USDT side (2000 USDT)", new(big.Int).Mul(big.NewInt(2000), big.NewInt(1e18)), 0.1, mustBig("200000000000000011102")},
		{"10% of the incident-time ETH side (~0.00029 ETH)", big.NewInt(292462000000000), 0.1, big.NewInt(29246200000000)},
		{"nil reserve yields no cap", nil, 0.1, big.NewInt(0)},
		{"zero reserve yields no cap", big.NewInt(0), 0.1, big.NewInt(0)},
		{"non-positive fraction yields no cap", big.NewInt(1e17), 0, big.NewInt(0)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := computeReserveLimit(tt.reserveIn, tt.fraction)
			if got.Cmp(tt.want) != 0 {
				t.Fatalf("computeReserveLimit() = %s, want %s", got.String(), tt.want.String())
			}
		})
	}

	// The guardrail's point: against every depth reading of the #37 incident
	// — the seeded 0.1 ETH and the ~0.00029 ETH the ping-pong left — the cap
	// stays far below the executed 0.326912 ETH sell.
	incidentSell, _ := new(big.Int).SetString("326912000000000000", 10)
	for _, depth := range []*big.Int{big.NewInt(1e17), big.NewInt(292462000000000)} {
		if cap := computeReserveLimit(depth, 0.1); cap.Cmp(incidentSell) >= 0 {
			t.Errorf("cap %s wei from depth %s wei must stay below the #37 incident sell %s wei", cap, depth, incidentSell)
		}
	}
}

func mustBig(dec string) *big.Int {
	v, ok := new(big.Int).SetString(dec, 10)
	if !ok {
		panic("mustBig: invalid decimal " + dec)
	}
	return v
}

func testConfig() *config.Config {
	return &config.Config{
		UniswapV2: config.V2Config{
			Factory: "0x00000000000000000000000000000000000000a1",
			Router:  "0x00000000000000000000000000000000000000a2",
		},
		UniswapV3: config.V3Config{
			Factory:    "0x00000000000000000000000000000000000000a3",
			QuoterV2:   "0x00000000000000000000000000000000000000a4",
			SwapRouter: "0x00000000000000000000000000000000000000a5",
		},
		UniswapV4: config.V4Config{
			PoolManager: "0x00000000000000000000000000000000000000a6",
			Quoter:      "0x00000000000000000000000000000000000000a7",
			SwapRouter:  "0x00000000000000000000000000000000000000a8",
		},
	}
}

func newBalanceRPCClient(t *testing.T, balance *big.Int) *ethclient.Client {
	t.Helper()

	server := rpc.NewServer()
	if err := server.RegisterName("eth", &keeperBalanceRPC{balance: balance}); err != nil {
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

type stubCodeCaller struct {
	codes map[common.Address][]byte
}

func (s stubCodeCaller) CodeAt(_ context.Context, addr common.Address, _ *big.Int) ([]byte, error) {
	return s.codes[addr], nil
}

func TestCheckContractsHaveCode(t *testing.T) {
	cfg := testConfig()
	codes := make(map[common.Address][]byte)
	for _, addr := range []string{
		cfg.UniswapV2.Factory, cfg.UniswapV2.Router,
		cfg.UniswapV3.Factory, cfg.UniswapV3.QuoterV2, cfg.UniswapV3.SwapRouter,
		cfg.UniswapV4.PoolManager, cfg.UniswapV4.Quoter, cfg.UniswapV4.SwapRouter,
	} {
		codes[common.HexToAddress(addr)] = []byte{0x60, 0x80} // some bytecode
	}

	if err := checkContractsHaveCode(context.Background(), stubCodeCaller{codes: codes}, cfg); err != nil {
		t.Fatalf("expected nil error when all contracts have code, got: %v", err)
	}

	// A code-less contract (issue #15 defect 1) must fail fast with a message
	// naming the contract and its address.
	dead := common.HexToAddress(cfg.UniswapV4.Quoter)
	delete(codes, dead)
	err := checkContractsHaveCode(context.Background(), stubCodeCaller{codes: codes}, cfg)
	if err == nil {
		t.Fatal("expected error for code-less quoter")
	}
	if !strings.Contains(err.Error(), "v4Quoter") || !strings.Contains(err.Error(), dead.Hex()) {
		t.Errorf("error should name contract and address, got: %v", err)
	}
}

// fakeLiquidityClient is a chain.ChainClient that also implements the
// chain.LiquidityReader capability, for exercising checkV4PoolsLiquidity.
type fakeLiquidityClient struct {
	version        chain.PoolVersion
	liquidity      *big.Int
	err            error
	gotAddr        common.Address
	liquidityCalls int
}

func (c *fakeLiquidityClient) GetPoolPrice(context.Context, common.Address) (*chain.PoolPrice, error) {
	return nil, fmt.Errorf("not implemented")
}

func (c *fakeLiquidityClient) QuoteSwap(context.Context, common.Address, common.Address, *big.Int) (*chain.SwapQuote, error) {
	return nil, fmt.Errorf("not implemented")
}

func (c *fakeLiquidityClient) ExecuteSwap(context.Context, common.Address, common.Address, *big.Int, *big.Int) (*types.Transaction, error) {
	return nil, fmt.Errorf("not implemented")
}

func (c *fakeLiquidityClient) PoolVersion() chain.PoolVersion {
	return c.version
}

func (c *fakeLiquidityClient) GetLiquidity(_ context.Context, poolIDAddress common.Address) (*big.Int, error) {
	c.liquidityCalls++
	c.gotAddr = poolIDAddress
	return c.liquidity, c.err
}

// fakeVersionClient is a chain.ChainClient without the LiquidityReader
// capability (like the V2/V3 clients), proving the guard skips non-V4 pools.
type fakeVersionClient struct {
	version chain.PoolVersion
}

func (c *fakeVersionClient) GetPoolPrice(context.Context, common.Address) (*chain.PoolPrice, error) {
	return nil, fmt.Errorf("not implemented")
}

func (c *fakeVersionClient) QuoteSwap(context.Context, common.Address, common.Address, *big.Int) (*chain.SwapQuote, error) {
	return nil, fmt.Errorf("not implemented")
}

func (c *fakeVersionClient) ExecuteSwap(context.Context, common.Address, common.Address, *big.Int, *big.Int) (*types.Transaction, error) {
	return nil, fmt.Errorf("not implemented")
}

func (c *fakeVersionClient) PoolVersion() chain.PoolVersion {
	return c.version
}

func TestCheckStartupV4LiquidityZeroFatal(t *testing.T) {
	poolAddr := "0x00000000000000000000000000000000000000d4"
	client := &fakeLiquidityClient{version: chain.VersionV4, liquidity: big.NewInt(0)}
	pools := []PoolEntry{
		{Address: poolAddr, Version: chain.VersionV4, Pair: "btc_usdt", Client: client},
	}

	err := checkV4PoolsLiquidity(context.Background(), pools)
	if err == nil {
		t.Fatal("checkV4PoolsLiquidity() error = nil, want zero-liquidity fatal error")
	}
	if !strings.Contains(err.Error(), "zero liquidity") {
		t.Errorf("error should mention zero liquidity, got: %v", err)
	}
	if !strings.Contains(err.Error(), poolAddr) || !strings.Contains(err.Error(), "btc_usdt") {
		t.Errorf("error should name pool address and pair, got: %v", err)
	}
	if !strings.Contains(err.Error(), "issue #16") {
		t.Errorf("error should reference issue #16, got: %v", err)
	}
	if client.gotAddr != common.HexToAddress(poolAddr) {
		t.Errorf("GetLiquidity called with %s, want %s", client.gotAddr.Hex(), poolAddr)
	}
}

func TestCheckStartupV4LiquidityHealthy(t *testing.T) {
	pools := []PoolEntry{
		// V2 entry is ignored even though its client lacks LiquidityReader.
		{Address: "0x00000000000000000000000000000000000000d2", Version: chain.VersionV2, Pair: "btc_usdt", Client: &fakeVersionClient{version: chain.VersionV2}},
		{Address: "0x00000000000000000000000000000000000000d4", Version: chain.VersionV4, Pair: "eth_usdt", Client: &fakeLiquidityClient{version: chain.VersionV4, liquidity: big.NewInt(12345)}},
	}

	if err := checkV4PoolsLiquidity(context.Background(), pools); err != nil {
		t.Fatalf("checkV4PoolsLiquidity() error = %v, want nil", err)
	}
}

func TestCheckStartupV4LiquidityReadError(t *testing.T) {
	readErr := errors.New("extsload call reverted")
	pools := []PoolEntry{
		{Address: "0x00000000000000000000000000000000000000d4", Version: chain.VersionV4, Pair: "eth_btc", Client: &fakeLiquidityClient{version: chain.VersionV4, err: readErr}},
	}

	err := checkV4PoolsLiquidity(context.Background(), pools)
	if err == nil {
		t.Fatal("checkV4PoolsLiquidity() error = nil, want read error")
	}
	if !errors.Is(err, readErr) {
		t.Errorf("error should wrap the GetLiquidity error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "eth_btc") {
		t.Errorf("error should name the pool pair, got: %v", err)
	}
}

func TestCheckStartupV4LiquidityClientWithoutReaderFatal(t *testing.T) {
	pools := []PoolEntry{
		{Address: "0x00000000000000000000000000000000000000d4", Version: chain.VersionV4, Pair: "btc_usdt", Client: &fakeVersionClient{version: chain.VersionV4}},
	}

	err := checkV4PoolsLiquidity(context.Background(), pools)
	if err == nil {
		t.Fatal("checkV4PoolsLiquidity() error = nil, want missing LiquidityReader fatal error")
	}
	if !strings.Contains(err.Error(), "chain.LiquidityReader") {
		t.Errorf("error should name the missing capability, got: %v", err)
	}
}

// TestCheckStartupV4LiquidityWiring drives the full checkStartup path (balance
// and contract-code checks included, both served by the balance fake) so the
// zero-liquidity failure must surface through the checkV4PoolsLiquidity call
// inside checkStartup. Deleting that call leaves this test red.
func TestCheckStartupV4LiquidityWiring(t *testing.T) {
	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	poolAddr := "0x00000000000000000000000000000000000000d4"
	client := &fakeLiquidityClient{version: chain.VersionV4, liquidity: big.NewInt(0)}
	k := &Keeper{
		cfg:        testConfig(),
		rpc:        newBalanceRPCClient(t, big.NewInt(1e18)),
		pools:      []PoolEntry{{Address: poolAddr, Version: chain.VersionV4, Pair: "btc_usdt", Client: client}},
		privateKey: privateKey,
	}

	err = k.checkStartup(context.Background())
	if err == nil {
		t.Fatal("checkStartup() error = nil, want zero-liquidity failure surfaced through the startup path")
	}
	if !strings.Contains(err.Error(), "zero liquidity") {
		t.Errorf("error should mention zero liquidity, got: %v", err)
	}
	if !strings.Contains(err.Error(), "v4 liquidity check") {
		t.Errorf("error should be wrapped by checkStartup's v4 liquidity step, got: %v", err)
	}
	if client.gotAddr != common.HexToAddress(poolAddr) {
		t.Errorf("GetLiquidity called with %s, want %s", client.gotAddr.Hex(), poolAddr)
	}
}

// TestProcessBlockRechecksV4LiquidityAfterQuoteFailures covers the runtime
// half of issue #16: liquidity pulled while the keeper runs keeps the WARN
// spam anonymous, so after a streak of failed V4 quotes processBlock must
// re-read liquidity once and name zero liquidity with pool address and pair.
func TestProcessBlockRechecksV4LiquidityAfterQuoteFailures(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	// No V2 pools configured, so the scanner short-circuits without RPC calls.
	scanner, err := events.NewScanner(newBalanceRPCClient(t, big.NewInt(1e18)), store, nil)
	if err != nil {
		t.Fatalf("create scanner: %v", err)
	}

	poolAddr := "0x00000000000000000000000000000000000000d4"
	client := &fakeLiquidityClient{version: chain.VersionV4, liquidity: big.NewInt(0)}
	k := &Keeper{
		cfg:   testConfig(),
		store: store,
		cache: seededCache(t),
		pools: []PoolEntry{{Address: poolAddr, Version: chain.VersionV4, Pair: "btc_usdt", Client: client}},
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	ctx := context.Background()
	runBlocks := func(from, to uint64) {
		t.Helper()
		for block := from; block <= to; block++ {
			if err := k.processBlock(ctx, block, scanner); err != nil {
				t.Fatalf("processBlock(%d) error = %v", block, err)
			}
		}
	}

	runBlocks(1, v4LiquidityRecheckFailures)
	if client.liquidityCalls != 1 {
		t.Fatalf("GetLiquidity called %d times after %d failed quotes, want 1", client.liquidityCalls, v4LiquidityRecheckFailures)
	}
	for _, want := range []string{"zero liquidity", "issue #16", poolAddr, "btc_usdt"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log after the failure streak should contain %q, got:\n%s", want, logs.String())
		}
	}

	// The probe fires once per streak, not on every failing block.
	runBlocks(v4LiquidityRecheckFailures+1, 2*v4LiquidityRecheckFailures)
	if client.liquidityCalls != 2 {
		t.Fatalf("GetLiquidity called %d times after two failure streaks, want 2", client.liquidityCalls)
	}
}

// cpPoolClient is a chain.ChainClient over an in-memory constant-product pool
// that also implements chain.ReserveReader, for driving processBlock end to
// end through the depth cap. base is token0, quote is token1.
type cpPoolClient struct {
	version      chain.PoolVersion
	base, quote  common.Address
	reserveBase  *big.Int
	reserveQuote *big.Int
	priceCalls   int
}

func (c *cpPoolClient) PoolVersion() chain.PoolVersion { return c.version }

func (c *cpPoolClient) GetPoolPrice(_ context.Context, _ common.Address) (*chain.PoolPrice, error) {
	c.priceCalls++
	pq := new(big.Float).Quo(new(big.Float).SetInt(c.reserveQuote), new(big.Float).SetInt(c.reserveBase))
	return &chain.PoolPrice{
		Version:    c.version,
		Token0:     c.base,
		Token1:     c.quote,
		Price0Per1: pq,
		Price1Per0: new(big.Float).Quo(big.NewFloat(1), pq),
	}, nil
}

// cpOut returns out = y·Δ/(x+Δ), the constant-product output for Δ of the
// input side into the output side.
func cpOut(outReserve, inReserve, amountIn *big.Int) *big.Int {
	out := new(big.Int).Mul(outReserve, amountIn)
	return out.Div(out, new(big.Int).Add(inReserve, amountIn))
}

func (c *cpPoolClient) QuoteSwap(_ context.Context, _ common.Address, tokenIn common.Address, amountIn *big.Int) (*chain.SwapQuote, error) {
	var out *big.Int
	var tokenOut common.Address
	var x2, y2 *big.Int // post-swap base/quote reserves
	switch tokenIn {
	case c.base: // sell base: base in, quote out
		out = cpOut(c.reserveQuote, c.reserveBase, amountIn)
		x2 = new(big.Int).Add(c.reserveBase, amountIn)
		y2 = new(big.Int).Sub(c.reserveQuote, out)
		tokenOut = c.quote
	case c.quote: // buy base: quote in, base out
		out = cpOut(c.reserveBase, c.reserveQuote, amountIn)
		x2 = new(big.Int).Sub(c.reserveBase, out)
		y2 = new(big.Int).Add(c.reserveQuote, amountIn)
		tokenOut = c.base
	default:
		return nil, fmt.Errorf("token %s not in pool", tokenIn.Hex())
	}

	// Marginal price out-per-in after the swap: the new out-reserve/in-reserve
	// ratio (constant product makes it exactly the landing price).
	var marginal *big.Float
	if tokenIn == c.base {
		marginal = new(big.Float).Quo(new(big.Float).SetInt(y2), new(big.Float).SetInt(x2))
	} else {
		marginal = new(big.Float).Quo(new(big.Float).SetInt(x2), new(big.Float).SetInt(y2))
	}

	return &chain.SwapQuote{
		AmountIn:              amountIn,
		AmountOut:             out,
		TokenIn:               tokenIn,
		TokenOut:              tokenOut,
		MarginalPriceOutPerIn: marginal,
	}, nil
}

func (c *cpPoolClient) ExecuteSwap(context.Context, common.Address, common.Address, *big.Int, *big.Int) (*types.Transaction, error) {
	return nil, fmt.Errorf("not implemented")
}

func (c *cpPoolClient) GetReserves(_ context.Context, _ common.Address) (*chain.Reserves, error) {
	return &chain.Reserves{Reserve0: new(big.Int).Set(c.reserveBase), Reserve1: new(big.Int).Set(c.reserveQuote)}, nil
}

// TestProcessBlockDepthCapBlocksUnreachableCorrection drives the whole
// processBlock path — price fetch, deviation, direction, reserve read, cap,
// search — against a constant-product pool priced +99% over the reference:
// landing within ±1% needs ≈41% of the input side (√2−1), far past the 10%
// depth cap, so the keeper must log the search failure and submit nothing.
// With the issue-#38 wiring removed the old 1M-token budget would let the
// search find a drain-size sell; this Keeper has no submit loop, so that
// regression fails this test loudly (nil submitLoop) instead of draining.
func TestProcessBlockDepthCapBlocksUnreachableCorrection(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	scanner, err := events.NewScanner(newBalanceRPCClient(t, big.NewInt(1e18)), store, nil)
	if err != nil {
		t.Fatalf("create scanner: %v", err)
	}

	base := common.HexToAddress("0x00000000000000000000000000000000000000b1")
	quote := common.HexToAddress("0x00000000000000000000000000000000000000c2")
	poolAddr := common.HexToAddress("0x00000000000000000000000000000000000000d3")
	client := &cpPoolClient{
		version:      chain.VersionV3,
		base:         base,
		quote:        quote,
		reserveBase:  big.NewInt(1e17),                // 0.1 base tokens — the seeded depth
		reserveQuote: mustBig("20000000000000000000"), // priced at 200 quote per base
	}
	k := &Keeper{
		cfg:   testConfig(),
		store: store,
		cache: seededCache(t),
		pools: []PoolEntry{{Address: poolAddr.Hex(), Version: chain.VersionV3, Pair: "btc_usdt", BaseToken: base, QuoteToken: quote, Client: client}},
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	if err := k.processBlock(context.Background(), 1, scanner); err != nil {
		t.Fatalf("processBlock() error = %v", err)
	}

	for _, want := range []string{
		"reserve limit",               // GetReserves fed the cap
		"WARN: search optimal amount", // the cap kept every candidate out of ±1%
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("processBlock log should contain %q, got:\n%s", want, logs.String())
		}
	}

	rows, err := store.QueryCorrectionLogs(poolAddr.Hex())
	if err != nil {
		t.Fatalf("query correction logs: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("no correction may be submitted when the depth cap blocks the ±1%% window, got %d rows", len(rows))
	}
}

// TestProcessBlockSkipsCorrectionWhileInFlight pins the issue-#48 guard: the
// 2026-10-28 Sepolia incident re-fired an identical correction ~11s after the
// first while its tx was still unmined, and the duplicate reverted on its
// stale amountOutMinimum. Once a pool's correction is submitted and
// unsettled, the next block must skip it before the reserve read and the
// seconds-long search — not queue a duplicate sized against pre-swap state.
func TestProcessBlockSkipsCorrectionWhileInFlight(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	scanner, err := events.NewScanner(newBalanceRPCClient(t, big.NewInt(1e18)), store, nil)
	if err != nil {
		t.Fatalf("create scanner: %v", err)
	}

	base := common.HexToAddress("0x00000000000000000000000000000000000000e1")
	quote := common.HexToAddress("0x00000000000000000000000000000000000000e2")
	poolAddr := common.HexToAddress("0x00000000000000000000000000000000000000e3")
	client := &cpPoolClient{
		version:      chain.VersionV3,
		base:         base,
		quote:        quote,
		reserveBase:  big.NewInt(1e17),
		reserveQuote: mustBig("20000000000000000000"), // priced +99% over the 100.5 reference
	}

	// An unstarted submit loop with a seed task marks the pool in-flight
	// while the task sits queued — exactly the unmined-tx window.
	submitLoop := executor.NewSubmitLoop(store, nil)
	if err := submitLoop.Submit(&executor.CorrectionTask{PoolAddress: poolAddr}); err != nil {
		t.Fatalf("Submit() error = %v", err)
	}

	k := &Keeper{
		cfg:        testConfig(),
		store:      store,
		cache:      seededCache(t),
		submitLoop: submitLoop,
		pools:      []PoolEntry{{Address: poolAddr.Hex(), Version: chain.VersionV3, Pair: "btc_usdt", BaseToken: base, QuoteToken: quote, Client: client}},
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	if err := k.processBlock(context.Background(), 1, scanner); err != nil {
		t.Fatalf("processBlock() error = %v", err)
	}

	logged := logs.String()
	if !strings.Contains(logged, "correction already in flight") {
		t.Errorf("processBlock log should contain %q, got:\n%s", "correction already in flight", logged)
	}
	if strings.Contains(logged, "will correct") {
		t.Errorf("an in-flight pool must be skipped before the will-correct decision, got:\n%s", logged)
	}

	rows, err := store.QueryCorrectionLogs(poolAddr.Hex())
	if err != nil {
		t.Fatalf("query correction logs: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("no correction may be submitted while one is in flight, got %d rows", len(rows))
	}
}

// countingBinanceServer serves a flat 100.5 price for every symbol and counts
// the HTTP hits, so tests can assert the issue-#53 on-demand rule: Binance is
// fetched only on blocks where at least one pool is due.
func countingBinanceServer(t *testing.T, hits *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		fmt.Fprintf(w, `{"symbol":%q,"price":"100.5"}`, r.URL.Query().Get("symbol"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// seededCache returns a fresh PriceCache holding the flat 100.5 reference
// that countingBinanceServer used to serve over REST.
func seededCache(t *testing.T) *binance.PriceCache {
	t.Helper()
	c := binance.NewPriceCache()
	for _, s := range []string{"BTCUSDT", "ETHUSDT", "ETHBTC"} {
		c.Set(s, 100.5)
	}
	return c
}

// newAtReferenceClient returns a cpPoolClient priced exactly at the counting
// server's 100.5 reference, so deviation is 0% and no correction path runs.
func newAtReferenceClient(version chain.PoolVersion, base, quote common.Address) *cpPoolClient {
	return &cpPoolClient{
		version:      version,
		base:         base,
		quote:        quote,
		reserveBase:  mustBig("10000000000000000000"),   // 10 base
		reserveQuote: mustBig("1005000000000000000000"), // 1005 quote → 100.5 per base
	}
}

// TestProcessBlockQuietBlockSkipsAllWork pins the issue-#53 throttle: with a
// 2-block interval, a block where no pool is due must not fetch Binance
// prices, query any pool price, or write a snapshot — and every second block
// performs exactly one round of that work.
func TestProcessBlockQuietBlockSkipsAllWork(t *testing.T) {
	binanceHits := 0
	binanceSrv := countingBinanceServer(t, &binanceHits)

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	scanner, err := events.NewScanner(newBalanceRPCClient(t, big.NewInt(1e18)), store, nil)
	if err != nil {
		t.Fatalf("create scanner: %v", err)
	}

	base := common.HexToAddress("0x00000000000000000000000000000000000000b1")
	quote := common.HexToAddress("0x00000000000000000000000000000000000000c2")
	client := newAtReferenceClient(chain.VersionV3, base, quote)
	cfg := testConfig()
	cfg.BinanceAPIURL = binanceSrv.URL
	cfg.CheckIntervalBlocks = 2
	k := &Keeper{
		cfg:   cfg,
		store: store,
		cache: seededCache(t),
		pools: []PoolEntry{{Address: "0x00000000000000000000000000000000000000d3", Version: chain.VersionV3, Pair: "btc_usdt", BaseToken: base, QuoteToken: quote, Client: client}},
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	// Blocks 1 and 3 are quiet (counter at 1 of 2); blocks 2 and 4 are due.
	for block := uint64(1); block <= 4; block++ {
		if err := k.processBlock(context.Background(), block, scanner); err != nil {
			t.Fatalf("processBlock(%d) error = %v", block, err)
		}
	}

	wantHits, wantPriceCalls, wantSnapshots := 0, 2, 2 // 2 due blocks × (0 REST calls, 1 price query, 1 snapshot)
	if binanceHits != wantHits {
		t.Errorf("binance REST hits = %d, want %d (prices come from the stream cache)", binanceHits, wantHits)
	}
	if client.priceCalls != wantPriceCalls {
		t.Errorf("pool price queries = %d, want %d (only on due blocks)", client.priceCalls, wantPriceCalls)
	}
	rows, err := store.QueryPriceHistory("v3", "btc_usdt", 1)
	if err != nil {
		t.Fatalf("query price history: %v", err)
	}
	if len(rows) != wantSnapshots {
		t.Errorf("snapshot rows = %d, want %d (written only on due blocks)", len(rows), wantSnapshots)
	}
	if len(rows) == wantSnapshots {
		for i, wantBlock := range []uint64{2, 4} {
			if rows[i].BlockNumber != wantBlock {
				t.Errorf("snapshot %d block = %d, want %d", i, rows[i].BlockNumber, wantBlock)
			}
		}
	}
	logged := logs.String()
	if !strings.Contains(logged, "binance stream price") || !strings.Contains(logged, "stream=btcusdt@miniTicker") {
		t.Errorf("processBlock log should show stream-sourced prices, got:\n%s", logged)
	}
	if strings.Contains(logged, "binance price: BTCUSDT=") {
		t.Errorf("processBlock log still shows the old REST price line, got:\n%s", logged)
	}
}

// TestProcessBlockSkipsStaleStreamCache pins the cold/stale cache rule: when
// the Binance stream has not delivered a fresh price for all three symbols,
// the due block is skipped with a WARN — no pool price query, no snapshot,
// no correction, no REST fallback.
func TestProcessBlockSkipsStaleStreamCache(t *testing.T) {
	binanceHits := 0
	binanceSrv := countingBinanceServer(t, &binanceHits)

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	scanner, err := events.NewScanner(newBalanceRPCClient(t, big.NewInt(1e18)), store, nil)
	if err != nil {
		t.Fatalf("create scanner: %v", err)
	}

	base := common.HexToAddress("0x00000000000000000000000000000000000000b1")
	quote := common.HexToAddress("0x00000000000000000000000000000000000000c2")
	client := newAtReferenceClient(chain.VersionV3, base, quote)
	cfg := testConfig()
	cfg.BinanceAPIURL = binanceSrv.URL
	k := &Keeper{
		cfg:   cfg,
		store: store,
		cache: binance.NewPriceCache(), // cold: no stream sample yet
		pools: []PoolEntry{{Address: "0x00000000000000000000000000000000000000d3", Version: chain.VersionV3, Pair: "btc_usdt", BaseToken: base, QuoteToken: quote, Client: client}},
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	if err := k.processBlock(context.Background(), 1, scanner); err != nil {
		t.Fatalf("processBlock() error = %v, want nil (stale tick skipped)", err)
	}

	logged := logs.String()
	t.Logf("processBlock log:\n%s", logged)
	if !strings.Contains(logged, "cold/stale") || !strings.Contains(logged, "skipping tick") {
		t.Errorf("processBlock log should contain cold/stale skip warning, got:\n%s", logged)
	}
	if client.priceCalls != 0 {
		t.Errorf("pool price queries = %d, want 0 (stale tick must skip before pool queries)", client.priceCalls)
	}
	rows, err := store.QueryPriceHistory("", "", 10)
	if err != nil {
		t.Fatalf("query price history: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("snapshot rows = %d, want 0", len(rows))
	}
	if binanceHits != 0 {
		t.Errorf("binance REST hits = %d, want 0 (no REST fallback)", binanceHits)
	}
}

// TestProcessBlockPerPoolIntervalOverride pins the issue-#53 per-pool
// counters: v4_eth_usdt overridden to 1 checks every block while v3_btc_usdt
// on the global 2-block interval checks every second block — independently.
func TestProcessBlockPerPoolIntervalOverride(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	scanner, err := events.NewScanner(newBalanceRPCClient(t, big.NewInt(1e18)), store, nil)
	if err != nil {
		t.Fatalf("create scanner: %v", err)
	}

	btc := common.HexToAddress("0x00000000000000000000000000000000000000b1")
	usdt := common.HexToAddress("0x00000000000000000000000000000000000000c2")
	eth := common.HexToAddress("0x00000000000000000000000000000000000000b3")
	btcClient := newAtReferenceClient(chain.VersionV3, btc, usdt)
	ethClient := newAtReferenceClient(chain.VersionV4, eth, usdt)
	cfg := testConfig()
	cfg.CheckIntervalBlocks = 2
	cfg.CheckIntervalOverrides = map[string]int{"v4_eth_usdt": 1}
	k := &Keeper{
		cfg:   cfg,
		store: store,
		cache: seededCache(t),
		pools: []PoolEntry{
			{Address: "0x00000000000000000000000000000000000000d3", Version: chain.VersionV3, Pair: "btc_usdt", BaseToken: btc, QuoteToken: usdt, Client: btcClient},
			{Address: "0x00000000000000000000000000000000000000d4", Version: chain.VersionV4, Pair: "eth_usdt", BaseToken: eth, QuoteToken: usdt, Client: ethClient},
		},
	}

	for block := uint64(1); block <= 4; block++ {
		if err := k.processBlock(context.Background(), block, scanner); err != nil {
			t.Fatalf("processBlock(%d) error = %v", block, err)
		}
	}

	if ethClient.priceCalls != 4 {
		t.Errorf("v4_eth_usdt price queries = %d, want 4 (interval override 1 → every block)", ethClient.priceCalls)
	}
	if btcClient.priceCalls != 2 {
		t.Errorf("v3_btc_usdt price queries = %d, want 2 (global interval 2 → every second block)", btcClient.priceCalls)
	}
}

// swapLogsRPC is an eth RPC fake whose eth_getLogs answers with Swap logs on
// the given pool — eventsPerBlock(bn) of them for each block in the requested
// range. It lets a test prove the keeper's V2 catch-up scan covers every
// block — including the ones the check interval skipped (issue #53).
type swapLogsRPC struct {
	pool           common.Address
	sender         common.Address
	to             common.Address
	data           []byte
	eventsPerBlock func(uint64) uint
}

func (r *swapLogsRPC) GetBalance(_ context.Context, _ common.Address, _ string) (*hexutil.Big, error) {
	balance := hexutil.Big(*big.NewInt(1e18))
	return &balance, nil
}

func (r *swapLogsRPC) GetCode(_ context.Context, _ common.Address, _ string) (hexutil.Bytes, error) {
	return hexutil.Bytes{0x60, 0x80}, nil
}

// GetLogs fabricates the events for every block in [fromBlock, toBlock].
func (r *swapLogsRPC) GetLogs(_ context.Context, crit map[string]any) ([]types.Log, error) {
	from := hexBlockArg(crit["fromBlock"])
	to := hexBlockArg(crit["toBlock"])
	var logs []types.Log
	for bn := from; bn <= to; bn++ {
		for i := uint(0); i < r.eventsPerBlock(bn); i++ {
			logs = append(logs, types.Log{
				Address:     r.pool,
				Topics:      []common.Hash{events.V2SwapEventTopic, common.BytesToHash(r.sender.Bytes()), common.BytesToHash(r.to.Bytes())},
				Data:        r.data,
				TxHash:      common.HexToHash(fmt.Sprintf("0x%x%08x", bn, i)),
				BlockNumber: bn,
				Index:       i,
			})
		}
	}
	return logs, nil
}

// hexBlockArg decodes a "0x…" block number from a decoded eth_getLogs arg.
func hexBlockArg(v any) uint64 {
	s, _ := v.(string)
	n, err := strconv.ParseUint(strings.TrimPrefix(s, "0x"), 16, 64)
	if err != nil {
		return 0
	}
	return n
}

func newSwapLogsClient(t *testing.T, pool common.Address, eventsPerBlock func(uint64) uint) *ethclient.Client {
	t.Helper()

	server := rpc.NewServer()
	if err := server.RegisterName("eth", &swapLogsRPC{
		pool:           pool,
		sender:         common.HexToAddress("0x00000000000000000000000000000000000000aa"),
		to:             common.HexToAddress("0x00000000000000000000000000000000000000bb"),
		eventsPerBlock: eventsPerBlock,
		// One Swap event shape: 1e18 amount0In, other amounts zero — four
		// ABI-encoded uint256 words.
		data: common.Hex2Bytes(
			"0000000000000000000000000000000000000000000000000de0b6b3a7640000" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000" +
				"0000000000000000000000000000000000000000000000000000000000000000"),
	}); err != nil {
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

// TestProcessBlockV2ScanBackfillsSkippedBlocks drives the issue-#53 V2
// catch-up: with a 2-block interval and one Swap event per block, the blocks
// skipped between checks must still land in swap_events — the due block's scan
// covers the whole gap since the last scanned block, leaving no holes in the
// block numbers.
func TestProcessBlockV2ScanBackfillsSkippedBlocks(t *testing.T) {
	binanceHits := 0
	binanceSrv := countingBinanceServer(t, &binanceHits)

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	defer store.Close()

	poolAddr := common.HexToAddress("0x00000000000000000000000000000000000000d2")
	scanner, err := events.NewScanner(newSwapLogsClient(t, poolAddr, func(uint64) uint { return 1 }), store, []string{poolAddr.Hex()})
	if err != nil {
		t.Fatalf("create scanner: %v", err)
	}

	base := common.HexToAddress("0x00000000000000000000000000000000000000b1")
	quote := common.HexToAddress("0x00000000000000000000000000000000000000c2")
	client := newAtReferenceClient(chain.VersionV2, base, quote)
	cfg := testConfig()
	cfg.BinanceAPIURL = binanceSrv.URL
	cfg.CheckIntervalBlocks = 2
	k := &Keeper{
		cfg:   cfg,
		store: store,
		cache: seededCache(t),
		pools: []PoolEntry{{Address: poolAddr.Hex(), Version: chain.VersionV2, Pair: "btc_usdt", BaseToken: base, QuoteToken: quote, Client: client}},
	}

	// Blocks 100 and 102 are quiet; 101 and 103 are due. Every one of the
	// four blocks carries a Swap event that must reach swap_events.
	for block := uint64(100); block <= 103; block++ {
		if err := k.processBlock(context.Background(), block, scanner); err != nil {
			t.Fatalf("processBlock(%d) error = %v", block, err)
		}
	}

	rows, err := store.QuerySwapEvents("")
	if err != nil {
		t.Fatalf("query swap events: %v", err)
	}
	gotBlocks := make(map[uint64]bool, len(rows))
	for _, row := range rows {
		gotBlocks[row.BlockNumber] = true
	}
	for block := uint64(100); block <= 103; block++ {
		if !gotBlocks[block] {
			t.Errorf("swap event for block %d missing (issue #53 backfill); blocks present: %v", block, gotBlocks)
		}
	}
	// The V2 price check itself still rides the interval: due on 101 and 103.
	if client.priceCalls != 2 {
		t.Errorf("v2 price queries = %d, want 2 (interval 2 → due blocks 101 and 103 only)", client.priceCalls)
	}
	if binanceHits != 0 {
		t.Errorf("binance REST hits = %d, want 0 (prices come from the stream cache)", binanceHits)
	}
}

// newHeadsWSServer runs a WebSocket server speaking just enough of the
// go-ethereum RPC protocol for monitor.WSClient: it answers one eth_subscribe
// call per connection, then broadcasts every pushed head to all subscribers.
// It returns the ws:// URL, a function pushing one head per block number, and
// a channel that signals on each new subscriber (so a test never pushes a
// head before the subscription is live).
func newHeadsWSServer(t *testing.T) (string, func(uint64), <-chan struct{}) {
	t.Helper()

	type subscriber struct {
		conn *websocket.Conn
		sub  string
	}
	var (
		mu          sync.Mutex
		subscribers = map[*websocket.Conn]string{}
		subCounter  uint64
	)
	subscribed := make(chan struct{}, 16)

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			mu.Lock()
			delete(subscribers, conn)
			mu.Unlock()
			conn.Close()
		}()

		var req struct {
			ID     json.RawMessage `json:"id"`
			Params []string        `json:"params"`
		}
		if err := conn.ReadJSON(&req); err != nil {
			return
		}

		mu.Lock()
		subCounter++
		sub := fmt.Sprintf("0x%x", subCounter)
		mu.Unlock()

		// Reply to eth_subscribe before registering: TCP ordering then
		// guarantees the client knows the subscription id before any
		// notification for it arrives.
		if err := conn.WriteJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  sub,
		}); err != nil {
			return
		}

		mu.Lock()
		subscribers[conn] = sub
		mu.Unlock()
		subscribed <- struct{}{}

		// Serve any further requests (eth_unsubscribe at teardown) with a
		// benign reply — the go-ethereum client blocks awaiting the answer.
		for {
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			if err := conn.ReadJSON(&req); err != nil {
				return
			}
			if err := conn.WriteJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  true,
			}); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	pushHead := func(number uint64) {
		mu.Lock()
		subs := make([]subscriber, 0, len(subscribers))
		for conn, sub := range subscribers {
			subs = append(subs, subscriber{conn: conn, sub: sub})
		}
		mu.Unlock()

		// types.Header's unmarshaller rejects headers missing these fields.
		zeroHash := "0x" + strings.Repeat("0", 64)
		header := map[string]any{
			"parentHash":            fmt.Sprintf("0x%064x", number),
			"sha3Uncles":            zeroHash,
			"miner":                 "0x0000000000000000000000000000000000000000",
			"stateRoot":             zeroHash,
			"transactionsRoot":      zeroHash,
			"receiptsRoot":          zeroHash,
			"logsBloom":             "0x" + strings.Repeat("0", 512),
			"difficulty":            "0x0",
			"number":                fmt.Sprintf("0x%x", number),
			"gasLimit":              "0x0",
			"gasUsed":               "0x0",
			"timestamp":             "0x0",
			"extraData":             "0x",
			"mixDigest":             zeroHash,
			"nonce":                 "0x0000000000000000",
			"baseFeePerGas":         "0x0",
			"withdrawalsRoot":       zeroHash,
			"blobGasUsed":           "0x0",
			"excessBlobGas":         "0x0",
			"parentBeaconBlockRoot": zeroHash,
		}
		for _, s := range subs {
			notif := map[string]any{
				"jsonrpc": "2.0",
				"method":  "eth_subscription",
				"params": map[string]any{
					"subscription": s.sub,
					"result":       header,
				},
			}
			if err := s.conn.WriteJSON(notif); err != nil {
				mu.Lock()
				delete(subscribers, s.conn)
				mu.Unlock()
			}
		}
	}
	return wsURL, pushHead, subscribed
}

// miniTickerEvent wraps a documented 24hrMiniTicker payload in a combined
// stream event, matching what Binance sends on /stream?streams=.
func miniTickerEvent(stream, symbol, closePrice string) string {
	return fmt.Sprintf(`{"stream":%q,"data":{"e":"24hrMiniTicker","E":1672515782136,"s":%q,"c":%q,"o":"0.0010","h":"0.0025","l":"0.0010","v":"10000","q":"18"}}`,
		stream, symbol, closePrice)
}

// newMiniTickerWSServer runs a WebSocket server that pushes the three
// wrapped miniTicker events every 100ms so the keeper's PriceCache stays
// fresh across both runKeeper phases. It returns the ws:// base URL expected
// by config.BinanceWSURL and a channel signalled after each connection's
// first round of events is written.
func newMiniTickerWSServer(t *testing.T) (string, <-chan struct{}) {
	t.Helper()

	ready := make(chan struct{}, 16)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		sentFirst := false
		for {
			for _, msg := range []string{
				miniTickerEvent("btcusdt@miniTicker", "BTCUSDT", "100.5"),
				miniTickerEvent("ethusdt@miniTicker", "ETHUSDT", "100.5"),
				miniTickerEvent("ethbtc@miniTicker", "ETHBTC", "100.5"),
			} {
				if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
					return
				}
			}
			if !sentFirst {
				sentFirst = true
				ready <- struct{}{}
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}))
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return "ws" + strings.TrimPrefix(srv.URL, "http"), ready
}

// TestRunV2ScanBackfillEndToEnd drives the whole keeper end to end — fake
// WebSocket newHeads into Keeper.Run, per-pool check intervals, the V2
// catch-up scan, SQLite persistence — against a fake RPC that puts Swap
// events in every block, then restarts the keeper on the same database and
// keeps pushing heads. Issue #53's promise: every block's events reach
// swap_events exactly once — across quiet blocks, interval skips, and the
// restart.
//
// Cadence under test: global interval 2 (the v3 pool), v2_btc_usdt override 4.
// The v2 scan therefore lags the snapshot cadence by two blocks at the end of
// phase 1 — exactly the state where a restart must resume from the scanner's
// own position ("上次扫到的块 + 1"), not from the snapshot high-water mark.
func TestRunV2ScanBackfillEndToEnd(t *testing.T) {
	// Ground-truth event count per block: none every 7th block, two every
	// 5th, one otherwise.
	eventsPerBlock := func(bn uint64) uint {
		switch {
		case bn%7 == 0:
			return 0
		case bn%5 == 0:
			return 2
		default:
			return 1
		}
	}

	v2Pool := common.HexToAddress("0x00000000000000000000000000000000000000d2")
	v3Pool := common.HexToAddress("0x00000000000000000000000000000000000000d3")
	rpcClient := newSwapLogsClient(t, v2Pool, eventsPerBlock)

	binanceHits := 0
	binanceSrv := countingBinanceServer(t, &binanceHits)

	dbPath := filepath.Join(t.TempDir(), "keeper.db")

	wsURL, pushHead, subscribed := newHeadsWSServer(t)
	miniTickerURL, miniTickerReady := newMiniTickerWSServer(t)

	btc := common.HexToAddress("0x00000000000000000000000000000000000000b1")
	usdt := common.HexToAddress("0x00000000000000000000000000000000000000c2")
	newCfg := func() *config.Config {
		cfg := testConfig()
		cfg.BinanceAPIURL = binanceSrv.URL
		cfg.BinanceWSURL = miniTickerURL
		cfg.CheckIntervalBlocks = 2
		cfg.CheckIntervalOverrides = map[string]int{"v2_btc_usdt": 4}
		cfg.UniswapV2.Pools = map[string]string{"btc_usdt": v2Pool.Hex()}
		cfg.UniswapV3.Pools = map[string]string{"btc_usdt": v3Pool.Hex()}
		return cfg
	}

	// snapshotSeen reports whether any pool has written a snapshot for block.
	snapshotSeen := func(block uint64) bool {
		store, err := db.NewStore(dbPath)
		if err != nil {
			t.Fatalf("reopen store: %v", err)
		}
		defer store.Close()
		rows, err := store.QueryPriceHistory("", "", 24*365)
		if err != nil {
			t.Fatalf("query price history: %v", err)
		}
		for _, row := range rows {
			if row.BlockNumber == block {
				return true
			}
		}
		return false
	}

	// runKeeper runs one keeper lifetime over blocks [from, to]: fresh keys,
	// fresh WS subscription, fresh scanner seeded from the shared database —
	// a docker-restart in miniature. It returns once the phase's last block
	// has been processed and the keeper has stopped.
	runKeeper := func(from, to uint64) {
		t.Helper()

		privateKey, err := crypto.GenerateKey()
		if err != nil {
			t.Fatalf("generate key: %v", err)
		}
		store, err := db.NewStore(dbPath)
		if err != nil {
			t.Fatalf("reopen store: %v", err)
		}

		clients := []chain.ChainClient{
			newAtReferenceClient(chain.VersionV2, btc, usdt),
			newAtReferenceClient(chain.VersionV3, btc, usdt),
		}
		wsClient := monitor.NewWSClient(wsURL)
		wsClient.Start()

		k := New(newCfg(), store, rpcClient, wsClient, privateKey, clients, rpcClient)

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- k.Run(ctx) }()

		select {
		case <-subscribed:
		case <-time.After(5 * time.Second):
			t.Fatal("websocket subscriber never connected")
		}
		select {
		case <-miniTickerReady:
		case <-time.After(5 * time.Second):
			t.Fatal("binance miniTicker stream never connected")
		}
		// Let the first three ticker frames reach the cache before heads fly.
		time.Sleep(20 * time.Millisecond)

		for bn := from; bn <= to; bn++ {
			pushHead(bn)
			time.Sleep(2 * time.Millisecond)
		}

		// The last head of each phase always falls on a v3-due block, so a
		// snapshot for it marks the phase complete (snapshots are the last
		// step of processBlock).
		deadline := time.Now().Add(5 * time.Second)
		for !snapshotSeen(to) {
			if time.Now().After(deadline) {
				t.Fatalf("block %d was never processed", to)
			}
			time.Sleep(5 * time.Millisecond)
		}

		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("keeper Run did not stop after cancel")
		}
		wsClient.Stop()
		if err := store.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
	}

	// assertSwapCoverage checks swap_events holds exactly the ground-truth
	// event count for every block in [from, to] — no holes, no extras — and
	// that no event was stored twice.
	assertSwapCoverage := func(from, to uint64, gap string) {
		t.Helper()

		store, err := db.NewStore(dbPath)
		if err != nil {
			t.Fatalf("reopen store: %v", err)
		}
		defer store.Close()

		rows, err := store.QuerySwapEvents("")
		if err != nil {
			t.Fatalf("query swap events: %v", err)
		}

		counts := make(map[uint64]int)
		seen := make(map[string]bool)
		for _, row := range rows {
			counts[row.BlockNumber]++
			key := fmt.Sprintf("%s#%d", row.TxHash, row.LogIndex)
			if seen[key] {
				t.Errorf("swap event %s stored more than once%s", key, gap)
			}
			seen[key] = true
			if row.BlockNumber < from || row.BlockNumber > to {
				t.Errorf("swap event for out-of-range block %d (want %d..%d)%s", row.BlockNumber, from, to, gap)
			}
		}
		for block := from; block <= to; block++ {
			if want := int(eventsPerBlock(block)); counts[block] != want {
				t.Errorf("swap events for block %d: got %d, want %d%s", block, counts[block], want, gap)
			}
		}
	}

	// Phase 1: blocks 100..109. The v2 pool is due on heads 4 and 8 (blocks
	// 103, 107), so by block 109 the scanner has covered 100..107 while
	// snapshots reach 109 — the restart-divergence state.
	runKeeper(100, 109)
	assertSwapCoverage(100, 107, " (phase 1: scanned range)")

	// Phase 2: restart, blocks 110..119. The v2 pool is due on heads 4 and 8
	// (blocks 113, 117); the first due scan must cover the whole gap since
	// the scanner's own last block (107), not just since the snapshot mark.
	runKeeper(110, 119)
	assertSwapCoverage(100, 117, " (after restart: full coverage incl. blocks 108-109)")

	// Quiet-block economics still hold across the two phases: prices come
	// from the stream cache, so the REST counting server sees zero hits.
	if binanceHits != 0 {
		t.Errorf("binance REST hits = %d, want 0 (prices come from the stream cache)", binanceHits)
	}
}
