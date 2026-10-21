package keeper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"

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

	submitLoop := executor.NewSubmitLoop(store)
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

func TestComputeReserveLimitReturnsTokenUnitCap(t *testing.T) {
	btc := common.HexToAddress("0x00000000000000000000000000000000000000b1")
	usdt := common.HexToAddress("0x00000000000000000000000000000000000000c2")
	millionQuoteUnits := new(big.Int).Mul(big.NewInt(1_000_000), big.NewInt(1e18))
	baseCap := new(big.Int).Quo(new(big.Int).Set(millionQuoteUnits), big.NewInt(70_000))

	tests := []struct {
		name    string
		price   *chain.PoolPrice
		tokenIn common.Address
		pool    PoolEntry
		want    *big.Int
	}{
		{
			name: "base token input uses quote price regardless of token ordering",
			price: &chain.PoolPrice{
				Token0:     usdt,
				Token1:     btc,
				Price0Per1: big.NewFloat(1.0 / 70_000.0),
				Price1Per0: big.NewFloat(70_000.0),
			},
			tokenIn: btc,
			pool: PoolEntry{
				BaseToken:  btc,
				QuoteToken: usdt,
			},
			want: baseCap,
		},
		{
			name: "quote token input stays in quote token units",
			price: &chain.PoolPrice{
				Token0:     btc,
				Token1:     usdt,
				Price0Per1: big.NewFloat(70_000.0),
				Price1Per0: big.NewFloat(1.0 / 70_000.0),
			},
			tokenIn: usdt,
			pool: PoolEntry{
				BaseToken:  btc,
				QuoteToken: usdt,
			},
			want: millionQuoteUnits,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := computeReserveLimit(tt.price, tt.tokenIn, tt.pool)
			if got.Cmp(tt.want) != 0 {
				t.Fatalf("computeReserveLimit() = %s, want %s", got.String(), tt.want.String())
			}
		})
	}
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
	binanceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"symbol":%q,"price":"100.5"}`, r.URL.Query().Get("symbol"))
	}))
	defer binanceSrv.Close()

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
		cfg:     testConfig(),
		store:   store,
		binance: binance.NewClient(binance.WithBaseURL(binanceSrv.URL)),
		pools:   []PoolEntry{{Address: poolAddr, Version: chain.VersionV4, Pair: "btc_usdt", Client: client}},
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
