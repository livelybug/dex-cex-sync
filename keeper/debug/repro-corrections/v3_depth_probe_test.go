package main

// Throwaway probe for the 2026-10-30 10:37 incident on the Sepolia V3 btc_usdt
// pool:
//
//	WARN: search optimal amount for btc_usdt: no swap amount found that brings
//	price within±1% of target 77478.520000: 13 of 13 quotes landed outside the
//	window (closest deviation +3.38%), 0 quotes failed
//
// Read-only — eth_call only, nothing is signed. It replays SearchOptimalAmount's
// exact doubling ladder against the live pool through the production
// chain.V3Client, then probes beyond the cap for the smallest amount that WOULD
// land within ±1% of the target, and compares the pool's liquidity-derived
// virtual depth with the balanceOf-derived cap. Skipped unless SEPOLIA_RPC_URL
// is set. Target defaults to the incident's 77478.52; override with
// V3_DEPTH_TARGET to stage a controlled deviation.

import (
	"context"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"dex-cex-sync/keeper/internal/chain"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
)

const (
	probePool     = "0xe2F57390C759065159DA0fe8391C0c88964C8085" // V3 btcUsdt
	probeFactory  = "0x0227628f3F023bb0B980b67D528571c95c6DaC1c"
	probeQuoterV2 = "0xEd1f6473345F45b75F8179591dd5bA1888cf2FB3"
	probeRouter   = "0x3bFA4769FB09eEfC5a80d6E87c3B9C650f7Ae48E"
	probeBTC      = "0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B" // base, token0
	probeUSDT     = "0x921368666E8BeaD92fE8548C1F95004e3f1AF07e" // quote, token1
)

const probeLiquidityABI = `[
  {"name":"liquidity","outputs":[{"internalType":"uint128","name":"","type":"uint128"}],
   "stateMutability":"view","type":"function"}
]`

// probeDeviation mirrors executor.estimateDeviationAfterSwap's primary path:
// post-swap marginal price (quote-per-base) vs target.
func probeDeviation(quote *chain.SwapQuote, target float64, sellBase bool) (float64, bool) {
	if quote == nil || quote.MarginalPriceOutPerIn == nil {
		return 0, false
	}
	m := quote.MarginalPriceOutPerIn
	if !sellBase {
		m = new(big.Float).Quo(big.NewFloat(1), m)
	}
	f, _ := m.Float64()
	if !(f > 0) {
		return 0, false
	}
	return (f - target) / target, true
}

func TestV3DepthProbeReproducesNoCandidate(t *testing.T) {
	if os.Getenv("SEPOLIA_RPC_URL") == "" {
		t.Skip("SEPOLIA_RPC_URL not set")
	}
	target := 77478.52
	if s := os.Getenv("V3_DEPTH_TARGET"); s != "" {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatalf("bad V3_DEPTH_TARGET %q: %v", s, err)
		}
		target = v
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	rpc, err := ethclient.Dial(os.Getenv("SEPOLIA_RPC_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer rpc.Close()

	pool := common.HexToAddress(probePool)
	btc := common.HexToAddress(probeBTC)
	client := chain.NewV3Client(rpc,
		common.HexToAddress(probeFactory),
		common.HexToAddress(probeQuoterV2),
		common.HexToAddress(probeRouter))

	pp, err := client.GetPoolPrice(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if pp.Token0 != btc {
		t.Fatalf("expected token0 = btcBeta, got %s (pool roster changed?)", pp.Token0)
	}
	price, _ := pp.Price0Per1.Float64() // usdt per btc (token0 = base here)
	dev := (price - target) / target
	t.Logf("pool price %.6f vs target %.6f -> deviation %+.4f%%", price, target, dev*100)
	if math.Abs(dev) <= 0.01 {
		t.Skipf("pool already within ±1%% of target (%+.4f%%); nothing to reproduce", dev*100)
	}
	sellBase := dev > 0
	tokenIn := btc
	if !sellBase {
		tokenIn = common.HexToAddress(probeUSDT)
	}

	reserves, err := client.GetReserves(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	reserveIn := reserves.Reserve0
	if !sellBase {
		reserveIn = reserves.Reserve1
	}

	// Pool anatomy: active liquidity vs balances. xVirt = L/sqrt(P) is the
	// token0-side virtual depth the swap actually pushes against; yVirt = L*sqrt(P).
	if l := probePoolLiquidity(t, ctx, rpc, pool); l.Sign() > 0 {
		sqrtP := new(big.Float).Sqrt(pp.Price0Per1)
		xVirt := new(big.Float).Quo(new(big.Float).SetInt(l), sqrtP)
		yVirt := new(big.Float).Mul(new(big.Float).SetInt(l), sqrtP)
		xr, _ := new(big.Float).Quo(xVirt, new(big.Float).SetInt(reserves.Reserve0)).Float64()
		yr, _ := new(big.Float).Quo(yVirt, new(big.Float).SetInt(reserves.Reserve1)).Float64()
		xe, _ := new(big.Float).Quo(xVirt, big.NewFloat(1e18)).Float64()
		t.Logf("liquidity=%s -> virtual depth: x0=%.4f ether units (%.1fx balance0), y1=%.1fx balance1",
			l, xe, xr, yr)
	}

	// Cap mirrors keeper.poolDepthLimit exactly: 10% (big.Rat floor) of the
	// tokenIn side of V3Client.GetReserves — production code, so this probe
	// automatically tracks any GetReserves fix (balance-based today,
	// liquidity-derived after the fix for concentrated V3 positions).
	frac := new(big.Rat).SetFloat64(0.1)
	capWei := new(big.Int).Mul(reserveIn, frac.Num())
	capWei.Div(capWei, frac.Denom())
	t.Logf("reserveIn=%s wei  cap(10%%)=%s wei", reserveIn, capWei)

	// == Ladder: exact replay of SearchOptimalAmount's doubling loop ==
	t.Logf("== ladder replay (floor 1e12 wei, doubling, <= cap) ==")
	rungs := 0
	closest := math.Inf(1)
	closestAmt := new(big.Int)
	var inWindow *big.Int
	for amount := big.NewInt(1e12); amount.Cmp(capWei) <= 0; amount.Lsh(amount, 1) {
		quote, qerr := client.QuoteSwap(ctx, pool, tokenIn, amount)
		if qerr != nil {
			t.Fatalf("rung %s wei: quote failed: %v (incident had 0 failures — different bug)", amount, qerr)
		}
		d, ok := probeDeviation(quote, target, sellBase)
		if !ok {
			t.Fatalf("rung %s wei: degenerate quote (nil marginal)", amount)
		}
		rungs++
		if math.Abs(d) < math.Abs(closest) {
			closest, closestAmt = d, new(big.Int).Set(amount)
		}
		t.Logf("rung %2d: amountIn=%s wei -> post-swap deviation %+.4f%% (price %.2f)",
			rungs, amount, d*100, target*(1+d))
		if math.Abs(d) <= 0.01 && inWindow == nil {
			inWindow = new(big.Int).Set(amount)
		}
	}

	if inWindow != nil {
		t.Logf("VERDICT: GREEN — rung %s wei landed within ±1%% (bug NOT reproduced on current state)", inWindow)
		return
	}
	t.Errorf("VERDICT: RED — reproduced: %d of %d quotes outside ±1%% window, closest %+.4f%% at %s wei (incident: 13 of 13, closest +3.38%%)",
		rungs, rungs, closest*100, closestAmt)

	// == Ground truth: how big a swap WOULD land in-window? ==
	t.Logf("== beyond-cap probes (doubling from cap, bounded by 2x full side balance) ==")
	bound := new(big.Int).Lsh(reserveIn, 1)
	found := ""
	for a := new(big.Int).Lsh(capWei, 1); a.Cmp(bound) <= 0; a.Lsh(a, 1) {
		quote, qerr := client.QuoteSwap(ctx, pool, tokenIn, a)
		if qerr != nil {
			t.Logf("probe %s wei: quote failed: %v — stopping", a, qerr)
			break
		}
		d, ok := probeDeviation(quote, target, sellBase)
		if !ok {
			t.Logf("probe %s wei: degenerate — stopping", a)
			break
		}
		t.Logf("probe %s wei -> post-swap deviation %+.4f%%", a, d*100)
		if math.Abs(d) <= 0.01 {
			found = a.String()
			ratioCap, _ := new(big.Float).Quo(new(big.Float).SetInt(a), new(big.Float).SetInt(capWei)).Float64()
			pctBal, _ := new(big.Float).Quo(new(big.Float).SetInt(a), new(big.Float).SetInt(reserveIn)).Float64()
			t.Logf("first in-window amount <= %s wei = %.2fx cap = %.1f%% of side balance", a, ratioCap, pctBal*100)
			break
		}
	}
	if found == "" {
		t.Logf("no amount up to 2x the side balance lands within ±1%%")
	}
}

func probePoolLiquidity(t *testing.T, ctx context.Context, rpc *ethclient.Client, pool common.Address) *big.Int {
	t.Helper()
	parsed, err := abi.JSON(strings.NewReader(probeLiquidityABI))
	if err != nil {
		t.Fatal(err)
	}
	data, err := parsed.Pack("liquidity")
	if err != nil {
		t.Fatal(err)
	}
	out, err := rpc.CallContract(ctx, ethereum.CallMsg{To: &pool, Data: data}, nil)
	if err != nil {
		t.Logf("liquidity() call failed (continuing without it): %v", err)
		return big.NewInt(0)
	}
	vals, err := parsed.Unpack("liquidity", out)
	if err != nil || len(vals) != 1 {
		t.Logf("liquidity() unpack failed (continuing without it): %v", err)
		return big.NewInt(0)
	}
	l, ok := vals[0].(*big.Int)
	if !ok {
		t.Logf("liquidity() returned unexpected type %T (continuing without it)", vals[0])
		return big.NewInt(0)
	}
	return l
}
