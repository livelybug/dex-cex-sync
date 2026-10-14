// Command repro-corrections is a debug harness for
// docs/bugs/keeper-corrections-not-firing.md.
//
// It replays the processBlock correction branch (keeper/internal/keeper/keeper.go)
// for the v3/v4 pools against live Sepolia state — GetPoolPrice, QuoteSwap and
// SearchOptimalAmount are all eth_calls, so nothing is signed or submitted.
// The direction-math regression guard lives in internal/executor/search_direction_test.go.
//
// Exit 0 (green): every pool over the ±1% threshold yields a correction candidate.
// Exit 1 (red):   a pool over threshold yields no candidate — the keeper would
//                 WARN "search optimal amount" and continue, i.e. corrections
//                 never fire. This is the reported symptom.
package main

import (
	"context"
	"fmt"
	"math/big"
	"os"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/binance"
	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/config"
	"dex-cex-sync/keeper/internal/executor"
	"dex-cex-sync/keeper/internal/monitor"
)

type poolCase struct {
	name    string
	version string
	address common.Address
	base    common.Address
	quote   common.Address
	derived bool
	client  chain.ChainClient
}

func main() {
	// Config validation requires a private key; this harness never signs, so a
	// dummy scalar satisfies it without touching the real key.
	if os.Getenv("PRIVATE_KEY") == "" {
		os.Setenv("PRIVATE_KEY", "0000000000000000000000000000000000000000000000000000000000000001")
	}

	cfg, err := config.Load("")
	must(err, "load config")

	rpc, err := ethclient.Dial(cfg.SepoliaRPCURL)
	must(err, "dial rpc")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	btc := common.HexToAddress(cfg.Tokens.BTCBeta)
	eth := common.HexToAddress(cfg.Tokens.ETHBeta)
	usdt := common.HexToAddress(cfg.Tokens.USDTBeta)

	v3 := chain.NewV3Client(
		rpc,
		common.HexToAddress(cfg.UniswapV3.Factory),
		common.HexToAddress(envOr(cfg.UniswapV3.QuoterV2, "REPRO_V3_QUOTER")),
		common.HexToAddress(cfg.UniswapV3.SwapRouter),
	)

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
		common.HexToAddress(envOr(cfg.UniswapV4.Quoter, "REPRO_V4_QUOTER")),
		common.HexToAddress(cfg.UniswapV4.SwapRouter),
		v4PoolKeys,
	)

	binanceClient := binance.NewClient(binance.WithBaseURL(cfg.BinanceAPIURL))
	ethUSDT, err := binanceClient.FetchPrice(ctx, "ETHUSDT")
	must(err, "fetch ETHUSDT")
	btcUSDT, err := binanceClient.FetchPrice(ctx, "BTCUSDT")
	must(err, "fetch BTCUSDT")

	pools := []poolCase{
		{name: "v3 btc_usdt", version: "v3", address: common.HexToAddress(cfg.UniswapV3.Pools["btc_usdt"]), base: btc, quote: usdt, client: v3},
		{name: "v4 btc_usdt", version: "v4", address: deriveV4PoolID(cfg.UniswapV4.Pools["btc_usdt"]), base: btc, quote: usdt, client: v4},
		{name: "v4 eth_usdt", version: "v4", address: deriveV4PoolID(cfg.UniswapV4.Pools["eth_usdt"]), base: eth, quote: usdt, client: v4},
		{name: "v4 eth_btc", version: "v4", address: deriveV4PoolID(cfg.UniswapV4.Pools["eth_btc"]), base: eth, quote: btc, derived: true, client: v4},
	}

	red := false
	for _, p := range pools {
		fmt.Printf("=== %s ===\n", p.name)

		pp, err := p.client.GetPoolPrice(ctx, p.address)
		if err != nil {
			fmt.Printf("  GetPoolPrice FAILED: %v\n", err)
			red = true
			continue
		}
		chainPrice := poolPriceToFloat(pp, p.base)

		var refPrice float64
		if p.derived {
			refPrice, err = monitor.DerivedPrice(ethUSDT, btcUSDT, pp.Token0, pp.Token1, p.base, p.quote)
			must(err, "derived price")
		} else {
			refPrice = btcUSDT
			if p.quote == btc { // eth_btc handled above; keep direct pairs explicit
				refPrice = btcUSDT
			}
			if p.name == "v4 eth_usdt" {
				refPrice = ethUSDT
			}
		}

		deviation := monitor.CalculateDeviation(chainPrice, refPrice)
		fmt.Printf("  chain=%.8f ref=%.8f deviation=%.4f%%", chainPrice, refPrice, deviation*100)
		if !monitor.IsOverThreshold(deviation) {
			fmt.Printf(" → within ±1%%, keeper would skip\n")
			continue
		}
		fmt.Printf(" → over threshold, keeper would correct\n")

		tokenIn, isSellBase := executor.DetermineDirection(deviation, p.base, p.quote)
		fmt.Printf("  direction: tokenIn=%s isSellBase=%v\n", label(tokenIn, p), isSellBase)

		// Probe the quoter at 1 unit to distinguish "quotes fail" from "search
		// finds no candidate".
		probe, err := p.client.QuoteSwap(ctx, p.address, tokenIn, big.NewInt(1e18))
		if err != nil {
			fmt.Printf("  quote probe FAILED: %v\n", err)
		} else {
			outPerIn, _ := new(big.Float).Quo(new(big.Float).SetInt(probe.AmountOut), new(big.Float).SetInt(probe.AmountIn)).Float64()
			fmt.Printf("  quote probe: 1 unit in → %.10f units out (out/in=%.10f, in/out=%.10f)\n",
				outPerIn, outPerIn, 1/outPerIn)
		}

		reserveLimit := computeReserveLimit(pp, tokenIn, p)
		result, err := executor.SearchOptimalAmount(ctx, p.client, p.address, tokenIn, isSellBase, refPrice, reserveLimit, executor.DefaultSearchConfig())
		if err != nil {
			fmt.Printf("  SearchOptimalAmount FAILED: %v\n", err)
			fmt.Printf("  ⇒ keeper logs WARN and continues: NO CORRECTION\n")
			red = true
			continue
		}
		fmt.Printf("  SearchOptimalAmount ok: amountIn=%s\n", result.AmountIn.String())
	}

	if red {
		fmt.Println("\nVERDICT: RED — pools over threshold produce no correction candidate")
		os.Exit(1)
	}
	fmt.Println("\nVERDICT: GREEN — all pools over threshold yield correction candidates")
}

func poolPriceToFloat(pp *chain.PoolPrice, base common.Address) float64 {
	if pp.Token0 == base {
		f, _ := pp.Price0Per1.Float64()
		return f
	}
	f, _ := pp.Price1Per0.Float64()
	return f
}

// computeReserveLimit mirrors keeper.computeReserveLimit.
func computeReserveLimit(pp *chain.PoolPrice, tokenIn common.Address, p poolCase) *big.Int {
	quoteLimit := new(big.Int).Mul(big.NewInt(1_000_000), big.NewInt(1e18))
	if tokenIn == p.quote {
		return quoteLimit
	}
	price := poolPriceToFloat(pp, p.base)
	if price <= 0 {
		return big.NewInt(0)
	}
	limitFloat := new(big.Float).Quo(new(big.Float).SetInt(quoteLimit), big.NewFloat(price))
	limitInt, _ := limitFloat.Int(nil)
	return limitInt
}

func label(token common.Address, p poolCase) string {
	switch token {
	case p.base:
		return "base"
	case p.quote:
		return "quote"
	}
	return token.Hex()
}

// deriveV4PoolID mirrors cmd/keeper.deriveV4PoolID (truncated 20-byte form,
// matching buildPoolEntries).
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
