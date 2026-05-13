package monitor

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/ethereum/go-ethereum/common"

	"dex-cex-sync/keeper/internal/chain"
	"dex-cex-sync/keeper/internal/db"
)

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
				cfg.BaseToken,
				cfg.QuoteToken,
			)
			if err != nil {
				log.Printf("WARN: derived price calc for %s: %v", cfg.Address, err)
				continue
			}
			binancePrice = derivedPrice
			chainPrice = poolPriceToFloat(poolPrice, cfg)
			deviation = CalculateDeviation(chainPrice, binancePrice)
			if ratio := chainPrice / binancePrice; ratio > 10 || ratio < 0.1 {
				log.Printf("inverted pool detected: pair=%s ratio=%.2f, trying opposite price direction", cfg.Pair, ratio)
				if poolPrice.Token0 == cfg.BaseToken {
					chainPrice, _ = poolPrice.Price1Per0.Float64()
				} else {
					chainPrice, _ = poolPrice.Price0Per1.Float64()
				}
				deviation = CalculateDeviation(chainPrice, binancePrice)
				log.Printf("adjusted chainPrice=%.6f deviation=%.6f%%", chainPrice, deviation*100)
			}
		} else {
			refPrice, ok := binancePrices[cfg.Pair]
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

// poolPriceToFloat converts a PoolPrice to a single float64 price.
// baseToken==token0 → price0Per1; otherwise → price1Per0.
func poolPriceToFloat(pp *chain.PoolPrice, cfg PoolConfig) float64 {
	log.Printf("snapshot poolPriceToFloat: pair=%s token0=%s token1=%s baseToken=%s",
		cfg.Pair, pp.Token0.Hex(), pp.Token1.Hex(), cfg.BaseToken.Hex())
	if pp.Token0 == cfg.BaseToken {
		price, _ := pp.Price0Per1.Float64()
		log.Printf("snapshot poolPriceToFloat: pair=%s baseToken==token0 → price0Per1=%.10f", cfg.Pair, price)
		return price
	}
	price, _ := pp.Price1Per0.Float64()
	log.Printf("snapshot poolPriceToFloat: pair=%s baseToken!=token0 → price1Per0=%.10f", cfg.Pair, price)
	return price
}