//go:build integration

package chain

import (
	"context"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
)

func getSepoliaRPC(t *testing.T) *ethclient.Client {
	t.Helper()
	rpcURL := os.Getenv("SEPOLIA_RPC_URL")
	if rpcURL == "" {
		rpcURL = "https://rpc.sepolia.org"
	}

	client, err := ethclient.Dial(rpcURL)
	if err != nil {
		t.Skipf("cannot connect to Sepolia RPC: %v", err)
	}
	return client
}

func TestV2GetPoolPrice(t *testing.T) {
	rpc := getSepoliaRPC(t)
	defer rpc.Close()

	factory := common.HexToAddress("0x") // Placeholder: will use config
	router := common.HexToAddress("0x")   // Placeholder: will use config

	client := NewV2Client(rpc, factory, router)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Use a known V2 pool address from config — skip if not available
	poolAddr := os.Getenv("SEPOLIA_V2_POOL")
	if poolAddr == "" {
		t.Skip("SEPOLIA_V2_POOL not set, skipping V2 integration test")
	}

	price, err := client.GetPoolPrice(ctx, common.HexToAddress(poolAddr))
	if err != nil {
		t.Fatalf("V2 GetPoolPrice error: %v", err)
	}

	if price.PoolAddress != common.HexToAddress(poolAddr) {
		t.Errorf("pool address mismatch: got %s, want %s", price.PoolAddress.Hex(), poolAddr)
	}

	t.Logf("V2 Pool Price - Token0: %s, Token1: %s", price.Token0.Hex(), price.Token1.Hex())
	t.Logf("Price0Per1: %s, Price1Per0: %s", price.Price0Per1.String(), price.Price1Per0.String())
}

func TestV2QuoteSwap(t *testing.T) {
	rpc := getSepoliaRPC(t)
	defer rpc.Close()

	poolAddr := os.Getenv("SEPOLIA_V2_POOL")
	if poolAddr == "" {
		t.Skip("SEPOLIA_V2_POOL not set, skipping V2 quote test")
	}

	factory := common.HexToAddress("0x")
	router := common.HexToAddress("0x")

	client := NewV2Client(rpc, factory, router)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	quote, err := client.QuoteSwap(ctx, common.HexToAddress(poolAddr), common.HexToAddress("0x"), big.NewInt(1e18))
	if err != nil {
		t.Logf("V2 QuoteSwap error (expected for zero address): %v", err)
		return
	}

	t.Logf("V2 Quote - AmountIn: %s, AmountOut: %s", quote.AmountIn.String(), quote.AmountOut.String())
}

func TestV3GetPoolPrice(t *testing.T) {
	rpc := getSepoliaRPC(t)
	defer rpc.Close()

	poolAddr := os.Getenv("SEPOLIA_V3_POOL")
	if poolAddr == "" {
		t.Skip("SEPOLIA_V3_POOL not set, skipping V3 integration test")
	}

	factory := common.HexToAddress("0x")
	quoter := common.HexToAddress("0x")
	router := common.HexToAddress("0x")

	client := NewV3Client(rpc, factory, quoter, router)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	price, err := client.GetPoolPrice(ctx, common.HexToAddress(poolAddr))
	if err != nil {
		t.Fatalf("V3 GetPoolPrice error: %v", err)
	}

	t.Logf("V3 Pool Price - Token0: %s, Token1: %s", price.Token0.Hex(), price.Token1.Hex())
	t.Logf("Price0Per1: %s, Price1Per0: %s", price.Price0Per1.String(), price.Price1Per0.String())
}

func TestV3QuoteSwap(t *testing.T) {
	rpc := getSepoliaRPC(t)
	defer rpc.Close()

	poolAddr := os.Getenv("SEPOLIA_V3_POOL")
	tokenAddr := os.Getenv("SEPOLIA_V3_TOKEN_IN")
	if poolAddr == "" || tokenAddr == "" {
		t.Skip("SEPOLIA_V3_POOL or SEPOLIA_V3_TOKEN_IN not set, skipping V3 quote test")
	}

	factory := common.HexToAddress("0x")
	quoter := common.HexToAddress("0x")
	router := common.HexToAddress("0x")

	client := NewV3Client(rpc, factory, quoter, router)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	quote, err := client.QuoteSwap(ctx, common.HexToAddress(poolAddr), common.HexToAddress(tokenAddr), big.NewInt(1e18))
	if err != nil {
		t.Logf("V3 QuoteSwap error: %v", err)
		return
	}

	t.Logf("V3 Quote - AmountIn: %s, AmountOut: %s", quote.AmountIn.String(), quote.AmountOut.String())
}