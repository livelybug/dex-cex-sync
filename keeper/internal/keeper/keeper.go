package keeper

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"log"
	"math/big"
	"strings"
	"sync"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"

	"dex-cex-sync/keeper/internal/binance"
	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/config"
	"dex-cex-sync/keeper/internal/db"
	"dex-cex-sync/keeper/internal/events"
	"dex-cex-sync/keeper/internal/executor"
	"dex-cex-sync/keeper/internal/monitor"
)

// PoolEntry describes a single pool for the keeper to manage.
type PoolEntry struct {
	Address     string
	Version     chain.PoolVersion
	Pair        string
	BaseToken   common.Address
	QuoteToken  common.Address
	IsDerived   bool
	DerivedFrom string
	Client      chain.ChainClient
}

// Keeper orchestrates the main price monitoring and correction loop.
type Keeper struct {
	cfg        *config.Config
	store      *db.Store
	rpc        *ethclient.Client
	ws         *monitor.WSClient
	binance    *binance.Client
	submitLoop *executor.SubmitLoop
	pools      []PoolEntry
	privateKey *ecdsa.PrivateKey

	// checkCounters tracks blocks received since each pool's last check
	// (issue #53); scanFloor records the first block this run observed, so a
	// never-scanned store starts V2 scanning there instead of at chain
	// height 0. Only touched from the Run loop's processBlock.
	checkCounters map[string]int
	scanFloor     uint64

	consecutiveFailures int
	v4QuoteFailures     map[string]int
	mu                  sync.Mutex
}

// New creates a new Keeper instance.
func New(
	cfg *config.Config,
	store *db.Store,
	rpc *ethclient.Client,
	ws *monitor.WSClient,
	privateKey *ecdsa.PrivateKey,
	chainClients []chain.ChainClient,
	rpcClient *ethclient.Client,
) *Keeper {
	binanceClient := binance.NewClient(
		binance.WithBaseURL(cfg.BinanceAPIURL),
	)

	chainID := big.NewInt(11155111) // Sepolia chain ID

	for _, client := range chainClients {
		if signer, ok := client.(interface {
			ConfigureTransactor(*ecdsa.PrivateKey, *big.Int)
		}); ok {
			signer.ConfigureTransactor(privateKey, chainID)
		}
	}

	submitLoop := executor.NewSubmitLoop(store, rpc)

	pools := buildPoolEntries(cfg, chainClients)

	return &Keeper{
		cfg:        cfg,
		store:      store,
		rpc:        rpc,
		ws:         ws,
		binance:    binanceClient,
		submitLoop: submitLoop,
		pools:      pools,
		privateKey: privateKey,
	}
}

func buildPoolEntries(cfg *config.Config, clients []chain.ChainClient) []PoolEntry {
	var pools []PoolEntry
	btcAddr := common.HexToAddress(cfg.Tokens.BTCBeta)
	usdtAddr := common.HexToAddress(cfg.Tokens.USDTBeta)

	ethAddr := common.HexToAddress(cfg.Tokens.ETHBeta)

	// pairBaseQuote maps pair names to their (baseToken, quoteToken) addresses.
	// Base token is the numerator in the price (e.g., BTC/USDT means 1 BTC = X USDT).
	pairBaseQuote := map[string][2]common.Address{
		"btc_usdt": {btcAddr, usdtAddr},
		"eth_usdt": {ethAddr, usdtAddr},
		"eth_btc":  {ethAddr, btcAddr},
	}

	// Only track pools the UI monitors (per CONTEXT.md):
	//   V2 btc_usdt — event scan + snapshots, no correction
	//   V3 btc_usdt — correction
	//   V4 btc_usdt — correction
	//   V4 eth_usdt — correction
	//   V4 eth_btc — derived correction
	trackedPools := map[chain.PoolVersion]map[string]bool{
		chain.VersionV2: {"btc_usdt": true},
		chain.VersionV3: {"btc_usdt": true},
		chain.VersionV4: {"btc_usdt": true, "eth_usdt": true, "eth_btc": true},
	}

	for _, client := range clients {
		tracked, ok := trackedPools[client.PoolVersion()]
		if !ok {
			continue
		}
		switch client.PoolVersion() {
		case chain.VersionV2:
			for pair, addr := range cfg.UniswapV2.Pools {
				if !tracked[pair] {
					continue
				}
				bq, ok := pairBaseQuote[pair]
				if !ok {
					log.Printf("WARN: unknown V2 pair %q, skipping", pair)
					continue
				}
				pools = append(pools, PoolEntry{
					Address:     addr,
					Version:     chain.VersionV2,
					Pair:        pair,
					BaseToken:   bq[0],
					QuoteToken:  bq[1],
					IsDerived:   pair == "eth_btc",
					DerivedFrom: "ETHUSDT,BTCUSDT",
					Client:      client,
				})
			}
		case chain.VersionV3:
			for pair, addr := range cfg.UniswapV3.Pools {
				if !tracked[pair] {
					continue
				}
				bq, ok := pairBaseQuote[pair]
				if !ok {
					log.Printf("WARN: unknown V3 pair %q, skipping", pair)
					continue
				}
				pools = append(pools, PoolEntry{
					Address:     addr,
					Version:     chain.VersionV3,
					Pair:        pair,
					BaseToken:   bq[0],
					QuoteToken:  bq[1],
					IsDerived:   pair == "eth_btc",
					DerivedFrom: "ETHUSDT,BTCUSDT",
					Client:      client,
				})
			}
		case chain.VersionV4:
			for pair, pc := range cfg.UniswapV4.Pools {
				if !tracked[pair] {
					continue
				}
				poolID := deriveV4PoolIDFromConfig(pc)
				bq, ok := pairBaseQuote[pair]
				if !ok {
					log.Printf("WARN: unknown V4 pair %q, skipping", pair)
					continue
				}
				pools = append(pools, PoolEntry{
					Address:     poolID.Hex(),
					Version:     chain.VersionV4,
					Pair:        pair,
					BaseToken:   bq[0],
					QuoteToken:  bq[1],
					IsDerived:   pair == "eth_btc",
					DerivedFrom: "ETHUSDT,BTCUSDT",
					Client:      client,
				})
			}
		}
	}

	return pools
}

// Run starts the keeper main loop. It subscribes to new blocks via WebSocket,
// checks price deviations on each block, and submits corrections when needed.
func (k *Keeper) Run(ctx context.Context) error {
	if err := k.checkStartup(ctx); err != nil {
		return fmt.Errorf("startup check failed: %w", err)
	}

	k.submitLoop.Start()
	defer k.submitLoop.Stop()

	eventScanner, err := events.NewScanner(k.rpc, k.store, k.v2PoolAddrs())
	if err != nil {
		return fmt.Errorf("init event scanner: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case err, ok := <-k.submitLoop.Errors():
			if !ok {
				return nil
			}
			return fmt.Errorf("submit loop: %w", err)
		case bh, ok := <-k.ws.Blocks():
			if !ok {
				return fmt.Errorf("websocket blocks channel closed")
			}
			if err := k.processBlock(ctx, bh.Number, eventScanner); err != nil {
				log.Printf("WARN: block %d processing error: %v", bh.Number, err)
				k.recordFailure()
				if k.shouldCrash() {
					return fmt.Errorf("consecutive failures exceeded threshold")
				}
				continue
			}
			k.resetFailures()
		case err, ok := <-k.ws.Errors():
			if !ok {
				return nil
			}
			log.Printf("WARN: websocket error: %v", err)
			k.recordFailure()
		}
	}
}

func (k *Keeper) processBlock(ctx context.Context, blockNumber uint64, scanner *events.Scanner) error {
	if k.scanFloor == 0 {
		k.scanFloor = blockNumber
	}

	// Throttle per pool (issue #53): a block where no pool's interval has
	// elapsed is quiet — no event scan, no Binance fetch, no pool queries,
	// no snapshot.
	due := k.tickDuePools()
	if len(due) == 0 {
		return nil
	}

	// Scan V2 swap events, riding the V2 pool's own interval
	for _, pool := range due {
		if pool.Version == chain.VersionV2 {
			k.scanV2Events(ctx, scanner, blockNumber)
			break
		}
	}

	// Fetch Binance prices
	binancePrices, err := k.fetchBinancePrices(ctx)
	if err != nil {
		return fmt.Errorf("fetch binance prices: %w", err)
	}

	// Query pool prices and check deviations
	poolPrices := make(map[string]*chain.PoolPrice)
	snapshotConfigs := make([]monitor.PoolConfig, 0)

	for _, pool := range due {
		pp, err := pool.Client.GetPoolPrice(ctx, common.HexToAddress(pool.Address))
		if err != nil {
			log.Printf("WARN: get pool price %s (%s v%s): %v", pool.Pair, pool.Address, pool.Version, err)
			if pool.Version == chain.VersionV4 {
				k.noteV4QuoteFailure(ctx, pool)
			}
			continue
		}
		poolPrices[pool.Address] = pp

		snapshotConfigs = append(snapshotConfigs, monitor.PoolConfig{
			Address:     pool.Address,
			Version:     string(pool.Version),
			Pair:        pool.Pair,
			BaseToken:   pool.BaseToken,
			QuoteToken:  pool.QuoteToken,
			IsDerived:   pool.IsDerived,
			DerivedFrom: pool.DerivedFrom,
		})

		// V2 pools are not corrected, only snapshot their prices.
		if pool.Version == chain.VersionV2 {
			continue
		}

		chainPrice := poolPriceToFloat(pp, pool)
		log.Printf("price debug: pair=%s version=%s pool=%s token0=%s token1=%s baseToken=%s chainPrice=%.10f price0Per1=%.10f price1Per0=%.10f",
			pool.Pair, pool.Version, pool.Address,
			pp.Token0.Hex(), pp.Token1.Hex(), pool.BaseToken.Hex(),
			chainPrice,
			func() float64 { f, _ := pp.Price0Per1.Float64(); return f }(),
			func() float64 { f, _ := pp.Price1Per0.Float64(); return f }(),
		)

		// Calculate deviation
		var deviation float64
		if pool.IsDerived {
			derivedPrice, err := monitor.DerivedPrice(
				binancePrices["ETHUSDT"],
				binancePrices["BTCUSDT"],
				pp.Token0,
				pp.Token1,
				pool.BaseToken,
				pool.QuoteToken,
			)
			if err != nil {
				log.Printf("WARN: derived price calc for %s: %v", pool.Address, err)
				continue
			}
			deviation = monitor.CalculateDeviation(chainPrice, derivedPrice)
			// A pool seeded with an inverted price (v4 eth_btc: in-pool 1 ETH =
			// 35.3 BTC vs derived ≈ 0.0295 BTC/ETH) shows up as a huge but
			// correctly-signed quote-per-base deviation: the raw deviation
			// already says "sell the overpriced base". Do NOT flip the price
			// orientation here — the flipped ETH-per-BTC compared against the
			// BTC-per-ETH target mismatches units and used to invert the
			// correction direction so no candidate could ever land (issue #34).
			// Fully repairing an inverted pool needs a deploy-side re-seed.
			if inverted, ratio := monitor.PriceInversion(chainPrice, derivedPrice); inverted {
				monitor.WarnInvertedOnce(pool.Pair, pool.Address, string(pool.Version), chainPrice, derivedPrice, ratio)
			}
			log.Printf("deviation debug: pair=%s version=%s isDerived=true ethUSDT=%.2f btcUSDT=%.2f derivedRef=%.10f chainPrice=%.10f deviation=%.6f%%",
				pool.Pair, pool.Version, binancePrices["ETHUSDT"], binancePrices["BTCUSDT"], derivedPrice, chainPrice, deviation*100)
		} else {
			binanceSymbol, ok := binancePairMap[pool.Pair]
			if !ok {
				log.Printf("WARN: no Binance symbol mapping for pair %s", pool.Pair)
				continue
			}
			binancePrice, ok := binancePrices[binanceSymbol]
			if !ok {
				log.Printf("WARN: no Binance price for symbol %s", binanceSymbol)
				continue
			}
			deviation = monitor.CalculateDeviation(chainPrice, binancePrice)
			log.Printf("deviation debug: pair=%s version=%s binanceSymbol=%s binancePrice=%.10f chainPrice=%.10f deviation=%.6f%% baseToken=%s",
				pool.Pair, pool.Version, binanceSymbol, binancePrice, chainPrice, deviation*100, pool.BaseToken.Hex())
		}

		// Check if correction needed
		if !monitor.IsOverThreshold(deviation) {
			log.Printf("deviation %.4f%% for %s within threshold, skipping", deviation*100, pool.Pair)
			continue
		}

		// A correction for this pool is already broadcast and unmined: skip
		// instead of queueing a duplicate sized against pre-swap state (#48).
		if k.submitLoop.IsInFlight(common.HexToAddress(pool.Address)) {
			log.Printf("correction already in flight for %s (%s), skipping", pool.Pair, pool.Address)
			continue
		}

		log.Printf("deviation %.4f%% for %s exceeds threshold, will correct", deviation*100, pool.Pair)

		// Determine correction direction
		tokenIn, isSellBase := executor.DetermineDirection(deviation, pool.BaseToken, pool.QuoteToken)

		// Cap the correction at a fraction of the pool's live depth
		// (issue #38): SearchConfig.ReserveLimitFraction of the input side's
		// reserve, so no single correction can drain a pool side even if the
		// search (or a future regression) mis-sizes it.
		searchCfg := executor.DefaultSearchConfig()
		reserveLimit := k.poolDepthLimit(ctx, pool, pp, tokenIn, searchCfg.ReserveLimitFraction)
		if reserveLimit == nil {
			continue
		}

		// Compute target price
		var targetPrice float64
		if pool.IsDerived {
			targetPrice, _ = monitor.DerivedPrice(
				binancePrices["ETHUSDT"],
				binancePrices["BTCUSDT"],
				pp.Token0,
				pp.Token1,
				pool.BaseToken,
				pool.QuoteToken,
			)
		} else {
			symbol := binancePairMap[pool.Pair]
			targetPrice = binancePrices[symbol]
		}

		// Search for optimal amount
		result, err := executor.SearchOptimalAmount(
			ctx,
			pool.Client,
			common.HexToAddress(pool.Address),
			tokenIn,
			isSellBase,
			targetPrice,
			reserveLimit,
			searchCfg,
		)
		if err != nil {
			log.Printf("WARN: search optimal amount for %s: %v", pool.Pair, err)
			if pool.Version == chain.VersionV4 {
				k.noteV4QuoteFailure(ctx, pool)
			}
			continue
		}

		// Submit correction
		task := &executor.CorrectionTask{
			PoolAddress:   common.HexToAddress(pool.Address),
			PoolVersion:   string(pool.Version),
			TokenIn:       tokenIn,
			AmountIn:      result.AmountIn,
			MinAmountOut:  result.Quote.AmountOut,
			Trader:        pool.Client,
			DetectedPrice: poolPriceToFloat(pp, pool),
			TargetPrice:   targetPrice,
			Deviation:     deviation,
		}

		if err := k.submitLoop.Submit(task); err != nil {
			log.Printf("WARN: submit correction for %s: %v", pool.Pair, err)
		}
	}

	// Write price snapshots for all pools
	if len(poolPrices) > 0 {
		if err := monitor.WriteSnapshots(ctx, k.store, poolPrices, binancePrices, snapshotConfigs, blockNumber); err != nil {
			log.Printf("WARN: write snapshots for block %d: %v", blockNumber, err)
		}
	}

	return nil
}

// binancePairMap maps config pair names to Binance API symbols.
var binancePairMap = map[string]string{
	"btc_usdt": "BTCUSDT",
	"eth_usdt": "ETHUSDT",
	"eth_btc":  "ETHBTC",
}

// maxV2ScanCatchupBlocks bounds one V2 catch-up scan so a long keeper
// downtime cannot turn the next due block into hours of sequential
// eth_getLogs replay. The interval skip gap (interval−1 blocks) is far below
// it; only downtime gaps can hit the cap.
const maxV2ScanCatchupBlocks = 500

// scanV2Events catches the V2 event scanner up through blockNumber. Blocks
// skipped between checks are re-scanned as one range so no Swap event is
// dropped (issue #53). A never-scanned store starts at the first block this
// run observed (scanFloor) rather than chain height 0; a gap wider than
// maxV2ScanCatchupBlocks is capped with a WARN.
func (k *Keeper) scanV2Events(ctx context.Context, scanner *events.Scanner, blockNumber uint64) {
	from := scanner.LastScannedBlock() + 1
	if scanner.LastScannedBlock() == 0 {
		from = k.scanFloor
	}
	if gap := blockNumber - from + 1; from < blockNumber && gap > maxV2ScanCatchupBlocks {
		log.Printf("WARN: v2 scan gap %d blocks (up to block %d) exceeds catch-up cap %d; scanning only the most recent %d blocks",
			gap, blockNumber, maxV2ScanCatchupBlocks, maxV2ScanCatchupBlocks)
		from = blockNumber - maxV2ScanCatchupBlocks + 1
	}
	if err := scanner.ScanRange(ctx, from, blockNumber); err != nil {
		log.Printf("WARN: catch-up scan to block %d: %v", blockNumber, err)
	}
}

// tickDuePools counts this block against every pool's check interval and
// returns the pools due on it, resetting their counters (issue #53). Intervals
// count received heads — not blockNumber % N — so a dropped WebSocket head
// cannot desync the rhythm.
func (k *Keeper) tickDuePools() []PoolEntry {
	if k.checkCounters == nil {
		k.checkCounters = make(map[string]int, len(k.pools))
	}
	due := make([]PoolEntry, 0, len(k.pools))
	for _, pool := range k.pools {
		key := fmt.Sprintf("%s_%s", pool.Version, pool.Pair)
		k.checkCounters[key]++
		if k.checkCounters[key] >= k.poolInterval(key) {
			k.checkCounters[key] = 0
			due = append(due, pool)
		}
	}
	return due
}

// poolInterval resolves a pool's check interval in blocks: its
// check_interval_overrides entry first, then check_interval_blocks. Load
// guarantees both are positive; a zero-value config yields 0, which makes
// every pool due on every block — the legacy rhythm for hand-built keepers
// in tests.
func (k *Keeper) poolInterval(key string) int {
	if blocks, ok := k.cfg.CheckIntervalOverrides[key]; ok {
		return blocks
	}
	return k.cfg.CheckIntervalBlocks
}

func (k *Keeper) fetchBinancePrices(ctx context.Context) (map[string]float64, error) {
	prices := make(map[string]float64)

	// Always fetch BTCUSDT and ETHUSDT (needed for direct and derived pairs).
	for _, symbol := range []string{"BTCUSDT", "ETHUSDT"} {
		price, err := k.binance.FetchPrice(ctx, symbol)
		if err != nil {
			return nil, fmt.Errorf("fetch %s: %w", symbol, err)
		}
		prices[symbol] = price
		lower := strings.ToLower(symbol)
		prices[lower[:3]+"_"+lower[3:]] = price
		log.Printf("binance price: %s=%.2f", symbol, price)
	}

	ethbtc, err := k.binance.FetchPrice(ctx, "ETHBTC")
	if err != nil {
		log.Printf("WARN: failed to fetch ETHBTC from Binance: %v (derived pair will use calculated ratio)", err)
	} else {
		prices["ETHBTC"] = ethbtc
		log.Printf("binance price: ETHBTC=%.8f", ethbtc)
	}

	log.Printf("binance prices map: %+v", prices)

	return prices, nil
}

func (k *Keeper) checkStartup(ctx context.Context) error {
	fromAddr := crypto.PubkeyToAddress(k.privateKey.PublicKey)
	balance, err := k.rpc.BalanceAt(ctx, fromAddr, nil)
	if err != nil {
		return fmt.Errorf("check ETH balance: %w", err)
	}

	minETH := big.NewInt(1e16) // 0.01 ETH, relaxed for testnet
	if balance.Cmp(minETH) < 0 {
		return fmt.Errorf("insufficient ETH for gas: have %s wei, need 1 ETH", balance.String())
	}

	if err := checkContractsHaveCode(ctx, k.rpc, k.cfg); err != nil {
		return fmt.Errorf("contract code check: %w", err)
	}

	if err := checkV4PoolsLiquidity(ctx, k.pools); err != nil {
		return fmt.Errorf("v4 liquidity check: %w", err)
	}

	log.Printf("Startup check passed: ETH balance = %s wei", balance.String())
	return nil
}

// codeCaller is the subset of ethclient.Client needed to check contract code.
type codeCaller interface {
	CodeAt(ctx context.Context, contract common.Address, blockNumber *big.Int) ([]byte, error)
}

// checkContractsHaveCode fails if any configured contract address holds no
// bytecode. Calls to code-less addresses return empty data instead of erroring,
// which is how the dead quoter addresses of issue #15 hid for weeks.
func checkContractsHaveCode(ctx context.Context, caller codeCaller, cfg *config.Config) error {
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
	for _, c := range contracts {
		addr := common.HexToAddress(c.address)
		code, err := caller.CodeAt(ctx, addr, nil)
		if err != nil {
			return fmt.Errorf("eth_getCode %s: %w", c.name, err)
		}
		if len(code) == 0 {
			return fmt.Errorf("%s %s has no contract code; check deploy/contracts.json", c.name, addr.Hex())
		}
	}
	return nil
}

// checkV4PoolsLiquidity fails startup when any monitored V4 pool reports zero
// or unreadable liquidity. V4 pools were once deployed price-only with no
// liquidity and every quote/swap reverted NotEnoughLiquidity (issue #16), so
// the keeper refuses to run instead of skipping the pool.
func checkV4PoolsLiquidity(ctx context.Context, pools []PoolEntry) error {
	for _, pool := range pools {
		if pool.Version != chain.VersionV4 {
			continue
		}
		reader, ok := pool.Client.(chain.LiquidityReader)
		if !ok {
			return fmt.Errorf("v4 pool %s (%s) client does not implement chain.LiquidityReader; this is a programming error", pool.Address, pool.Pair)
		}
		liquidity, err := reader.GetLiquidity(ctx, common.HexToAddress(pool.Address))
		if err != nil {
			return fmt.Errorf("read liquidity for v4 pool %s (%s): %w", pool.Address, pool.Pair, err)
		}
		if liquidity == nil || liquidity.Sign() == 0 {
			log.Printf("ERROR: v4 pool %s (%s) has zero liquidity; refusing to start (issue #16)", pool.Address, pool.Pair)
			return fmt.Errorf("v4 pool %s (%s) has zero liquidity; seed it before running the keeper (issue #16)", pool.Address, pool.Pair)
		}
	}
	return nil
}

// v4LiquidityRecheckFailures is the number of failed V4 quotes (pool price or
// optimal-amount search) after which the keeper re-reads that pool's liquidity
// once at runtime. Liquidity pulled while the keeper runs freezes V4 slot0
// (issue #16): prices keep serving the frozen value while every quote reverts,
// so the re-check names the root cause explicitly.
const v4LiquidityRecheckFailures = 3

// noteV4QuoteFailure counts a failed V4 quote for a pool and, once
// v4LiquidityRecheckFailures failures have accumulated, re-reads the pool's
// liquidity once, logging the issue #16 wording when it reads zero. The streak
// counter resets after each probe, so the extra call happens at most once per
// v4LiquidityRecheckFailures failed quotes, not on every block.
func (k *Keeper) noteV4QuoteFailure(ctx context.Context, pool PoolEntry) {
	k.mu.Lock()
	if k.v4QuoteFailures == nil {
		k.v4QuoteFailures = make(map[string]int)
	}
	k.v4QuoteFailures[pool.Address]++
	failures := k.v4QuoteFailures[pool.Address]
	if failures < v4LiquidityRecheckFailures {
		k.mu.Unlock()
		return
	}
	k.v4QuoteFailures[pool.Address] = 0
	k.mu.Unlock()

	reader, ok := pool.Client.(chain.LiquidityReader)
	if !ok {
		return // the startup guard already rejects V4 clients without the reader
	}
	liquidity, err := reader.GetLiquidity(ctx, common.HexToAddress(pool.Address))
	if err != nil {
		log.Printf("WARN: re-check liquidity for v4 pool %s (%s): %v", pool.Address, pool.Pair, err)
		return
	}
	if liquidity == nil || liquidity.Sign() == 0 {
		log.Printf("ERROR: v4 pool %s (%s) has zero liquidity; seed it before running the keeper (issue #16)", pool.Address, pool.Pair)
	}
}

// poolDepthLimit computes the depth cap for one correction: at most fraction
// of the input side's live reserve, read through the client's ReserveReader
// capability. It returns nil (after logging) when the depth cannot be read or
// leaves no headroom — the keeper then skips the correction rather than trade
// a size it cannot bound (issue #38).
func (k *Keeper) poolDepthLimit(ctx context.Context, pool PoolEntry, pp *chain.PoolPrice, tokenIn common.Address, fraction float64) *big.Int {
	reader, ok := pool.Client.(chain.ReserveReader)
	if !ok {
		log.Printf("WARN: pool %s (%s v%s) client does not implement chain.ReserveReader; skipping correction", pool.Pair, pool.Address, pool.Version)
		return nil
	}
	reserves, err := reader.GetReserves(ctx, common.HexToAddress(pool.Address))
	if err != nil {
		log.Printf("WARN: get reserves for %s: %v", pool.Pair, err)
		return nil
	}

	var reserveIn *big.Int
	switch tokenIn {
	case pp.Token0:
		reserveIn = reserves.Reserve0
	case pp.Token1:
		reserveIn = reserves.Reserve1
	default:
		log.Printf("WARN: tokenIn %s is not a side of pool %s; skipping correction", tokenIn.Hex(), pool.Pair)
		return nil
	}

	limit := computeReserveLimit(reserveIn, fraction)
	if limit.Sign() <= 0 {
		log.Printf("WARN: pool %s input-side depth %s wei leaves no correction headroom at fraction %g; skipping correction", pool.Pair, reserveIn, fraction)
		return nil
	}
	log.Printf("reserve limit: pair=%s tokenIn side reserve=%s wei fraction=%g cap=%s wei", pool.Pair, reserveIn, fraction, limit)
	return limit
}

// computeReserveLimit caps a single correction at a fraction of the input
// side's live reserve (issue #38), replacing the fixed 1M-quote-token budget
// that bore no relation to the toy pools' ~0.01 BTC / ~0.1 ETH depth. Capping
// the input also bounds the output draw — a constant-product swap of f·x
// draws at most f/(1+f) of the output side — so no single correction can
// drain either side even if the search mis-sizes it.
func computeReserveLimit(reserveIn *big.Int, fraction float64) *big.Int {
	if reserveIn == nil || reserveIn.Sign() <= 0 || !(fraction > 0) {
		return big.NewInt(0)
	}
	frac := new(big.Rat).SetFloat64(fraction)
	limit := new(big.Int).Mul(reserveIn, frac.Num())
	return limit.Div(limit, frac.Denom())
}

func (k *Keeper) v2PoolAddrs() []string {
	var addrs []string
	for _, pool := range k.pools {
		if pool.Version == chain.VersionV2 {
			addrs = append(addrs, pool.Address)
		}
	}
	return addrs
}

func (k *Keeper) recordFailure() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.consecutiveFailures++
}

func (k *Keeper) resetFailures() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.consecutiveFailures = 0
}

func (k *Keeper) shouldCrash() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.consecutiveFailures >= 100 // relaxed for testnet
}

func poolPriceToFloat(pp *chain.PoolPrice, pool PoolEntry) float64 {
	if pp.Token0 == pool.BaseToken {
		f, _ := pp.Price0Per1.Float64()
		log.Printf("poolPriceToFloat: pair=%s baseToken=%s==token0 → using price0Per1=%.10f", pool.Pair, pool.BaseToken.Hex(), f)
		return f
	}
	f, _ := pp.Price1Per0.Float64()
	log.Printf("poolPriceToFloat: pair=%s baseToken=%s!=token0(%s) → using price1Per0=%.10f", pool.Pair, pool.BaseToken.Hex(), pp.Token0.Hex(), f)
	return f
}

// deriveV4PoolIDFromConfig computes the V4 pool ID from its pool key config.
func deriveV4PoolIDFromConfig(pc config.V4PoolConfig) common.Address {
	data := make([]byte, 0, 32*5)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Currency0).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Currency1).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.Fee)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.TickSpacing)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Hooks).Bytes(), 32)...)
	hash := crypto.Keccak256Hash(data)
	return common.BytesToAddress(hash[12:])
}
