package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/config"
	"dex-cex-sync/keeper/internal/db"
	"dex-cex-sync/keeper/internal/events"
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
		v3Client := chain.NewV3Client(
			rpcClient,
			common.HexToAddress(cfg.UniswapV3.Factory),
			common.HexToAddress(cfg.UniswapV3.QuoterV2),
			common.HexToAddress(cfg.UniswapV3.SwapRouter),
		)
		chainClients = append(chainClients, v3Client)
		log.Println("V3 chain client initialized")
	}

	if cfg.UniswapV4.PoolManager != "" {
		v4Client := chain.NewV4Client(
			rpcClient,
			common.HexToAddress(cfg.UniswapV4.PoolManager),
			common.HexToAddress(cfg.UniswapV4.Quoter),
		)
		chainClients = append(chainClients, v4Client)
		log.Println("V4 chain client initialized")
	}

	log.Printf("Initialized %d chain client(s)", len(chainClients))

	// Collect V2 pool addresses for event scanning.
	var v2PoolAddrs []string
	for _, addr := range cfg.UniswapV2.Pools {
		v2PoolAddrs = append(v2PoolAddrs, addr)
	}

	// Initialize event scanner with cursor from database.
	eventScanner, err := events.NewScanner(rpcClient, store, v2PoolAddrs)
	if err != nil {
		log.Fatalf("Failed to initialize event scanner: %v", err)
	}
	log.Printf("Event scanner initialized (last scanned: %d)", eventScanner.LastScannedBlock())

	// Start WebSocket block listener if WS URL is configured.
	var wsClient *monitor.WSClient
	if cfg.SepoliaWSURL != "" {
		wsClient = monitor.NewWSClient(cfg.SepoliaWSURL)
		wsClient.Start()
		log.Println("WebSocket block listener started")
	}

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
	for name, addr := range cfg.UniswapV4.Pools {
		log.Printf("  V4 %s: %s", name, addr)
	}
	log.Println("---------------------------")

	log.Println("Keeper running. Press Ctrl+C to stop.")

	// Event loop: scan each new block for V2 Swap events.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case bh, ok := <-wsClient.Blocks():
				if !ok {
					return
				}
				if err := eventScanner.ScanBlock(ctx, bh.Number); err != nil {
					log.Printf("WARN: failed to scan block %d: %v", bh.Number, err)
				}
				// M3 price check and M4 correction will be integrated in Wave 2.
			case err, ok := <-wsClient.Errors():
				if !ok {
					return
				}
				log.Printf("WARN: WebSocket error: %v", err)
			}
		}
	}()

	// Wait for shutdown signal.
	sig := <-sigCh
	log.Printf("Received signal %v, shutting down...", sig)

	cancel()
	if wsClient != nil {
		wsClient.Stop()
	}

	_ = chainClients
	_ = eventScanner

	log.Println("Keeper stopped.")
	fmt.Println("dex-cex-sync keeper exited.")
}
