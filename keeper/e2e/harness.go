// Package e2e holds the live-Sepolia correction E2E harness (issue #59).
// The pure helpers here are hermetically tested in harness_unit_test.go; the
// live tests that use them live in correction_integration_test.go behind the
// `integration` build tag.
package e2e

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/binance"
	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/config"
	"dex-cex-sync/keeper/internal/executor"
	"dex-cex-sync/keeper/internal/monitor"
)

// initializedTicksInWord decodes one Uniswap V3 tickBitmap word (a 32-byte
// big-endian uint256) into the tick numbers it marks initialized, ascending.
// Per v3-core TickBitmap.position: tick t lives at word t>>8, bit t&0xff;
// bit p of the integer is byte 31−p/8, shift p%8.
func initializedTicksInWord(word []byte, wordIndex int) []int {
	if len(word) != 32 {
		return nil
	}
	var ticks []int
	for i := 31; i >= 0; i-- { // byte 31 holds bit 0 → scan LSB-first
		b := word[i]
		for j := 0; j < 8; j++ {
			if b&(1<<j) != 0 {
				bitPos := (31-i)*8 + j
				ticks = append(ticks, wordIndex*256+int(bitPos))
			}
		}
	}
	return ticks // already ascending
}

// tickPriceRatio returns the price ratio between two ticks: V3 prices are
// 1.0001^tick in token1-per-token0, so moving fromTick → toTick multiplies
// the price by 1.0001^(toTick−fromTick).
func tickPriceRatio(fromTick, toTick int) float64 {
	return math.Pow(1.0001, float64(toTick-fromTick))
}

// parseEnvFile parses deploy/.env's KEY=VALUE format; comments (#) and lines
// without '=' are ignored.
func parseEnvFile(content string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return out
}

// deriveWSURL turns an HTTPS RPC URL into its WebSocket sibling for the
// providers this repo uses: publicnode/alchemy expose wss on the same path,
// infura inserts a /ws segment before /v3. ws(s) URLs and "" pass through.
func deriveWSURL(rpcURL string) string {
	if rpcURL == "" || strings.HasPrefix(rpcURL, "ws://") || strings.HasPrefix(rpcURL, "wss://") {
		return rpcURL
	}
	if !strings.HasPrefix(rpcURL, "https://") && !strings.HasPrefix(rpcURL, "http://") {
		return ""
	}
	ws := "wss://" + strings.TrimPrefix(strings.TrimPrefix(rpcURL, "https://"), "http://")
	// infura: https://sepolia.infura.io/v3/KEY → wss://sepolia.infura.io/ws/v3/KEY
	if host, path, ok := strings.Cut(ws, "/v3"); ok && strings.HasSuffix(host, ".infura.io") {
		return host + "/ws/v3" + path
	}
	return ws
}

// phaseResult records one shock→correction cycle for the run summary.
type phaseResult struct {
	Pool       string  // pool key, e.g. "v3_btc_usdt"
	Dir        string  // "down" | "up"
	Factor     float64 // shock target as a multiple of the pre-shock pool price
	Passed     bool
	PassOffset int     // blocks after the shock tx mined when deviation first hit band
	Window     int     // 2N monitoring window in blocks
	FinalDev   float64 // deviation at the pass block, or the last observed
	Err        string  // failure reason, "" on pass
}

// renderPhaseSummary renders one line per phase:
//
//	PASS v3_btc_usdt down (x0.90): in band at block +3/6, dev 0.12%
//	FAIL v3_btc_usdt up (x1.15): dev 9.80% after 6/6 blocks: <reason>
func renderPhaseSummary(results []phaseResult) string {
	var b strings.Builder
	for _, r := range results {
		if r.Passed {
			fmt.Fprintf(&b, "PASS %s %s (x%.2f): in band at block +%d/%d, dev %.2f%%\n",
				r.Pool, r.Dir, r.Factor, r.PassOffset, r.Window, r.FinalDev*100)
			continue
		}
		fmt.Fprintf(&b, "FAIL %s %s (x%.2f): dev %.2f%% after %d/%d blocks: %s\n",
			r.Pool, r.Dir, r.Factor, r.FinalDev*100, r.Window, r.Window, r.Err)
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Live harness. Everything below talks to Sepolia / Binance / a keeper and
// is exercised only by the integration-tagged tests.
// ---------------------------------------------------------------------------

// defaultKeeperAPIURL is the Cloudflare container (DEPLOYMENT.md §11); used
// unless KEEPER_API_URL overrides it.
const defaultKeeperAPIURL = "https://dex-keeper.livelybug.workers.dev"

const sepoliaChainID = 11155111

// Shock targets as multiples of the pre-shock pool price (issue #59: 0.90×
// down, then 1.15× up — both inside the one-swap-correctable envelope of
// ~≤17% down / ≤21% up that the 10% depth cap allows the keeper to fix).
const (
	shockFactorDown = 0.90
	shockFactorUp   = 1.15
)

// monitoredPoolKeys is the run order of issue #59: V3 first, then the V4s.
var monitoredPoolKeys = []string{"v3_btc_usdt", "v4_btc_usdt", "v4_eth_usdt", "v4_eth_btc"}

// poolSpec describes one pool under test, mirroring keeper.PoolEntry's
// essentials plus the client wired for the same signer the keeper uses.
type poolSpec struct {
	Key       string // check_interval_overrides key, e.g. "v3_btc_usdt"
	Pair      string // "btc_usdt" | "eth_usdt" | "eth_btc"
	Version   chain.PoolVersion
	Address   common.Address // V3 pool; V4 truncated pool-ID address
	Base      common.Address
	Quote     common.Address
	IsDerived bool
	Client    chain.ChainClient
}

// harness bundles everything a live phase needs.
type harness struct {
	t         testingT
	cfg       *config.Config
	rpc       *ethclient.Client
	pk        *ecdsa.PrivateKey
	binance   *binance.Client
	keeperAPI string // base URL of the keeper under test (remote or local)
	pools     map[string]poolSpec
}

// testingT is the slice of *testing.T the harness uses; it keeps the harness
// testable without dragging *testing.T into untagged builds' signatures.
type testingT interface {
	Logf(format string, args ...any)
	Skipf(format string, args ...any)
	Fatalf(format string, args ...any)
	Helper()
}

// repoRootDir locates the repository root from this file's path.
func repoRootDir() string {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(thisFile))) // e2e/ → keeper/ → repo
}

// envOrDotEnv reads an env var, falling back to deploy/.env (the same file
// scripts/start-local.sh sources).
func envOrDotEnv(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	raw, err := os.ReadFile(filepath.Join(repoRootDir(), "deploy", ".env"))
	if err != nil {
		return ""
	}
	return parseEnvFile(string(raw))[key]
}

// newHarness loads config, dials Sepolia, builds chain clients whose
// transactor signs with the keeper EOA (the manipulator of issue #59), and
// resolves which keeper API the test runs against. Skips when env is absent.
func newHarness(t testingT) *harness {
	t.Helper()

	rpcURL := envOrDotEnv("SEPOLIA_RPC_URL")
	pkHex := envOrDotEnv("PRIVATE_KEY")
	if rpcURL == "" || pkHex == "" {
		t.Skipf("SEPOLIA_RPC_URL and PRIVATE_KEY are required (env or deploy/.env); skipping live E2E")
	}
	// config.Load overrides from os.Environ only, so export the .env
	// fallbacks the way start-local.sh's `source deploy/.env` would.
	if os.Getenv("SEPOLIA_RPC_URL") == "" {
		os.Setenv("SEPOLIA_RPC_URL", rpcURL)
	}
	if os.Getenv("PRIVATE_KEY") == "" {
		os.Setenv("PRIVATE_KEY", pkHex)
	}

	cfg, err := config.Load(filepath.Join(repoRootDir(), "deploy", "config.json"))
	if err != nil {
		t.Fatalf("load deploy/config.json: %v", err)
	}

	rpc, err := ethclient.Dial(rpcURL)
	if err != nil {
		t.Fatalf("dial Sepolia RPC %s: %v", rpcURL, err)
	}

	pk, err := crypto.HexToECDSA(strings.TrimPrefix(strings.TrimPrefix(pkHex, "0x"), "0X"))
	if err != nil {
		t.Fatalf("parse PRIVATE_KEY: %v", err)
	}

	h := &harness{
		t:       t,
		cfg:     cfg,
		rpc:     rpc,
		pk:      pk,
		binance: binance.NewClient(binance.WithBaseURL(cfg.BinanceAPIURL)),
		pools:   buildPools(cfg, rpc, pk),
	}
	h.keeperAPI = resolveKeeperAPI(h)
	if resolveErr != nil {
		t.Fatalf("resolve keeper: %v", resolveErr)
	}
	return h
}

// buildPools mirrors keeper.buildPoolEntries for the four monitored non-V2
// pools, wiring each client's transactor with the same private key the
// deployed keeper signs corrections with.
func buildPools(cfg *config.Config, rpc *ethclient.Client, pk *ecdsa.PrivateKey) map[string]poolSpec {
	btc := common.HexToAddress(cfg.Tokens.BTCBeta)
	eth := common.HexToAddress(cfg.Tokens.ETHBeta)
	usdt := common.HexToAddress(cfg.Tokens.USDTBeta)

	v3Client := chain.NewV3Client(rpc,
		common.HexToAddress(cfg.UniswapV3.Factory),
		common.HexToAddress(cfg.UniswapV3.QuoterV2),
		common.HexToAddress(cfg.UniswapV3.SwapRouter))

	v4PoolKeys := make(map[common.Address]chain.V4PoolKey)
	for _, pc := range cfg.UniswapV4.Pools {
		v4PoolKeys[poolIDAddress(pc)] = poolKeyOf(pc)
	}
	v4Client := chain.NewV4Client(rpc,
		common.HexToAddress(cfg.UniswapV4.PoolManager),
		common.HexToAddress(cfg.UniswapV4.Quoter),
		common.HexToAddress(cfg.UniswapV4.SwapRouter),
		v4PoolKeys)

	chainID := big.NewInt(sepoliaChainID)
	v3Client.ConfigureTransactor(pk, chainID)
	v4Client.ConfigureTransactor(pk, chainID)

	pools := make(map[string]poolSpec, len(monitoredPoolKeys))
	for _, key := range monitoredPoolKeys {
		spec := poolSpec{
			Key:       key,
			Version:   chain.VersionV3,
			Client:    v3Client,
			IsDerived: false,
		}
		switch key {
		case "v3_btc_usdt":
			spec.Pair = "btc_usdt"
			spec.Address = common.HexToAddress(cfg.UniswapV3.Pools["btc_usdt"])
			spec.Base, spec.Quote = btc, usdt
		case "v4_btc_usdt":
			spec.Pair = "btc_usdt"
			spec.Version = chain.VersionV4
			spec.Address = poolIDAddress(cfg.UniswapV4.Pools["btc_usdt"])
			spec.Base, spec.Quote = btc, usdt
		case "v4_eth_usdt":
			spec.Pair = "eth_usdt"
			spec.Version = chain.VersionV4
			spec.Address = poolIDAddress(cfg.UniswapV4.Pools["eth_usdt"])
			spec.Base, spec.Quote = eth, usdt
		case "v4_eth_btc":
			spec.Pair = "eth_btc"
			spec.Version = chain.VersionV4
			spec.Address = poolIDAddress(cfg.UniswapV4.Pools["eth_btc"])
			spec.Base, spec.Quote = eth, btc
			spec.IsDerived = true
		default:
			continue
		}
		pools[key] = spec
	}
	return pools
}

// poolKeyOf converts a V4PoolConfig to the V4PoolKey the client consumes.
func poolKeyOf(pc config.V4PoolConfig) chain.V4PoolKey {
	return chain.V4PoolKey{
		Currency0:   common.HexToAddress(pc.Currency0),
		Currency1:   common.HexToAddress(pc.Currency1),
		Fee:         big.NewInt(int64(pc.Fee)),
		TickSpacing: big.NewInt(int64(pc.TickSpacing)),
		Hooks:       common.HexToAddress(pc.Hooks),
	}
}

// poolIDAddress maps a V4PoolConfig to its truncated pool-ID address, the
// form both the keeper and the V4 client key pools by.
func poolIDAddress(pc config.V4PoolConfig) common.Address {
	poolID := poolKeyOf(pc).PoolID()
	return common.BytesToAddress(poolID[12:])
}

// poolInterval mirrors keeper.poolInterval: the pool's
// check_interval_overrides entry, else check_interval_blocks.
func (h *harness) poolInterval(key string) int {
	if n, ok := h.cfg.CheckIntervalOverrides[key]; ok {
		return n
	}
	return h.cfg.CheckIntervalBlocks
}

// ---------------------------------------------------------------------------
// Keeper resolution: use the deployed keeper when it is healthy, else start
// one locally from this checkout (issue #59 runs against "the deployed
// keeper", but a stale or stopped deployment must not block the test — the
// harness brings its own).
// ---------------------------------------------------------------------------

const (
	// remoteGrace bounds how long a reachable-but-not-yet-healthy remote
	// keeper (e.g. cold-started, pools still converging) has before the
	// harness falls back to a local keeper.
	remoteGrace = 2 * time.Minute
	// localGrace bounds build + start + first checks + convergence of a
	// locally started keeper.
	localGrace = 5 * time.Minute
	// keeperPollInterval paces keeper-health polls.
	keeperPollInterval = 5 * time.Second
	// keeperFreshBlocks is the max lag (in blocks) between chain head and the
	// keeper's last checked block for it to count as alive.
	keeperFreshBlocks = 50
)

// keeperStatusJSON mirrors GET /api/keeper-status.
type keeperStatusJSON struct {
	Status           string `json:"status"`
	LastCheckedBlock uint64 `json:"last_checked_block"`
	Pools            []struct {
		PoolVersion string  `json:"pool_version"`
		Pair        string  `json:"pair"`
		Deviation   float64 `json:"deviation"`
	} `json:"pools"`
}

// keeperHTTP is the shared client for keeper API probes and diagnostics.
var keeperHTTP = &http.Client{Timeout: 10 * time.Second}

// resolvedKeeperAPI caches the process-wide decision so parallel tests never
// start two local keepers; localProc is stopped by the tagged TestMain.
var (
	resolveOnce    sync.Once
	resolvedAPI    string
	resolveErr     error
	localKeeperLog string // log path of a locally started keeper, "" if none
	localProc      *os.Process
)

// resolveKeeperAPI picks the keeper API to run against. The remote at
// KEEPER_API_URL (default the Cloudflare container) wins when it is online,
// serves /api/corrections, watches all four pools in band, and is fresh
// within keeperFreshBlocks; when NO keeper is reachable the harness builds
// ./cmd/keeper and runs it locally against the same config, waiting for the
// same health bar. A reachable-but-unhealthy keeper fails the run rather
// than racing a locally started twin on the same EOA.
func resolveKeeperAPI(h *harness) string {
	resolveOnce.Do(func() {
		remote := os.Getenv("KEEPER_API_URL")
		if remote == "" {
			remote = defaultKeeperAPIURL
		}
		if reachable(h, remote) {
			// Reachable gets a grace window (cold start, pools converging),
			// but a keeper that stays unhealthy FAILS the run instead of
			// racing a locally started one on the same EOA: the #48
			// in-flight guard is per-process, so two correcting keepers
			// would double-correct and clash on nonces.
			healthy, why := waitForKeeperHealthy(h, remote, remoteGrace)
			if healthy {
				h.t.Logf("testing against remote keeper at %s", remote)
				resolvedAPI = remote
				return
			}
			resolveErr = fmt.Errorf(
				"the keeper at %s is reachable but not usable (%s) — fix it, or stop it (deploy/cloudflare-keeper.sh stop) and rerun to fall back to a locally started keeper",
				remote, why)
			return
		}
		h.t.Logf("no keeper reachable at %s; starting a local keeper", remote)
		resolvedAPI, resolveErr = startLocalKeeper(h)
	})
	return resolvedAPI
}

// reachable reports whether the keeper's status endpoint answers HTTP at all.
func reachable(h *harness, apiURL string) bool {
	resp, err := keeperHTTP.Get(apiURL + "/api/keeper-status")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

// waitForKeeperHealthy polls until the keeper meets every pre-flight bar the
// issue sets — online, /api/corrections present, all four monitored pools
// within ±1%, snapshots fresh against chain head — or the timeout lapses.
// It returns the last failure reason on timeout.
func waitForKeeperHealthy(h *harness, apiURL string, timeout time.Duration) (bool, string) {
	deadline := time.Now().Add(timeout)
	var why string
	for {
		var ok bool
		ok, why = keeperHealthy(h, apiURL)
		if ok {
			return true, ""
		}
		if time.Now().After(deadline) {
			return false, why
		}
		time.Sleep(keeperPollInterval)
	}
}

// keeperHealthy checks one snapshot of the keeper's health: status online,
// corrections endpoint served, all monitored pools in band, and the last
// checked block within keeperFreshBlocks of chain head.
func keeperHealthy(h *harness, apiURL string) (bool, string) {
	resp, err := keeperHTTP.Get(apiURL + "/api/keeper-status")
	if err != nil {
		return false, fmt.Sprintf("GET /api/keeper-status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("/api/keeper-status returned %d", resp.StatusCode)
	}
	var st keeperStatusJSON
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return false, fmt.Sprintf("decode keeper status: %v", err)
	}
	if st.Status != "online" {
		return false, fmt.Sprintf("keeper status %q", st.Status)
	}

	// The corrections endpoint is the diagnostics channel a failed phase
	// dumps; a keeper without it (a pre-#45 build) is unusable for this test.
	corrResp, err := keeperHTTP.Get(apiURL + "/api/corrections")
	if err != nil {
		return false, fmt.Sprintf("GET /api/corrections: %v", err)
	}
	io.Copy(io.Discard, corrResp.Body)
	corrResp.Body.Close()
	if corrResp.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("/api/corrections returned %d (pre-#45 keeper build?)", corrResp.StatusCode)
	}

	// Dedupe the status rows by pool key (snapshots repeat pool addresses).
	deviations := make(map[string]float64, len(st.Pools))
	for _, p := range st.Pools {
		deviations[p.PoolVersion+"_"+p.Pair] = p.Deviation
	}
	for _, key := range monitoredPoolKeys {
		dev, ok := deviations[key]
		if !ok {
			return false, fmt.Sprintf("pool %s missing from keeper status", key)
		}
		if math.Abs(dev) >= 0.01 {
			return false, fmt.Sprintf("pool %s out of band: %+.3f%%", key, dev*100)
		}
	}

	head, err := h.rpc.BlockNumber(context.Background())
	if err != nil {
		return false, fmt.Sprintf("read chain head: %v", err)
	}
	// Only a head BEHIND ours counts as lag: a snapshot block ahead of our
	// head just means the keeper's RPC leads ours (uint64 subtraction would
	// otherwise wrap and declare a healthy keeper stale).
	if head > st.LastCheckedBlock && head-st.LastCheckedBlock > keeperFreshBlocks {
		return false, fmt.Sprintf("keeper is stale: last checked block %d is %d blocks behind head %d", st.LastCheckedBlock, head-st.LastCheckedBlock, head)
	}
	return true, ""
}

// startLocalKeeper builds ./cmd/keeper and runs it on a free API port with a
// throwaway SQLite and a patched copy of deploy/config.json (only api_port,
// sqlite_path and contracts_path differ — intervals stay exactly what the
// deployed config says). It waits for the keeper to become healthy and
// returns its API URL. The process is left for the tagged TestMain to stop.
func startLocalKeeper(h *harness) (string, error) {
	dir, err := os.MkdirTemp("", "e2e-keeper-")
	if err != nil {
		return "", fmt.Errorf("temp dir: %w", err)
	}

	// Pick a free API port (8080 may be taken by a dev keeper).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("pick port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	// Patch deploy/config.json → <tmp>/config.json as a generic JSON map so
	// unknown fields survive the round-trip.
	raw, err := os.ReadFile(filepath.Join(repoRootDir(), "deploy", "config.json"))
	if err != nil {
		return "", fmt.Errorf("read deploy/config.json: %w", err)
	}
	var cfgMap map[string]any
	if err := json.Unmarshal(raw, &cfgMap); err != nil {
		return "", fmt.Errorf("parse deploy/config.json: %w", err)
	}
	cfgMap["api_port"] = port
	cfgMap["sqlite_path"] = filepath.Join(dir, "keeper.db")
	cfgMap["contracts_path"] = filepath.Join(repoRootDir(), "deploy", "contracts.json")
	cfgPath := filepath.Join(dir, "config.json")
	patched, _ := json.MarshalIndent(cfgMap, "", "  ")
	if err := os.WriteFile(cfgPath, patched, 0o600); err != nil {
		return "", fmt.Errorf("write patched config: %w", err)
	}

	// Build the keeper binary from this checkout.
	bin := filepath.Join(dir, "keeper-bin")
	build := exec.Command("go", "build", "-o", bin, "./cmd/keeper")
	build.Dir = filepath.Join(repoRootDir(), "keeper")
	if out, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build ./cmd/keeper: %v\n%s", err, out)
	}

	// Run it, mirroring scripts/start-local.sh's env wiring.
	wsURL := envOrDotEnv("SEPOLIA_WS_URL")
	if wsURL == "" {
		wsURL = deriveWSURL(envOrDotEnv("SEPOLIA_RPC_URL"))
	}
	logPath := filepath.Join(dir, "keeper.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return "", fmt.Errorf("create keeper log: %w", err)
	}
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		"CONFIG_PATH="+cfgPath,
		"SEPOLIA_RPC_URL="+envOrDotEnv("SEPOLIA_RPC_URL"),
		"SEPOLIA_WS_URL="+wsURL,
		"PRIVATE_KEY="+envOrDotEnv("PRIVATE_KEY"),
	)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return "", fmt.Errorf("start keeper: %w", err)
	}

	localProc = cmd.Process
	localKeeperLog = logPath
	apiURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	h.t.Logf("local keeper started (pid %d, api %s, log %s)", cmd.Process.Pid, apiURL, logPath)

	if healthy, why := waitForKeeperHealthy(h, apiURL, localGrace); !healthy {
		return "", fmt.Errorf("local keeper did not become healthy within %s: %s (log: %s)", localGrace, why, logPath)
	}
	return apiURL, nil
}

// stopLocalKeeper kills a locally started keeper; called from the tagged
// TestMain so the process never outlives the test binary.
func stopLocalKeeper() {
	if localProc == nil {
		return
	}
	localProc.Kill()
	localProc.Wait()
}

// ---------------------------------------------------------------------------
// Pre-flight (issue #59): the keeper-side bars are enforced by
// resolveKeeperAPI/waitForKeeperHealthy; preflight adds the chain-side ones.
// ---------------------------------------------------------------------------

const (
	// minLowerHeadroom: the down phase lands at 0.90× plus the search's ±1%
	// tolerance, so the seeded range's lower edge must sit ≥12% below the
	// current price. Crossing it zeroes active liquidity — depth reads error
	// and the keeper skips correcting entirely (docs/bugs/v3-concentrated-depth-cap.md).
	minLowerHeadroom = 0.12
	// minUpperHeadroom guards the mirrored hazard on the up phase: 1.15× plus
	// ±1% plus margin. The issue lists only the lower-edge check; the upper
	// edge is checked because crossing IT equally strands the pool at L=0.
	minUpperHeadroom = 0.17
	// headroomScanWords bounds the tickBitmap scan on each side: 14 words =
	// 3584 ticks ≈ ±43%, beyond any seeded ±20% position.
	headroomScanWords = 14
	// minManipulatorETH is the gas floor for the manipulator EOA.
	minManipulatorETH = "50000000000000000" // 0.05 ETH in wei
)

// preflight runs the chain-side pre-flight checks: manipulator gas and the
// V3 btc_usdt seeded-range headroom on both edges.
func (h *harness) preflight(ctx context.Context) {
	manipulator := crypto.PubkeyToAddress(h.pk.PublicKey)
	balance, err := h.rpc.BalanceAt(ctx, manipulator, nil)
	if err != nil {
		h.t.Fatalf("pre-flight: read manipulator %s balance: %v", manipulator.Hex(), err)
	}
	if min, _ := new(big.Int).SetString(minManipulatorETH, 10); balance.Cmp(min) < 0 {
		h.t.Fatalf("pre-flight: manipulator %s has %s wei ETH, need ≥0.05 ETH for the run's swaps — faucet it and retry",
			manipulator.Hex(), balance.String())
	}
	h.t.Logf("pre-flight: manipulator %s gas %s wei OK", manipulator.Hex(), balance.String())

	v3 := h.pools["v3_btc_usdt"]
	if err := h.preflightV3Headroom(ctx, v3); err != nil {
		h.t.Fatalf("pre-flight: %v", err)
	}
}

// preflightV3Headroom verifies the V3 btc_usdt price sits far enough inside
// its seeded position's range on both edges, by locating the nearest
// initialized tick below and above the current tick through the pool's
// tickBitmap (the seeded position's edges are the only initialized ticks).
func (h *harness) preflightV3Headroom(ctx context.Context, pool poolSpec) error {
	tick, err := h.v3CurrentTick(ctx, pool.Address)
	if err != nil {
		return fmt.Errorf("read %s slot0: %w", pool.Key, err)
	}
	lower, err := h.nearestInitializedTick(ctx, pool.Address, tick, -1)
	if err != nil {
		return fmt.Errorf("locate range edge below %s: %w", pool.Key, err)
	}
	upper, err := h.nearestInitializedTick(ctx, pool.Address, tick, +1)
	if err != nil {
		return fmt.Errorf("locate range edge above %s: %w", pool.Key, err)
	}

	// Both headrooms are fractions of the CURRENT price — the same
	// denominator the shock's 0.90×/1.15× factors use. (Measured against
	// the edge price instead, a 12% bar would still admit a worst-case
	// 0.90××0.99 landing at 0.891× crossing an edge at 0.8929×.)
	downRoom := 1 - 1/tickPriceRatio(lower, tick) // how far price can fall
	upRoom := tickPriceRatio(tick, upper) - 1     // how far price can rise
	if downRoom < minLowerHeadroom {
		return fmt.Errorf("%s at tick %d has only %.1f%% headroom to its range lower edge (tick %d), need ≥%.0f%% — the 0.90× down shock would cross it, zeroing liquidity; re-center the position before testing",
			pool.Key, tick, downRoom*100, lower, minLowerHeadroom*100)
	}
	if upRoom < minUpperHeadroom {
		return fmt.Errorf("%s at tick %d has only %.1f%% headroom to its range upper edge (tick %d), need ≥%.0f%% — the 1.15× up shock would cross it, zeroing liquidity; re-center the position before testing",
			pool.Key, tick, upRoom*100, upper, minUpperHeadroom*100)
	}
	h.t.Logf("pre-flight: %s tick %d, lower edge %d (%.1f%% below), upper edge %d (%.1f%% above) — headroom OK",
		pool.Key, tick, lower, downRoom*100, upper, upRoom*100)
	return nil
}

// v3CurrentTick reads slot0.tick from a V3 pool.
func (h *harness) v3CurrentTick(ctx context.Context, pool common.Address) (int, error) {
	parsed, err := abi.JSON(strings.NewReader(v3Slot0MiniABI))
	if err != nil {
		return 0, err
	}
	data, err := parsed.Pack("slot0")
	if err != nil {
		return 0, err
	}
	raw, err := h.ethCall(ctx, pool, data)
	if err != nil {
		return 0, err
	}
	var out struct {
		SqrtPriceX96               *big.Int `abi:"sqrtPriceX96"`
		Tick                       *big.Int `abi:"tick"`
		ObservationIndex           uint16   `abi:"observationIndex"`
		ObservationCardinality     uint16   `abi:"observationCardinality"`
		ObservationCardinalityNext uint16   `abi:"observationCardinalityNext"`
		FeeProtocol                uint8    `abi:"feeProtocol"`
		Unlocked                   bool     `abi:"unlocked"`
	}
	if err := parsed.UnpackIntoInterface(&out, "slot0", raw); err != nil {
		return 0, err
	}
	return int(out.Tick.Int64()), nil
}

// nearestInitializedTick scans the pool's tickBitmap from fromTick in dir
// (−1 below, +1 above) for the closest initialized tick strictly beyond
// fromTick — the seeded position's near edge.
func (h *harness) nearestInitializedTick(ctx context.Context, pool common.Address, fromTick, dir int) (int, error) {
	parsed, err := abi.JSON(strings.NewReader(v3TickBitmapMiniABI))
	if err != nil {
		return 0, err
	}

	startWord := fromTick >> 8
	for w := 0; w < headroomScanWords; w++ {
		wordIndex := startWord + dir*w
		data, err := parsed.Pack("tickBitmap", int16(wordIndex))
		if err != nil {
			return 0, err
		}
		raw, err := h.ethCall(ctx, pool, data)
		if err != nil {
			return 0, err
		}
		var word [32]byte
		copy(word[:], raw)
		if tick, found := nearestTickBeyond(initializedTicksInWord(word[:], wordIndex), fromTick, dir); found {
			return tick, nil
		}
	}
	return 0, fmt.Errorf("no initialized tick within %d words of tick %d", headroomScanWords, fromTick)
}

// ethCall is a minimal raw eth_call helper for the pre-flight probes.
func (h *harness) ethCall(ctx context.Context, to common.Address, data []byte) ([]byte, error) {
	msg := ethereum.CallMsg{To: &to, Data: data}
	return h.rpc.CallContract(ctx, msg, nil)
}

const v3Slot0MiniABI = `[
	{"inputs":[],"name":"slot0","outputs":[{"internalType":"uint160","name":"sqrtPriceX96","type":"uint160"},{"internalType":"int24","name":"tick","type":"int24"},{"internalType":"uint16","name":"observationIndex","type":"uint16"},{"internalType":"uint16","name":"observationCardinality","type":"uint16"},{"internalType":"uint16","name":"observationCardinalityNext","type":"uint16"},{"internalType":"uint8","name":"feeProtocol","type":"uint8"},{"internalType":"bool","name":"unlocked","type":"bool"}],"stateMutability":"view","type":"function"}
]`

const v3TickBitmapMiniABI = `[
	{"inputs":[{"internalType":"int16","name":"word","type":"int16"}],"name":"tickBitmap","outputs":[{"internalType":"uint256","name":"","type":"uint256"}],"stateMutability":"view","type":"function"}
]`

// ---------------------------------------------------------------------------
// Phase runner: shock a pool, then watch it return to band.
// ---------------------------------------------------------------------------

// passThreshold mirrors monitor.IsOverThreshold's 1% band: a block passes
// when |deviation| is strictly inside it.
const passThreshold = 0.01

// phasePlan is one shock→correction cycle.
type phasePlan struct {
	PoolKey string
	Dir     string  // "down" | "up"
	Factor  float64 // shock target = factor × pre-shock pool price
}

// bothDirections returns the down (0.90×) then up (1.15×) plans for a pool.
func bothDirections(poolKey string) []phasePlan {
	return []phasePlan{
		{PoolKey: poolKey, Dir: "down", Factor: shockFactorDown},
		{PoolKey: poolKey, Dir: "up", Factor: shockFactorUp},
	}
}

// traceRow is one monitored block of the per-block price trace.
type traceRow struct {
	Offset int // blocks after the shock tx mined
	Block  uint64
	Chain  float64
	Ref    float64
	Dev    float64
}

// runPhases runs plans sequentially, aborting on the first failure (issue
// #59: abort the whole run, exit non-zero — the caller fatals).
func (h *harness) runPhases(ctx context.Context, plans []phasePlan) []phaseResult {
	results := make([]phaseResult, 0, len(plans))
	for _, plan := range plans {
		res := h.runPhase(ctx, plan)
		results = append(results, res)
		if !res.Passed {
			return results
		}
	}
	return results
}

// runPhase executes one shock→correction cycle:
//
//  1. size the shock with the keeper's own SearchOptimalAmount against a
//     target of factor × the current pool price (issue #59: reuse, don't
//     reinvent), capped at the same 10%-of-input-side-depth limit;
//  2. sign and send the manipulation swap as the keeper EOA;
//  3. for 2N blocks from the tx being MINED, sample pool price and live
//     Binance each block — first block inside ±1% passes.
func (h *harness) runPhase(ctx context.Context, plan phasePlan) phaseResult {
	pool, ok := h.pools[plan.PoolKey]
	if !ok {
		h.t.Fatalf("unknown pool key %q", plan.PoolKey)
	}
	window := 2 * h.poolInterval(pool.Key)
	res := phaseResult{Pool: pool.Key, Dir: plan.Dir, Factor: plan.Factor, Window: window}

	// Size the shock.
	pp, err := pool.Client.GetPoolPrice(ctx, pool.Address)
	if err != nil {
		res.Err = fmt.Sprintf("read pool price: %v", err)
		return res
	}
	chainPrice := basePrice(pp, pool)
	shockTarget := chainPrice * plan.Factor
	shockDev := monitor.CalculateDeviation(chainPrice, shockTarget)
	tokenIn, isSellBase := executor.DetermineDirection(shockDev, pool.Base, pool.Quote)

	reserveLimit, err := h.depthLimit(ctx, pool, pp, tokenIn)
	if err != nil {
		res.Err = err.Error()
		return res
	}
	dirWord := "sell"
	if !isSellBase {
		dirWord = "buy"
	}
	h.t.Logf("%s %s: pool price %.8f → shock target %.8f (%s base, tokenIn %s, reserve cap %s wei)",
		pool.Key, plan.Dir, chainPrice, shockTarget, dirWord, tokenIn.Hex(), reserveLimit.String())

	search, err := executor.SearchOptimalAmount(ctx, pool.Client, pool.Address, tokenIn, isSellBase,
		shockTarget, reserveLimit, executor.DefaultSearchConfig())
	if err != nil {
		res.Err = fmt.Sprintf("size shock: %v", err)
		return res
	}
	h.t.Logf("%s %s: sized shock %s wei (est. out %s)", pool.Key, plan.Dir,
		search.AmountIn.String(), search.Quote.AmountOut.String())

	// Send it.
	tx, err := pool.Client.(chain.PoolTrader).ExecuteSwap(ctx, pool.Address, tokenIn, search.AmountIn, big.NewInt(0))
	if err != nil {
		res.Err = fmt.Sprintf("send manipulation swap: %v", err)
		return res
	}
	receipt, err := h.waitForReceipt(ctx, tx.Hash())
	if err != nil {
		res.Err = fmt.Sprintf("wait for manipulation tx %s: %v", tx.Hash().Hex(), err)
		return res
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		res.Err = fmt.Sprintf("manipulation tx %s reverted", tx.Hash().Hex())
		return res
	}
	shockBlock := receipt.BlockNumber.Uint64()
	h.t.Logf("%s %s: shock tx %s mined in block %d; monitoring %d blocks (2N, N=%d)",
		pool.Key, plan.Dir, tx.Hash().Hex(), shockBlock, window, window/2)

	// Watch the window, one block at a time.
	trace := make([]traceRow, 0, window)
	for i := 1; i <= window; i++ {
		if err := h.waitForBlock(ctx, shockBlock+uint64(i)); err != nil {
			res.Err = fmt.Sprintf("wait for block %d: %v", shockBlock+uint64(i), err)
			h.dumpFailureDiagnostics(res, trace)
			return res
		}
		pp, err := pool.Client.GetPoolPrice(ctx, pool.Address)
		if err != nil {
			res.Err = fmt.Sprintf("read pool price at block +%d: %v", i, err)
			h.dumpFailureDiagnostics(res, trace)
			return res
		}
		chain := basePrice(pp, pool)
		ref, err := h.liveRef(ctx, pool, pp)
		if err != nil {
			res.Err = fmt.Sprintf("fetch Binance reference at block +%d: %v", i, err)
			h.dumpFailureDiagnostics(res, trace)
			return res
		}
		dev := monitor.CalculateDeviation(chain, ref)
		row := traceRow{Offset: i, Block: shockBlock + uint64(i), Chain: chain, Ref: ref, Dev: dev}
		trace = append(trace, row)
		h.t.Logf("%s %s: block +%d/%d pool=%.8f binance=%.8f dev=%+.3f%%",
			pool.Key, plan.Dir, i, window, chain, ref, dev*100)

		if math.Abs(dev) < passThreshold {
			res.Passed = true
			res.PassOffset = i
			res.FinalDev = dev
			h.t.Logf("%s %s: PASS — back in band at block +%d/%d", pool.Key, plan.Dir, i, window)
			return res
		}
	}
	res.FinalDev = trace[len(trace)-1].Dev
	res.Err = "deviation never returned to band within the 2N-block window"
	h.dumpFailureDiagnostics(res, trace)
	return res
}

// depthLimit mirrors the keeper's poolDepthLimit: the input side's live
// reserve (via the client's ReserveReader) capped at the search config's
// ReserveLimitFraction.
func (h *harness) depthLimit(ctx context.Context, pool poolSpec, pp *chain.PoolPrice, tokenIn common.Address) (*big.Int, error) {
	reader, ok := pool.Client.(chain.ReserveReader)
	if !ok {
		return nil, fmt.Errorf("pool %s client lacks ReserveReader", pool.Key)
	}
	reserves, err := reader.GetReserves(ctx, pool.Address)
	if err != nil {
		return nil, fmt.Errorf("read reserves: %w", err)
	}
	reserveIn := reserves.Reserve1
	if tokenIn == pp.Token0 {
		reserveIn = reserves.Reserve0
	}
	if reserveIn.Sign() <= 0 {
		return nil, fmt.Errorf("input-side depth is zero for %s", pool.Key)
	}
	fraction := executor.DefaultSearchConfig().ReserveLimitFraction
	limit := new(big.Rat).Mul(new(big.Rat).SetInt(reserveIn), new(big.Rat).SetFloat64(fraction))
	return new(big.Int).Div(limit.Num(), limit.Denom()), nil
}

// basePrice mirrors keeper.poolPriceToFloat: the pool price in quote per
// base, whichever side of the pair the base token is.
func basePrice(pp *chain.PoolPrice, pool poolSpec) float64 {
	if pp.Token0 == pool.Base {
		f, _ := pp.Price0Per1.Float64()
		return f
	}
	f, _ := pp.Price1Per0.Float64()
	return f
}

// liveRef fetches the Binance reference for the block being judged: the
// direct symbol for btc/eth_usdt, the derived ETH/BTC ratio for eth_btc.
func (h *harness) liveRef(ctx context.Context, pool poolSpec, pp *chain.PoolPrice) (float64, error) {
	switch pool.Pair {
	case "btc_usdt":
		return h.binance.FetchPrice(ctx, "BTCUSDT")
	case "eth_usdt":
		return h.binance.FetchPrice(ctx, "ETHUSDT")
	default: // eth_btc, derived (issue #59 Task 3)
		eth, err := h.binance.FetchPrice(ctx, "ETHUSDT")
		if err != nil {
			return 0, err
		}
		btc, err := h.binance.FetchPrice(ctx, "BTCUSDT")
		if err != nil {
			return 0, err
		}
		return monitor.DerivedPrice(eth, btc, pp.Token0, pp.Token1, pool.Base, pool.Quote)
	}
}

// waitForReceipt polls for a tx receipt, treating ethereum.NotFound as
// pending (mirrors executor.SubmitLoop's receipt wait).
func (h *harness) waitForReceipt(ctx context.Context, txHash common.Hash) (*types.Receipt, error) {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		receipt, err := h.rpc.TransactionReceipt(ctx, txHash)
		if err == nil {
			return receipt, nil
		}
		if err != ethereum.NotFound {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("not mined within 3 minutes")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// waitForBlock blocks until chain head reaches target.
func (h *harness) waitForBlock(ctx context.Context, target uint64) error {
	for {
		head, err := h.rpc.BlockNumber(ctx)
		if err != nil {
			return err
		}
		if head >= target {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// ---------------------------------------------------------------------------
// Failure diagnostics: price trace + the keeper's correction log.
// ---------------------------------------------------------------------------

// correctionLogJSON mirrors the rows of GET /api/corrections.
type correctionLogJSON struct {
	Timestamp   string  `json:"timestamp"`
	PoolAddress string  `json:"pool_address"`
	PoolVersion string  `json:"pool_version"`
	Deviation   float64 `json:"deviation"`
	Action      string  `json:"action"`
	AmountIn    string  `json:"amount_in"`
	TxHash      string  `json:"tx_hash"`
	Success     bool    `json:"success"`
	ErrorMsg    string  `json:"error_msg"`
}

// dumpFailureDiagnostics prints everything issue #59 asks for on failure:
// the per-block price trace and the pool's correction log from the keeper
// API (plus the local keeper's log tail when the harness started one).
func (h *harness) dumpFailureDiagnostics(res phaseResult, trace []traceRow) {
	pool := h.pools[res.Pool]
	h.t.Logf("--- FAILURE DIAGNOSTICS: %s %s (x%.2f): %s ---", res.Pool, res.Dir, res.Factor, res.Err)
	h.t.Logf("price trace (%d blocks):", len(trace))
	for _, row := range trace {
		h.t.Logf("  +%d block %d pool=%.8f binance=%.8f dev=%+.3f%%",
			row.Offset, row.Block, row.Chain, row.Ref, row.Dev*100)
	}

	resp, err := keeperHTTP.Get(fmt.Sprintf("%s/api/corrections?pool=%s", h.keeperAPI, pool.Address.Hex()))
	if err != nil {
		h.t.Logf("correction log: GET failed: %v", err)
	} else {
		defer resp.Body.Close()
		var rows []correctionLogJSON
		if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
			h.t.Logf("correction log: decode failed: %v", err)
		} else {
			h.t.Logf("correction log for %s (%d rows, newest first):", pool.Address.Hex(), len(rows))
			for i, row := range rows {
				if i >= 20 {
					h.t.Logf("  … %d more rows truncated", len(rows)-20)
					break
				}
				h.t.Logf("  %s %s dev=%+.3f%% action=%s tx=%s success=%t err=%q",
					row.Timestamp, row.PoolVersion, row.Deviation*100, row.Action, row.TxHash, row.Success, row.ErrorMsg)
			}
		}
	}

	if localKeeperLog != "" {
		if tail, err := tailLines(localKeeperLog, 40); err == nil {
			h.t.Logf("local keeper log tail (%s):\n%s", localKeeperLog, tail)
		}
	}
}

// tailLines returns the last n lines of a file.
func tailLines(path string, n int) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n"), nil
}

// runAndReport runs the plans, prints the per-phase summary, and fails the
// test on the first failed phase (abort-on-first-failure).
func (h *harness) runAndReport(ctx context.Context, plans []phasePlan) {
	results := h.runPhases(ctx, plans)
	summary := renderPhaseSummary(results)
	h.t.Logf("phase summary:\n%s", summary)
	for _, res := range results {
		if !res.Passed {
			h.t.Fatalf("phase %s %s failed — aborting run (see diagnostics above)\nsummary:\n%s", res.Pool, res.Dir, summary)
		}
	}
}

// nearestTickBeyond picks from an ascending tick list the tick strictly
// beyond fromTick closest to it — the seeded range's near edge.
func nearestTickBeyond(ticks []int, fromTick, dir int) (int, bool) {
	if dir < 0 { // nearest below = largest tick < fromTick → scan descending
		for i := len(ticks) - 1; i >= 0; i-- {
			if ticks[i] < fromTick {
				return ticks[i], true
			}
		}
		return 0, false
	}
	for _, tick := range ticks { // nearest above = smallest tick > fromTick → ascending
		if tick > fromTick {
			return tick, true
		}
	}
	return 0, false
}
