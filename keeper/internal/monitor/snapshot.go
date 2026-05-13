package monitor

import (
	"context"
	"fmt"
	"time"

	"github.com/ethereum/go-ethereum/common"

	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/db"
)

// binancePairMap maps config pair names to Binance API symbols.
var binancePairMap = map[string]string{
	"btc_usdt": "BTCUSDT",
	"eth_usdt": "ETHUSDT",
	"eth_btc":  "ETHBTC",
}

// PoolConfig describes a single pool for price snapshot purposes.
type PoolConfig struct {
	Address      string
	Version      string
	Pair         string
	BaseToken    common.Address
	QuoteToken   common.Address
	IsDerived    bool
	DerivedFrom  string
}

// SnapshotData holds the computed price data for a pool at a given block.
type SnapshotData struct {
	PoolAddress string
	PoolVersion string
	Pair         string
	ChainPrice   float64
	BinancePrice float64
	Deviation    float64
	BlockNumber  uint64
}

// WriteSnapshots writes price snapshots for all configured pools.
// It queries each pool's on-chain price, compares with Binance reference price,
// and stores the result.
func WriteSnapshots(ctx context.Context, store *db.Store, poolPrices map[string]*chain.PoolPrice, binancePrices map[string]float64, configs []PoolConfig, blockNumber uint64) error {
	now := time.Now().UTC()
	snapshots := make([]SnapshotData, 0, len(configs))

	for _, cfg := range configs {
		poolPrice, ok := poolPrices[cfg.Address]
		if !ok {
			continue
		}

		var chainPrice float64
		var binancePrice float64
		var deviation float64

		if cfg.IsDerived {
			derivedPrice, err := DerivedPrice(
				binancePrices["ETHUSDT"],
				binancePrices["BTCUSDT"],
				poolPrice.Token0,
				poolPrice.Token1,
			)
			if err != nil {
				continue
			}
			binancePrice = derivedPrice
			chainPrice = poolPriceToFloat(poolPrice, cfg)
			deviation = CalculateDeviation(chainPrice, binancePrice)
		} else {
			binanceSymbol, ok := binancePairMap[cfg.Pair]
			if !ok {
				continue
			}
			refPrice, ok := binancePrices[binanceSymbol]
			if !ok {
				continue
			}
			binancePrice = refPrice
			chainPrice = poolPriceToFloat(poolPrice, cfg)
			deviation = CalculateDeviation(chainPrice, binancePrice)
		}

		snapshots = append(snapshots, SnapshotData{
			PoolAddress: cfg.Address,
			PoolVersion: cfg.Version,
			Pair:         cfg.Pair,
			ChainPrice:   chainPrice,
			BinancePrice: binancePrice,
			Deviation:    deviation,
			BlockNumber:  blockNumber,
		})
	}

	for _, s := range snapshots {
		if err := store.InsertPriceSnapshot(
			s.PoolAddress,
			s.PoolVersion,
			s.Pair,
			s.ChainPrice,
			s.BinancePrice,
			s.Deviation,
			s.BlockNumber,
			now,
		); err != nil {
			return fmt.Errorf("insert price snapshot for %s: %w", s.PoolAddress, err)
		}
	}

	return nil
}

// poolPriceToFloat converts a PoolPrice struct to a single float64 price.
// For BTC/USDT and ETH/USDT pairs, it returns the price of base token
// in terms of quote token (how much USDT per BTC or ETH).
func poolPriceToFloat(pp *chain.PoolPrice, cfg PoolConfig) float64 {
	// If base token is token0, the price is Price0Per1 (how many token1 per 1 token0)
	// Since both tokens have 18 decimals, Price0Per1 is the direct price.
	if pp.Token0 == cfg.BaseToken {
		price, _ := pp.Price0Per1.Float64()
		return price
	}
	price, _ := pp.Price1Per0.Float64()
	return price
}