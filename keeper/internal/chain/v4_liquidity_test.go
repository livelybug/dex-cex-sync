package chain

// Tests for V4Client.GetLiquidity, the LiquidityReader capability added for
// issue #16. The draft-era Sepolia PoolManager exposes no getLiquidity(bytes32)
// view, so liquidity is read via extsload at
// keccak256(poolId || bytes32(uint256(6))) + V4PoolStateLiquiditySlotOffset.
// The committed forensic probe (debug/repro-v4-liquidity) previously read
// offset +1 — feeGrowthGlobal, not liquidity.

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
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
