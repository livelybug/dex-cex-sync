package chain

// Regression guard for issue #16 (contract row C16): the deployed draft-era
// Sepolia PoolManager 0xE03A1074c86CFeDd5C142C4F04F1a1536e203543 treats a
// NEGATIVE amountSpecified as exact-INPUT and a POSITIVE one as exact-OUTPUT
// (fork-measured on the real bytecode by
// contracts/scripts/e2e-fork-v4-swap.ts). V4 ExecuteSwap receives amountIn
// from quoteExactInputSingle — an exact-input quantity — so the packed
// executeSwap calldata must carry it negated. Before the fix the keeper
// packed it positive and live corrections would have executed exact-output
// swaps with mis-sized amounts.

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
)

// v4ExecuteSwapArgs holds the decoded scalar arguments of a packed
// V4SwapRouter.executeSwap call.
type v4ExecuteSwapArgs struct {
	zeroForOne        bool
	amountSpecified   *big.Int
	sqrtPriceLimitX96 *big.Int
	amountOutMinimum  *big.Int
}

// decodeV4ExecuteSwap verifies the executeSwap selector and unpacks the scalar
// args from raw calldata. It works for both eth_estimateGas payloads and
// signed transaction data — both carry the same packed executeSwap bytes.
func decodeV4ExecuteSwap(t *testing.T, data []byte) v4ExecuteSwapArgs {
	t.Helper()

	parsed := mustParseABI(t, v4SwapRouterABI)
	if len(data) < 4 {
		t.Fatalf("executeSwap calldata too short: %d bytes", len(data))
	}
	if want := parsed.Methods["executeSwap"].ID; string(data[:4]) != string(want) {
		t.Fatalf("executeSwap selector = %s, want %s", hexutil.Encode(data[:4]), hexutil.Encode(want))
	}

	unpacked, err := parsed.Methods["executeSwap"].Inputs.Unpack(data[4:])
	if err != nil {
		t.Fatalf("unpack executeSwap args: %v", err)
	}
	if len(unpacked) != 5 {
		t.Fatalf("executeSwap arg count = %d, want 5", len(unpacked))
	}

	var args v4ExecuteSwapArgs
	var ok bool
	if args.zeroForOne, ok = unpacked[1].(bool); !ok {
		t.Fatalf("zeroForOne type = %T, want bool", unpacked[1])
	}
	if args.amountSpecified, ok = unpacked[2].(*big.Int); !ok {
		t.Fatalf("amountSpecified type = %T, want *big.Int", unpacked[2])
	}
	if args.sqrtPriceLimitX96, ok = unpacked[3].(*big.Int); !ok {
		t.Fatalf("sqrtPriceLimitX96 type = %T, want *big.Int", unpacked[3])
	}
	if args.amountOutMinimum, ok = unpacked[4].(*big.Int); !ok {
		t.Fatalf("amountOutMinimum type = %T, want *big.Int", unpacked[4])
	}
	return args
}

// v4Sign* are the dummy V4 addresses and pool key shared by the two sign
// guards below; the tests differ only in RPC nonce, swap arguments, and the
// assertions they pin.
var (
	v4SignPoolManager = common.HexToAddress("0x00000000000000000000000000000000000000e8")
	v4SignQuoter      = common.HexToAddress("0x00000000000000000000000000000000000000e9")
	v4SignSwapRouter  = common.HexToAddress("0x00000000000000000000000000000000000000ea")
	v4SignPoolID      = common.HexToAddress("0x00000000000000000000000000000000000000f0")
	v4SignToken0      = common.HexToAddress("0x00000000000000000000000000000000000000f6")
	v4SignToken1      = common.HexToAddress("0x0000000000000000000000000000000000000017")

	v4SignPoolKeys = map[common.Address]V4PoolKey{
		v4SignPoolID: {
			Currency0:   v4SignToken0,
			Currency1:   v4SignToken1,
			Fee:         big.NewInt(3000),
			TickSpacing: big.NewInt(60),
			Hooks:       common.Address{},
		},
	}
)

// newV4SignClient builds the scaffolding both sign guards share: a fake RPC
// with the given nonce, a throwaway signing key, and a Sepolia-configured
// transactor over the dummy V4 addresses above.
func newV4SignClient(t *testing.T, nonce uint64) (*V4Client, *executeSwapRPC) {
	t.Helper()

	rpcAPI := &executeSwapRPC{
		t:        t,
		gasLimit: 26000,
		nonce:    nonce,
	}
	rpcClient := newRPCBackedEthClient(t, rpcAPI)

	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	client := NewV4Client(rpcClient, v4SignPoolManager, v4SignQuoter, v4SignSwapRouter, v4SignPoolKeys)
	client.ConfigureTransactor(privateKey, big.NewInt(11155111))
	return client, rpcAPI
}

// TestV4SwapSignExactInputNegated drives ExecuteSwap through the fake RPC and
// decodes the calldata submitted with eth_estimateGas: amountSpecified must be
// strictly negative and exactly -amountIn for a positive amountIn.
func TestV4SwapSignExactInputNegated(t *testing.T) {
	client, rpcAPI := newV4SignClient(t, 13)

	amountIn := tokenAmount(1)
	if _, err := client.ExecuteSwap(context.Background(), v4SignPoolID, v4SignToken0, amountIn, nil); err != nil {
		t.Fatalf("ExecuteSwap() error = %v", err)
	}

	if rpcAPI.estimateData == nil {
		t.Fatal("expected eth_estimateGas calldata to be captured")
	}
	args := decodeV4ExecuteSwap(t, rpcAPI.estimateData)
	if args.amountSpecified.Sign() >= 0 {
		t.Fatalf("amountSpecified = %s, want strictly negative (exact-input)", args.amountSpecified)
	}
	if want := new(big.Int).Neg(amountIn); args.amountSpecified.Cmp(want) != 0 {
		t.Fatalf("amountSpecified = %s, want %s (negated amountIn)", args.amountSpecified, want)
	}
}

// TestV4SwapSignIndependentlyComputed repeats the strict sign assertion with an
// independently chosen amount and the opposite swap direction, decoding the
// signed transaction data instead of the estimateGas payload, and additionally
// pins the other packed fields so the sign fix cannot damage them.
func TestV4SwapSignIndependentlyComputed(t *testing.T) {
	client, rpcAPI := newV4SignClient(t, 17)

	// tokenIn = currency1, so the swap runs oneForZero (zeroForOne=false).
	amountIn := big.NewInt(123456789012345678)
	minAmountOut := big.NewInt(42)
	if _, err := client.ExecuteSwap(context.Background(), v4SignPoolID, v4SignToken1, amountIn, minAmountOut); err != nil {
		t.Fatalf("ExecuteSwap() error = %v", err)
	}

	// The negation must not mutate the caller's amountIn (big.Int aliasing).
	if want := big.NewInt(123456789012345678); amountIn.Cmp(want) != 0 {
		t.Fatalf("amountIn mutated: %s, want %s", amountIn, want)
	}

	if rpcAPI.sentTx == nil {
		t.Fatal("expected raw transaction to be sent")
	}
	args := decodeV4ExecuteSwap(t, rpcAPI.sentTx.Data())
	if args.amountSpecified.Sign() >= 0 {
		t.Fatalf("amountSpecified = %s, want strictly negative (exact-input)", args.amountSpecified)
	}
	if want := new(big.Int).Neg(amountIn); args.amountSpecified.Cmp(want) != 0 {
		t.Fatalf("amountSpecified = %s, want %s (negated amountIn)", args.amountSpecified, want)
	}
	if args.zeroForOne {
		t.Fatal("zeroForOne = true, want false (tokenIn is currency1)")
	}
	if want := maxSqrtRatioMinusOne(); args.sqrtPriceLimitX96.Cmp(want) != 0 {
		t.Fatalf("sqrtPriceLimitX96 = %s, want %s", args.sqrtPriceLimitX96, want)
	}
	if args.amountOutMinimum.Cmp(minAmountOut) != 0 {
		t.Fatalf("amountOutMinimum = %s, want %s", args.amountOutMinimum, minAmountOut)
	}
}
