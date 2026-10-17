# Bug: Keeper WARN burst — v4 quote reverts + "context canceled" (2026-10-16 10:11)

- **Date observed**: 2026-10-16 10:11:42–10:11:50 (local keeper, Sepolia)
- **Status**: Diagnosed 2026-10-16 — root cause found, **no code fix applied** (owner
  asked for diagnosis only). Two independent causes, neither introduced by the
  suspected commit range.
- **Related**: [issue #16](https://github.com/livelybug/dex-cex-sync/issues/16)
  (v4 zero liquidity — the actual defect), [#15](https://github.com/livelybug/dex-cex-sync/issues/15)
  / commit `535cbe7` (made this failure loud), `docs/bugs/keeper-corrections-not-firing.md`
- **Suspected range at intake**: `535cbe7..HEAD` (`535cbe7` → `4bd56d3` → `3d1d740` → `6b8e497`)

## Original log

```text
2026/10/16 10:11:42 WARN: search optimal amount for eth_usdt: all 20 candidate quotes failed; last error: failed to quote swap via Quoter: eth_call quoteExactInputSingle failed: execution reverted

2026/10/16 10:11:50 WARN: search optimal amount for eth_btc: all 20 candidate quotes failed; last error: failed to quote swap via Quoter: eth_call quoteExactInputSingle failed: Post "https://sepolia.infura.io/v3/<REDACTED>": context canceled

2026/10/16 10:11:50 WARN: get pool price btc_usdt (0x064A69bDC3952DcDc6deF23DE150FD8B0BE6995D vv4): failed to read slot0 for pool 0x064A69bDC3952DcDc6deF23DE150FD8B0BE6995D: eth_call extsload failed: Post "https://sepolia.infura.io/v3/<REDACTED>": context canceled

2026/10/16 10:11:50 WARN: get pool price eth_usdt (0xa9fDB10f76A7e71dE1A9272fe2B59687696eF2a0 vv4): failed to read slot0 for pool 0xa9fDB10f76A7e71dE1A9272fe2B59687696eF2a0: eth_call extsload failed: Post "https://sepolia.infura.io/v3/<REDACTED>": context canceled
```

(Infura project key redacted; rotate it — it circulated in plaintext logs.)

## TL;DR

| Log lines | Symptom | Root cause |
|---|---|---|
| 1–2 | `quoteExactInputSingle … execution reverted` | **All three v4 pools have zero liquidity** — `NotEnoughLiquidity(poolId)`. Known open defect, issue **#16**. |
| 2–4 | `context canceled` (×3, all at 10:11:50) | **Keeper shutdown** — SIGINT/SIGTERM canceled the root context mid-cycle. Benign log noise. |

Neither cause was *introduced* by `535cbe7..HEAD`. Those commits **unmasked** a
pre-existing on-chain state defect (see "Why it appeared after 535cbe7").

## Symptom A — quote reverts: v4 pools were never seeded with liquidity

### Reproduced on-chain (2026-10-16, read-only probe)

```text
=== eth_usdt (poolId 0xd13ec0a9edaf86aa6fe1039ca9fdb10f76a7e71de1a9272fe2b59687696ef2a0) ===
  initialized: NOT FOUND in scan window   (see note below — event-shape mismatch, pool IS initialized)
  modifyLiquidity: NONE — liquidity was never added
  swaps ever: 0
  current: tick=77400 state.liquidity=0
  quote zeroForOne=true  FAILED: execution reverted
    data=0x6190b2b0…00000024 7a5ed734 d13ec0a9…96ef2a0 …
  quote zeroForOne=false FAILED: execution reverted  (same shape)
```

Identical results for `btc_usdt` (poolId `0xee5774ed…064a69bdc3952dcdc6def23de150fd8b0be6995d`,
tick=113039) and `eth_btc` (poolId `0x8db030bf…`, tick=-35640): `state.liquidity = 0`,
zero `ModifyLiquidity` events in their lifetime, zero swaps ever, both-direction
quotes revert.

### Decoding the revert

```text
0x6190b2b0  UnexpectedRevertBytes(bytes)      ← v4 Quoter's wrapper for reverts
                                            bubbling out of its swap simulation
   payload: offset=0x20, len=0x24
0x7a5ed734  NotEnoughLiquidity(bytes32)       ← the real error, from the pool
   arg: the full 32-byte poolId
```

Selectors resolved against the etherscan-verified deployed V4Quoter source and
the openchain signature database (first established while diagnosing #15; probe
`keeper/debug/repro-v4-liquidity/` decodes them inline).

The poolId embedded in the revert payload ties it to the exact pools in the log:
last 20 bytes of `0xd13ec0a9…` = `a9fDB10f76A7e71dE1A9272fe2B59687696eF2a0`
(eth_usdt), last 20 of `0xee5774ed…` = `064A69bDC3952DcDc6deF23DE150FD8B0BE6995D`
(btc_usdt) — the two addresses in the WARN lines.

So `execution reverted` is the quoter refusing to quote a pool with no
liquidity. That is why **all 20** candidate amounts fail: no amount can succeed
against `liquidity = 0`.

### Source-level cause (issue #16)

- `contracts/contracts/V4Initializer.sol` only calls
  `poolManager.initialize(key, sqrtPriceX96)` — price is set, liquidity never is.
- `contracts/scripts/deploy-pools.ts` seeds V2 (`router.addLiquidity`) and V3
  (`positionManager.mint`) but has **no V4 liquidity section**;
  `deploy-v4.ts` has none either.

Consequences beyond the WARN: v4 pool prices are frozen at their seeded values
(no swap ever moved them), so their deviations keep growing and every block the
keeper retries and fails the same way.

### Code path (where the WARN comes from)

`keeper/internal/keeper/keeper.go:369-381` — deviation exceeds ±1% →
`executor.SearchOptimalAmount` → 20 sequential `QuoteSwap` eth_calls
(amounts 1, 2, 4, … doubling up to `reserveLimit`) → every call reverts →
`search.go:96-98` wraps the last error as "all 20 candidate quotes failed" →
keeper WARNs and `continue`s. Note the WARN surfaces only the **last** error,
which is why line 2 of the log shows `context canceled` even though its quotes
1–19 were the same `NotEnoughLiquidity` reverts.

## Symptom B — `context canceled` (×3): shutdown, not a defect

`context canceled` (as opposed to `context deadline exceeded`) means an explicit
parent `Cancel()`. The keeper's block-cycle context has exactly one production
cancel site: `keeper/cmd/keeper/main.go:181`, invoked only by the SIGINT/SIGTERM
handler (`main.go:225`). Verified there is **no** timeout context anywhere in the
`processBlock` path (`WithTimeout|WithDeadline` grep hits only tests).

Timeline reconstruction:

1. ~10:11:3x — eth_usdt search runs; 20 quotes revert one by one; WARN at 10:11:42.
2. ~10:11:42 — eth_btc search starts (its quotes also revert).
3. **10:11:50 — shutdown signal arrives**; `cancel()` aborts the in-flight quote
   eth_call → eth_btc WARN's last error is `context canceled`.
4. Same second: one already-buffered block is picked from `ws.Blocks()` before
   `ctx.Done()` wins the next `select`, so one more `processBlock` runs with the
   dead context → the two `get pool price … slot0 … context canceled` WARNs
   (btc_usdt and eth_usdt are processed first in pool order).

**Verification**: the full keeper log should show
`Received signal interrupt/terminated, shutting down...` at 10:11:50, right
after these lines.

## Why it appeared after 535cbe7 — the unmasking chain

Each commit in the suspect range removed one layer that had been hiding the
zero-liquidity defect:

1. **Before `3d1d740`** ("Fix dead v2Factory address blocking keeper startup"):
   the keeper failed `checkContractsHaveCode` at startup and never ran — no WARNs
   at all.
2. **Before `535cbe7`** ("Fix keeper corrections never firing (#15)"): the quoter
   addresses in `deploy/contracts.json` were dead (empty `eth_call` returns) and
   the v4 quoter ABI used the wrong flat-params selector (`0x6501a3ce` vs the
   deployed struct-param `0xaa9d21cb`) — `QuoteSwap` errored before ever
   reaching the quoter's real liquidity check.
3. **Now**: addresses and ABI are correct, the keeper starts and runs — so every
   quote reaches the chain and gets the truthful answer: `NotEnoughLiquidity`.

The keeper code is behaving correctly; the pools are empty.

## Hypotheses tested / refuted

| # | Hypothesis | Verdict |
|---|---|---|
| 1 | v4 zero liquidity → `NotEnoughLiquidity` | **Confirmed** (probe above) |
| 2 | Shutdown cancel → `context canceled` | **Confirmed** (single cancel site, `main.go:181/225`) |
| 3 | SPL constant change (`6b8e497`) broke quoting | **Refuted** — quoting never uses those constants: V4 `QuoteSwap` passes no SPL (`keeper/internal/chain/v4.go:252-262`), V3 passes literal `0` (`keeper/internal/chain/v3.go:137`). They are only used in `ExecuteSwap` (`v3.go:195-197`, `v4.go:292-294`). |
| 4 | `v2Factory` change (`3d1d740`) | **Refuted** — affects only V2 pool discovery/startup; all failing calls are V4. |
| 5 | Infura throttling/network | **Refuted** for the reverts — `execution reverted` is an EVM-level revert carrying data, and the probe reproduced it independently. Throttling would surface as HTTP 429/timeouts. (It did surface once, in 4bd56d3-era harness notes, as transient getLogs throttling — unrelated.) |

## Feedback loop (for whoever picks this up)

One command, read-only, no signing, ~1–2 min, deterministic on current chain
state; **red until liquidity is seeded, green after**:

```bash
source deploy/.env && go -C keeper run ./debug/repro-v4-liquidity -quick
```

Per pool it prints: lifetime `ModifyLiquidity`/`Swap` scan, current
`state.liquidity` via `extsload`, and a 1e18-unit quote in both directions with
the revert selector decoded.

Note: `keeper/debug/repro-v4-liquidity/` was **uncommitted** as of this
diagnosis (untracked in the worktree) — commit it along with the fix. Also note
its `initialized: NOT FOUND in scan window` line is a scan-signature artifact,
not a finding: the official Sepolia PoolManager (`0xE03A1074c86CFeDd5C142C4F04F1a1536e203543`)
runs **draft-era v4-core bytecode** whose `Initialize` event signature differs
from current v4-core (see memory of 2026-10-16 forensics); the pools are
initialized — nonzero slot0/tick proves it.

## Fix directions (not applied — per owner)

1. **The actual fix (issue #16)**: seed the three v4 pools with liquidity — e.g.
   official `PositionManager.modifyLiquidity` from v4-periphery, extending the
   script pattern already used for V2/V3 in `deploy-pools.ts`.
2. **Hardening (also suggested in #16)**:
   - Startup check that each monitored v4 pool has non-zero `state.liquidity`
     (read via `extsload`, same mechanism as `GetPoolPrice` slot0), or catch
     `NotEnoughLiquidity` distinctly.
   - Skip v4 pools with known-zero liquidity instead of WARNing every block.
   - Optionally: don't log canceled RPC aborts during shutdown (symptom B
     noise), and/or make `SearchOptimalAmount` report the *first* error class
     rather than only the last, so shutdown cancels can't mask the real revert.
3. **When liquidity lands**: the first real v4 swap will also empirically
   validate the v4 SPL constants from `6b8e497` (derived from *current* v4-core
   TickMath; the deployed manager is draft-era bytecode whose bounds could in
   principle differ — worth watching the first correction swap).

## Key addresses (Sepolia)

| Role | Address |
|---|---|
| PoolManager | `0xE03A1074c86CFeDd5C142C4F04F1a1536e203543` |
| V4 Quoter | `0x61b3f2011a92d183c7dbadbda940a7555ccf9227` |
| v4 btc_usdt poolId | `0xee5774ed937a22a336ba15ba064a69bdc3952dcdc6def23de150fd8b0be6995d` |
| v4 eth_usdt poolId | `0xd13ec0a9edaf86aa6fe1039ca9fdb10f76a7e71de1a9272fe2b59687696ef2a0` |
| v4 eth_btc poolId | `0x8db030bfb214678a2dbf1cbe4d932d5ce70077eba2a0adc7e05840aa183102f1` |

# Explain

**One WARN burst, two independent causes — the keeper is healthy; the v4 pools are empty.**

## 1 · Map log lines → causes

```text
WARN burst 10:11:42–10:11:50
├─ ① eth_usdt "all 20 quotes failed: execution reverted"   10:11:42
│     cause: v4 pools have liquidity = 0 (issue #16) — real defect, on-chain
├─ ② eth_btc "…context canceled"                            10:11:50
│     cause: SIGINT/SIGTERM shutdown canceled the in-flight quote — benign
└─ ③④ btc_usdt + eth_usdt "slot0 … context canceled"        10:11:50
      cause: one buffered block raced ctx.Done → processBlock ran on dead ctx — benign
```

Decoding WARN ① — the revert is nested:

```text
"execution reverted"
└─ 0x6190b2b0  UnexpectedRevertBytes(bytes)     ← Quoter's wrapper for simulation reverts
   └─ 0x7a5ed734  NotEnoughLiquidity(bytes32)   ← the real error, from the pool
      └─ arg = poolId …a9fdB10f… / …064A69bD…  ← exactly the pools in the log
```

No amount can quote against `liquidity = 0`, so all 20 candidates fail.

## 2 · Timeline — why ② shows "context canceled" though its cause is also empty pools

```mermaid
sequenceDiagram
    participant SIG as SIGINT/SIGTERM
    participant K as Keeper
    participant RPC as Infura eth_call

    Note over K: 10:11:3x–42 · eth_usdt search
    K->>RPC: quote ×20 (amounts 1,2,4,… doubling)
    RPC-->>K: every one reverts NotEnoughLiquidity
    K->>K: WARN ① 10:11:42 (last error = real revert)

    Note over K: ~10:11:42 · eth_btc search starts (also reverting)
    SIG->>K: 10:11:50 · cancel()  (main.go:181)
    K->>RPC: in-flight quote aborted
    RPC-->>K: Post …: context canceled
    K->>K: WARN ② (shutdown masks the real revert)

    K->>K: buffered block wins select vs ctx.Done
    K->>RPC: slot0 extsload ×2 → already canceled
    K->>K: WARN ③④ btc_usdt, eth_usdt
```

The only production `cancel()` site is `main.go:181` (signal handler, `main.go:225`); there is no timeout in the `processBlock` path, so `context canceled` can only mean shutdown.

## 3 · Why it appeared after `535cbe7` — layers removed, defect exposed

```text
on-chain defect (present all along): deploy sets v4 pool PRICE, never liquidity
      │
layer 1  dead v2Factory ────────────── keeper failed startup check, never ran
         removed by 3d1d740            → no WARNs at all
      │
layer 2  dead quoter addrs + wrong ABI ─ QuoteSwap errored before reaching the pool
         removed by 535cbe7 (#15)
      │
now:     keeper runs, quotes reach the chain → truthful NotEnoughLiquidity every block
```

Suspected-range commits `4bd56d3` / `6b8e497` were **refuted**: quoting never touches the SPL constants (`v4.go:252-262` passes none; `v3.go:137` passes `0`), and `3d1d740` only affects V2 discovery.

## 4 · What's next

- **Actual fix (#16)**: seed the three v4 pools (e.g. `PositionManager.modifyLiquidity`, extending the V2/V3 pattern in `deploy-pools.ts`).
- **Hardening**: distinct `NotEnoughLiquidity` handling / skip empty pools; report *first* error class in `SearchOptimalAmount` so shutdown cancels can't mask it; silence RPC aborts during shutdown.
- **Feedback loop**: `source deploy/.env && go -C keeper run ./debug/repro-v4-liquidity -quick` — red until liquidity lands, green after. (Probe dir still uncommitted.)