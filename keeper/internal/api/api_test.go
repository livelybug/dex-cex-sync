package api_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/api"
	"dex-cex-sync/keeper/internal/config"
	"dex-cex-sync/keeper/internal/db"
)

func TestPriceHistoryEndpoint(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	if err := store.InsertPriceSnapshot("0xpool-a", "v3", "btc_usdt", 69000, 68950, 0.07, 100, now.Add(-30*time.Minute)); err != nil {
		t.Fatalf("InsertPriceSnapshot() error = %v", err)
	}
	if err := store.InsertPriceSnapshot("0xpool-b", "v4", "ETHUSDT", 3500, 3495, 0.14, 101, now.Add(-15*time.Minute)); err != nil {
		t.Fatalf("InsertPriceSnapshot() error = %v", err)
	}

	server := httptest.NewServer(api.NewAPI(store, nil, config.TokenConfig{}).Handler())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/price-history?pair=BTC-USDT&pool=v3&hours=1")
	if err != nil {
		t.Fatalf("GET /api/price-history error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if contentType := resp.Header.Get("Content-Type"); !strings.Contains(contentType, "application/json") {
		t.Fatalf("content-type = %s, want application/json", contentType)
	}

	var body []db.PriceSnapshotRow
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("len(body) = %d, want 1", len(body))
	}
	if body[0].PoolAddress != "0xpool-a" {
		t.Errorf("pool_address = %s, want 0xpool-a", body[0].PoolAddress)
	}
}

func TestTransactionsEndpoint(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	address := "0x00000000000000000000000000000000000000aa"

	if err := store.InsertSwapEvent(100, "0xtx1", 1, "0xpool-a", address, "1", "0", "0", "1", now.Add(-2*time.Minute)); err != nil {
		t.Fatalf("InsertSwapEvent() error = %v", err)
	}
	if err := store.InsertSwapEvent(101, "0xtx2", 0, "0xpool-a", "0x00000000000000000000000000000000000000bb", "2", "0", "0", "2", now.Add(-1*time.Minute)); err != nil {
		t.Fatalf("InsertSwapEvent() error = %v", err)
	}

	server := httptest.NewServer(api.NewAPI(store, nil, config.TokenConfig{}).Handler())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/transactions?address=" + address)
	if err != nil {
		t.Fatalf("GET /api/transactions error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body []db.SwapEventRow
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("len(body) = %d, want 1", len(body))
	}
	if body[0].TxHash != "0xtx1" {
		t.Errorf("tx_hash = %s, want 0xtx1", body[0].TxHash)
	}
}

func TestKeeperStatusEndpoint(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	if err := store.InsertSwapEvent(123, "0xtx1", 0, "0xpool-a", "0x00000000000000000000000000000000000000aa", "1", "0", "0", "1", now); err != nil {
		t.Fatalf("InsertSwapEvent() error = %v", err)
	}
	// The scanner persists its own cursor per scanned block (issue #53);
	// last_checked_block surfaces that cursor, not the snapshot max.
	if err := store.SetLastScannedBlock(123); err != nil {
		t.Fatalf("SetLastScannedBlock() error = %v", err)
	}
	if err := store.InsertPriceSnapshot("0xpool-a", "v3", "BTCUSDT", 69000, 68950, 0.07, 123, now.Add(-2*time.Minute)); err != nil {
		t.Fatalf("InsertPriceSnapshot() error = %v", err)
	}
	if err := store.InsertPriceSnapshot("0xpool-b", "v4", "ETHUSDT", 3500, 3495, 0.14, 122, now.Add(-1*time.Minute)); err != nil {
		t.Fatalf("InsertPriceSnapshot() error = %v", err)
	}
	if err := store.InsertCorrectionLog("0xpool-a", "v3", 69000, 68950, 0.07, "sell", "1", "1", "0xtx-c", true, "", now.Add(-30*time.Second)); err != nil {
		t.Fatalf("InsertCorrectionLog() error = %v", err)
	}

	server := httptest.NewServer(api.NewAPI(store, nil, config.TokenConfig{}).Handler())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/keeper-status")
	if err != nil {
		t.Fatalf("GET /api/keeper-status error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body struct {
		Status           string `json:"status"`
		LastCheckedBlock uint64 `json:"last_checked_block"`
		Pools            []struct {
			PoolAddress         string  `json:"pool_address"`
			Pair                string  `json:"pair"`
			PoolVersion         string  `json:"pool_version"`
			ChainPrice          float64 `json:"chain_price"`
			BinancePrice        float64 `json:"binance_price"`
			Deviation           float64 `json:"deviation"`
			BlockNumber         uint64  `json:"block_number"`
			Timestamp           string  `json:"timestamp"`
			LastCorrectionTime  string  `json:"last_correction_time,omitempty"`
		} `json:"pools"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if body.Status != "online" {
		t.Errorf("status = %s, want online", body.Status)
	}
	if body.LastCheckedBlock != 123 {
		t.Errorf("last_checked_block = %d, want 123", body.LastCheckedBlock)
	}
	if len(body.Pools) != 2 {
		t.Fatalf("len(pools) = %d, want 2", len(body.Pools))
	}
	if body.Pools[0].LastCorrectionTime == "" && body.Pools[1].LastCorrectionTime == "" {
		t.Errorf("expected one pool to include last_correction_time")
	}
}

func TestBalancesEndpoint(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	addrA := "0x00000000000000000000000000000000000000aa"
	addrB := "0x00000000000000000000000000000000000000bb"

	if err := store.InsertSwapEvent(100, "0xtx1", 0, "0xpool-a", addrA, "1", "0", "0", "1", now); err != nil {
		t.Fatalf("InsertSwapEvent() error = %v", err)
	}
	if err := store.InsertSwapEvent(101, "0xtx2", 1, "0xpool-a", addrB, "1", "0", "0", "1", now); err != nil {
		t.Fatalf("InsertSwapEvent() error = %v", err)
	}

	balanceMap := map[string]string{
		strings.ToLower(addrA) + ":" + strings.ToLower("0x00000000000000000000000000000000000000b1"): "101",
		strings.ToLower(addrA) + ":" + strings.ToLower("0x00000000000000000000000000000000000000e1"): "202",
		strings.ToLower(addrA) + ":" + strings.ToLower("0x00000000000000000000000000000000000000f1"): "303",
		strings.ToLower(addrB) + ":" + strings.ToLower("0x00000000000000000000000000000000000000b1"): "404",
		strings.ToLower(addrB) + ":" + strings.ToLower("0x00000000000000000000000000000000000000e1"): "505",
		strings.ToLower(addrB) + ":" + strings.ToLower("0x00000000000000000000000000000000000000f1"): "606",
	}

	rpcServer, callCount := newFakeRPCServer(t, balanceMap)
	defer rpcServer.Close()

	rpcClient, err := ethclient.Dial(rpcServer.URL)
	if err != nil {
		t.Fatalf("ethclient.Dial() error = %v", err)
	}
	t.Cleanup(func() {
		rpcClient.Close()
	})

	apiServer := httptest.NewServer(api.NewAPI(store, rpcClient, config.TokenConfig{
		BTCBeta:  "0x00000000000000000000000000000000000000b1",
		ETHBeta:  "0x00000000000000000000000000000000000000e1",
		USDTBeta: "0x00000000000000000000000000000000000000f1",
	}).Handler())
	defer apiServer.Close()

	resp, err := http.Get(apiServer.URL + "/api/balances")
	if err != nil {
		t.Fatalf("GET /api/balances error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body []struct {
		Address  string `json:"address"`
		Balances struct {
			BTCBeta  string `json:"btc_beta"`
			ETHBeta  string `json:"eth_beta"`
			USDTBeta string `json:"usdt_beta"`
		} `json:"balances"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if len(body) != 2 {
		t.Fatalf("len(body) = %d, want 2", len(body))
	}
	if body[0].Address != addrA {
		t.Fatalf("first address = %s, want %s", body[0].Address, addrA)
	}
	if body[0].Balances.BTCBeta != "101" || body[0].Balances.ETHBeta != "202" || body[0].Balances.USDTBeta != "303" {
		t.Errorf("address A balances = %+v, want 101/202/303", body[0].Balances)
	}
	if body[1].Balances.BTCBeta != "404" || body[1].Balances.ETHBeta != "505" || body[1].Balances.USDTBeta != "606" {
		t.Errorf("address B balances = %+v, want 404/505/606", body[1].Balances)
	}
	if got := atomic.LoadInt32(callCount); got != 6 {
		t.Errorf("RPC call count = %d, want 6", got)
	}
}

func newTestStore(t *testing.T) *db.Store {
	t.Helper()

	store, err := db.NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	})

	return store
}

func newFakeRPCServer(t *testing.T, balances map[string]string) (*httptest.Server, *int32) {
	t.Helper()

	var callCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&callCount, 1)

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("ReadAll() error = %v", err)
		}

		var req struct {
			ID     int64             `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("json.Unmarshal() error = %v", err)
		}

		if req.Method != "eth_call" {
			t.Fatalf("method = %s, want eth_call", req.Method)
		}
		if len(req.Params) == 0 {
			t.Fatalf("params missing")
		}

		var call struct {
			To    string `json:"to"`
			Data  string `json:"data"`
			Input string `json:"input"`
		}
		if err := json.Unmarshal(req.Params[0], &call); err != nil {
			t.Fatalf("json.Unmarshal(call) error = %v", err)
		}
		payload := call.Data
		if payload == "" {
			payload = call.Input
		}

		decoded, err := hex.DecodeString(strings.TrimPrefix(payload, "0x"))
		if err != nil {
			t.Fatalf("hex.DecodeString() error = %v", err)
		}
		if len(decoded) != 36 {
			t.Fatalf("decoded call length = %d, want 36", len(decoded))
		}

		address := common.BytesToAddress(decoded[16:36]).Hex()
		key := strings.ToLower(address) + ":" + strings.ToLower(call.To)
		value := balances[key]
		if value == "" {
			value = "0"
		}

		encoded := fmt.Sprintf("0x%064x", mustBigInt(t, value))
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  encoded,
		}
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			t.Fatalf("Encode() error = %v", err)
		}
	}))

	return server, &callCount
}

func mustBigInt(t *testing.T, value string) *big.Int {
	t.Helper()

	n := new(big.Int)
	if _, ok := n.SetString(value, 10); !ok {
		t.Fatalf("SetString(%s) failed", value)
	}
	return n
}

func TestEncodeBalanceOfLayoutViaRPCFixture(t *testing.T) {
	addr := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	encoded := encodeBalanceOfTest(addr)
	if len(encoded) != 36 {
		t.Fatalf("len(encoded) = %d, want 36", len(encoded))
	}
	if hex.EncodeToString(encoded[:4]) != "70a08231" {
		t.Fatalf("selector = %s, want 70a08231", hex.EncodeToString(encoded[:4]))
	}
	if !bytes.Equal(encoded[16:36], addr.Bytes()) {
		t.Fatalf("encoded address bytes do not match input address")
	}
}

func encodeBalanceOfTest(addr common.Address) []byte {
	data := make([]byte, 36)
	copy(data[:4], common.Hex2Bytes("70a08231"))
	copy(data[16:36], addr.Bytes())
	return data
}

// TestBalancesEndpointMalformedRPCResponse verifies that a non-32-byte RPC
// result causes the balances endpoint to return 500 rather than silently
// producing a garbage balance.
func TestBalancesEndpointMalformedRPCResponse(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	addr := "0x00000000000000000000000000000000000000aa"

	if err := store.InsertSwapEvent(100, "0xtx1", 0, "0xpool-a", addr, "1", "0", "0", "1", now); err != nil {
		t.Fatalf("InsertSwapEvent() error = %v", err)
	}

	rpcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID int64 `json:"id"`
		}
		_ = json.Unmarshal(body, &req)
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  "0xdeadbeef",
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer rpcServer.Close()

	rpcClient, err := ethclient.Dial(rpcServer.URL)
	if err != nil {
		t.Fatalf("ethclient.Dial() error = %v", err)
	}
	t.Cleanup(rpcClient.Close)

	apiServer := httptest.NewServer(api.NewAPI(store, rpcClient, config.TokenConfig{
		BTCBeta:  "0x00000000000000000000000000000000000000b1",
		ETHBeta:  "0x00000000000000000000000000000000000000e1",
		USDTBeta: "0x00000000000000000000000000000000000000f1",
	}).Handler())
	defer apiServer.Close()

	resp, err := http.Get(apiServer.URL + "/api/balances")
	if err != nil {
		t.Fatalf("GET /api/balances error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusInternalServerError)
	}
}

func TestBalancesEndpointWithAddressParam(t *testing.T) {
	store := newTestStore(t)

	addr := "0x00000000000000000000000000000000000000aa"
	balanceMap := map[string]string{
		strings.ToLower(addr) + ":" + strings.ToLower("0x00000000000000000000000000000000000000b1"): "42",
		strings.ToLower(addr) + ":" + strings.ToLower("0x00000000000000000000000000000000000000e1"): "7",
		strings.ToLower(addr) + ":" + strings.ToLower("0x00000000000000000000000000000000000000f1"): "13",
	}

	rpcServer, callCount := newFakeRPCServer(t, balanceMap)
	defer rpcServer.Close()

	rpcClient, err := ethclient.Dial(rpcServer.URL)
	if err != nil {
		t.Fatalf("ethclient.Dial() error = %v", err)
	}
	t.Cleanup(rpcClient.Close)

	apiServer := httptest.NewServer(api.NewAPI(store, rpcClient, config.TokenConfig{
		BTCBeta:  "0x00000000000000000000000000000000000000b1",
		ETHBeta:  "0x00000000000000000000000000000000000000e1",
		USDTBeta: "0x00000000000000000000000000000000000000f1",
	}).Handler())
	defer apiServer.Close()

	resp, err := http.Get(apiServer.URL + "/api/balances?address=" + addr)
	if err != nil {
		t.Fatalf("GET /api/balances?address= error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body []struct {
		Address  string `json:"address"`
		Balances struct {
			BTCBeta  string `json:"btc_beta"`
			ETHBeta  string `json:"eth_beta"`
			USDTBeta string `json:"usdt_beta"`
		} `json:"balances"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("len(body) = %d, want 1", len(body))
	}
	if body[0].Address != addr {
		t.Errorf("address = %s, want %s", body[0].Address, addr)
	}
	if body[0].Balances.BTCBeta != "42" || body[0].Balances.ETHBeta != "7" || body[0].Balances.USDTBeta != "13" {
		t.Errorf("balances = %+v, want 42/7/13", body[0].Balances)
	}
	if got := atomic.LoadInt32(callCount); got != 3 {
		t.Errorf("RPC call count = %d, want 3", got)
	}
}

func TestBalancesEndpointInvalidAddressParam(t *testing.T) {
	store := newTestStore(t)

	apiServer := httptest.NewServer(api.NewAPI(store, nil, config.TokenConfig{}).Handler())
	defer apiServer.Close()

	resp, err := http.Get(apiServer.URL + "/api/balances?address=not-an-address")
	if err != nil {
		t.Fatalf("GET /api/balances error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestPriceHistoryHoursValidation(t *testing.T) {
	store := newTestStore(t)
	server := httptest.NewServer(api.NewAPI(store, nil, config.TokenConfig{}).Handler())
	defer server.Close()

	tests := []struct {
		name       string
		query      string
		wantStatus int
	}{
		{"invalid string", "?hours=abc", http.StatusBadRequest},
		{"zero treated as default", "?hours=0", http.StatusOK},
		{"negative treated as default", "?hours=-5", http.StatusOK},
		{"valid hours", "?hours=24", http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := http.Get(server.URL + "/api/price-history" + tt.query)
			if err != nil {
				t.Fatalf("GET error = %v", err)
			}
			resp.Body.Close()
			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}
		})
	}
}

func TestMethodNotAllowed(t *testing.T) {
	store := newTestStore(t)
	server := httptest.NewServer(api.NewAPI(store, nil, config.TokenConfig{}).Handler())
	defer server.Close()

	endpoints := []string{
		"/api/price-history",
		"/api/transactions",
		"/api/balances",
		"/api/keeper-status",
	}

	for _, endpoint := range endpoints {
		t.Run(endpoint, func(t *testing.T) {
			resp, err := http.Post(server.URL+endpoint, "application/json", strings.NewReader("{}"))
			if err != nil {
				t.Fatalf("POST error = %v", err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusMethodNotAllowed)
			}
		})
	}
}

func TestCorrectionsEndpoint(t *testing.T) {
	store := newTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	// Two corrections for pool-a, one failed; one for pool-b.
	inserts := []struct {
		pool, txHash string
		success      bool
		at           time.Time
	}{
		{"0xpool-a", "0xtx1", true, now.Add(-2 * time.Minute)},
		{"0xpool-a", "0xtx2", false, now.Add(-1 * time.Minute)},
		{"0xpool-b", "0xtx3", true, now.Add(-30 * time.Second)},
	}
	for _, in := range inserts {
		errStr := ""
		if !in.success {
			errStr = "failed to submit"
		}
		if err := store.InsertCorrectionLog(in.pool, "v3", 100, 101, 0.01, "sell", "1", "2", in.txHash, in.success, errStr, in.at); err != nil {
			t.Fatalf("InsertCorrectionLog() error = %v", err)
		}
	}

	server := httptest.NewServer(api.NewAPI(store, nil, config.TokenConfig{}).Handler())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/corrections?pool=0xpool-a")
	if err != nil {
		t.Fatalf("GET /api/corrections error = %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want %d, body: %s", resp.StatusCode, http.StatusOK, raw)
	}

	var body []db.CorrectionLogRow
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if len(body) != 2 {
		t.Fatalf("len(body) = %d, want 2", len(body))
	}
	// Newest first.
	if body[0].TxHash != "0xtx2" || body[0].Success {
		t.Errorf("newest row = %+v, want failed 0xtx2", body[0])
	}
	if body[0].ErrorMsg != "failed to submit" {
		t.Errorf("error_msg = %q, want %q", body[0].ErrorMsg, "failed to submit")
	}
}
