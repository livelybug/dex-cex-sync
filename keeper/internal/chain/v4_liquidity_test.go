package chain

// Tests for V4Client.GetLiquidity, the LiquidityReader capability added for
// issue #16. The draft-era Sepolia PoolManager exposes no getLiquidity(bytes32)
// view, so liquidity is read via extsload at
// keccak256(poolId || bytes32(uint256(6))) + V4PoolStateLiquiditySlotOffset.
// The committed forensic probe (debug/repro-v4-liquidity) previously read
// offset +1 — feeGrowthGlobal, not liquidity.

import (
	"context"
	"fmt"
	"math/big"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
)

func TestV4GetLiquiditySlotDerivation(t *testing.T) {
	// Foreign pool on the deployed Sepolia PoolManager; base slot precomputed
	// with the same keccak256(poolId || bytes32(uint256(6))) formula (cast keccak).
	poolId := common.HexToHash("0x2a4135ca6fc4144db6d96958880cb8dd0c12850fe9b6ec2346d589ad7ddd1c37")
	wantBase := common.HexToHash("0x25176be66374e14cbc4a353bff11c16d795612d9379ed4ec884fdbb8258fdc40")
	// wantBase + 3, precomputed independently of the helper's own arithmetic.
	wantLiquidity := common.HexToHash("0x25176be66374e14cbc4a353bff11c16d795612d9379ed4ec884fdbb8258fdc43")

	if got := poolStateSlot(poolId, 0); got != wantBase {
		t.Errorf("poolStateSlot(offset 0) = %s, want %s", got.Hex(), wantBase.Hex())
	}
	if got := poolStateSlot(poolId, V4PoolStateLiquiditySlotOffset); got != wantLiquidity {
		t.Errorf("poolStateSlot(offset %d) = %s, want %s", V4PoolStateLiquiditySlotOffset, got.Hex(), wantLiquidity.Hex())
	}
}

func TestV4GetLiquidityUnknownPool(t *testing.T) {
	client := NewV4Client(nil, common.Address{}, common.Address{}, common.Address{}, nil)

	_, err := client.GetLiquidity(context.Background(), common.HexToAddress("0x000000000000000000000000000000000000dead"))
	if err == nil {
		t.Fatal("GetLiquidity on unknown pool: got nil error, want 'no pool key'")
	}
	if !strings.Contains(err.Error(), "no pool key") {
		t.Errorf("GetLiquidity error = %q, want it to contain 'no pool key'", err.Error())
	}
}

func TestV4GetLiquidityWordParsing(t *testing.T) {
	maxUint128 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))
	rep, _ := new(big.Int).SetString("123456789012345678901234567", 10)

	// Upper 128 bits set (garbage above the uint128 width), low byte 0x2a.
	dirty := make([]byte, 32)
	copy(dirty, common.Hex2Bytes("ffffffffffffffffffffffffffffffff"))
	dirty[31] = 0x2a

	tests := []struct {
		name string
		word []byte
		want *big.Int
	}{
		{"zero word", make([]byte, 32), big.NewInt(0)},
		{"bits above 128 masked off", dirty, big.NewInt(0x2a)},
		{"representative uint128 round-trips", common.LeftPadBytes(rep.Bytes(), 32), rep},
		{"max uint128 round-trips", common.LeftPadBytes(maxUint128.Bytes(), 32), maxUint128},
	}
	for _, tt := range tests {
		if got := liquidityFromStateWord(tt.word); got.Cmp(tt.want) != 0 {
			t.Errorf("%s: liquidityFromStateWord = %s, want %s", tt.name, got, tt.want)
		}
	}
}

// extsloadABIJSON mirrors the ABI literal used by V4Client.readPoolStateSlot;
// it is declared separately here so the test pins the selector on its own.
const extsloadABIJSON = `[{"inputs":[{"internalType":"bytes32","name":"slot","type":"bytes32"}],"name":"extsload","outputs":[{"internalType":"bytes32","name":"","type":"bytes32"}],"stateMutability":"view","type":"function"}]`

// extsloadRPC is a fake eth backend that captures the calldata (and target) of
// the eth_call GetLiquidity makes and answers it with a canned 32-byte word.
// newRPCBackedEthClient (execute_test.go) cannot be reused for this: it is
// hard-wired to *executeSwapRPC, whose Call rejects every selector but
// token0/token1/fee — so this file mirrors that helper instead.
type extsloadRPC struct {
	t        *testing.T
	result   hexutil.Bytes
	callData []byte
	callTo   common.Address
}

func (r *extsloadRPC) Call(_ context.Context, call map[string]any, _ string) (hexutil.Bytes, error) {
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
	r.callData = data
	if to, ok := call["to"].(string); ok {
		r.callTo = common.HexToAddress(to)
	}
	return r.result, nil
}

// newExtsloadEthClient mirrors newRPCBackedEthClient (execute_test.go) for the
// extsload fake.
func newExtsloadEthClient(t *testing.T, api *extsloadRPC) *ethclient.Client {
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

// TestV4GetLiquidityExtsloadCalldata drives GetLiquidity through a fake RPC
// and inspects the eth_call payload actually sent on the wire: the selector
// must be extsload(bytes32) and its argument must be the Pool.State.liquidity
// slot, keccak256(abi.encodePacked(poolId, bytes32(uint256(6)))) + 3. That +3
// is the heart of the issue-#16 fix: offset +1 is feeGrowthGlobal — exactly
// what the pre-fix forensic probe misread — and a wrong offset returns
// nonzero garbage that sails past the liquidity > 0 startup guard. The
// expected slot is derived entirely independently of poolStateSlot: poolId is
// a constant precomputed out-of-band with cast keccak over abi.encode of the
// pool key, the base hash is recomputed here, and the offset is the literal 3
// (not V4PoolStateLiquiditySlotOffset, so retargeting the constant alone
// cannot make this test lie).
func TestV4GetLiquidityExtsloadCalldata(t *testing.T) {
	poolManager := common.HexToAddress("0x00000000000000000000000000000000000000e8")
	poolAddr := common.HexToAddress("0x00000000000000000000000000000000000000f0")
	poolKey := V4PoolKey{
		Currency0:   common.HexToAddress("0x00000000000000000000000000000000000000f6"),
		Currency1:   common.HexToAddress("0x0000000000000000000000000000000000000017"),
		Fee:         big.NewInt(3000),
		TickSpacing: big.NewInt(60),
		Hooks:       common.Address{},
	}

	// Canned storage word: junk in the high 128 bits, a representative uint128
	// below — GetLiquidity must return exactly the masked low value.
	rep, _ := new(big.Int).SetString("123456789012345678901234567", 10)
	word := append(common.Hex2Bytes("deadbeefdeadbeefdeadbeefdeadbeef"), common.LeftPadBytes(rep.Bytes(), 16)...)

	rpcAPI := &extsloadRPC{t: t, result: word}
	rpcClient := newExtsloadEthClient(t, rpcAPI)

	client := NewV4Client(rpcClient, poolManager, common.Address{}, common.Address{},
		map[common.Address]V4PoolKey{poolAddr: poolKey})

	liquidity, err := client.GetLiquidity(context.Background(), poolAddr)
	if err != nil {
		t.Fatalf("GetLiquidity() error = %v", err)
	}

	if rpcAPI.callData == nil {
		t.Fatal("expected an eth_call to be captured")
	}
	data := rpcAPI.callData

	parsed := mustParseABI(t, extsloadABIJSON)
	if want := parsed.Methods["extsload"].ID; string(data[:4]) != string(want) {
		t.Fatalf("eth_call selector = %s, want extsload(bytes32) %s", hexutil.Encode(data[:4]), hexutil.Encode(want))
	}

	unpacked, err := parsed.Methods["extsload"].Inputs.Unpack(data[4:])
	if err != nil {
		t.Fatalf("unpack extsload slot arg: %v", err)
	}
	gotSlot, ok := unpacked[0].([32]byte)
	if !ok {
		t.Fatalf("extsload arg type = %T, want [32]byte", unpacked[0])
	}

	poolId := common.HexToHash("0xbf726674254d040f6c07443d9b44e82aeeed74a7be7acbfe1dedd73a1a57515b")
	base := crypto.Keccak256Hash(append(poolId.Bytes(), common.BigToHash(big.NewInt(6)).Bytes()...))
	wantSlot := common.BigToHash(new(big.Int).Add(base.Big(), big.NewInt(3)))
	if common.Hash(gotSlot) != wantSlot {
		t.Fatalf("extsload slot = %s, want %s (keccak256(poolId,bytes32(uint256(6)))+3)",
			common.Hash(gotSlot).Hex(), wantSlot.Hex())
	}

	if rpcAPI.callTo != poolManager {
		t.Fatalf("eth_call target = %s, want PoolManager %s", rpcAPI.callTo.Hex(), poolManager.Hex())
	}
	if liquidity.Cmp(rep) != 0 {
		t.Fatalf("GetLiquidity = %s, want low-128-bits-masked %s", liquidity, rep)
	}
}
