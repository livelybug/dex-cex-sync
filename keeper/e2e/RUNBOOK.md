# E2E Correction Test Runbook (issue #59)

Live-Sepolia regression guard for the #46 fix of #37: after a manual price
shock, the keeper must detect the deviation and correct the pool back within
±1% of Binance inside a **2N-block window** (N = the pool's `check_interval`
override in `deploy/config.json`).

## What each phase does

Per pool, both directions:

1. **Shock** — push the pool price to **0.90×** (down), then **1.15×** (up)
   of its current price. The size comes from the keeper's own
   `executor.SearchOptimalAmount` against the shock target, capped at the
   same 10%-of-input-side-depth limit, so the shock is always inside the
   envelope the keeper can correct (one swap restores ≤~17% down / ≤~21% up;
   see `docs/bugs/search-optimal-amount-explained.md`).
2. **Sign** — the manipulation swap is signed by the test itself using the
   keeper EOA (`PRIVATE_KEY`), whose router allowances are already max, so
   the keeper's correction log stays clean.
3. **Monitor** — every block for 2N blocks **from the manipulation tx being
   mined**: read pool price, fetch live Binance (direct symbol for
   `btc_usdt`/`eth_usdt`, derived `ETHUSDT/BTCUSDT` ratio for `eth_btc`),
   compute deviation.
4. **PASS** at the **first** in-window block with deviation < 1%. No extra
   stability wait. First failure aborts the whole run (non-zero exit) with
   diagnostics.

## Invocation

```bash
cd keeper

# Task 1 — single pool, V3 (both directions)
go test -tags integration ./e2e/ -run TestE2ECorrectionV3BTCUSDT -v -timeout 25m

# Task 2 — single pool, V4
go test -tags integration ./e2e/ -run TestE2ECorrectionV4BTCUSDT -v -timeout 25m

# Task 3 — full sequential run: v3_btc_usdt → v4_btc_usdt → v4_eth_usdt →
# v4_eth_btc, both directions each, per-phase PASS/FAIL summary
go test -tags integration ./e2e/ -run TestE2ECorrectionFullRun -v -timeout 50m
```

Environment:

| Variable | Required | Notes |
|---|---|---|
| `SEPOLIA_RPC_URL` | yes | or present in `deploy/.env` (read as fallback, like `scripts/start-local.sh`) |
| `PRIVATE_KEY` | yes | the keeper EOA — it is also the manipulator |
| `KEEPER_API_URL` | no | default `https://dex-keeper.livelybug.workers.dev` |
| `SEPOLIA_WS_URL` | no | only needed when a **local** keeper is started; derived from the RPC URL if unset |

The hermetic `go test ./...` suite is unaffected — the live tests are behind
the `integration` build tag and skip without env.

## Keeper policy: remote when healthy, local when none, fail-fast otherwise

The test does not depend on the deployed keeper being up:

- If the keeper at `KEEPER_API_URL` is **healthy** — status online,
  `/api/corrections` served, all four monitored pools within ±1%, snapshots
  fresh within 50 blocks of head — the test runs against it. A reachable
  keeper gets a 2-minute grace to reach that bar (cold start, pools
  converging).
- If **no** keeper is reachable at all, the harness builds `./cmd/keeper`
  and runs it **locally** against a patched copy of `deploy/config.json`
  (free API port, throwaway SQLite, identical intervals) and waits for the
  same health bar.
- If a keeper is **reachable but stays unhealthy**, the run fails fast with
  the reason instead of racing a locally started twin: both would sign with
  the same EOA, and the #48 in-flight guard is per-process, so two
  correcting keepers would double-correct and clash on nonces. Fix the
  keeper, or stop it (`deploy/cloudflare-keeper.sh stop`) and rerun to get
  the local fallback.

Notes:

- If you change `deploy/config.json` (e.g. `check_interval_overrides`), the
  **remote** container must be rebuilt to pick it up (`cd cloudflare &&
  npx wrangler deploy`, DEPLOYMENT.md §11) — the container bakes the config
  at build time. A locally started keeper always reads the repo copy.
- A remote keeper older than PR #45 shows up here as reachable-but-unhealthy
  (`/api/corrections` 404; its baked `contracts.json` has dead quoter
  addresses so it never corrects). Stop it to fall back to a local keeper.

## Pre-run checklist

- [ ] Keeper EOA (`0x338cC641Ef5c36B13A5425b25778E802b9cd51d3`) holds
      **≥ 0.05 ETH** for a single-pool run, **≥ 0.1 ETH** for the full run
      (the test pre-flights the 0.05 floor and fails fast).
- [ ] V3 `btc_usdt` sits ≥12% above / ≥17% below its seeded-range edges —
      pre-flighted via the pool's `tickBitmap`; crossing an edge zeroes
      active liquidity and the keeper skips correcting entirely
      (`docs/bugs/v3-concentrated-depth-cap.md`). If it fails, re-center the
      position before testing.
- [ ] All four pools in band, or a keeper that can correct them — the
      harness waits (≤5 min for a local keeper) and the keeper's own
      corrections count.

## Failure diagnostics

A failed phase prints:

- the **per-block price trace** (block, pool price, Binance, deviation), and
- the pool's **correction log** via the keeper API (`/api/corrections?pool=…`),
- plus the **local keeper log tail** when the harness started one (full log
  path is logged at startup; temp dir survives the run under
  `/tmp/e2e-keeper-*`).

## Known limitation (accepted at design, 2026-11-01)

The **first-in-band pass** rule validates that a correction fires and reaches
the band in time; it cannot detect #37-style oscillation (the pool re-exiting
the band after passing). Covering oscillation would require tightening the
rule to "in band through window end" — deliberately not done.
