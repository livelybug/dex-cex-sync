// Command check-contract-code is a debug harness for the keeper startup guard
// (checkContractsHaveCode in keeper/internal/keeper/keeper.go).
//
// It loads configuration exactly like the keeper does (deploy/config.json →
// deploy/contracts.json) and eth_getCode's every configured contract against
// live Sepolia. Read-only: no signing, no state changes.
//
// Exit 0 (green): every configured contract holds bytecode.
// Exit 1 (red):   some configured address has no code — the keeper would exit
//                 at startup with "contract code check: <name> <addr> has no
//                 contract code". This is the reported symptom.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/config"
)

func main() {
	// Config validation requires a private key; this harness never signs, so a
	// dummy scalar satisfies it without touching the real key.
	if os.Getenv("PRIVATE_KEY") == "" {
		os.Setenv("PRIVATE_KEY", "0000000000000000000000000000000000000000000000000000000000000001")
	}

	cfg, err := config.Load("")
	must(err, "load config")

	rpc, err := ethclient.Dial(cfg.SepoliaRPCURL)
	must(err, "dial rpc")

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Minute)
	defer cancel()

	// Mirrors the contract list in keeper.checkContractsHaveCode.
	contracts := []struct{ name, address string }{
		{"v2Factory", cfg.UniswapV2.Factory},
		{"v2Router", cfg.UniswapV2.Router},
		{"v3Factory", cfg.UniswapV3.Factory},
		{"v3Quoter", cfg.UniswapV3.QuoterV2},
		{"v3Router", cfg.UniswapV3.SwapRouter},
		{"v4PoolManager", cfg.UniswapV4.PoolManager},
		{"v4Quoter", cfg.UniswapV4.Quoter},
		{"v4Router", cfg.UniswapV4.SwapRouter},
	}

	red := false
	for _, c := range contracts {
		addr := common.HexToAddress(c.address)
		code, err := rpc.CodeAt(ctx, addr, nil)
		must(err, "eth_getCode "+c.name)
		if len(code) == 0 {
			fmt.Printf("RED  %s %s has no contract code\n", c.name, addr.Hex())
			red = true
			continue
		}
		fmt.Printf("OK   %s %s code=%d bytes\n", c.name, addr.Hex(), len(code))
	}

	if red {
		fmt.Println("\nVERDICT: RED — keeper startup would fail its contract code check")
		os.Exit(1)
	}
	fmt.Println("\nVERDICT: GREEN — all configured contracts hold code; keeper startup check passes")
}

func must(err error, what string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
		os.Exit(2)
	}
}
