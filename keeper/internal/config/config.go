package config

import (
	"encoding/json"
	"fmt"
	"os"
)

// Config holds all configuration for the Keeper application.
type Config struct {
	SepoliaRPCURL  string         `json:"sepolia_rpc_url"`
	SepoliaWSURL   string         `json:"sepolia_ws_url"`
	PrivateKey     string         `json:"private_key"`
	KeeperAddress  string         `json:"keeper_address"`
	SQLitePath     string         `json:"sqlite_path"`
	APIPort        int            `json:"api_port"`
	BinanceAPIURL  string         `json:"binance_api_url"`
	Tokens         TokenConfig    `json:"tokens"`
	UniswapV2      V2Config       `json:"uniswap_v2"`
	UniswapV3      V3Config       `json:"uniswap_v3"`
	UniswapV4      V4Config       `json:"uniswap_v4"`
}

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

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		APIPort:       8080,
		SQLitePath:    "data/keeper.db",
		BinanceAPIURL: "https://api.binance.com",
	}
}

// Load reads configuration from a JSON file. If path is empty, the
// CONFIG_PATH environment variable is used. If that is also empty,
// defaults to "../deploy/config.json" (local dev from keeper/ dir).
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
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file %s: %w", path, err)
	}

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

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return cfg, nil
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
		return fmt.Errorf("keeper_address is required")
	}
	if c.Tokens.BTCBeta == "" {
		return fmt.Errorf("tokens.btc_beta is required")
	}
	if c.Tokens.ETHBeta == "" {
		return fmt.Errorf("tokens.eth_beta is required")
	}
	if c.Tokens.USDTBeta == "" {
		return fmt.Errorf("tokens.usdt_beta is required")
	}
	if c.APIPort <= 0 || c.APIPort > 65535 {
		return fmt.Errorf("api_port must be between 1 and 65535")
	}
	return nil
}
