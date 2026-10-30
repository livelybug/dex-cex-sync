package main

// Throwaway probe: what does the official Sepolia V4 Quoter (0x61b3…9227)
// actually return from quoteExactInputSingle(QuoteExactSingleParams)?
// selector_probe_test.go proved the struct-param selector (0xaa9d21cb) is the
// deployed one, but the return shape differs across v4-periphery versions
// (bare uint256 vs (uint256,uint160,uint32,uint256) vs (uint256,uint256)).
// This eth_calls the real btc_usdt pool and prints the raw return so the
// keeper's ABI can match it exactly. Skipped unless SEPOLIA_RPC_URL is set.

import (
	"context"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/chain"
)

const quoterV4Sepolia = "0x61b3f2011a92d183c7dbadbda940a7555ccf9227"

const probeStructParamABI = `[
  {"inputs":[{"components":[
    {"components":[
      {"internalType":"address","name":"currency0","type":"address"},
      {"internalType":"address","name":"currency1","type":"address"},
      {"internalType":"uint24","name":"fee","type":"uint24"},
      {"internalType":"int24","name":"tickSpacing","type":"int24"},
      {"internalType":"address","name":"hooks","type":"address"}
    ],"internalType":"struct PoolKey","name":"poolKey","type":"tuple"},
    {"internalType":"bool","name":"zeroForOne","type":"bool"},
    {"internalType":"uint128","name":"exactAmount","type":"uint128"},
    {"internalType":"bytes","name":"hookData","type":"bytes"}
  ],"internalType":"struct V4Quoter.QuoteExactSingleParams","name":"params","type":"tuple"}],
  "name":"quoteExactInputSingle","outputs":[],"stateMutability":"nonpayable","type":"function"}
]`

type probeQuoteParams struct {
	PoolKey     chain.V4PoolKey
	ZeroForOne  bool
	ExactAmount *big.Int
	HookData    []byte
}

func TestProbeV4QuoterReturnShape(t *testing.T) {
	rpcURL := os.Getenv("SEPOLIA_RPC_URL")
	if rpcURL == "" {
		t.Skip("SEPOLIA_RPC_URL not set")
	}

	rawCfg, err := os.ReadFile("../../../deploy/contracts.json")
	if err != nil {
		t.Fatalf("read contracts.json: %v", err)
	}
	var cf struct {
		Pools struct {
			V4 map[string]struct {
				Currency0   string `json:"currency0"`
				Currency1   string `json:"currency1"`
				Fee         uint32 `json:"fee"`
				TickSpacing int32  `json:"tick_spacing"`
				Hooks       string `json:"hooks"`
			} `json:"v4"`
		} `json:"pools"`
	}
	if err := json.Unmarshal(rawCfg, &cf); err != nil {
		t.Fatalf("parse contracts.json: %v", err)
	}
	pc, ok := cf.Pools.V4["btcUsdt"]
	if !ok {
		t.Fatal("btcUsdt v4 pool not in contracts.json")
	}
	poolKey := chain.V4PoolKey{
		Currency0:   common.HexToAddress(pc.Currency0),
		Currency1:   common.HexToAddress(pc.Currency1),
		Fee:         big.NewInt(int64(pc.Fee)),
		TickSpacing: big.NewInt(int64(pc.TickSpacing)),
		Hooks:       common.HexToAddress(pc.Hooks),
	}

	quoterABI, err := abi.JSON(strings.NewReader(probeStructParamABI))
	if err != nil {
		t.Fatal(err)
	}
	calldata, err := quoterABI.Pack("quoteExactInputSingle", probeQuoteParams{
		PoolKey:     poolKey,
		ZeroForOne:  true,
		ExactAmount: big.NewInt(1e18),
		HookData:    []byte{},
	})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}

	rpc, err := ethclient.Dial(rpcURL)
	if err != nil {
		t.Fatal(err)
	}
	defer rpc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	quoter := common.HexToAddress(quoterV4Sepolia)
	raw, err := rpc.CallContract(ctx, ethereum.CallMsg{To: &quoter, Data: calldata}, nil)
	if err != nil {
		t.Logf("eth_call FAILED: %v", err)
		if de, ok := err.(interface{ ErrorData() interface{} }); ok {
			t.Logf("revert data: %v", de.ErrorData())
		}
		return
	}

	t.Logf("raw return (%d bytes = %d words): 0x%s", len(raw), len(raw)/32, common.Bytes2Hex(raw))
	tryDecode(t, raw, "uint256", "uint160", "uint32", "uint256") // 2024/2025 v4-periphery
	tryDecode(t, raw, "uint256", "uint256")                      // current main
}

func tryDecode(t *testing.T, raw []byte, outputs ...string) {
	args := make([]abi.Argument, len(outputs))
	var outVals []interface{}
	components := ""
	for i, o := range outputs {
		args[i] = abi.Argument{Name: string(rune('a' + i)), Type: mustType(t, o)}
		outVals = append(outVals, new(big.Int))
		components += o + ","
	}
	res, err := abi.Arguments(args).Unpack(raw)
	if err != nil {
		t.Logf("decode as (%s): failed: %v", strings.TrimSuffix(components, ","), err)
		return
	}
	t.Logf("decode as (%s): OK → %s", strings.TrimSuffix(components, ","), formatWords(res))
}

func mustType(t *testing.T, s string) abi.Type {
	typ, err := abi.NewType(s, "", nil)
	if err != nil {
		t.Fatalf("NewType %s: %v", s, err)
	}
	return typ
}

func formatWords(vals []interface{}) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = v.(*big.Int).String()
	}
	return strings.Join(parts, ", ")
}

// TestProbeV4QuoterPoolManager reads the immutable poolManager() of the
// official Sepolia V4 Quoter: if it is not the repo's own PoolManager
// (0xE03A…3543 in deploy/contracts.json), the official quoter can never
// quote this repo's pools.
func TestProbeV4QuoterPoolManager(t *testing.T) {
	rpcURL := os.Getenv("SEPOLIA_RPC_URL")
	if rpcURL == "" {
		t.Skip("SEPOLIA_RPC_URL not set")
	}

	rawCfg, err := os.ReadFile("../../../deploy/contracts.json")
	if err != nil {
		t.Fatalf("read contracts.json: %v", err)
	}
	var cf struct {
		Contracts struct {
			V4PoolManager string `json:"v4PoolManager"`
		} `json:"contracts"`
	}
	if err := json.Unmarshal(rawCfg, &cf); err != nil {
		t.Fatal(err)
	}

	rpc, err := ethclient.Dial(rpcURL)
	if err != nil {
		t.Fatal(err)
	}
	defer rpc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	quoter := common.HexToAddress(quoterV4Sepolia)

	// function poolManager() view returns (address)
	pmABI, err := abi.JSON(strings.NewReader(`[
  {"inputs":[],"name":"poolManager","outputs":[{"internalType":"address","name":"","type":"address"}],"stateMutability":"view","type":"function"}
]`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := rpc.CallContract(ctx, ethereum.CallMsg{To: &quoter, Data: pmABI.Methods["poolManager"].ID}, nil)
	if err != nil {
		t.Fatalf("eth_call poolManager(): %v", err)
	}
	if len(raw) != 32 {
		t.Fatalf("poolManager() returned %d bytes, want 32", len(raw))
	}
	deployedPM := common.BytesToAddress(raw)
	t.Logf("official quoter's poolManager: %s", deployedPM.Hex())
	t.Logf("repo's poolManager:            %s", cf.Contracts.V4PoolManager)
	if deployedPM != common.HexToAddress(cf.Contracts.V4PoolManager) {
		t.Logf("MISMATCH: official quoter cannot quote repo pools (PoolNotInitialized)")
	}
}

// TestProbeDecodeRevert computes selector candidates for the observed revert
// (outer 0x6190b2b0 wrapping 36 bytes starting 0x7a5ed734) and the canonical
// poolId of the btcUsdt pool, to identify what the Quoter is complaining about.
func TestProbeDecodeRevert(t *testing.T) {
	for _, sig := range []string{
		"UnexpectedRevertBytes(bytes)",
		"UnexpectedRevertBytes32(bytes32)",
		"QuoteSwap(uint256)",
		"PoolNotInitialized()",
		"PoolNotInitialized(bytes32)",
		"NoLiquidityToSwap()",
		"PoolManagerAlreadyUnlocked()",
		"NotPoolManagerError(address)",
		"UnlockFailed()",
		"CurrenciesOutOfOrderOrEqual()",
	} {
		h := crypto.Keccak256Hash([]byte(sig))
		t.Logf("%-42s → 0x%s", sig, common.Bytes2Hex(h[:4]))
	}

	rawCfg, err := os.ReadFile("../../../deploy/contracts.json")
	if err != nil {
		t.Fatal(err)
	}
	var cf struct {
		Pools struct {
			V4 map[string]struct {
				Currency0   string `json:"currency0"`
				Currency1   string `json:"currency1"`
				Fee         uint32 `json:"fee"`
				TickSpacing int32  `json:"tick_spacing"`
				Hooks       string `json:"hooks"`
			} `json:"v4"`
		} `json:"pools"`
	}
	if err := json.Unmarshal(rawCfg, &cf); err != nil {
		t.Fatal(err)
	}
	pc := cf.Pools.V4["btcUsdt"]
	data := make([]byte, 0, 32*5)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Currency0).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Currency1).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.Fee)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.TickSpacing)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Hooks).Bytes(), 32)...)
	t.Logf("btcUsdt poolId = 0x%s", common.Bytes2Hex(crypto.Keccak256Hash(data).Bytes()))
}

// TestProbeV4PoolLiquidity exercises the fixed ABI path (struct-param
// quoteExactInputSingle, selector 0xaa9d21cb) against every configured v4 pool.
// The deployed PoolManager does not expose getLiquidity, so this quotes 1 unit
// per pool: with the ABI now correct, a NotEnoughLiquidity revert is the
// quoter's own zero-liquidity check, not a caller-side encoding error.
func TestProbeV4PoolLiquidity(t *testing.T) {
	rpcURL := os.Getenv("SEPOLIA_RPC_URL")
	if rpcURL == "" {
		t.Skip("SEPOLIA_RPC_URL not set")
	}

	rawCfg, err := os.ReadFile("../../../deploy/contracts.json")
	if err != nil {
		t.Fatal(err)
	}
	var cf struct {
		Pools struct {
			V4 map[string]struct {
				Currency0   string `json:"currency0"`
				Currency1   string `json:"currency1"`
				Fee         uint32 `json:"fee"`
				TickSpacing int32  `json:"tick_spacing"`
				Hooks       string `json:"hooks"`
			} `json:"v4"`
		} `json:"pools"`
	}
	if err := json.Unmarshal(rawCfg, &cf); err != nil {
		t.Fatal(err)
	}

	rpc, err := ethclient.Dial(rpcURL)
	if err != nil {
		t.Fatal(err)
	}
	defer rpc.Close()

	quoterABI, err := abi.JSON(strings.NewReader(probeStructParamABI))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	quoter := common.HexToAddress(quoterV4Sepolia)

	for name, pc := range cf.Pools.V4 {
		poolKey := chain.V4PoolKey{
			Currency0:   common.HexToAddress(pc.Currency0),
			Currency1:   common.HexToAddress(pc.Currency1),
			Fee:         big.NewInt(int64(pc.Fee)),
			TickSpacing: big.NewInt(int64(pc.TickSpacing)),
			Hooks:       common.HexToAddress(pc.Hooks),
		}
		calldata, err := quoterABI.Pack("quoteExactInputSingle", probeQuoteParams{
			PoolKey:     poolKey,
			ZeroForOne:  true,
			ExactAmount: big.NewInt(1e18),
			HookData:    []byte{},
		})
		if err != nil {
			t.Fatal(err)
		}

		raw, err := rpc.CallContract(ctx, ethereum.CallMsg{To: &quoter, Data: calldata}, nil)
		if err != nil {
			t.Logf("%-8s quote FAILED: %v", name, err)
			if de, ok := err.(interface{ ErrorData() interface{} }); ok {
				t.Logf("%-8s revert data: %v", name, de.ErrorData())
			}
			continue
		}
		if len(raw) >= 64 {
			t.Logf("%-8s quote OK: amountOut=%s gasEstimate=%s", name,
				new(big.Int).SetBytes(raw[:32]), new(big.Int).SetBytes(raw[32:64]))
		} else {
			t.Logf("%-8s quote OK but unexpected return length %d", name, len(raw))
		}
	}
}
