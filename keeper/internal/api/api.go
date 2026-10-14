package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"golang.org/x/sync/errgroup"

	"dex-cex-sync/keeper/internal/config"
	"dex-cex-sync/keeper/internal/db"
)

type API struct {
	store     *db.Store
	rpcClient *ethclient.Client
	tokens    config.TokenConfig
}

type balanceResponse struct {
	Address  string         `json:"address"`
	Balances tokenBalances  `json:"balances"`
}

type tokenBalances struct {
	BTCBeta  string `json:"btc_beta"`
	ETHBeta  string `json:"eth_beta"`
	USDTBeta string `json:"usdt_beta"`
}

type keeperStatusResponse struct {
	Status           string             `json:"status"`
	LastCheckedBlock uint64             `json:"last_checked_block"`
	Pools            []poolStatusRecord `json:"pools"`
}

type poolStatusRecord struct {
	PoolAddress        string  `json:"pool_address"`
	PoolVersion        string  `json:"pool_version"`
	Pair               string  `json:"pair"`
	ChainPrice         float64 `json:"chain_price"`
	BinancePrice       float64 `json:"binance_price"`
	Deviation          float64 `json:"deviation"`
	BlockNumber        uint64  `json:"block_number"`
	Timestamp          string  `json:"timestamp"`
	LastCorrectionTime string  `json:"last_correction_time,omitempty"`
}

func NewAPI(store *db.Store, rpcClient *ethclient.Client, tokens config.TokenConfig) *API {
	return &API{store: store, rpcClient: rpcClient, tokens: tokens}
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/price-history", a.handlePriceHistory)
	mux.HandleFunc("/api/transactions", a.handleTransactions)
	mux.HandleFunc("/api/corrections", a.handleCorrections)
	mux.HandleFunc("/api/balances", a.handleBalances)
	mux.HandleFunc("/api/keeper-status", a.handleKeeperStatus)
	return corsMiddleware(mux)
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) handlePriceHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	hours := 1
	if rawHours := r.URL.Query().Get("hours"); rawHours != "" {
		parsed, err := strconv.Atoi(rawHours)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid hours")
			return
		}
		if parsed > 0 {
			hours = parsed
		}
	}

	rows, err := a.store.QueryPriceHistory(r.URL.Query().Get("pool"), r.URL.Query().Get("pair"), hours)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("query price history: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, rows)
}

func (a *API) handleTransactions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	rows, err := a.store.QuerySwapEvents(r.URL.Query().Get("address"))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("query swap events: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, rows)
}

func (a *API) handleCorrections(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	rows, err := a.store.QueryCorrectionLogs(r.URL.Query().Get("pool"))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("query correction logs: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, rows)
}

func (a *API) handleBalances(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	reqAddr := r.URL.Query().Get("address")
	if reqAddr != "" && !common.IsHexAddress(reqAddr) {
		writeJSONError(w, http.StatusBadRequest, "invalid address")
		return
	}

	if a.rpcClient == nil {
		writeJSONError(w, http.StatusInternalServerError, "rpc client is not configured")
		return
	}

	// If a specific address is requested, query that address directly
	// instead of relying on swap_events (allows showing wallet balance
	// even without swap history).
	var addresses []string
	if reqAddr != "" {
		addresses = []string{reqAddr}
	} else {
		var err error
		addresses, err = a.store.GetUniqueSenders()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("query unique senders: %v", err))
			return
		}
	}

	tokens := []struct {
		name    string
		address string
	}{
		{name: "btc_beta", address: a.tokens.BTCBeta},
		{name: "eth_beta", address: a.tokens.ETHBeta},
		{name: "usdt_beta", address: a.tokens.USDTBeta},
	}

	responses := make([]balanceResponse, len(addresses))
	for i, address := range addresses {
		responses[i].Address = address
	}

	g, ctx := errgroup.WithContext(r.Context())
	g.SetLimit(10)
	var mu sync.Mutex

	for i, address := range addresses {
		for _, token := range tokens {
			i := i
			address := address
			token := token

			g.Go(func() error {
				balance, err := a.fetchBalance(ctx, common.HexToAddress(token.address), common.HexToAddress(address))
				if err != nil {
					return fmt.Errorf("fetch %s balance for %s: %w", token.name, address, err)
				}

				mu.Lock()
				switch token.name {
				case "btc_beta":
					responses[i].Balances.BTCBeta = balance
				case "eth_beta":
					responses[i].Balances.ETHBeta = balance
				case "usdt_beta":
					responses[i].Balances.USDTBeta = balance
				}
				mu.Unlock()

				return nil
			})
		}
	}

	if err := g.Wait(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, responses)
}

func (a *API) handleKeeperStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	snapshots, err := a.store.GetLatestPriceSnapshots()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("query latest price snapshots: %v", err))
		return
	}
	corrections, err := a.store.GetLatestCorrections()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("query latest corrections: %v", err))
		return
	}
	lastScannedBlock, err := a.store.GetLastScannedBlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("query last scanned block: %v", err))
		return
	}

	pools := make([]poolStatusRecord, 0, len(snapshots))
	for _, snapshot := range snapshots {
		record := poolStatusRecord{
			PoolAddress:  snapshot.PoolAddress,
			PoolVersion:  snapshot.PoolVersion,
			Pair:         snapshot.Pair,
			ChainPrice:   snapshot.ChainPrice,
			BinancePrice: snapshot.BinancePrice,
			Deviation:    snapshot.Deviation,
			BlockNumber:  snapshot.BlockNumber,
			Timestamp:    snapshot.Timestamp.UTC().Format(time.RFC3339),
		}
		if lastCorrection, ok := corrections[snapshot.PoolAddress]; ok {
			record.LastCorrectionTime = lastCorrection.UTC().Format(time.RFC3339)
		}
		pools = append(pools, record)
	}

	sort.Slice(pools, func(i, j int) bool {
		if pools[i].PoolAddress == pools[j].PoolAddress {
			return pools[i].Pair < pools[j].Pair
		}
		return pools[i].PoolAddress < pools[j].PoolAddress
	})

	writeJSON(w, http.StatusOK, keeperStatusResponse{
		Status:           "online",
		LastCheckedBlock: lastScannedBlock,
		Pools:            pools,
	})
}

func (a *API) fetchBalance(ctx context.Context, tokenAddress, walletAddress common.Address) (string, error) {
	result, err := a.rpcClient.CallContract(ctx, ethereum.CallMsg{
		To:   &tokenAddress,
		Data: encodeBalanceOf(walletAddress),
	}, nil)
	if err != nil {
		return "", fmt.Errorf("call contract: %w", err)
	}

	if len(result) == 0 {
		return "0", nil
	}
	if len(result) != 32 {
		return "", fmt.Errorf("unexpected balanceOf result length: got %d bytes, want 32", len(result))
	}

	balance := new(big.Int).SetBytes(result)
	return balance.String(), nil
}

func encodeBalanceOf(addr common.Address) []byte {
	data := make([]byte, 36)
	copy(data[:4], common.Hex2Bytes("70a08231"))
	copy(data[16:36], addr.Bytes())
	return data
}

func writeJSON(w http.ResponseWriter, statusCode int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		http.Error(w, fmt.Sprintf("failed to encode response: %v", err), http.StatusInternalServerError)
	}
}

func writeJSONError(w http.ResponseWriter, statusCode int, message string) {
	writeJSON(w, statusCode, map[string]string{"error": message})
}
