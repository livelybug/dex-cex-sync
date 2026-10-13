# Bug: V2 BTC-USDT pool price permanently out of sync (~8k vs ~83k Binance, -90%)

- **Date observed**: 2026-10-13
- **Status**: Documented only — fix intentionally deferred (owner's choice, 2026-10-13)
- **Discovered via**: the "V2 chart price line displays as zero" report on branch
  `livelybug/fix-chart-price-lines`. The chart was never lying — see "Impact" below.

## Current state (verified 2026-10-13)

| Item | Value |
|------|-------|
| Pool | `0xF12Ff16672469b6F8bc8EAF6179f231B752eCAd4` (V2 BTC-USDT) |
| On-chain reserves | 0.65 BTC-β / 5220.414410952 USDT-β (both 18 decimals) |
| Pool price (reserve ratio) | **8031.40678608** |
| Binance BTCUSDT at the time | ~83,500 |
| Deviation | **-90%**, flat since at least the first recorded snapshot (DB history only spans ~3h) |

Re-verify any time: `node ui/debug/check-v2-onchain.mjs` (reads reserves via RPC,
needs `deploy/.env`).

## Root cause

Two facts combine into a permanent -90% state:

1. **V2 pools are excluded from keeper corrections by design.**
   `keeper/internal/keeper/keeper.go:108` ("V2 btc_usdt — event scan + snapshots, no
   correction") and `:276` ("V2 pools are not corrected, only snapshot their prices").
   There is no mechanism that ever brings the pool back in sync.
2. **The pool was seeded and/or traded to this ratio.** `contracts/scripts/deploy-pools.ts:198-202`
   seeds BTCB/USDTB with 0.01 BTC-β + 2000 USDT-β (implied price 200,000), but current
   reserves are 0.65 / 5220.41 — the state was moved by swaps after seeding (test swaps
   via the UI land here and are never reverted). Note the script's "Pair already exists"
   path: on re-deploys the old ratio persists.

So unlike V3/V4 (which hold ~-3…-9% and *should* be corrected — see
[keeper-corrections-not-firing.md](keeper-corrections-not-firing.md)), V2's -90% is
*expected behavior of the current code*, not a logic failure.

## Impact

- `/api/price-history` and the UI V2 tab faithfully show 8,031 vs ~83,500 — a 10× gap
  on one linear Y-axis, so the Chain line sits at the axis floor. This was originally
  reported as "chart draws the line as zero"; the chart axis was fixed separately
  (padded Y domain in `ui/src/components/PriceChart.tsx`), but the underlying gap
  remains until this bug is addressed. **Do not "fix" the chart again for this.**

## Remediation options (pick one)

### Option A — one-off corrective swap (fastest, no keeper change)

Constant-product math for target price P' with current reserves (x=0.65, y=5220.41,
k=x·y=3393.27):

- x' = √(k/P'), y' = √(k·P')
- For P' = 83,500: x' ≈ 0.2016 BTC-β, y' ≈ 16,832.66 USDT-β
- Swap **≈ 11,612 USDT-β in** for ≈ 0.4484 BTC-β out.

Funds are available: the keeper wallet (`0x347a8539dfeC1f900B5030b13e4ed89b922dc3D7`)
holds 700,000 USDT-β. The swap can be executed via the UI swap page or a script
(`contracts/scripts/approve-swap-router.ts` exists for approvals).
Caveat: the pool will drift again with future test swaps (V2 still uncorrected).

### Option B — enable V2 corrections in the keeper (systemic fix)

Remove the V2 skip at `keeper/internal/keeper/keeper.go:108` / `:276` and make sure the
executor supports V2 routing (check the `executor` package's swap paths — it currently
targets V3/V4). Caveat: whatever is preventing v3/v4 corrections from firing
(see the related bug doc) will likely block V2 corrections too — diagnose that first.

### Option C — re-seed the pool at market ratio

Burn existing LP (`contracts/scripts/burn-lp.ts` exists) and re-add liquidity at
≈ 1:83,500. Cleanest state, but a manual, one-time operation like Option A.

## Post-fix verification

1. `node ui/debug/check-v2-onchain.mjs` → reserve ratio within ±1% of Binance.
2. `curl -s http://localhost:8080/api/keeper-status` → `btc_usdt v2` deviation < 0.01.
3. UI V2 tab → both price lines render adjacent (like the V3/V4 tabs).

## Related

- [keeper-corrections-not-firing.md](keeper-corrections-not-firing.md) — v3/v4
  corrections not firing despite ±1% rule (undiagnosed; blocks Option B until fixed).
