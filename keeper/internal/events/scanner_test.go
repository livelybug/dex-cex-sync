package events

import (
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"dex-cex-sync/keeper/internal/db"
)

func TestProcessSwapLogStoresRecipientNotRouter(t *testing.T) {
	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	routerAddr := common.HexToAddress("0xeE567Fe1712Faf6149d80dA1E6934E354124CfE3")
	userAddr := common.HexToAddress("0x338cc641ef5c36b13a5425b25778e802b9cd51d3")
	poolAddr := common.HexToAddress("0xF12Ff16672469b6F8bc8EAF6179f231B752eCAd4")

	amount0In := new(big.Int).Mul(big.NewInt(100), big.NewInt(1e18))
	amount1Out := new(big.Int).Mul(big.NewInt(5000), big.NewInt(1e18))

	parsedABI, err := abi.JSON(strings.NewReader(v2PairEventABI))
	if err != nil {
		t.Fatalf("parse ABI: %v", err)
	}
	eventData, err := parsedABI.Events["Swap"].Inputs.NonIndexed().Pack(
		amount0In, big.NewInt(0), big.NewInt(0), amount1Out,
	)
	if err != nil {
		t.Fatalf("pack event data: %v", err)
	}

	// V2 Swap event: Topics[1]=sender(Router), Topics[2]=to(recipient)
	vLog := types.Log{
		Address: poolAddr,
		Topics: []common.Hash{
			V2SwapEventTopic,
			common.BytesToHash(routerAddr.Bytes()),
			common.BytesToHash(userAddr.Bytes()),
		},
		Data:   eventData,
		TxHash: common.HexToHash("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
	}
	scanner := &Scanner{store: store, eventABI: parsedABI}
	if err := scanner.processSwapLog(42, vLog); err != nil {
		t.Fatalf("processSwapLog: %v", err)
	}

	rows, err := store.QuerySwapEvents("")
	if err != nil {
		t.Fatalf("QuerySwapEvents: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 swap event, got %d", len(rows))
	}

	row := rows[0]
	if row.Sender == routerAddr.Hex() {
		t.Errorf("BUG REGRESSION: sender = Router %s; want user %s", routerAddr.Hex(), userAddr.Hex())
	}
	if row.Sender != userAddr.Hex() {
		t.Errorf("sender = %s, want %s", row.Sender, userAddr.Hex())
	}
	if row.Amount0In != amount0In.String() {
		t.Errorf("amount0_in = %s, want %s", row.Amount0In, amount0In.String())
	}
}
