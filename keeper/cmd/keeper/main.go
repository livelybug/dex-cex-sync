package main

import (
	"context"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/api"
	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/config"
	"dex-cex-sync/keeper/internal/db"
	"dex-cex-sync/keeper/internal/keeper"
	"dex-cex-sync/keeper/internal/monitor"
)

func main() {
	log.Println("dex-cex-sync keeper starting...")

	// Load configuration from JSON file (path from env CONFIG_PATH
	// or default "config/config.json").
	cfg, err := config.Load("")
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}
	log.Printf("Configuration loaded (API port: %d, SQLite: %s)", cfg.APIPort, cfg.SQLitePath)

	// Initialize SQLite database with migrations.
	store, err := db.NewStore(cfg.SQLitePath)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	defer store.Close()
	log.Println("Database initialized successfully")

	// Connect to Sepolia RPC.
	rpcClient, err := ethclient.Dial(cfg.SepoliaRPCURL)
	if err != nil {
		log.Fatalf("Failed to connect to Sepolia RPC: %v", err)
	}
	defer rpcClient.Close()
	log.Println("Connected to Sepolia RPC")

	// Parse private key for keeper operations.
	pkHex := cfg.PrivateKey
	if strings.HasPrefix(pkHex, "0x") || strings.HasPrefix(pkHex, "0X") {
		pkHex = pkHex[2:]
	}
	privateKey, err := crypto.HexToECDSA(pkHex)
	if err != nil {
		log.Fatalf("Failed to parse private key: %v", err)
	}

	const ethUnits = 18
	minSepoliaETHWei := new(big.Int).Exp(big.NewInt(10), big.NewInt(ethUnits-2), nil) // 0.01 ETH, relaxed for testnet

	keeperAddr := common.HexToAddress(cfg.KeeperAddress)
	balance, err := rpcClient.BalanceAt(context.Background(), keeperAddr, nil)
	if err != nil {
		log.Fatalf("Failed to check ETH balance for keeper %s: %v", cfg.KeeperAddress, err)
	}
	log.Printf("Keeper address: %s, ETH balance: %s wei", cfg.KeeperAddress, balance.String())

	if balance.Cmp(minSepoliaETHWei) < 0 {
		log.Fatalf("Insufficient ETH balance for keeper %s: have %s wei, need at least %s wei. "+
			"Get Sepolia ETH from a faucet and try again.",
			cfg.KeeperAddress, balance.String(), minSepoliaETHWei.String())
	}

	// Build chain clients for each Uniswap version.
	var chainClients []chain.ChainClient

	if cfg.UniswapV2.Factory != "" && cfg.UniswapV2.Router != "" {
		v2Client := chain.NewV2Client(
			rpcClient,
			common.HexToAddress(cfg.UniswapV2.Factory),
			common.HexToAddress(cfg.UniswapV2.Router),
		)
		chainClients = append(chainClients, v2Client)
		log.Println("V2 chain client initialized")
	}

	if cfg.UniswapV3.Factory != "" && cfg.UniswapV3.QuoterV2 != "" && cfg.UniswapV3.SwapRouter != "" {
		v3SwapRouter := common.HexToAddress(cfg.UniswapV3.SwapRouter)
		v3Client := chain.NewV3Client(
			rpcClient,
			common.HexToAddress(cfg.UniswapV3.Factory),
			common.HexToAddress(cfg.UniswapV3.QuoterV2),
			v3SwapRouter,
		)
		chainClients = append(chainClients, v3Client)
		log.Println("V3 chain client initialized")

		tokenAddrs := []common.Address{
			common.HexToAddress(cfg.Tokens.BTCBeta),
			common.HexToAddress(cfg.Tokens.ETHBeta),
			common.HexToAddress(cfg.Tokens.USDTBeta),
		}
		chainID, err := rpcClient.ChainID(context.Background())
		if err != nil {
			log.Fatalf("Failed to get chain ID for V3 approvals: %v", err)
		}
		if err := chain.ApproveTokens(context.Background(), rpcClient, tokenAddrs, v3SwapRouter, privateKey, chainID); err != nil {
			log.Fatalf("V3SwapRouter token approvals failed: %v", err)
		}
		log.Println("V3 token approvals completed")
	}

	if cfg.UniswapV4.PoolManager != "" && cfg.UniswapV4.SwapRouter != "" {
		v4PoolKeys := make(map[common.Address]chain.V4PoolKey)
		for name, pc := range cfg.UniswapV4.Pools {
			poolID := deriveV4PoolID(pc)
			v4PoolKeys[poolID] = chain.V4PoolKey{
				Currency0:   common.HexToAddress(pc.Currency0),
				Currency1:   common.HexToAddress(pc.Currency1),
				Fee:         big.NewInt(int64(pc.Fee)),
				TickSpacing: big.NewInt(int64(pc.TickSpacing)),
				Hooks:       common.HexToAddress(pc.Hooks),
			}
			log.Printf("V4 pool %s: id=%s currency0=%s currency1=%s fee=%d tickSpacing=%d",
				name, poolID.Hex(), pc.Currency0, pc.Currency1, pc.Fee, pc.TickSpacing)
		}

		swapRouterAddr := common.HexToAddress(cfg.UniswapV4.SwapRouter)
		v4Client := chain.NewV4Client(
			rpcClient,
			common.HexToAddress(cfg.UniswapV4.PoolManager),
			common.HexToAddress(cfg.UniswapV4.Quoter),
			swapRouterAddr,
			v4PoolKeys,
		)
		chainClients = append(chainClients, v4Client)
		log.Println("V4 chain client initialized")

		tokenAddrs := []common.Address{
			common.HexToAddress(cfg.Tokens.BTCBeta),
			common.HexToAddress(cfg.Tokens.ETHBeta),
			common.HexToAddress(cfg.Tokens.USDTBeta),
		}
		chainID, err := rpcClient.ChainID(context.Background())
		if err != nil {
			log.Fatalf("Failed to get chain ID: %v", err)
		}
		if err := chain.ApproveTokens(context.Background(), rpcClient, tokenAddrs, swapRouterAddr, privateKey, chainID); err != nil {
			log.Fatalf("V4SwapRouter token approvals failed: %v", err)
		}
		log.Println("V4 token approvals completed")
	}

	log.Printf("Initialized %d chain client(s)", len(chainClients))

	// Collect V2 pool addresses for event scanning.
	var v2PoolAddrs []string
	for _, addr := range cfg.UniswapV2.Pools {
		v2PoolAddrs = append(v2PoolAddrs, addr)
	}

	// Start WebSocket block listener if WS URL is configured.
	var wsClient *monitor.WSClient
	if cfg.SepoliaWSURL != "" {
		wsClient = monitor.NewWSClient(cfg.SepoliaWSURL)
		wsClient.Start()
		log.Println("WebSocket block listener started")
	} else {
		log.Fatalf("WebSocket URL is required for keeper operation")
	}

	// Create and start the keeper.
	k := keeper.New(cfg, store, rpcClient, wsClient, privateKey, chainClients, rpcClient)

	// Graceful shutdown setup.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// Log pool configuration summary.
	log.Println("--- Pool Configuration ---")
	for name, addr := range cfg.UniswapV2.Pools {
		log.Printf("  V2 %s: %s", name, addr)
	}
	for name, addr := range cfg.UniswapV3.Pools {
		log.Printf("  V3 %s: %s", name, addr)
	}
	for name, pc := range cfg.UniswapV4.Pools {
		log.Printf("  V4 %s: id=%s currency0=%s currency1=%s fee=%d", name, deriveV4PoolID(pc).Hex(), pc.Currency0, pc.Currency1, pc.Fee)
	}
	log.Println("---------------------------")

	log.Println("Keeper starting...")

	go func() {
		if err := k.Run(ctx); err != nil {
			log.Fatalf("Keeper run failed: %v", err)
		}
	}()

	// Start HTTP API server.
	apiHandler := api.NewAPI(store, rpcClient, cfg.Tokens)
	apiServer := &http.Server{
		Addr:    fmt.Sprintf(":%d", cfg.APIPort),
		Handler: apiHandler.Handler(),
	}
	go func() {
		log.Printf("API server listening on :%d", cfg.APIPort)
		if err := apiServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("API server error: %v", err)
		}
	}()

	// Wait for shutdown signal.
	sig := <-sigCh
	log.Printf("Received signal %v, shutting down...", sig)

	cancel()
	if wsClient != nil {
		wsClient.Stop()
	}
	if err := apiServer.Shutdown(context.Background()); err != nil {
		log.Printf("WARN: API server shutdown error: %v", err)
	}

	log.Println("Keeper stopped.")
	fmt.Println("dex-cex-sync keeper exited.")
}

// deriveV4PoolID computes the V4 pool ID as keccak256(abi.encode(PoolKey))[12:].
func deriveV4PoolID(pc config.V4PoolConfig) common.Address {
	data := make([]byte, 0, 32*5)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Currency0).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Currency1).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.Fee)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.TickSpacing)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Hooks).Bytes(), 32)...)
	hash := crypto.Keccak256Hash(data)
	return common.BytesToAddress(hash[12:])
}
