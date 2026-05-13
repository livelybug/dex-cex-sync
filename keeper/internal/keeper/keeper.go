package keeper

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"log"
	"math/big"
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
	Address    string
	Version    chain.PoolVersion
	Pair       string
	BaseToken  common.Address
	QuoteToken common.Address
	IsDerived  bool
	DerivedFrom string
	Client     chain.ChainClient
}

// Keeper orchestrates the main price monitoring and correction loop.
type Keeper struct {
	cfg         *config.Config
	store       *db.Store
	rpc         *ethclient.Client
	ws          *monitor.WSClient
	binance     *binance.Client
	submitLoop  *executor.SubmitLoop
	pools       []PoolEntry
	privateKey  *ecdsa.PrivateKey

	consecutiveFailures int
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

	submitLoop := executor.NewSubmitLoop(store)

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
	ethAddr := common.HexToAddress(cfg.Tokens.ETHBeta)
	usdtAddr := common.HexToAddress(cfg.Tokens.USDTBeta)

	pairTokens := map[string]struct{ base, quote common.Address }{
		"btc_usdt": {btcAddr, usdtAddr},
		"eth_usdt": {ethAddr, usdtAddr},
		"eth_btc":  {ethAddr, btcAddr},
	}

	for _, client := range clients {
		switch client.PoolVersion() {
		case chain.VersionV2:
			for pair, addr := range cfg.UniswapV2.Pools {
				addrs := pairTokens[pair]
				pools = append(pools, PoolEntry{
					Address:     addr,
					Version:     chain.VersionV2,
					Pair:        pair,
					BaseToken:   addrs.base,
					QuoteToken:  addrs.quote,
					IsDerived:   pair == "eth_btc",
					DerivedFrom: "ETHUSDT,BTCUSDT",
					Client:      client,
				})
			}
		case chain.VersionV3:
			for pair, addr := range cfg.UniswapV3.Pools {
				addrs := pairTokens[pair]
				pools = append(pools, PoolEntry{
					Address:     addr,
					Version:     chain.VersionV3,
					Pair:        pair,
					BaseToken:   addrs.base,
					QuoteToken:  addrs.quote,
					IsDerived:   pair == "eth_btc",
					DerivedFrom: "ETHUSDT,BTCUSDT",
					Client:      client,
				})
			}
		case chain.VersionV4:
			for pair, pc := range cfg.UniswapV4.Pools {
				poolID := deriveV4PoolIDFromConfig(pc)
				tokens := pairTokens[pair]
				pools = append(pools, PoolEntry{
					Address:     poolID.Hex(),
					Version:     chain.VersionV4,
					Pair:        pair,
					BaseToken:   tokens.base,
					QuoteToken:  tokens.quote,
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
	// Scan V2 swap events
	if err := scanner.ScanBlock(ctx, blockNumber); err != nil {
		log.Printf("WARN: scan block %d: %v", blockNumber, err)
	}

	// Fetch Binance prices
	binancePrices, err := k.fetchBinancePrices(ctx)
	if err != nil {
		return fmt.Errorf("fetch binance prices: %w", err)
	}

	// Query pool prices and check deviations
	poolPrices := make(map[string]*chain.PoolPrice)
	snapshotConfigs := make([]monitor.PoolConfig, 0)

	for _, pool := range k.pools {
		// V2 pools are not corrected, only snapshot
		if pool.Version == chain.VersionV2 {
			pp, err := pool.Client.GetPoolPrice(ctx, common.HexToAddress(pool.Address))
			if err != nil {
				log.Printf("WARN: get V2 pool price %s: %v", pool.Address, err)
				continue
			}
			poolPrices[pool.Address] = pp
			snapshotConfigs = append(snapshotConfigs, monitor.PoolConfig{
				Address:    pool.Address,
				Version:    string(pool.Version),
				Pair:       pool.Pair,
				BaseToken:  pool.BaseToken,
				QuoteToken: pool.QuoteToken,
				IsDerived:  pool.IsDerived,
				DerivedFrom: pool.DerivedFrom,
			})
			continue
		}

		pp, err := pool.Client.GetPoolPrice(ctx, common.HexToAddress(pool.Address))
		if err != nil {
			log.Printf("WARN: get pool price %s: %v", pool.Address, err)
			continue
		}
		poolPrices[pool.Address] = pp

		// Calculate deviation
		var deviation float64
		if pool.IsDerived {
			derivedPrice, err := monitor.DerivedPrice(
				binancePrices["ETHUSDT"],
				binancePrices["BTCUSDT"],
				pp.Token0,
				pp.Token1,
			)
			if err != nil {
				log.Printf("WARN: derived price calc for %s: %v", pool.Address, err)
				continue
			}
			chainPrice := poolPriceToFloat(pp, pool)
			deviation = monitor.CalculateDeviation(chainPrice, derivedPrice)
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
			chainPrice := poolPriceToFloat(pp, pool)
			deviation = monitor.CalculateDeviation(chainPrice, binancePrice)
		}

		snapshotConfigs = append(snapshotConfigs, monitor.PoolConfig{
			Address:    pool.Address,
			Version:    string(pool.Version),
			Pair:       pool.Pair,
			BaseToken:  pool.BaseToken,
			QuoteToken: pool.QuoteToken,
			IsDerived:  pool.IsDerived,
			DerivedFrom: pool.DerivedFrom,
		})

		// Check if correction needed
		if !monitor.IsOverThreshold(deviation) {
			log.Printf("deviation %.4f%% for %s within threshold, skipping", deviation*100, pool.Pair)
			continue
		}

		log.Printf("deviation %.4f%% for %s exceeds threshold, will correct", deviation*100, pool.Pair)

		// Determine correction direction
		tokenIn, _ := executor.DetermineDirection(deviation, pool.BaseToken, pool.QuoteToken)

		// Compute reserve limit in token units expected by search.go.
		reserveLimit := computeReserveLimit(pp, tokenIn, pool)

		// Compute target price
		var targetPrice float64
		if pool.IsDerived {
			targetPrice, _ = monitor.DerivedPrice(
				binancePrices["ETHUSDT"],
				binancePrices["BTCUSDT"],
				pp.Token0,
				pp.Token1,
			)
		} else {
			binanceSymbol, _ := binancePairMap[pool.Pair]
			targetPrice = binancePrices[binanceSymbol]
		}

		// Search for optimal amount
		result, err := executor.SearchOptimalAmount(
			ctx,
			pool.Client,
			common.HexToAddress(pool.Address),
			tokenIn,
			targetPrice,
			reserveLimit,
			executor.DefaultSearchConfig(),
		)
		if err != nil {
			log.Printf("WARN: search optimal amount for %s: %v", pool.Pair, err)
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
	"eth_btc": "ETHBTC",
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
	}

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

	log.Printf("Startup check passed: ETH balance = %s wei", balance.String())
	return nil
}

func computeReserveLimit(pp *chain.PoolPrice, tokenIn common.Address, pool PoolEntry) *big.Int {
	quoteLimit := new(big.Int).Mul(big.NewInt(1_000_000), big.NewInt(1e18)) // 10% of 10M USDT floor
	if tokenIn == pool.QuoteToken {
		return quoteLimit
	}
	if tokenIn != pool.BaseToken || pp == nil {
		return big.NewInt(0)
	}

	price := poolPriceToFloat(pp, pool)
	if price <= 0 {
		return big.NewInt(0)
	}

	limitFloat := new(big.Float).Quo(new(big.Float).SetInt(quoteLimit), big.NewFloat(price))
	limitInt, _ := limitFloat.Int(nil)
	return limitInt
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
		return f
	}
	f, _ := pp.Price1Per0.Float64()
	return f
}

// deriveV4PoolIDFromConfig computes the V4 pool ID from its pool key config.
// Tokens are sorted by address as required by Uniswap V4 PoolKey.
func deriveV4PoolIDFromConfig(pc config.V4PoolConfig) common.Address {
	c0 := common.HexToAddress(pc.Currency0)
	c1 := common.HexToAddress(pc.Currency1)
	if c0.Hex() > c1.Hex() {
		c0, c1 = c1, c0
	}
	data := make([]byte, 0, 32*5)
	data = append(data, common.LeftPadBytes(c0.Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(c1.Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.Fee)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(int64(pc.TickSpacing)).Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(common.HexToAddress(pc.Hooks).Bytes(), 32)...)
	hash := crypto.Keccak256Hash(data)
	return common.BytesToAddress(hash[12:])
}
