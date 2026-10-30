package monitor

import (
	"log"
	"sync"
)

// invertedWarned tracks pool addresses already warned about this run.
var invertedWarned sync.Map

// PriceInversion reports whether chainPrice sits more than 10x away from
// referencePrice in either direction — the signature of a pool seeded with an
// inverted price (e.g. v4 eth_btc: in-pool 1 ETH = 34.47 BTC vs derived
// ≈ 0.0295 BTC/ETH). Do NOT "fix" such a pool by flipping the price
// orientation: the flipped price is in the wrong units for the reference
// (ETH-per-BTC compared against a BTC-per-ETH target), which used to store
// and act on an inverted deviation (issues #34, #36). Both the keeper
// correction path and the snapshot path keep the raw deviation and only warn.
func PriceInversion(chainPrice, referencePrice float64) (inverted bool, ratio float64) {
	ratio = chainPrice / referencePrice
	return ratio > 10 || ratio < 0.1, ratio
}

// WarnInvertedOnce logs the price-inversion WARN at most once per pool per
// run, shared by the keeper correction path and the snapshot path: an
// inverted pool stays inverted until it is re-seeded, so repeating the
// warning every block would bury everything else in the log.
func WarnInvertedOnce(pair, address, version string, chainPrice, referencePrice, ratio float64) {
	if _, already := invertedWarned.LoadOrStore(address, struct{}{}); already {
		return
	}
	log.Printf("WARN: pool %s (%s v%s) is price-inverted (chain %.6f vs derived %.6f, ratio %.1f); the raw deviation drives correction direction, but keeper swaps cannot fully repair the pool — re-seed it",
		pair, address, version, chainPrice, referencePrice, ratio)
}
