package chain

// Issue #37: QuoteSwap must surface the pool's post-swap marginal price, not
// just the average execution price. QuoterV2's quoteExactInputSingle returns
// (uint256 amountOut, uint160 sqrtPriceX96After, uint32 initializedTicksCrossed,
// uint256 gasEstimate); sqrtPriceX96After is the pool's sqrtPriceX96 at the end
// of the simulated swap, so (sqrtPriceX96After / 2^96)^2 is the token1-per-token0
// price the pool LANDS on.

import (
	"context"
	"fmt"
	"math/big"
	"net/http/httptest"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
)

// v3QuoteRPC answers the eth_calls QuoteSwap makes: token0/token1/fee on the
// pool and quoteExactInputSingle on the quoter.
type v3QuoteRPC struct {
	t            *testing.T
	token0       common.Address
	token1       common.Address
	fee          uint32
	amountOut    *big.Int
	sqrtAfter    *big.Int
	ticksCrossed uint32
	gasEstimate  *big.Int
}

func (r *v3QuoteRPC) Call(_ context.Context, call map[string]any, _ string) (hexutil.Bytes, error) {
	r.t.Helper()

	dataHex, ok := call["data"].(string)
	if !ok {
		dataHex, ok = call["input"].(string)
	}
	if !ok {
		return nil, fmt.Errorf("eth_call missing data field")
	}

	data, err := hexutil.Decode(dataHex)
	if err != nil {
		return nil, fmt.Errorf("decode eth_call data: %w", err)
	}
	if len(data) < 4 {
		return nil, fmt.Errorf("eth_call data too short")
	}

	switch hexutil.Encode(data[:4]) {
	case hexutil.Encode(methodID(r.t, v3PoolABI, "token0")):
		return packMethodOutputs(r.t, v3PoolABI, "token0", r.token0), nil
	case hexutil.Encode(methodID(r.t, v3PoolABI, "token1")):
		return packMethodOutputs(r.t, v3PoolABI, "token1", r.token1), nil
	case hexutil.Encode(methodID(r.t, v3PoolABI, "fee")):
		return packMethodOutputs(r.t, v3PoolABI, "fee", big.NewInt(int64(r.fee))), nil
	case hexutil.Encode(methodID(r.t, v3QuoterV2ABI, "quoteExactInputSingle")):
		return packQuoterV2Return(r.t, r.amountOut, r.sqrtAfter, r.ticksCrossed, r.gasEstimate), nil
	default:
		return nil, fmt.Errorf("unexpected eth_call selector %s", hexutil.Encode(data[:4]))
	}
}

// packQuoterV2Return encodes QuoterV2's four static return words exactly as the
// deployed contract returns them, independent of how much of the return the
// keeper's ABI currently declares.
func packQuoterV2Return(t *testing.T, amountOut, sqrtPriceX96After *big.Int, ticksCrossed uint32, gasEstimate *big.Int) hexutil.Bytes {
	t.Helper()

	ret := make(hexutil.Bytes, 4*32)
	amountOut.FillBytes(ret[0:32])
	sqrtPriceX96After.FillBytes(ret[32:64])
	new(big.Int).SetUint64(uint64(ticksCrossed)).FillBytes(ret[64:96])
	gasEstimate.FillBytes(ret[96:128])
	return ret
}

// newQuoteTestClient serves api as an "eth" JSON-RPC service over an
// in-process HTTP server and returns a dialed ethclient; the server and the
// client are closed by t.Cleanup. Shared by the v3 and v4 marginal tests.
func newQuoteTestClient(t *testing.T, api any) *ethclient.Client {
	t.Helper()

	server := rpc.NewServer()
	if err := server.RegisterName("eth", api); err != nil {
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

func TestV3QuoteSwapMarginalPriceFromSqrtPriceAfter(t *testing.T) {
	pool := common.HexToAddress("0x00000000000000000000000000000000000000a1")
	token0 := common.HexToAddress("0x00000000000000000000000000000000000000b2")
	token1 := common.HexToAddress("0x00000000000000000000000000000000000000c3")
	quoter := common.HexToAddress("0x00000000000000000000000000000000000000d4")

	q96 := new(big.Int).Lsh(big.NewInt(1), 96)
	// A bit above 50*2^96, so a wrong formula (forgotten square, reciprocal
	// mix-up) cannot accidentally match.
	sqrtAfter := new(big.Int).Add(new(big.Int).Mul(big.NewInt(50), q96), big.NewInt(12345))
	amountOut := big.NewInt(1234567890123456789)

	rpcAPI := &v3QuoteRPC{
		t:            t,
		token0:       token0,
		token1:       token1,
		fee:          3000,
		amountOut:    amountOut,
		sqrtAfter:    sqrtAfter,
		ticksCrossed: 2,
		gasEstimate:  big.NewInt(150000),
	}
	client := NewV3Client(newQuoteTestClient(t, rpcAPI), common.Address{}, quoter, common.Address{})

	// Expected prices computed independently from sqrtAfter:
	// (sqrtAfter / 2^96)^2 is token1-per-token0.
	ratio := new(big.Float).SetPrec(256).Quo(
		new(big.Float).SetPrec(256).SetInt(sqrtAfter),
		new(big.Float).SetPrec(256).SetInt(q96))
	wantToken1PerToken0 := new(big.Float).SetPrec(256).Mul(ratio, ratio)
	wantToken0PerToken1 := new(big.Float).SetPrec(256).Quo(
		new(big.Float).SetPrec(256).SetInt(big.NewInt(1)),
		wantToken1PerToken0)

	ctx := context.Background()

	// token0 in, token1 out: marginal price is (sqrtAfter/2^96)^2 itself.
	quote, err := client.QuoteSwap(ctx, pool, token0, tokenAmount(1))
	if err != nil {
		t.Fatalf("QuoteSwap(token0 in) error = %v", err)
	}
	if quote.AmountOut.Cmp(amountOut) != 0 {
		t.Errorf("AmountOut = %s, want %s", quote.AmountOut, amountOut)
	}
	assertRelWithin(t, "MarginalPriceOutPerIn (token0 in)", quote.MarginalPriceOutPerIn, wantToken1PerToken0, big.NewFloat(1e-9))

	// token1 in, token0 out: marginal price is the reciprocal.
	quote, err = client.QuoteSwap(ctx, pool, token1, tokenAmount(1))
	if err != nil {
		t.Fatalf("QuoteSwap(token1 in) error = %v", err)
	}
	if quote.AmountOut.Cmp(amountOut) != 0 {
		t.Errorf("AmountOut = %s, want %s", quote.AmountOut, amountOut)
	}
	assertRelWithin(t, "MarginalPriceOutPerIn (token1 in)", quote.MarginalPriceOutPerIn, wantToken0PerToken1, big.NewFloat(1e-9))
}

// TestV3QuoterV2ABIReturnShape pins the QuoterV2 return ABI to the deployed
// contract's full four-value return (output-only ABI changes do not affect the
// function selector).
func TestV3QuoterV2ABIReturnShape(t *testing.T) {
	parsed := mustParseABI(t, v3QuoterV2ABI)

	method, ok := parsed.Methods["quoteExactInputSingle"]
	if !ok {
		t.Fatal("quoteExactInputSingle missing from v3QuoterV2ABI")
	}

	wantTypes := []string{"uint256", "uint160", "uint32", "uint256"}
	if len(method.Outputs) != len(wantTypes) {
		t.Fatalf("quoteExactInputSingle declares %d outputs, want %d (%v)", len(method.Outputs), len(wantTypes), wantTypes)
	}
	for i, want := range wantTypes {
		if got := method.Outputs[i].Type.String(); got != want {
			t.Errorf("output %d type = %s, want %s", i, got, want)
		}
	}

	// Pack the four return values and round-trip them through the decode
	// struct QuoteSwap uses.
	q96 := new(big.Int).Lsh(big.NewInt(1), 96)
	amountOut := big.NewInt(1234567890123456789)
	sqrtAfter := new(big.Int).Add(new(big.Int).Mul(big.NewInt(50), q96), big.NewInt(12345))
	ticksCrossed := uint32(2)
	gasEstimate := big.NewInt(150000)

	ret, err := method.Outputs.PackValues([]interface{}{amountOut, sqrtAfter, ticksCrossed, gasEstimate})
	if err != nil {
		t.Fatalf("pack return values: %v", err)
	}
	if len(ret) != 4*32 {
		t.Errorf("packed return length = %d, want %d (four static words)", len(ret), 4*32)
	}

	var out struct {
		AmountOut               *big.Int `abi:"amountOut"`
		SqrtPriceX96After       *big.Int `abi:"sqrtPriceX96After"`
		InitializedTicksCrossed uint32   `abi:"initializedTicksCrossed"`
		GasEstimate             *big.Int `abi:"gasEstimate"`
	}
	if err := parsed.UnpackIntoInterface(&out, "quoteExactInputSingle", ret); err != nil {
		t.Fatalf("unpack return values: %v", err)
	}
	if out.AmountOut.Cmp(amountOut) != 0 {
		t.Errorf("AmountOut = %s, want %s", out.AmountOut, amountOut)
	}
	if out.SqrtPriceX96After.Cmp(sqrtAfter) != 0 {
		t.Errorf("SqrtPriceX96After = %s, want %s", out.SqrtPriceX96After, sqrtAfter)
	}
	if out.InitializedTicksCrossed != ticksCrossed {
		t.Errorf("InitializedTicksCrossed = %d, want %d", out.InitializedTicksCrossed, ticksCrossed)
	}
	if out.GasEstimate.Cmp(gasEstimate) != 0 {
		t.Errorf("GasEstimate = %s, want %s", out.GasEstimate, gasEstimate)
	}
}

// assertRelWithin fails if got differs from want by more than the given
// relative tolerance. Exact decodes (v3's sqrtPriceX96After) use 1e-9; the
// v4 ε-probe's forward difference carries an inherent O(ε/(x+X)) bias, so it
// passes a looser tolerance.
func assertRelWithin(t *testing.T, label string, got, want, tol *big.Float) {
	t.Helper()

	if got == nil {
		t.Fatalf("%s is nil", label)
	}
	rel := new(big.Float).SetPrec(128).Quo(
		new(big.Float).SetPrec(128).Abs(new(big.Float).SetPrec(128).Sub(got, want)),
		want)
	if rel.Cmp(tol) > 0 {
		gotF, _ := got.Float64()
		wantF, _ := want.Float64()
		t.Errorf("%s = %.12f, want %.12f (relative diff %s > %s)", label, gotF, wantF, rel.Text('g', 6), tol.Text('g', 6))
	}
}
