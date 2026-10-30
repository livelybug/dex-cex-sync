# Bug: Keeper re-fires a correction while the previous tx is unmined (duplicate reverts on amountOutMinimum)

- **Date observed**: 2026-10-28, while validating #38 on Sepolia
- **Status**: Fixed (2026-10-30, #48) — per-pool in-flight guard in `processBlock` +
  receipt-settled `correction_logs`; both wired through one receipt wait in `SubmitLoop`
- **Environment**: Sepolia keeper, v4 eth_btc pool, txs A/B `0xb367af7e…` / `0xd51ef477…`

## Symptom

The same correction decision logged twice, ~11 s apart, for a bit-identical pool state:

```
2026/10/28 20:53:07 deviation 1.6452% for eth_btc exceeds threshold, will correct
2026/10/28 20:53:18 deviation 1.6452% for eth_btc exceeds threshold, will correct
```

Each line is honest — one block's reading of the same `sqrtPriceX96`/tick. The second
"will correct" is the symptom, not the bug: `processBlock` had no notion of *a correction
for this pool is already in flight*.

Incident timeline (keeper log + `correction_logs` + on-chain receipts):

| When (UTC) | Block | What happened |
|---|---|---|
| 12:53:07 | N | deviation +1.6452% → "will correct" → ~5 s search |
| 12:53:14 | N | tx A broadcast (in 64000000000000 wei, minOut 1866537795372) |
| 12:53:18 | N+1 | A unmined → identical state → same deviation → duplicate ~6 s search |
| 12:53:26 | N+1 | tx B broadcast, **identical parameters to A** |
| 12:53:24 | 0xb74b98 | A mined, status 0x1 ✓ — deviation +1.6452% → +0.3370% |
| 12:53:29 | 0xb74b98 | keeper reads moved price → within threshold → skip ✓ |
| 12:53:36 | 0xb74b99 | B mined, status **0x0 REVERTED** (71,526 gas burned) |

B's stale `amountOutMinimum` was sized against pre-swap-A state; only the router's
slippage guard stopped it from double-correcting the pool.

## Root causes (two, sharing one plumbing fix)

1. **No in-flight guard.** `submitLoop.Submit` was fire-and-forget; every block arriving
   before the swap mined re-detected the deviation and re-ran the whole pipeline — a
   ~5–6 s `SearchOptimalAmount` plus a doomed duplicate tx. A deviation that takes k
   block-times to resolve burned k−1 reverts.
2. **`success=1` meant "accepted into mempool", not "executed".** `logCorrection` ran at
   broadcast time and never checked a receipt, so the incident read as *2 successful
   corrections* when it was 1 success + 1 revert. `GetLatestCorrections`
   (`WHERE success = 1`) feeds `/api/keeper-status`, so the UI inherited the blind spot.

## Fix (2026-10-30, #48)

- `SubmitLoop` (keeper/internal/executor/submit.go) now owns a per-pool in-flight flag:
  set when `Submit` enqueues a task (keyed by `common.Address`), cleared on every exit
  path of `processTask`. After broadcasting, the worker polls `eth_getTransactionReceipt`
  every 2 s (each call capped at 10 s, whole wait capped at 3 min; `ethereum.NotFound` =
  still pending; transient RPC errors retried until the deadline) and then logs the real
  outcome: `success = receipt.Status == 1`, `"reverted on-chain (status 0)"` on revert,
  `"no receipt within 3m"` on timeout — always with the real tx hash. Reverts/timeouts do
  **not** enter the `Errors()` channel: `Run` treats that channel as fatal.
- `processBlock` (keeper/internal/keeper/keeper.go) consults `IsInFlight(pool)` right
  after the threshold check and skips the pool before the reserve read and search.
- No schema change: rows are simply written after settlement instead of at broadcast, so
  they now appear ~one block-time later than before. That delay is the price of honesty.

## Known gaps (accepted)

- **Restart forgets the flag.** The flag is in-memory; a keeper restart with an unmined
  tx re-fires. The re-fired tx reuses the nonce and typically replaces the stuck one.
  Persisting the flag needs a schema change (out of scope for #48).
- **Timeout can double-fire.** After the 3-minute deadline the pool un-guards while the
  old tx might still land late (3 min ≈ 15 Sepolia blocks). Same-nonce replacement would
  be safer but needs nonce-management changes.
- **Global serialization.** With the inline wait, one pool's pending tx delays other
  pools' corrections for up to 3 min; bounded by the 16-slot submit queue and the
  per-pool guard.

---

Explain for 5 year old

## 1. Pressing the button again while the first can is still falling

The keeper is a vending-machine finger: see "price crooked", press the *fix-it* button.
But the button doesn't fix instantly — the coin (the transaction) takes one or two slow
blocks to drop.

```mermaid
flowchart TD
    subgraph BEFORE ["BEFORE: no memory between pushes"]
        K1["👁 see crooked price"] --> B1["🔘 push button"]
        B1 --> W1["⏳ coin still falling…"] --> K2["👁 same crooked price (coin hasn't landed!)"]
        K2 --> B2["🔘 push button AGAIN"] --> X1["💥 second coin bonks the first → REVERT"]
    end
    subgraph AFTER ["AFTER: one 'fixing!' sign per machine"]
        K3["👁 see crooked price"] --> Q{"🔧 fixing! sign up?"}
        Q -->|yes| S["🚶 walk away, check again next block"]
        Q -->|no| B3["🔘 push button + hang the sign"] --> W3["⏳ wait for coin to land"] --> T["📋 take the sign down"]
    end
```

The "sign" is the in-flight flag. It goes up the moment the button is pressed, and comes
down when the coin lands (mined), bonks (reverted), or after 3 minutes of nothing
(so a lost coin never jams the machine forever).

## 2. Writing "sold!" when the customer walks in, not when they pay

The old logbook rule: the moment the trade *leaves the keeper's hands* (into the
mempool), write `success=1`. That's marking "sold!" when someone grabs the item off the
shelf — they might still put it back, or drop it at the till.

```mermaid
flowchart LR
    OLD["📝 old row: 'success!' at hand-off\n→ incident read as 2 wins\n(really: 1 win + 1 bonk 💥)"]
    NEW["📝 new row: written AFTER the receipt\nstatus 1 → ✅ success\nstatus 0 → ❌ 'reverted on-chain'\nno receipt in 3m → ❌ 'no receipt within 3m'"]
```

The new rule: follow the package. The blockchain's delivery note is the **receipt**
(`eth_getTransactionReceipt`); the keeper now waits for it and copies *its* verdict into
the logbook — with the parcel number (tx hash) on every line, even the sad ones.
