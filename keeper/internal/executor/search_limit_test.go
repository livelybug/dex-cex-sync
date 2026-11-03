package executor

// Regression guard for the issue #59 E2E finding (2026-11-03): the sizing
// ladder's rungs are powers of two times the floor, so the last rung below a
// non-power reserveLimit leaves the interval (last rung, limit] unprobed. The
// live v4_btc_usdt up-shock landed +14.3%; the correction needed 6.9% of the
// base reserve — inside the 10% cap but above the 512e12 rung — and the
// keeper skipped correcting a deviation its own cap could fix, so the pool
// stayed 14% off Binance for the whole monitoring window.

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestSearchOptimalAmountProbesTheLimitRung(t *testing.T) {
	// The live pool right after the failing shock: 0.0096 base against 845.5
	// quote, price 88151.16 vs Binance target 77093.17.
	quoter := &cpQuoter{
		reserveBase:  new(big.Int).SetUint64(9591546839808430),
		reserveQuote: mustWei("845505958052744578530"),
	}
	// The keeper's hardcoded cap: 10% of the input-side (base) reserve.
	reserveLimit := new(big.Int).SetUint64(959154683980843)

	result, err := SearchOptimalAmount(
		context.Background(), quoter, common.Address{}, mockBase, true,
		77093.17, reserveLimit, DefaultSearchConfig(),
	)
	if err != nil {
		t.Fatalf("search must find the in-band amount under the cap: %v", err)
	}
	// Constant-product closed form, independent of the search: the ±1% band
	// maps to sell amounts [613946963394969, 716517317520593] wei — the exact
	// interval the power-of-two ladder skipped between its 512e12 rung and
	// the 959e12 cap.
	lo := mustWei("613946963394969")
	hi := mustWei("716517317520593")
	if result.AmountIn.Cmp(lo) < 0 || result.AmountIn.Cmp(hi) > 0 {
		t.Errorf("AmountIn = %s wei, want within the ±1%% band [%s, %s]", result.AmountIn, lo, hi)
	}
	if result.AmountIn.Cmp(reserveLimit) > 0 {
		t.Errorf("AmountIn = %s wei exceeds the reserve limit %s", result.AmountIn, reserveLimit)
	}
}

// mustWei parses a decimal wei literal that does not fit int64.
func mustWei(s string) *big.Int {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic("bad wei literal: " + s)
	}
	return n
}
