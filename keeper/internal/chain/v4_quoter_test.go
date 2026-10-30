package chain

// Regression guard for issue #15 defect 2: v4QuoterABI must match the V4Quoter
// actually deployed on Sepolia (etherscan-verified source). The keeper
// previously packed the old flat-params signature (selector 0x6501a3ce), which
// the deployed Quoter does not implement — every V4 quote reverted.

import (
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
)

func TestV4QuoterABISelector(t *testing.T) {
	parsed, err := abi.JSON(strings.NewReader(v4QuoterABI))
	if err != nil {
		t.Fatalf("parse v4QuoterABI: %v", err)
	}

	method, ok := parsed.Methods["quoteExactInputSingle"]
	if !ok {
		t.Fatal("quoteExactInputSingle missing from v4QuoterABI")
	}

	// Selector of the struct-param signature quoteExactInputSingle(
	//   (address,address,uint24,int24,address),bool,uint128,bytes)
	// present in the deployed V4Quoter bytecode; the flat-params selector the
	// keeper used before is 0x6501a3ce and reverts on-chain.
	want := common.Hex2Bytes("aa9d21cb")
	if string(method.ID) != string(want) {
		t.Errorf("quoteExactInputSingle selector = 0x%x, want 0xaa9d21cb", method.ID)
	}
	if len(method.Inputs) != 1 || method.Inputs[0].Type.T != abi.TupleTy {
		t.Errorf("expected a single tuple input (QuoteExactSingleParams), got %v", method.Inputs)
	}
}

func TestV4QuoterABIPackAndUnpack(t *testing.T) {
	parsed, err := abi.JSON(strings.NewReader(v4QuoterABI))
	if err != nil {
		t.Fatalf("parse v4QuoterABI: %v", err)
	}

	key := V4PoolKey{
		Currency0:   common.HexToAddress("0x0000000000000000000000000000000000000001"),
		Currency1:   common.HexToAddress("0x0000000000000000000000000000000000000002"),
		Fee:         big.NewInt(3000),
		TickSpacing: big.NewInt(60),
		Hooks:       common.HexToAddress("0x0000000000000000000000000000000000000000"),
	}
	quoteParams := struct {
		PoolKey     V4PoolKey
		ZeroForOne  bool
		ExactAmount *big.Int
		HookData    []byte
	}{key, true, big.NewInt(1e18), []byte{}}

	calldata, err := parsed.Pack("quoteExactInputSingle", quoteParams)
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if len(calldata) != 4+10*32 { // selector + arg offset + tuple: 5-word key + bool + uint128 + bytes offset + bytes length
		t.Errorf("packed calldata length = %d, want %d", len(calldata), 4+10*32)
	}

	// The deployed V4Quoter returns (uint256 amountOut, uint256 gasEstimate).
	amountOut, gasEstimate := big.NewInt(123456789), big.NewInt(424242)
	args := parsed.Methods["quoteExactInputSingle"].Outputs
	ret, err := args.PackValues([]interface{}{amountOut, gasEstimate})
	if err != nil {
		t.Fatalf("pack return values: %v", err)
	}

	var out struct {
		AmountOut   *big.Int
		GasEstimate *big.Int
	}
	if err := parsed.UnpackIntoInterface(&out, "quoteExactInputSingle", ret); err != nil {
		t.Fatalf("unpack return values: %v", err)
	}
	if out.AmountOut.Cmp(amountOut) != 0 || out.GasEstimate.Cmp(gasEstimate) != 0 {
		t.Errorf("unpacked (%s, %s), want (%s, %s)", out.AmountOut, out.GasEstimate, amountOut, gasEstimate)
	}
}
