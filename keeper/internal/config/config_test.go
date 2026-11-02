package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
)

// writeConfigFixture writes a config.json + contracts.json pair into a temp
// dir and returns the config path. extra keys are merged into the config
// object on top of the minimal valid set.
func writeConfigFixture(t *testing.T, extra map[string]any) string {
	t.Helper()

	dir := t.TempDir()

	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	contracts := `{
		"tokens": {
			"btcBeta": "0x00000000000000000000000000000000000000b1",
			"usdtBeta": "0x00000000000000000000000000000000000000b2",
			"ethBeta": "0x00000000000000000000000000000000000000b3"
		},
		"pools": {},
		"contracts": {}
	}`
	contractsPath := filepath.Join(dir, "contracts.json")
	if err := os.WriteFile(contractsPath, []byte(contracts), 0o644); err != nil {
		t.Fatalf("write contracts fixture: %v", err)
	}

	cfgJSON := map[string]any{
		"sepolia_rpc_url": "https://sepolia.example",
		"private_key":     fmt.Sprintf("0x%x", crypto.FromECDSA(key)),
		"contracts_path":  contractsPath,
	}
	for k, v := range extra {
		cfgJSON[k] = v
	}
	data, err := json.Marshal(cfgJSON)
	if err != nil {
		t.Fatalf("marshal config fixture: %v", err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, data, 0o644); err != nil {
		t.Fatalf("write config fixture: %v", err)
	}
	return cfgPath
}

func TestLoadCheckIntervalDefaultsToTwoBlocks(t *testing.T) {
	cfg, err := Load(writeConfigFixture(t, nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CheckIntervalBlocks != 2 {
		t.Errorf("CheckIntervalBlocks = %d, want 2 (default when check_interval_blocks is absent)", cfg.CheckIntervalBlocks)
	}
	if len(cfg.CheckIntervalOverrides) != 0 {
		t.Errorf("CheckIntervalOverrides = %v, want empty when check_interval_overrides is absent", cfg.CheckIntervalOverrides)
	}
}

func TestLoadCheckIntervalOverridesPerPool(t *testing.T) {
	path := writeConfigFixture(t, map[string]any{
		"check_interval_blocks": 3,
		"check_interval_overrides": map[string]int{
			"v4_eth_usdt": 4,
			"v2_btc_usdt": 1,
		},
	})
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CheckIntervalBlocks != 3 {
		t.Errorf("CheckIntervalBlocks = %d, want 3", cfg.CheckIntervalBlocks)
	}
	want := map[string]int{"v4_eth_usdt": 4, "v2_btc_usdt": 1}
	if len(cfg.CheckIntervalOverrides) != len(want) {
		t.Fatalf("CheckIntervalOverrides = %v, want %v", cfg.CheckIntervalOverrides, want)
	}
	for key, n := range want {
		if got := cfg.CheckIntervalOverrides[key]; got != n {
			t.Errorf("CheckIntervalOverrides[%s] = %d, want %d", key, got, n)
		}
	}
}

func TestLoadCheckIntervalRejectsNonPositive(t *testing.T) {
	tests := []struct {
		name  string
		extra map[string]any
		want  string // substring the error must name
	}{
		{
			name:  "explicit zero global interval",
			extra: map[string]any{"check_interval_blocks": 0},
			want:  "check_interval_blocks",
		},
		{
			name:  "negative global interval",
			extra: map[string]any{"check_interval_blocks": -2},
			want:  "check_interval_blocks",
		},
		{
			name: "zero per-pool override",
			extra: map[string]any{
				"check_interval_overrides": map[string]int{"v3_btc_usdt": 0},
			},
			want: "v3_btc_usdt",
		},
		{
			name: "negative per-pool override",
			extra: map[string]any{
				"check_interval_overrides": map[string]int{"v4_btc_usdt": -1},
			},
			want: "v4_btc_usdt",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeConfigFixture(t, tt.extra))
			if err == nil {
				t.Fatalf("Load() error = nil, want rejection of non-positive interval")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Load() error = %v, want it to name %q", err, tt.want)
			}
		})
	}
}

func TestLoadCheckIntervalRejectsUnknownPoolKey(t *testing.T) {
	path := writeConfigFixture(t, map[string]any{
		"check_interval_overrides": map[string]int{"v4_bt_usdt": 2}, // typo'd pair
	})
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load() error = nil, want rejection of unknown override pool key")
	}
	if !strings.Contains(err.Error(), "v4_bt_usdt") {
		t.Errorf("Load() error = %v, want it to name the unknown key %q", err, "v4_bt_usdt")
	}
}
