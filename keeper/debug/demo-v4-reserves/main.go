// Command demo-v4-reserves is the issue-#38 "mini verifiable demo": it
// calculates each V4 pool's per-side reserves on the shared PoolManager via
// V4Client.GetReserves (extsload slot0 + liquidity word → full-range amounts)
// and proves per-pool attribution — the same currency (BTC) reads a different
// depth in the two pools that share it, which balanceOf(PoolManager) could
// never show. All eth_calls, read-only: nothing is signed or submitted.
//
// Exits 0 and prints DEMO-V4-RESERVES-OK when every configured V4 pool reads
// back with both sides positive and BTC's depth differs between btc_usdt and
// eth_btc; exits 1 otherwise.
package main

import (
	"context"
	"fmt"
	"math/big"
	"os"
	"sort"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/config"
)

func main() {
	// Config validation requires a private key; this demo never signs, so a
	// dummy scalar satisfies it without touching the real key (same trick as
	// repro-corrections).
	if os.Getenv("PRIVATE_KEY") == "" {
		os.Setenv("PRIVATE_KEY", "0000000000000000000000000000000000000000000000000000000000000001")
	}

	cfg, err := config.Load("")
	must(err, "load config")

	rpc, err := ethclient.Dial(cfg.SepoliaRPCURL)
	must(err, "dial rpc")

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	v4PoolKeys := make(map[common.Address]chain.V4PoolKey)
	for _, pc := range cfg.UniswapV4.Pools {
		v4PoolKeys[deriveV4PoolID(pc)] = chain.V4PoolKey{
			Currency0:   common.HexToAddress(pc.Currency0),
			Currency1:   common.HexToAddress(pc.Currency1),
			Fee:         big.NewInt(int64(pc.Fee)),
			TickSpacing: big.NewInt(int64(pc.TickSpacing)),
			Hooks:       common.HexToAddress(pc.Hooks),
		}
	}
	v4 := chain.NewV4Client(
		rpc,
		common.HexToAddress(cfg.UniswapV4.PoolManager),
		common.HexToAddress(envOr(cfg.UniswapV4.Quoter, "DEMO_V4_QUOTER")),
		common.HexToAddress(cfg.UniswapV4.SwapRouter),
		v4PoolKeys,
	)

	btc := common.HexToAddress(cfg.Tokens.BTCBeta)
	labels := map[common.Address]string{
		btc:                        "BTC",
		common.HexToAddress(cfg.Tokens.ETHBeta):  "ETH",
		common.HexToAddress(cfg.Tokens.USDTBeta): "USDT",
	}

	names := make([]string, 0, len(cfg.UniswapV4.Pools))
	for name := range cfg.UniswapV4.Pools {
		names = append(names, name)
	}
	sort.Strings(names)

	// BTC-side reserve per pool, for the two pools that share the BTC currency.
	btcSide := make(map[string]*big.Int)
	for _, name := range names {
		pc := cfg.UniswapV4.Pools[name]
		reserves, err := v4.GetReserves(ctx, deriveV4PoolID(pc))
		if err != nil {
			fmt.Printf("%s: GetReserves FAILED: %v\n", name, err)
			os.Exit(1)
		}
		c0, c1 := common.HexToAddress(pc.Currency0), common.HexToAddress(pc.Currency1)
		fmt.Printf("%s: %s=%s (%.6f) %s=%s (%.6f)\n",
			name, labels[c0], reserves.Reserve0, weiToTokens(reserves.Reserve0),
			labels[c1], reserves.Reserve1, weiToTokens(reserves.Reserve1))
		if reserves.Reserve0.Sign() <= 0 || reserves.Reserve1.Sign() <= 0 {
			fmt.Printf("%s: non-positive side — pool not seeded?\n", name)
			os.Exit(1)
		}
		switch btc {
		case c0:
			btcSide[name] = reserves.Reserve0
		case c1:
			btcSide[name] = reserves.Reserve1
		}
	}

	a, b := btcSide["btc_usdt"], btcSide["eth_btc"]
	if a == nil || b == nil {
		fmt.Println("missing a BTC-side pool (want btc_usdt and eth_btc in config)")
		os.Exit(1)
	}
	fmt.Printf("BTC depth via shared PoolManager: btc_usdt=%s (%.6f) vs eth_btc=%s (%.6f)\n",
		a, weiToTokens(a), b, weiToTokens(b))
	if a.Cmp(b) == 0 {
		fmt.Println("BTC depth identical across pools — reads look conflated; demo FAILED")
		os.Exit(1)
	}
	fmt.Println("same currency, different per-pool depth — per-pool attribution proven")
	fmt.Println("DEMO-V4-RESERVES-OK")
}

// weiToTokens renders an 18-decimal wei amount as whole tokens.
func weiToTokens(wei *big.Int) float64 {
	f, _ := new(big.Float).Quo(new(big.Float).SetInt(wei), big.NewFloat(1e18)).Float64()
	return f
}

// deriveV4PoolID mirrors debug/repro-corrections.deriveV4PoolID (truncated
// 20-byte form, matching buildPoolEntries).
func deriveV4PoolID(pc config.V4PoolConfig) common.Address {
	data := make([]byte, 0, 32*5)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Currency0).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Currency1).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.Fee)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.TickSpacing)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Hooks).Bytes(), 32)...)
	hash := crypto.Keccak256Hash(data)
	return common.BytesToAddress(hash[12:])
}

func envOr(fallback, envVar string) string {
	if v := os.Getenv(envVar); v != "" {
		return v
	}
	return fallback
}

func must(err error, what string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
		os.Exit(2)
	}
}
