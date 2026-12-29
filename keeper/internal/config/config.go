package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ethereum/go-ethereum/crypto"
)

// Config holds all configuration for the Keeper application.
// Runtime settings come from config.json; chain addresses come from contracts.json.
type Config struct {
	SepoliaRPCURL string `json:"sepolia_rpc_url"`
	SepoliaWSURL  string `json:"sepolia_ws_url"`
	PrivateKey    string `json:"private_key"`
	KeeperAddress string `json:"keeper_address"`
	SQLitePath    string `json:"sqlite_path"`
	APIPort       int    `json:"api_port"`
	BinanceAPIURL string `json:"binance_api_url"`
	BinanceWSURL  string `json:"binance_ws_url"`
	ContractsPath string `json:"contracts_path"`

	// CheckIntervalBlocks is the default price-check interval in blocks for
	// every pool without a CheckIntervalOverrides entry (issue #53).
	CheckIntervalBlocks    int            `json:"check_interval_blocks"`
	CheckIntervalOverrides map[string]int `json:"check_interval_overrides"`

	Tokens    TokenConfig `json:"tokens"`
	UniswapV2 V2Config    `json:"uniswap_v2"`
	UniswapV3 V3Config    `json:"uniswap_v3"`
	UniswapV4 V4Config    `json:"uniswap_v4"`

	configFilePath string
}

// DefaultCheckIntervalBlocks is the check interval applied when
// check_interval_blocks is absent from config.json (issue #53).
const DefaultCheckIntervalBlocks = 2

// TokenConfig holds deployed token addresses.
type TokenConfig struct {
	BTCBeta  string `json:"btc_beta"`
	ETHBeta  string `json:"eth_beta"`
	USDTBeta string `json:"usdt_beta"`
}

// V2Config holds Uniswap V2 contract addresses.
type V2Config struct {
	Factory string            `json:"factory"`
	Router  string            `json:"router"`
	Pools   map[string]string `json:"pools"`
}

// V3Config holds Uniswap V3 contract addresses.
type V3Config struct {
	Factory    string            `json:"factory"`
	QuoterV2   string            `json:"quoter_v2"`
	SwapRouter string            `json:"swap_router"`
	Pools      map[string]string `json:"pools"`
}

// V4PoolConfig holds the PoolKey fields for a Uniswap V4 pool.
type V4PoolConfig struct {
	Currency0   string `json:"currency0"`
	Currency1   string `json:"currency1"`
	Fee         uint32 `json:"fee"`
	TickSpacing int32  `json:"tick_spacing"`
	Hooks       string `json:"hooks"`
}

// V4Config holds Uniswap V4 contract addresses.
type V4Config struct {
	PoolManager string                  `json:"pool_manager"`
	Quoter      string                  `json:"quoter"`
	SwapRouter  string                  `json:"swap_router"`
	Pools       map[string]V4PoolConfig `json:"pools"`
}

// ContractsFile mirrors contracts.json structure (single source of truth for chain addresses).
type ContractsFile struct {
	Tokens struct {
		BTCBeta  string `json:"btcBeta"`
		USDTBeta string `json:"usdtBeta"`
		ETHBeta  string `json:"ethBeta"`
	} `json:"tokens"`
	Pools struct {
		V2 struct {
			BTCUSDT string `json:"btcUsdt"`
			ETHUSDT string `json:"ethUsdt"`
			ETHBTC  string `json:"ethBtc"`
		} `json:"v2"`
		V3 struct {
			BTCUSDT string `json:"btcUsdt"`
			ETHUSDT string `json:"ethUsdt"`
			ETHBTC  string `json:"ethBtc"`
		} `json:"v3"`
		V4 map[string]V4PoolConfig `json:"v4"`
	} `json:"pools"`
	Contracts struct {
		V4SwapRouter  string `json:"v4SwapRouter"`
		V4PoolManager string `json:"v4PoolManager"`
		V4Quoter       string `json:"v4Quoter"`
		V3SwapRouter  string `json:"v3SwapRouter"`
		V2Factory     string `json:"v2Factory"`
		V2Router      string `json:"v2Router"`
		V3Factory     string `json:"v3Factory"`
		V3Quoter      string `json:"v3Quoter"`
	} `json:"contracts"`
	Network string `json:"network"`
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		APIPort:             8080,
		SQLitePath:          "data/keeper.db",
		BinanceAPIURL:       "https://api.binance.com",
		BinanceWSURL:        "wss://stream.binance.com:443",
		ContractsPath:       "./contracts.json",
		CheckIntervalBlocks: DefaultCheckIntervalBlocks,
	}
}

// Load reads configuration from a JSON file, then merges chain addresses
// from contracts.json. KeeperAddress is derived from PrivateKey.
func Load(path string) (*Config, error) {
	if path == "" {
		path = os.Getenv("CONFIG_PATH")
	}
	if path == "" {
		path = "../deploy/config.json"
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file %s: %w", path, err)
	}

	cfg := DefaultConfig()
	cfg.configFilePath = path
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file %s: %w", path, err)
	}

	// Override runtime settings from environment.
	if v := os.Getenv("SEPOLIA_RPC_URL"); v != "" {
		cfg.SepoliaRPCURL = v
	}
	if v := os.Getenv("SEPOLIA_WS_URL"); v != "" {
		cfg.SepoliaWSURL = v
	}
	if v := os.Getenv("PRIVATE_KEY"); v != "" {
		cfg.PrivateKey = v
	}
	if v := os.Getenv("SQLITE_PATH"); v != "" {
		cfg.SQLitePath = v
	}

	// Derive keeper address from private key.
	keeperAddr, err := deriveKeeperAddress(cfg.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("failed to derive keeper address: %w", err)
	}
	cfg.KeeperAddress = keeperAddr

	// Load chain addresses from contracts.json.
	if err := cfg.loadContracts(); err != nil {
		return nil, fmt.Errorf("failed to load contracts: %w", err)
	}

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return cfg, nil
}

func deriveKeeperAddress(privateKeyHex string) (string, error) {
	if privateKeyHex == "" {
		return "", fmt.Errorf("private_key is required to derive keeper address")
	}
	pkHex := privateKeyHex
	if len(pkHex) > 2 && (pkHex[:2] == "0x" || pkHex[:2] == "0X") {
		pkHex = pkHex[2:]
	}
	privateKey, err := crypto.HexToECDSA(pkHex)
	if err != nil {
		return "", fmt.Errorf("invalid private key: %w", err)
	}
	address := crypto.PubkeyToAddress(privateKey.PublicKey)
	return address.Hex(), nil
}

// loadContracts reads contracts.json and populates chain address fields.
func (c *Config) loadContracts() error {
	contractsPath := c.ContractsPath
	if !filepath.IsAbs(contractsPath) {
		contractsPath = filepath.Join(filepath.Dir(c.configFilePath), contractsPath)
	}

	data, err := os.ReadFile(contractsPath)
	if err != nil {
		return fmt.Errorf("failed to read contracts file %s: %w", contractsPath, err)
	}

	var cf ContractsFile
	if err := json.Unmarshal(data, &cf); err != nil {
		return fmt.Errorf("failed to parse contracts file %s: %w", contractsPath, err)
	}

	// Token addresses
	c.Tokens = TokenConfig{
		BTCBeta:  cf.Tokens.BTCBeta,
		ETHBeta:  cf.Tokens.ETHBeta,
		USDTBeta: cf.Tokens.USDTBeta,
	}

	// V2 addresses
	c.UniswapV2 = V2Config{
		Factory: cf.Contracts.V2Factory,
		Router:  cf.Contracts.V2Router,
		Pools: map[string]string{
			"btc_usdt": cf.Pools.V2.BTCUSDT,
			"eth_usdt": cf.Pools.V2.ETHUSDT,
			"eth_btc":  cf.Pools.V2.ETHBTC,
		},
	}

	// V3 addresses
	c.UniswapV3 = V3Config{
		Factory:    cf.Contracts.V3Factory,
		QuoterV2:   cf.Contracts.V3Quoter,
		SwapRouter: cf.Contracts.V3SwapRouter,
		Pools: map[string]string{
			"btc_usdt": cf.Pools.V3.BTCUSDT,
			"eth_usdt": cf.Pools.V3.ETHUSDT,
			"eth_btc":  cf.Pools.V3.ETHBTC,
		},
	}

	// V4 addresses (convert camelCase keys to snake_case for consistency)
	v4Pools := make(map[string]V4PoolConfig)
	for key, pool := range cf.Pools.V4 {
		snakeKey := camelToSnake(key)
		v4Pools[snakeKey] = pool
	}
	c.UniswapV4 = V4Config{
		PoolManager: cf.Contracts.V4PoolManager,
		Quoter:      cf.Contracts.V4Quoter,
		SwapRouter:  cf.Contracts.V4SwapRouter,
		Pools:       v4Pools,
	}

	return nil
}

// validate checks that required fields are present.
func (c *Config) validate() error {
	if c.SepoliaRPCURL == "" {
		return fmt.Errorf("sepolia_rpc_url is required")
	}
	if c.PrivateKey == "" {
		return fmt.Errorf("private_key is required")
	}
	if c.KeeperAddress == "" {
		return fmt.Errorf("keeper_address derivation failed")
	}
	if c.Tokens.BTCBeta == "" {
		return fmt.Errorf("tokens.btc_beta is required (check contracts.json)")
	}
	if c.Tokens.ETHBeta == "" {
		return fmt.Errorf("tokens.eth_beta is required (check contracts.json)")
	}
	if c.Tokens.USDTBeta == "" {
		return fmt.Errorf("tokens.usdt_beta is required (check contracts.json)")
	}
	if c.APIPort <= 0 || c.APIPort > 65535 {
		return fmt.Errorf("api_port must be between 1 and 65535")
	}
	if c.CheckIntervalBlocks <= 0 {
		return fmt.Errorf("check_interval_blocks must be a positive number of blocks (got %d)", c.CheckIntervalBlocks)
	}
	for key, blocks := range c.CheckIntervalOverrides {
		if !validCheckIntervalPoolKeys[key] {
			keys := make([]string, 0, len(validCheckIntervalPoolKeys))
			for validKey := range validCheckIntervalPoolKeys {
				keys = append(keys, validKey)
			}
			sort.Strings(keys)
			return fmt.Errorf("check_interval_overrides: unknown pool %q (valid keys: %s)", key, strings.Join(keys, ", "))
		}
		if blocks <= 0 {
			return fmt.Errorf("check_interval_overrides.%s must be a positive number of blocks (got %d)", key, blocks)
		}
	}
	return nil
}

// validCheckIntervalPoolKeys is the legal check_interval_overrides vocabulary:
// one <version>_<pair> key per monitored pool (issue #53). Mirrors the
// trackedPools set in keeper.buildPoolEntries.
var validCheckIntervalPoolKeys = map[string]bool{
	"v2_btc_usdt": true,
	"v3_btc_usdt": true,
	"v4_btc_usdt": true,
	"v4_eth_usdt": true,
	"v4_eth_btc":  true,
}

func camelToSnake(s string) string {
	var result []byte
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				result = append(result, '_')
			}
			result = append(result, byte(r+32))
		} else {
			result = append(result, byte(r))
		}
	}
	return string(result)
}