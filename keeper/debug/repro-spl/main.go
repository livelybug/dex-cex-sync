// Command repro-spl replays the V3 swap-execution estimate that crashes the
// keeper after PR #17:
//
//	Keeper run failed: submit loop: execute swap: failed to estimate gas:
//	execution reverted: SPL
//
// It mirrors V3Client.ExecuteSwap's calldata construction (internal/chain/v3.go)
// — same router ABI, same exactInputSingle params, same sqrtPriceLimitX96
// selection — but stops at eth_estimateGas: nothing is signed or submitted.
//
// Exit 0 (green): estimate succeeds (gas number printed).
// Exit 1 (red):   estimate reverts with SPL — the reported symptom.
// Exit 2:         any other failure (config, RPC, etc).
//
// Run from keeper/: source ../deploy/.env && go run ./debug/repro-spl
// -limit current   (default) use maxSqrtRatioMinusOne() as shipped: 2^160-2
// -limit v3max1    use Uniswap V3 TickMath.MAX_SQRT_RATIO-1
// -limit <decimal> use an explicit value, e.g. -limit 1461501637330902918203684832716283019655932542974
package main

import (
	"context"
	"flag"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/binance"
	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/config"
)

// Mirrors internal/chain/v3.go (unexported there).
const minSqrtRatioPlusOne = 4295128740

// Uniswap V3 TickMath.MAX_SQRT_RATIO (v3-core TickMath.sol).
var v3TickMathMaxSqrtRatio, _ = new(big.Int).SetString("1461446703485210103287273052203988822378723970342", 10)

// Mirrors internal/chain/v3.go maxSqrtRatioMinusOne(): TickMath.MAX_SQRT_RATIO - 1.
func shippedMaxSqrtRatioMinusOne() *big.Int {
	max, _ := new(big.Int).SetString("1461446703485210103287273052203988822378723970342", 10)
	return new(big.Int).Sub(max, big.NewInt(1))
}

// Mirrors internal/chain/v3.go v3SwapRouterABI (unexported there).
const v3SwapRouterABI = `[
	{"inputs":[{"components":[{"internalType":"address","name":"tokenIn","type":"address"},{"internalType":"address","name":"tokenOut","type":"address"},{"internalType":"uint24","name":"fee","type":"uint24"},{"internalType":"address","name":"recipient","type":"address"},{"internalType":"uint256","name":"amountIn","type":"uint256"},{"internalType":"uint256","name":"amountOutMinimum","type":"uint256"},{"internalType":"uint160","name":"sqrtPriceLimitX96","type":"uint160"}],"internalType":"struct ISwapRouter.ExactInputSingleParams","name":"params","type":"tuple"}],"name":"exactInputSingle","outputs":[{"internalType":"uint256","name":"amountOut","type":"uint256"}],"stateMutability":"payable","type":"function"}
]`

func main() {
	limitMode := flag.String("limit", "current", "sqrtPriceLimitX96 to test: current | v3max1 | <decimal>")
	amount := flag.String("amount", "1000000000000000000", "amountIn in raw units")
	flag.Parse()

	if os.Getenv("PRIVATE_KEY") == "" {
		os.Setenv("PRIVATE_KEY", "0000000000000000000000000000000000000000000000000000000000000001")
	}
	cfg, err := config.Load("")
	must(err, "load config")

	rpc, err := ethclient.Dial(cfg.SepoliaRPCURL)
	must(err, "dial rpc")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	poolAddr := common.HexToAddress(cfg.UniswapV3.Pools["btc_usdt"])
	router := common.HexToAddress(cfg.UniswapV3.SwapRouter)
	from := common.HexToAddress(os.Getenv("KEEPER_ADDR"))
	if from == (common.Address{}) {
		must(fmt.Errorf("KEEPER_ADDR not set (source deploy/.env)"), "from address")
	}

	v3 := chain.NewV3Client(rpc, common.HexToAddress(cfg.UniswapV3.Factory), common.HexToAddress(cfg.UniswapV3.QuoterV2), router)
	pp, err := v3.GetPoolPrice(ctx, poolAddr)
	must(err, "get pool price")

	btc := common.HexToAddress(cfg.Tokens.BTCBeta)
	usdt := common.HexToAddress(cfg.Tokens.USDTBeta)

	// Replicate the keeper's direction decision (negative deviation → buy base).
	ref := 0.0
	if v := os.Getenv("REPRO_REF_PRICE"); v != "" {
		fmt.Sscanf(v, "%f", &ref)
	} else {
		bc := binance.NewClient(binance.WithBaseURL(cfg.BinanceAPIURL))
		ref, err = bc.FetchPrice(ctx, "BTCUSDT")
		must(err, "fetch BTCUSDT")
	}
	chainPrice, _ := pp.Price0Per1.Float64() // token0 = BTC-β (lower address)
	deviation := (chainPrice - ref) / ref
	fmt.Printf("pool=%s token0=%s token1=%s chain=%.2f ref=%.2f deviation=%.4f%%\n",
		poolAddr.Hex(), pp.Token0.Hex(), pp.Token1.Hex(), chainPrice, ref, deviation*100)

	tokenIn, tokenOut := usdt, btc // buy base
	if deviation >= 0 {
		tokenIn, tokenOut = btc, usdt
	}

	var sqrtPriceLimitX96 *big.Int
	zeroForOne := tokenIn == pp.Token0
	switch {
	case *limitMode == "current" && zeroForOne:
		sqrtPriceLimitX96 = big.NewInt(minSqrtRatioPlusOne)
	case *limitMode == "current":
		sqrtPriceLimitX96 = shippedMaxSqrtRatioMinusOne()
	case *limitMode == "v3max1" && zeroForOne:
		sqrtPriceLimitX96 = big.NewInt(minSqrtRatioPlusOne)
	case *limitMode == "v3max1":
		sqrtPriceLimitX96 = new(big.Int).Sub(v3TickMathMaxSqrtRatio, big.NewInt(1))
	default:
		sqrtPriceLimitX96, ok := new(big.Int).SetString(*limitMode, 10)
		if !ok {
			must(fmt.Errorf("bad -limit value"), "parse limit")
		}
		_ = sqrtPriceLimitX96
	}
	if sqrtPriceLimitX96 == nil { // unreachable; keeps compiler honest about the default branch
		sqrtPriceLimitX96 = shippedMaxSqrtRatioMinusOne()
	}

	amountIn, ok := new(big.Int).SetString(*amount, 10)
	if !ok {
		must(fmt.Errorf("bad -amount value"), "parse amount")
	}

	routerABI, err := abi.JSON(strings.NewReader(v3SwapRouterABI))
	must(err, "parse router ABI")

	inputData, err := routerABI.Pack("exactInputSingle", struct {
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
		Fee:               big.NewInt(3000),
		Recipient:         from,
		AmountIn:          amountIn,
		AmountOutMinimum:  big.NewInt(0),
		SqrtPriceLimitX96: sqrtPriceLimitX96,
	})
	must(err, "pack exactInputSingle")

	fmt.Printf("estimate: from=%s router=%s tokenIn=%s amountIn=%s zeroForOne=%v sqrtPriceLimitX96=%s (v3 MAX_SQRT_RATIO=%s)\n",
		from.Hex(), router.Hex(), tokenIn.Hex(), amountIn.String(), zeroForOne,
		sqrtPriceLimitX96.String(), v3TickMathMaxSqrtRatio.String())

	gasLimit, err := rpc.EstimateGas(ctx, ethereum.CallMsg{From: from, To: &router, Data: inputData})
	if err != nil {
		if strings.Contains(err.Error(), "SPL") {
			fmt.Printf("\nVERDICT: RED — estimate reverted: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("\nVERDICT: UNKNOWN — estimate failed differently: %v\n", err)
		os.Exit(2)
	}
	fmt.Printf("\nVERDICT: GREEN — estimate succeeded, gas=%d\n", gasLimit)
}

func must(err error, what string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
		os.Exit(2)
	}
}
