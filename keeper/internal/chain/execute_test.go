package chain

import (
	"context"
	"fmt"
	"math/big"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
)

type executeSwapRPC struct {
	t            *testing.T
	token0       common.Address
	token1       common.Address
	fee          uint32
	gasLimit     uint64
	nonce        uint64
	sentTx       *types.Transaction
	estimateData []byte // calldata captured from the eth_estimateGas request
}

func (r *executeSwapRPC) Call(_ context.Context, call map[string]any, _ string) (hexutil.Bytes, error) {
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
	case hexutil.Encode(methodID(r.t, v2PairABI, "token0")), hexutil.Encode(methodID(r.t, v3PoolABI, "token0")):
		return packMethodOutputs(r.t, v2PairABI, "token0", r.token0), nil
	case hexutil.Encode(methodID(r.t, v2PairABI, "token1")), hexutil.Encode(methodID(r.t, v3PoolABI, "token1")):
		return packMethodOutputs(r.t, v2PairABI, "token1", r.token1), nil
	case hexutil.Encode(methodID(r.t, v3PoolABI, "fee")):
		return packMethodOutputs(r.t, v3PoolABI, "fee", big.NewInt(int64(r.fee))), nil
	default:
		return nil, fmt.Errorf("unexpected eth_call selector %s", hexutil.Encode(data[:4]))
	}
}

func (r *executeSwapRPC) EstimateGas(_ context.Context, call map[string]any) (hexutil.Uint64, error) {
	dataHex, ok := call["data"].(string)
	if !ok {
		dataHex, ok = call["input"].(string)
	}
	if ok {
		if data, err := hexutil.Decode(dataHex); err == nil {
			r.estimateData = data
		}
	}
	return hexutil.Uint64(r.gasLimit), nil
}

func (r *executeSwapRPC) GetTransactionCount(_ context.Context, _ common.Address, _ string) (hexutil.Uint64, error) {
	return hexutil.Uint64(r.nonce), nil
}

func (r *executeSwapRPC) SendRawTransaction(_ context.Context, raw hexutil.Bytes) (common.Hash, error) {
	var tx types.Transaction
	if err := tx.UnmarshalBinary(raw); err != nil {
		return common.Hash{}, fmt.Errorf("unmarshal raw tx: %w", err)
	}
	r.sentTx = &tx
	return tx.Hash(), nil
}

func TestV2ExecuteSwapConfiguredTransactorSendsSignedTransaction(t *testing.T) {
	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000a1")
	tokenIn := common.HexToAddress("0x00000000000000000000000000000000000000b2")
	tokenOut := common.HexToAddress("0x00000000000000000000000000000000000000c3")
	router := common.HexToAddress("0x00000000000000000000000000000000000000d4")

	rpcAPI := &executeSwapRPC{
		t:        t,
		token0:   tokenIn,
		token1:   tokenOut,
		gasLimit: 21000,
		nonce:    7,
	}
	rpcClient := newRPCBackedEthClient(t, rpcAPI)

	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	fromAddr := crypto.PubkeyToAddress(privateKey.PublicKey)

	client := NewV2Client(rpcClient, common.Address{}, router)
	client.ConfigureTransactor(privateKey, big.NewInt(11155111))

	tx, err := client.ExecuteSwap(context.Background(), poolAddress, tokenIn, tokenAmount(2), tokenAmount(3))
	if err != nil {
		t.Fatalf("ExecuteSwap() error = %v", err)
	}
	if tx == nil {
		t.Fatal("ExecuteSwap() returned nil tx")
	}
	if rpcAPI.sentTx == nil {
		t.Fatal("expected raw transaction to be sent")
	}
	if tx.Hash() != rpcAPI.sentTx.Hash() {
		t.Fatalf("tx hash = %s, want %s", tx.Hash().Hex(), rpcAPI.sentTx.Hash().Hex())
	}
	if got := rpcAPI.sentTx.Nonce(); got != rpcAPI.nonce {
		t.Fatalf("nonce = %d, want %d", got, rpcAPI.nonce)
	}
	if to := rpcAPI.sentTx.To(); to == nil || *to != router {
		t.Fatalf("tx.To = %v, want %s", to, router.Hex())
	}
	if rpcAPI.sentTx.ChainId().Cmp(big.NewInt(11155111)) != 0 {
		t.Fatalf("chain id = %s, want 11155111", rpcAPI.sentTx.ChainId())
	}
	if rpcAPI.sentTx.GasPrice().Cmp(big.NewInt(1_000_000_000)) < 0 {
		t.Fatalf("gas price = %s, want >= 1 gwei", rpcAPI.sentTx.GasPrice())
	}

	recipient := decodeV2Recipient(t, rpcAPI.sentTx.Data())
	if recipient != fromAddr {
		t.Fatalf("swap recipient = %s, want %s", recipient.Hex(), fromAddr.Hex())
	}
}

func TestV3ExecuteSwapConfiguredTransactorSendsSignedTransaction(t *testing.T) {
	poolAddress := common.HexToAddress("0x00000000000000000000000000000000000000e5")
	tokenIn := common.HexToAddress("0x00000000000000000000000000000000000000f6")
	tokenOut := common.HexToAddress("0x0000000000000000000000000000000000000017")
	router := common.HexToAddress("0x0000000000000000000000000000000000000018")

	rpcAPI := &executeSwapRPC{
		t:        t,
		token0:   tokenIn,
		token1:   tokenOut,
		fee:      3000,
		gasLimit: 24000,
		nonce:    11,
	}
	rpcClient := newRPCBackedEthClient(t, rpcAPI)

	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	fromAddr := crypto.PubkeyToAddress(privateKey.PublicKey)

	client := NewV3Client(rpcClient, common.Address{}, common.Address{}, router)
	client.ConfigureTransactor(privateKey, big.NewInt(11155111))

	tx, err := client.ExecuteSwap(context.Background(), poolAddress, tokenIn, tokenAmount(1), tokenAmount(2))
	if err != nil {
		t.Fatalf("ExecuteSwap() error = %v", err)
	}
	if tx == nil {
		t.Fatal("ExecuteSwap() returned nil tx")
	}
	if rpcAPI.sentTx == nil {
		t.Fatal("expected raw transaction to be sent")
	}
	if tx.Hash() != rpcAPI.sentTx.Hash() {
		t.Fatalf("tx hash = %s, want %s", tx.Hash().Hex(), rpcAPI.sentTx.Hash().Hex())
	}
	if got := rpcAPI.sentTx.Nonce(); got != rpcAPI.nonce {
		t.Fatalf("nonce = %d, want %d", got, rpcAPI.nonce)
	}
	if to := rpcAPI.sentTx.To(); to == nil || *to != router {
		t.Fatalf("tx.To = %v, want %s", to, router.Hex())
	}

	recipient := decodeV3Recipient(t, rpcAPI.sentTx.Data())
	if recipient != fromAddr {
		t.Fatalf("swap recipient = %s, want %s", recipient.Hex(), fromAddr.Hex())
	}
}

func TestV4ExecuteSwapConfiguredTransactorSendsSignedTransaction(t *testing.T) {
	poolManager := common.HexToAddress("0x00000000000000000000000000000000000000e8")
	quoter := common.HexToAddress("0x00000000000000000000000000000000000000e9")
	swapRouter := common.HexToAddress("0x00000000000000000000000000000000000000ea")
	poolID := common.HexToAddress("0x00000000000000000000000000000000000000f0")
	tokenIn := common.HexToAddress("0x00000000000000000000000000000000000000f6")
	tokenOut := common.HexToAddress("0x0000000000000000000000000000000000000017")

	rpcAPI := &executeSwapRPC{
		t:        t,
		token0:   tokenIn,
		token1:   tokenOut,
		gasLimit: 26000,
		nonce:    13,
	}
	rpcClient := newRPCBackedEthClient(t, rpcAPI)

	privateKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	poolKeys := map[common.Address]V4PoolKey{
		poolID: {
			Currency0:   tokenIn,
			Currency1:   tokenOut,
			Fee:         big.NewInt(3000),
			TickSpacing: big.NewInt(60),
			Hooks:       common.Address{},
		},
	}

	client := NewV4Client(rpcClient, poolManager, quoter, swapRouter, poolKeys)
	client.ConfigureTransactor(privateKey, big.NewInt(11155111))

	tx, err := client.ExecuteSwap(context.Background(), poolID, tokenIn, tokenAmount(1), tokenAmount(2))
	if err != nil {
		t.Fatalf("ExecuteSwap() error = %v", err)
	}
	if tx == nil {
		t.Fatal("ExecuteSwap() returned nil tx")
	}
	if rpcAPI.sentTx == nil {
		t.Fatal("expected raw transaction to be sent")
	}
	if tx.Hash() != rpcAPI.sentTx.Hash() {
		t.Fatalf("tx hash = %s, want %s", tx.Hash().Hex(), rpcAPI.sentTx.Hash().Hex())
	}
	if got := rpcAPI.sentTx.Nonce(); got != rpcAPI.nonce {
		t.Fatalf("nonce = %d, want %d", got, rpcAPI.nonce)
	}
	if to := rpcAPI.sentTx.To(); to == nil || *to != swapRouter {
		t.Fatalf("tx.To = %v, want %s", to, swapRouter.Hex())
	}
	if rpcAPI.sentTx.ChainId().Cmp(big.NewInt(11155111)) != 0 {
		t.Fatalf("chain id = %s, want 11155111", rpcAPI.sentTx.ChainId())
	}

	// The draft-era PoolManager reads NEGATIVE amountSpecified as
	// exact-input (issue #16), so the packed calldata must carry -amountIn.
	args := decodeV4ExecuteSwap(t, rpcAPI.sentTx.Data())
	if want := new(big.Int).Neg(tokenAmount(1)); args.amountSpecified.Cmp(want) != 0 {
		t.Fatalf("amountSpecified = %s, want %s (negated exact-input amount)", args.amountSpecified, want)
	}
}

func newRPCBackedEthClient(t *testing.T, api *executeSwapRPC) *ethclient.Client {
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

func decodeV2Recipient(t *testing.T, data []byte) common.Address {
	t.Helper()

	parsed := mustParseABI(t, v2RouterABI)
	args, err := parsed.Methods["swapExactTokensForTokens"].Inputs.Unpack(data[4:])
	if err != nil {
		t.Fatalf("unpack v2 swap call: %v", err)
	}

	recipient, ok := args[3].(common.Address)
	if !ok {
		t.Fatalf("recipient type = %T, want common.Address", args[3])
	}
	return recipient
}

func decodeV3Recipient(t *testing.T, data []byte) common.Address {
	t.Helper()

	parsed := mustParseABI(t, v3SwapRouterABI)
	args, err := parsed.Methods["exactInputSingle"].Inputs.Unpack(data[4:])
	if err != nil {
		t.Fatalf("unpack v3 swap call: %v", err)
	}

	params := reflect.ValueOf(args[0])
	recipientField := params.FieldByName("Recipient")
	if !recipientField.IsValid() {
		t.Fatal("exactInputSingle params missing Recipient field")
	}

	recipient, ok := recipientField.Interface().(common.Address)
	if !ok {
		t.Fatalf("recipient type = %T, want common.Address", recipientField.Interface())
	}
	return recipient
}

func mustParseABI(t *testing.T, abiJSON string) abi.ABI {
	t.Helper()

	parsed, err := abi.JSON(strings.NewReader(abiJSON))
	if err != nil {
		t.Fatalf("parse abi: %v", err)
	}
	return parsed
}

func methodID(t *testing.T, abiJSON, method string) []byte {
	t.Helper()
	parsed := mustParseABI(t, abiJSON)
	return parsed.Methods[method].ID
}

func packMethodOutputs(t *testing.T, abiJSON, method string, values ...any) hexutil.Bytes {
	t.Helper()

	parsed := mustParseABI(t, abiJSON)
	packed, err := parsed.Methods[method].Outputs.Pack(values...)
	if err != nil {
		t.Fatalf("pack method output %s: %v", method, err)
	}
	return packed
}

func tokenAmount(units int64) *big.Int {
	return new(big.Int).Mul(big.NewInt(units), big.NewInt(1e18))
}
