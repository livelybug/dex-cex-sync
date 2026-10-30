# Bug: V3 corrections never fire — balanceOf-based depth cap ~12× too small on the concentrated btc_usdt pool

- **Date observed**: 2026-10-30 10:37 (live Sepolia keeper)
- **Status**: Fixed (2026-10-30) — V3 `GetReserves` now derives per-side depth from
  `slot0.sqrtPriceX96` + `liquidity()` via the `fullRangeReserves` helper shared with V4,
  so the 10% correction cap is 10% of *real* depth. Fix lives in this worktree
  (branch `livelybug/issue-48`, cited as issue #48 in the code comments) and was
  uncommitted at doc time. Verified: regression test red-before/green-after, live probe
  flips RED→GREEN (rung 15 of 17 lands at −0.16%), full keeper suite green.
- **Environment**: Sepolia keeper; v3 btc_usdt pool `0xe2F57390C759065159DA0fe8391C0c88964C8085`
  (token0 = btc-β `0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B`,
  token1 = usdt-β `0x921368666E8BeaD92fE8548C1F95004e3f1AF07e`)
- **Related**: issues [#34](https://github.com/livelybug/dex-cex-sync/issues/34) /
  [#37](https://github.com/livelybug/dex-cex-sync/issues/37) /
  [#38](https://github.com/livelybug/dex-cex-sync/issues/38) (cap wired by PR #47),
  `docs/bugs/search-optimal-amount-explained.md` (PR #49),
  `docs/bugs/keeper-corrections-not-firing.md` (same WARN shape, different root cause),
  `docs/bugs/duplicate-correction-fired-while-previous-unmined.md` (#48, same day/branch)

## Symptom

v3 btc_usdt sits at +4.60% deviation for hours; the keeper detects it, searches, and
fires nothing — every block, forever. The pool state was byte-identical when re-checked
hours later (nothing else was trading it either). Keeper log, 10:37:

```text
2026/10/30 10:37:xx deviation 4.6041% for btc_usdt exceeds threshold, will correct
2026/10/30 10:37:xx reserve limit: pair=btc_usdt tokenIn side reserve=59935653240621829 wei fraction=0.1 cap=5993565324062183 wei
2026/10/30 10:37:xx WARN: search optimal amount for btc_usdt: no swap amount found that brings price within ±1% of target 77478.520000: 13 of 13 quotes landed outside the window (closest deviation +3.38%), 0 quotes failed
```

Pool price 81045.71 vs Binance 77478.52 → sell base (token0). All 13 ladder rungs
quoted successfully (`0 quotes failed`) and all 13 landed outside ±1% — the search's
honest "landed outside the window" error (class 3 of the #37 taxonomy), not a quoter
failure. The WARN then repeats every block because nothing ever changes the pool.

## Not a #37 regression

`keeper/internal/executor/search.go` is byte-identical to the #37 fix (untouched in this
worktree's diff). The marginal-price (`sqrtPriceX96After`) judging worked exactly as
designed: every sub-cap candidate really does land outside ±1%, so refusing them was
correct. The candidates were too *small* — a cap problem, not a search problem. This is
the V3 sibling of the exact concern #38 fixed for V4: there, `balanceOf(PoolManager)`
conflates every pool sharing a currency, so #38/#47 gave V4 liquidity-derived reserves;
V3 kept `balanceOf(pool)` and got bitten by *concentration* instead.

## The numbers (all read on-chain, 2026-10-30 10:37)

| Quantity | Value |
|---|---|
| Pool price (slot0, tick 113033) | 81045.71 USDT-β per BTC-β |
| Binance target | 77478.52 → deviation **+4.6041%** |
| `balanceOf(pool)` token0 | 59935653240621829 wei ≈ 0.0599 BTC-β |
| Old cap = 10% × balance0 | 5993565324062183 wei ≈ 0.0060 BTC-β |
| `liquidity()` (active, in-range) | 197359337574699549102 |
| Virtual depth token0, L/√P | 693254430320139588 raw ≈ 0.6933 BTC-β = **11.57× balance0** |
| Virtual depth token1, L·√P | 56185299977004221212976 ≈ 56185 USDT-β = **11.29× balance1** |
| Old cap as share of real depth | ≈ 0.87% |

Probe results (`v3_depth_probe_test.go`, read-only), post-swap deviation per amount in
— old cap = 5993565324062183 wei:

| amountIn | wei | × old cap | post-swap deviation |
|---|---|---|---|
| top ladder rung | 4096000000000000 | 0.68× | **+3.38%** (the WARN's closest) |
| probe beyond cap | 11987130648124366 | 2× | +1.089% — still outside |
| probe beyond cap | 23974261296248732 | 4× | −2.25% — overshot through |

The required single swap is ~2–4× the old cap (constant-product math against the
virtual depth: a swap of a/x of side x moves price by (1+a/x)²−1; all three measured
points match to ~0.1pp).

## Root cause

Two facts multiplied into a dead lock:

1. **The seeder writes concentrated positions.** `contracts/scripts/deploy-pools.ts:360`
   seeds every V3 pool with a ±20% range
   (`tickRange = floor(log(1.2)/log(1.0001)) = 1823` ticks). In a concentrated pool the
   ERC20 balances are just the in-range inventory; the depth a swap actually pushes
   against is the *virtual* reserves L/√P and L·√P implied by `liquidity()`. Measured on
   the incident pool, the balances were ~8.7% of virtual depth on both sides — balanceOf
   is simply not a depth measure for concentrated positions (and can err in either
   direction: an out-of-range position parks one side entirely in the balance).
2. **#47 wired the cap to 10% × `GetReserves`, and V3's `GetReserves` returned raw
   balances** (`ERC20.balanceOf(pool)`, per-pool contracts "holding their own
   inventory"). So the cap was 0.87% of real depth. A cap-sized swap moves the pool
   price at most (1 + 0.1/11.57)² − 1 ≈ **1.7%**, and the doubling ladder's top rung is
   only 68% of the cap → ~1.2%. Once deviation exceeded ~2%, no candidate ≤ cap could
   land inside ±1%; at +4.60% the closest landing was +3.38%. PRD story 14
   (`docs/PRD.md:39`) requires correction within 1–2 blocks, which rules out converging
   via several sub-cap partial swaps — the cap has to admit the single swap that lands.

## Fix

- `V3Client.GetReserves` (`keeper/internal/chain/v3.go:304`) no longer reads balances.
  It reads `slot0.sqrtPriceX96` + `liquidity()` and derives each side's depth with the
  same integer math V4 uses — `fullRangeReserves` (`keeper/internal/chain/v4.go:221`,
  comments updated to say it is shared): for the incident state
  Reserve0 = 693254430320139577, Reserve1 = 56185299977004221212976. The cap is now 10%
  of real depth (69325443032013957 wei on the BTC side, ~11.6× the old cap).
- Zero active liquidity (price outside every position's range) returns an error instead
  of (0, 0); `poolDepthLimit` (`keeper/internal/keeper/keeper.go:591`) then logs and
  skips the correction rather than guess a size — same "skip, don't guess" endpoint V4
  reaches via clamping.
- `ReserveReader`'s doc (`keeper/internal/chain/interface.go:95`) now records the
  per-version source of truth: V2 pair `getReserves()`, V3 liquidity-derived virtual
  depth, V4 liquidity-derived full-range amounts.

## Verification

(a) Regression test — `TestV3GetReservesDerivesLiquidityDepth`
(`keeper/internal/chain/reserves_test.go:192`). Every input is captured from the
incident pool, so it doubles as incident documentation. Red before the fix (the old
test asserted `Reserve0 == balanceOf(pool)`), green after; also asserts `balanceOf` is
never consulted and pins the zero-liquidity error path:

```bash
cd keeper && go test ./internal/chain/ -run TestV3GetReservesDerivesLiquidityDepth -v
```

(b) Live probe — `TestV3DepthProbeReproducesNoCandidate`
(`keeper/debug/repro-corrections/v3_depth_probe_test.go`). Read-only (`eth_call` only,
nothing signed), env-gated, replays `SearchOptimalAmount`'s exact doubling ladder
through the production `chain.V3Client` — so it tracks any `GetReserves` change
automatically — then probes beyond the cap for the amount that *would* land, and
compares liquidity-derived depth with the balance-derived cap:

```bash
cd keeper && SEPOLIA_RPC_URL=<sepolia-endpoint> \
  go test ./debug/repro-corrections -run TestV3DepthProbeReproducesNoCandidate -v
```

- **Before the fix**: exact symptom reproduction — `VERDICT: RED`, 13 of 13 rungs
  outside ±1%, closest **+3.3825%**; beyond-cap probes: 2× cap → +1.089%, 4× cap →
  −2.25%.
- **After the fix**: `VERDICT: GREEN` — 17 rungs under the new cap, rung 15
  (16384000000000000 wei) lands at **−0.1565%**, a single swap within the PRD's 1–2
  block requirement. (`V3_DEPTH_TARGET=<price>` stages a controlled deviation.)

(c) Full keeper suite:

```bash
cd keeper && go test ./...
```

## Lineage

`#34` (search floor/direction) → `#37` (judge by post-swap marginal price) →
`#38`/#47 (cap corrections at pool depth — V4 got liquidity-derived reserves, V3 got
`balanceOf`) → **this incident** (V3's concentrated positions make `balanceOf` ~11.6×
off, so the well-meaning cap starved the search). PR #49
(`search-optimal-amount-explained.md`) documents the search this cap feeds.

## Key addresses (Sepolia)

| Role | Address |
|---|---|
| v3 btc_usdt pool | `0xe2F57390C759065159DA0fe8391C0c88964C8085` |
| btc-β (token0, base) | `0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B` |
| usdt-β (token1, quote) | `0x921368666E8BeaD92fE8548C1F95004e3f1AF07e` |
| V3 factory | `0x0227628f3F023bb0B980b67D528571c95c6DaC1c` |
| QuoterV2 | `0xEd1f6473345F45b75F8179591dd5bA1888cf2FB3` |
| SwapRouter | `0x3bFA4769FB09eEfC5a80d6E87c3B9C650f7Ae48E` |

---

Explain for 5 year old

## The ruler that measured the wrong thing

The keeper has a safety rule before it trades: "never swap more than 10% of what the
pool holds." Sensible! But *what the pool holds* was measured with the wrong ruler.

```mermaid
flowchart LR
    subgraph RULE ["The 10% rule"]
        B["🪙 pool balance\nbalanceOf = 0.06 BTC"] -->|"10% of it"| C["📏 cap = 0.006 BTC\nthe biggest swap allowed"]
    end
    subgraph REAL ["what a swap actually pushes against"]
        L["🌊 virtual depth\nfrom liquidity() = 0.69 BTC\n(12× the balance!)"]
    end
    C -.->|"only 0.87% of the real depth"| L
```

Why is the balance so much smaller than the depth? This pool's money was deposited as a
**narrow band** around the price (±20%), not spread over all prices. In a concentrated
pool, the tokens in the contract are just the band's inventory — but the *spring* the
price pushes against is the whole concentrated position. Like judging a trampoline's
bounciness by counting only the springs directly under your feet.

## Thimble-sized sips can't fill a bucket

The pool was 4.6% too expensive. To fix it, the keeper must sell enough BTC to push the
price down past the ±1% line — one swap, within 1–2 blocks.

```mermaid
flowchart TD
    subgraph BEFORE ["BEFORE: cap from balanceOf"]
        A1["pool +4.60%"] -->|"biggest allowed swap (0.006 BTC)"| A2["lands at +3.38%\n❌ still too expensive"]
        A2 -->|"try again next block… same pool, same cap"| A1
    end
    subgraph AFTER ["AFTER: cap from real depth"]
        B1["pool +4.60%"] -->|"one 0.016 BTC swap\n(allowed: cap is now 12× bigger)"| B2["lands at −0.16%\n✅ inside ±1%"]
    end
```

The search tried every sip size up to its allowance — 13 of them — and each one was too
small. So it honestly said "nothing I'm allowed to do fixes this" and warned, every
block, forever. The pool sat crooked for hours not because the keeper was lazy, but
because its leash was 12× too short.
