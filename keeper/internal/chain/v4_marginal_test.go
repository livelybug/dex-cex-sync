package chain

// Issue #37: V4Client.QuoteSwap must surface the pool's post-swap marginal
// price, not just the average execution price. The draft-era Sepolia V4Quoter
// returns only (amountOut, gasEstimate) — no post-swap state — so the marginal
// is estimated by a second ε-larger quote: marginal ≈ (out(X+ε) − out(X))/ε.

import (
	"context"
	"fmt"
	"math/big"
	"reflect"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// v4QuoteCall is one recorded quoteExactInputSingle eth_call.
type v4QuoteCall struct {
	data []byte
	to   common.Address
}

// v4QuoteRPC answers the eth_calls V4Client.QuoteSwap makes — only
// quoteExactInputSingle on the quoter address (QuoteSwap reads no pool state)
// — modeling a constant-product pool: out(X) = y·X/(x+X) (integer floor),
// whose true post-swap marginal is the closed form x·y/(x+X)².
type v4QuoteRPC struct {
	t          *testing.T
	reserveIn  *big.Int // x: currency0 (tokenIn) reserve
	reserveOut *big.Int // y: currency1 (tokenOut) reserve
	failAbove  *big.Int // when set, calls with exactAmount > failAbove error
	calls      []v4QuoteCall
}

func (r *v4QuoteRPC) Call(_ context.Context, call map[string]any, _ string) (hexutil.Bytes, error) {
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

	if string(data[:4]) != string(methodID(r.t, v4QuoterABI, "quoteExactInputSingle")) {
		return nil, fmt.Errorf("unexpected eth_call selector %s", hexutil.Encode(data[:4]))
	}

	rec := v4QuoteCall{data: data}
	if to, ok := call["to"].(string); ok {
		rec.to = common.HexToAddress(to)
	}
	r.calls = append(r.calls, rec)

	_, _, exactAmount := decodeV4QuoteCall(r.t, data)
	if r.failAbove != nil && exactAmount.Cmp(r.failAbove) > 0 {
		return nil, fmt.Errorf("quote reverted: exactAmount %s too large", exactAmount)
	}

	out := new(big.Int).Quo(
		new(big.Int).Mul(r.reserveOut, exactAmount),
		new(big.Int).Add(r.reserveIn, exactAmount))
	return packMethodOutputs(r.t, v4QuoterABI, "quoteExactInputSingle", out, big.NewInt(150000)), nil
}

// decodeV4QuoteCall decodes a quoteExactInputSingle calldata with the
// package's own quoter ABI, reflecting into the params tuple.
func decodeV4QuoteCall(t *testing.T, data []byte) (key V4PoolKey, zeroForOne bool, exactAmount *big.Int) {
	t.Helper()

	parsed := mustParseABI(t, v4QuoterABI)
	args, err := parsed.Methods["quoteExactInputSingle"].Inputs.Unpack(data[4:])
	if err != nil {
		t.Fatalf("unpack quote calldata: %v", err)
	}

	params := reflect.ValueOf(args[0])
	keyVal := params.FieldByName("PoolKey")

	var ok bool
	if key.Currency0, ok = keyVal.FieldByName("Currency0").Interface().(common.Address); !ok {
		t.Fatalf("poolKey.Currency0 type = %T, want common.Address", keyVal.FieldByName("Currency0").Interface())
	}
	if key.Currency1, ok = keyVal.FieldByName("Currency1").Interface().(common.Address); !ok {
		t.Fatalf("poolKey.Currency1 type = %T, want common.Address", keyVal.FieldByName("Currency1").Interface())
	}
	if key.Fee, ok = keyVal.FieldByName("Fee").Interface().(*big.Int); !ok {
		t.Fatalf("poolKey.Fee type = %T, want *big.Int", keyVal.FieldByName("Fee").Interface())
	}
	if key.TickSpacing, ok = keyVal.FieldByName("TickSpacing").Interface().(*big.Int); !ok {
		t.Fatalf("poolKey.TickSpacing type = %T, want *big.Int", keyVal.FieldByName("TickSpacing").Interface())
	}
	if key.Hooks, ok = keyVal.FieldByName("Hooks").Interface().(common.Address); !ok {
		t.Fatalf("poolKey.Hooks type = %T, want common.Address", keyVal.FieldByName("Hooks").Interface())
	}
	if zeroForOne, ok = params.FieldByName("ZeroForOne").Interface().(bool); !ok {
		t.Fatalf("zeroForOne type = %T, want bool", params.FieldByName("ZeroForOne").Interface())
	}
	if exactAmount, ok = params.FieldByName("ExactAmount").Interface().(*big.Int); !ok {
		t.Fatalf("exactAmount type = %T, want *big.Int", params.FieldByName("ExactAmount").Interface())
	}
	return key, zeroForOne, exactAmount
}

// sameV4PoolKey compares pool keys by value (V4PoolKey holds *big.Int fields,
// so == would compare pointers).
func sameV4PoolKey(a, b V4PoolKey) bool {
	return a.Currency0 == b.Currency0 &&
		a.Currency1 == b.Currency1 &&
		a.Fee.Cmp(b.Fee) == 0 &&
		a.TickSpacing.Cmp(b.TickSpacing) == 0 &&
		a.Hooks == b.Hooks
}

// marginalProbeFixture is the shared setup of the two QuoteSwap marginal
// tests: fake contract addresses, one pool key, and constant-product reserves.
type marginalProbeFixture struct {
	poolManager, quoter, swapRouter, poolID common.Address
	tokenIn                                 common.Address
	poolKey                                 V4PoolKey
	x, y, X                                 *big.Int
}

// newMarginalProbeFixture builds the fixture: tokenIn is currency0, its
// counterparty currency1; reserves x (in) = 2^60 wei, y (out) = 2^80 wei,
// swap size X = 2^56 wei (~incident scale, X ≈ x/16).
func newMarginalProbeFixture() marginalProbeFixture {
	tokenIn := common.HexToAddress("0x00000000000000000000000000000000000000f6")  // currency0
	tokenOut := common.HexToAddress("0x0000000000000000000000000000000000000017") // currency1
	return marginalProbeFixture{
		poolManager: common.HexToAddress("0x00000000000000000000000000000000000000e8"),
		quoter:      common.HexToAddress("0x00000000000000000000000000000000000000e9"),
		swapRouter:  common.HexToAddress("0x00000000000000000000000000000000000000ea"),
		poolID:      common.HexToAddress("0x00000000000000000000000000000000000000f0"),
		tokenIn:     tokenIn,
		poolKey: V4PoolKey{
			Currency0:   tokenIn,
			Currency1:   tokenOut,
			Fee:         big.NewInt(3000),
			TickSpacing: big.NewInt(60),
			Hooks:       common.Address{},
		},
		x: new(big.Int).Lsh(big.NewInt(1), 60),
		y: new(big.Int).Lsh(big.NewInt(1), 80),
		X: new(big.Int).Lsh(big.NewInt(1), 56),
	}
}

func TestV4QuoteSwapMarginalPriceFromDeltaQuote(t *testing.T) {
	fx := newMarginalProbeFixture()

	// Constant-product reserves (see newMarginalProbeFixture): the
	// forward-difference bias is ε/(x+X+ε) ≈ 1.4e-5 — well inside the
	// 0.1% window below — while Δout = marginal·ε ≈ 4e21 wei dwarfs the
	// ≤2-wei total floor error of the two out() evaluations.
	rpcAPI := &v4QuoteRPC{t: t, reserveIn: fx.x, reserveOut: fx.y}
	client := NewV4Client(newQuoteTestClient(t, rpcAPI), fx.poolManager, fx.quoter, fx.swapRouter,
		map[common.Address]V4PoolKey{fx.poolID: fx.poolKey})

	quote, err := client.QuoteSwap(context.Background(), fx.poolID, fx.tokenIn, fx.X)
	if err != nil {
		t.Fatalf("QuoteSwap() error = %v", err)
	}

	// AmountOut must be the mock's out(X) = y·X/(x+X), floored.
	wantOut := new(big.Int).Quo(new(big.Int).Mul(fx.y, fx.X), new(big.Int).Add(fx.x, fx.X))
	if quote.AmountOut.Cmp(wantOut) != 0 {
		t.Errorf("AmountOut = %s, want mock out(X) = %s", quote.AmountOut, wantOut)
	}

	// (a) Marginal price within 0.1% of the true closed form x·y/(x+X)²,
	// computed independently here.
	wantMarginal := new(big.Float).SetPrec(256).Quo(
		new(big.Float).SetPrec(256).SetInt(new(big.Int).Mul(fx.x, fx.y)),
		new(big.Float).SetPrec(256).SetInt(new(big.Int).Exp(new(big.Int).Add(fx.x, fx.X), big.NewInt(2), nil)))
	assertRelWithin(t, "MarginalPriceOutPerIn", quote.MarginalPriceOutPerIn, wantMarginal, big.NewFloat(1e-3))

	// (b) exactly two quote calls: the main quote and the ε-probe.
	if len(rpcAPI.calls) != 2 {
		t.Fatalf("quoteExactInputSingle called %d times, want 2 (main + ε-probe)", len(rpcAPI.calls))
	}
	for i, call := range rpcAPI.calls {
		if call.to != fx.quoter {
			t.Errorf("call %d eth_call target = %s, want quoter %s", i, call.to.Hex(), fx.quoter.Hex())
		}
	}

	// (c) the probe calldata: exactAmount == X + max(1, X>>12) and the same
	// poolKey/zeroForOne as the main call.
	mainKey, mainZeroForOne, mainAmount := decodeV4QuoteCall(t, rpcAPI.calls[0].data)
	if mainAmount.Cmp(fx.X) != 0 {
		t.Errorf("main quote exactAmount = %s, want %s", mainAmount, fx.X)
	}
	if !sameV4PoolKey(mainKey, fx.poolKey) {
		t.Errorf("main quote poolKey = %+v, want %+v", mainKey, fx.poolKey)
	}
	if !mainZeroForOne {
		t.Errorf("main quote zeroForOne = false, want true (currency0 in)")
	}

	epsilon := new(big.Int).Rsh(fx.X, 12)
	if epsilon.Sign() == 0 {
		epsilon = big.NewInt(1)
	}
	probeKey, probeZeroForOne, probeAmount := decodeV4QuoteCall(t, rpcAPI.calls[1].data)
	if want := new(big.Int).Add(fx.X, epsilon); probeAmount.Cmp(want) != 0 {
		t.Errorf("probe exactAmount = %s, want %s (X + max(1, X>>12))", probeAmount, want)
	}
	if !sameV4PoolKey(probeKey, mainKey) {
		t.Errorf("probe poolKey = %+v, want the main call's %+v", probeKey, mainKey)
	}
	if probeZeroForOne != mainZeroForOne {
		t.Errorf("probe zeroForOne = %v, want the main call's %v", probeZeroForOne, mainZeroForOne)
	}
}

func TestV4QuoteSwapMarginalProbeFailureFallsBackToNil(t *testing.T) {
	fx := newMarginalProbeFixture()

	// The probe (exactAmount = X + X>>12 > X) reverts; the main quote at X
	// must still succeed.
	rpcAPI := &v4QuoteRPC{t: t, reserveIn: fx.x, reserveOut: fx.y, failAbove: fx.X}
	client := NewV4Client(newQuoteTestClient(t, rpcAPI), fx.poolManager, fx.quoter, fx.swapRouter,
		map[common.Address]V4PoolKey{fx.poolID: fx.poolKey})

	quote, err := client.QuoteSwap(context.Background(), fx.poolID, fx.tokenIn, fx.X)
	if err != nil {
		t.Fatalf("QuoteSwap() error = %v, want nil (a failed probe must not fail the quote)", err)
	}

	wantOut := new(big.Int).Quo(new(big.Int).Mul(fx.y, fx.X), new(big.Int).Add(fx.x, fx.X))
	if quote.AmountOut.Cmp(wantOut) != 0 {
		t.Errorf("AmountOut = %s, want mock out(X) = %s", quote.AmountOut, wantOut)
	}
	if quote.MarginalPriceOutPerIn != nil {
		t.Errorf("MarginalPriceOutPerIn = %v, want nil after failed probe", quote.MarginalPriceOutPerIn)
	}
	if len(rpcAPI.calls) != 2 {
		t.Errorf("quoteExactInputSingle called %d times, want 2 (main + failed probe)", len(rpcAPI.calls))
	}
}
