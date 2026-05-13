package keeper

import (
	"context"
	"fmt"
	"math/big"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"

	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/db"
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
