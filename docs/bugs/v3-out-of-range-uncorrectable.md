# Bug: V3 pool out of range — liquidity()=0 makes GetReserves error, btc_usdt stuck at −100% forever

- **Date observed**: 2026-11-28 09:58 (live Sepolia keeper log)
- **Status**: Fixed (2026-11-28) — `V3Client.GetReserves` falls back to
  `ERC20.balanceOf(pool)` when `liquidity() == 0` (out-of-range V3 pools custody
  their own funds, so the balance IS the position's one-sided inventory);
  `deploy-pools.ts` now seeds V3 full range (±887220, the `seed-v4-liquidity.ts`
  pattern) so new pools cannot drift out of range; the stuck btc_usdt pool was
  additionally repaired by a one-time rescue
  (`contracts/scripts/rescue-v3-btc-usdt.ts`, see "Rescue" below — the seeded
  band sat entirely above the reference price, so no swap could ever land within
  ±1%). Verified: regression test red-before/green-after, live probe, live
  keeper run — evidence below. Issue [#63](https://github.com/livelybug/dex-cex-sync/issues/63).
- **Environment**: Sepolia; v3 btc_usdt pool `0xe2F57390C759065159DA0fe8391C0c88964C8085`
  (token0 = btc-β `0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B`,
  token1 = usdt-β `0x921368666E8BeaD92fE8548C1F95004e3f1AF07e`)
- **Related**: `docs/bugs/v3-concentrated-depth-cap.md` (#54/#48 — the in-range
  half of the same depth story; its lesson is unchanged and kept),
  `docs/bugs/keeper-corrections-not-firing.md`, issue
  [#64](https://github.com/livelybug/dex-cex-sync/issues/64) (V4 btc_usdt runaway
  price, a separately-broken pool found during this verification)

## Symptom

btc_usdt v3 deviation pinned at −100%; every cycle the keeper picks the right
direction (buy base) then aborts before probing a single quote:

```text
price debug: pair=btc_usdt version=v3 ... chainPrice=0.0000000000 ...
deviation -100.000000% for btc_usdt exceeds threshold, will correct
WARN: get reserves for btc_usdt: V3 pool 0xe2F57390C759065159DA0fe8391C0c88964C8085 has no active liquidity (price outside every position's range); cannot derive swap depth
```

On-chain (cast, 2026-11-28): `slot0.sqrtPriceX96 = 4295128740`
(MIN_SQRT_RATIO+1), `tick = -887272`, `liquidity() = 0`, pool balances
129467729068880495 base + 162332590080000000016 quote.

## Root cause

1. `deploy-pools.ts` seeded V3 positions ±20% (`log(1.2)` ≈ ±1823 ticks). The
   Oct-minted band was `[67.3k, 96.9k]` (verified via `ticks(111180)` →
   L = 197359337574699549102); BTC's fall to ~60k walked the price below it.
2. Out of range, `liquidity() = 0`; `GetReserves` (v3.go) returned an error;
   `poolDepthLimit` failed; `SearchOptimalAmount` never ran.

## Fix and live verification (2026-11-28)

1. **Unit (red→green)**: `TestV3GetReservesFallsBackToBalancesWhenOutOfRange`
   (`keeper/internal/chain/reserves_test.go`) uses the incident values above;
   failed with the exact WARN error pre-fix, passes post-fix.
2. **Live probe**: local keeper run, first cycle after the fix —

   ```text
   V3 GetReserves: pool=0xe2F5...8085 out of range (liquidity=0); using pool ERC20 balances as depth
   V3 GetReserves: ... reserve0=129467729068880495 reserve1=162332590080000000016
   reserve limit: pair=btc_usdt tokenIn side reserve=162332590080000000016 wei fraction=0.1 cap=16233259008000000902 wei
   WARN: search optimal amount for btc_usdt: no swap amount found that brings price within ±1% of target 59958.050000: 64 of 64 quotes landed outside the window (closest deviation +12.30%), 0 quotes failed
   ```

   The fallback and the search now work — but no landing exists: the band's
   lower edge (67.3k) is +12.3% above the target, and below it there is no
   liquidity, so **no swap can rest the price at 60k**. The issue's expected
   one-shot self-heal was geometrically impossible for this band placement.

## Rescue (btc_usdt, 2026-11-28, keeper wallet 0x338c…51d3)

`contracts/scripts/rescue-v3-btc-usdt.ts` (`npm run rescue-v3-btc-usdt`):

1. Minted a ±20% band around the live Binance price — ticks [108180, 111780]
   (tx `0xfb7cb17429d6237cd4f23b3a6daa09e5dc8f6401dbe1f50fe05577df4e35c449`).
   A full-range mint from below is impossible: at the floor
   L = amount0·sA/2^96 < 1 wei → the position manager computes liquidity 0 and
   the pool reverts; full range only becomes capital-efficient once the price
   sits inside it.
2. Landed the pool with one uncapped, quoter-bisected buy — 291.72 USDT →
   0.00532 BTC, price exactly 59,925.98 (deviation 0.000%,
   tx `0xb129c82edc7008e7ae6e863960ba50775e906fdeafbfa498ba9ef2e81bc8063a`,
   status 1). Uncapped because the pool's idle 162 USDT caps the keeper at
   16 USDT per correction — far below the traverse cost.
3. Minted the full-range LP at the landed price, 0.01 BTC + 2000 USDT desired
   (tx `0x5824dddd208dadab637b84de4794d30777bc1676da15058e9bd7fca0f43c92e5`);
   the price can never leave the range again.

Final pool state: tick 110014, price 59,925.98, balances 0.144 BTC + 1,053 USDT.
Subsequent keeper cycles:

```text
deviation -0.0432% for btc_usdt within threshold, skipping
deviation -0.0135% for btc_usdt within threshold, skipping
```

The stale ±20% position at [111180, 114840] was left in place — ordinary
liquidity if the price ever trades up into it. The same rescue path covers the
other two V3 pools if they ever strand (they were in range on 2026-11-28).
