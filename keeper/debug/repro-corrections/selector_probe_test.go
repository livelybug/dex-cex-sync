package main

// Throwaway probe: does the official Sepolia V4 Quoter (0x61b3…9227) expose
// quoteExactInputSingle with the flat-params signature the keeper's ABI uses,
// or the newer struct-param signature? Greps the runtime bytecode's dispatch
// table for both selectors. Skipped unless SEPOLIA_RPC_URL is set.

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
)

const v4QuoterStructABI = `[
  {"inputs":[{"components":[
    {"components":[
      {"internalType":"address","name":"currency0","type":"address"},
      {"internalType":"address","name":"currency1","type":"address"},
      {"internalType":"uint24","name":"fee","type":"uint24"},
      {"internalType":"int24","name":"tickSpacing","type":"int24"},
      {"internalType":"address","name":"hooks","type":"address"}
    ],"internalType":"struct PoolKey","name":"key","type":"tuple"},
    {"internalType":"bool","name":"zeroForOne","type":"bool"},
    {"internalType":"uint128","name":"exactAmount","type":"uint128"},
    {"internalType":"bytes","name":"hookData","type":"bytes"}
  ],"internalType":"struct V4Quoter.QuoteExactSingleParams","name":"params","type":"tuple"}],
  "name":"quoteExactInputSingle","outputs":[],"stateMutability":"nonpayable","type":"function"}
]`

func TestProbeV4QuoterSelectors(t *testing.T) {
	if os.Getenv("SEPOLIA_RPC_URL") == "" {
		t.Skip("SEPOLIA_RPC_URL not set")
	}

	flatABI, err := abi.JSON(strings.NewReader(`[
  {"inputs":[
    {"components":[
      {"internalType":"address","name":"currency0","type":"address"},
      {"internalType":"address","name":"currency1","type":"address"},
      {"internalType":"uint24","name":"fee","type":"uint24"},
      {"internalType":"int24","name":"tickSpacing","type":"int24"},
      {"internalType":"address","name":"hooks","type":"address"}
    ],"internalType":"struct PoolKey","name":"key","type":"tuple"},
    {"internalType":"bool","name":"zeroForOne","type":"bool"},
    {"internalType":"uint128","name":"exactAmount","type":"uint128"},
    {"internalType":"bytes","name":"hookData","type":"bytes"}
  ],"name":"quoteExactInputSingle","outputs":[],"stateMutability":"nonpayable","type":"function"}
]`))
	if err != nil {
		t.Fatal(err)
	}
	structABI, err := abi.JSON(strings.NewReader(v4QuoterStructABI))
	if err != nil {
		t.Fatal(err)
	}

	flatSel := common.Bytes2Hex(flatABI.Methods["quoteExactInputSingle"].ID)
	structSel := common.Bytes2Hex(structABI.Methods["quoteExactInputSingle"].ID)
	t.Logf("flat-params selector:  0x%s (keeper's current ABI)", flatSel)
	t.Logf("struct-param selector: 0x%s (newer v4-periphery)", structSel)

	rpc, err := ethclient.Dial(os.Getenv("SEPOLIA_RPC_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer rpc.Close()

	code, err := rpc.CodeAt(context.Background(), common.HexToAddress("0x61b3f2011a92d183c7dbadbda940a7555ccf9227"), nil)
	if err != nil {
		t.Fatal(err)
	}
	hex := common.Bytes2Hex(code)
	t.Logf("bytecode contains flat-params selector:  %v", strings.Contains(hex, flatSel))
	t.Logf("bytecode contains struct-param selector: %v", strings.Contains(hex, structSel))
}
