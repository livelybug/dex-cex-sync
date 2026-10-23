# Bug: Keeper corrections not firing despite deviations exceeding ±1% threshold

- **Date observed**: 2026-10-13
- **Status**: Fixed (2026-10-21, #34) — re-opened earlier that day with two new root causes (below);
  fixed by the 1e12-wei bracket+bisect search and by dropping the inverted-pool flip.
  Verified live: repro harness prints VERDICT: GREEN, a keeper run submits corrections for all
  four v3/v4 pools (eth_btc sell-side) with zero `search optimal amount` WARNs. After that
  sell drains the tiny eth_btc pool it swings to the opposite extreme (−99.9%) — and, far
  from parking there, the buy side "lands" under the wrong average-price criterion and
  swaps back, ping-ponging forever; that oscillation (not a dead end) is issue #37, whose
  fix sizes swaps by the post-swap marginal pool price. The deploy-side re-seed is #35.
- **Environment**: Local keeper (Sepolia), started via `scripts/start-local.sh`, API on `:8080`

## Symptom

All monitored pools deviate more than the PRD's ±1% auto-correction threshold, and have
been stable at those deviations for hours, but `/api/transactions` returns **zero
correction swaps in the last 24h**:

| Pool | Chain price | Binance price | Deviation |
|------|------------|---------------|-----------|
| v2 btc_usdt | 8031.41 | ~82774 | **-90.3%** |
| v3 btc_usdt | 81016.67 | ~82774 | -2.1% |
| v4 btc_usdt | 81097.10 | ~82976 | -2.3% |
| v4 eth_btc | 0.02833 | 0.02997 | -5.5% |

## What is already ruled out

- **V2 is not supposed to be corrected.** `keeper/internal/keeper/keeper.go:108` and
  `:276` — "V2 pools are not corrected, only snapshot their prices". The -90% deviation
  on v2 is by design (for testing), not a bug.
- **The recorded v2 chain price is accurate.** On-chain reserves of pool
  `0xF12Ff16672469b6F8bc8EAF6179f231B752eCAd4` (5220.414410952 USDT-β / 0.65 BTC-β)
  give exactly the recorded 8031.40678608. Verify again with
  `node ui/debug/check-v2-onchain.mjs`.
- **Not a display issue.** The DB rows and `/api/keeper-status` both carry the
  deviations above.

So the actual open question is only about the **v3/v4 pools**: -2%…-5.5% sustained
deviations with no corrections recorded.

## Where to look next

Correction decision path (`keeper/internal/keeper/keeper.go`):

1. `:348` — `monitor.IsOverThreshold(deviation)` gate. Threshold logic:
   `keeper/internal/monitor/deviation.go:15` (±1% with 0.01% tolerance, unit tests in
   `deviation_test.go` pass per repo history).
2. `:379` — `executor.SearchOptimalAmount(...)`: a failure only logs
   `WARN: search optimal amount for %s: %v` and `continue`s — it can fail **every
   block without any other trace**. Check the keeper stdout (the terminal running
   `scripts/start-local.sh`) for this WARN.
3. `:406` — `k.submitLoop.Submit(task)`: same pattern, `WARN: submit correction ...`.
4. Corrections may be firing but not surfacing: `/api/transactions`
   (`keeper/internal/api/api.go:65`) may query a different store/table than the one the
   executor writes (`a.store.GetLatestCorrections` at `api.go:223` exists but is used
   by a different handler). Inspect the SQLite DB directly (`keeper/data/*.db`).

## Repro / evidence commands

```bash
curl -s http://localhost:8080/api/keeper-status | python3 -m json.tool | head -40
curl -s "http://localhost:8080/api/transactions?hours=24"        # -> []
curl -s "http://localhost:8080/api/price-history?pair=BTC-USDT&pool=v3&hours=1" | head -c 500
```

Keeper stdout should contain per-block lines like
`deviation -2.1234% for btc_usdt exceeds threshold, will correct` — if those appear but
no transactions follow, the failure is in steps 2–3 above.

## Diagnosis (2026-10-14) — issue #15

Root cause: the quoter addresses in `deploy/contracts.json` (from the hardcoded
`UNISWAP_SEPOLIA` table in `contracts/scripts/export-config.ts`) point to
addresses with **no contract code** (`eth_getCode` = 0, nonce 0, balance 0).
Every `QuoteSwap` eth_call returns empty data → ABI unpack error → swallowed by
`SearchOptimalAmount` (`executor/search.go:62` `continue`) → "no swap amount
found" → keeper WARNs and skips every block. `correction_logs` has 0 rows
because `InsertCorrectionLog` only runs on submit attempts. The WARNs predicted
above are in the keeper stdout.

Two further defects block corrections even after fixing the addresses:

1. **V4 ABI mismatch** — the deployed Sepolia Quoter
   (`0x61b3f2011a92d183c7dbadbda940a7555ccf9227`) implements the newer
   struct-param `quoteExactInputSingle` (selector `0xaa9d21cb`, verified in
   runtime bytecode); the keeper's ABI packs flat params (`0x6501a3ce`) →
   `execution reverted`.
2. **Buy-direction inversion** — `estimateDeviationAfterSwap`
   (`executor/search.go:130`) compares `AmountOut/AmountIn` (base-per-quote
   when buying base) against the quote-per-base target price, so buy-side
   corrections can never find a candidate. All monitored pools currently
   deviate negative (buy side).

Correct addresses (verified on-chain, sourced from Uniswap docs):

- v3 QuoterV2: `0xEd1f6473345F45b75F8179591dd5bA1888cf2FB3`
- v4 Quoter:   `0x61b3f2011a92d183c7dbadbda940a7555ccf9227`

Repro harness: `keeper/debug/repro-corrections/` — `go run ./debug/repro-corrections`
from `keeper/` with `../deploy/.env` sourced; quoter overrides via
`REPRO_V3_QUOTER` / `REPRO_V4_QUOTER`; deterministic buy/sell proof via
`go test ./debug/repro-corrections -run 'TestRepro_Buy|TestControl' -v`.

## Re-opening (2026-10-21) — same WARN, new root causes

After the #15 fixes and the issue #16 seeding, the keeper WARNs again, now with a
telltale difference: **quotes succeed** (`0 of 20 quotes failed`, not all failing):

```
WARN: search optimal amount for eth_btc: no swap amount found that brings price within ±1% of target 0.029256 (0 of 20 quotes failed)
WARN: search optimal amount for eth_usdt: no swap amount found that brings price within ±1% of target 2385.620000 (0 of 9 quotes failed)
```

Reproduced RED with the same harness (which prints a quote curve for both
directions; at diagnosis time it mirrored the keeper's flip — the fix below
removes the flip from both the keeper and the harness):

```bash
cd keeper && set -a && source ../deploy/.env && set +a && go run ./debug/repro-corrections
# → v4 eth_btc: SearchOptimalAmount FAILED: … (0 of 20 quotes failed) → VERDICT: RED
```

Two stacked root causes, both confirmed against live pool state:

1. **Search ladder floor = 1 whole token** (`executor/search.go`, `unit := big.NewInt(1e18)`,
   doubling ladder). The V4 pools are toy-sized — seeded with 0.01 BTC / 0.1 ETH /
   2000 USDT (`contracts/scripts/seed-v4-liquidity.ts`), i.e. ~0.01 BTC, ~236 USDT
   and ~811 USDT of actual depth at pool prices. The measured ±1% windows sit at
   1e13–1e17 wei (e.g. eth_usdt sell side: ~1.2e14–1.8e15; eth_btc sell side:
   ~1.6e17–6.6e17) — **below the first rung**. The first candidate (1e18 = 1 whole
   token) already exceeds the pool several times over, drains it, and every larger
   rung is worse. Explains the eth_usdt WARN (its 9 rungs = 1e18…2.56e20).
   Fix direction: start the ladder far below (bracket from ~1e12 or
   `reserveLimit >> k`), then binary-refine between the rungs that bracket the
   window instead of stepping by 1e18.

2. **The inverted-pool flip picks the wrong direction for v4 eth_btc**
   (`keeper/internal/keeper/keeper.go`, ratio > 10 heuristic). The eth_btc pool was
   initialized with the price inverted (in-pool 1 ETH = 35.3 BTC vs market 0.0295).
   `poolPriceToFloat` already returns the unit-correct quote-per-base (35.3 BTC/ETH)
   for comparison against the derived target (0.0295 BTC/ETH) — a valid, just huge,
   deviation whose sign correctly says "sell ETH". The flip replaces chainPrice with
   `price0Per1` (**ETH-per-BTC**, 0.0283) and compares it against the derived target
   (**BTC-per-ETH**, 0.0295) — mismatched units that only look close by coincidence —
   yielding −3.9% → *buy* ETH. The measured buy curve runs monotonically AWAY from the
   target (+120000% and worse), so no amount can ever land: eth_btc warns every block
   (its 20 rungs = 1e18…5.24e20).
   Fix direction: drop the flip and let the raw quote-per-base deviation drive
   `DetermineDirection` (sell base when the pool overprices base); optionally warn
   once that the pool itself is price-inverted — it cannot be fully corrected by
   keeper swaps and deserves a deploy-side repair (re-seed or rebalancing swap).

Side finding: the draft-era V4 quoter does **not revert** when a swap exceeds the
pool's liquidity — it returns roughly the pool's entire contents (sell curve output
pins at 0.00999 BTC = the whole BTC side). That is why the error says `0 of N quotes
failed` while every quote is useless, and why the `failures` counter in
`SearchOptimalAmount`'s error message is misleading here.


---

Explain for 5 year old

Four little stories. Each one is a reason the keeper's "should I make a correction trade?" question fails silently.

## 1. The typo'd mailing address

A blockchain address is a mailing address. The keeper mails "please quote this swap" letters to an address where **no building exists** — someone fat-fingered the address when typing it into the config.

```mermaid
flowchart LR
    K[📮 Keeper] -->|"quote this swap?"| A["config says 0x…3b86\n🏠 empty lot"]
    A -->|"returns an empty envelope\n(no error message!) ⚠️"| K
    K -.->|"should have mailed to"| B["real Quoter 0x…2FB3\n🏢 has the answer"]
```

The nasty part: Ethereum's post office **doesn't return-to-sender**. Mailing to an empty lot returns an empty envelope (`0x`), not an error. So the keeper thinks "no useful answer" instead of "wrong address" — and blames the wrong thing.

Both typos are *corrupted copies of real addresses*: the v3 one shares its first half with the real Sepolia QuoterV2; the v4 one shares its first half with the **mainnet** Quoter — a copy-paste from the wrong page.

## 2 & 3. The doorbell code (selector) and the boxed arguments

You can't call a contract function by name — you call it by a **4-digit doorbell code**: the first 4 bytes of a hash of the function *signature*. Change the signature even slightly → different code → nobody answers.

The new Quoter changed how `quoteExactInputSingle` takes its arguments:

```mermaid
flowchart TD
    subgraph OLD ["OLD signature the keeper presses"]
        direction LR
        A1[PoolKey] & A2[bool] & A3[amount] & A4[bytes] -->|"passed one-by-one"| B1[🔔 0x6501a3ce]
    end
    subgraph NEW ["NEW signature the contract has"]
        direction LR
        C1[PoolKey] & C2[bool] & C3[amount] & C4[bytes] --> P["📦 QuoteExactSingleParams\n(one box = a struct)"] --> B2[🔔 0xaa9d21cb]
    end
    B1 -->|"❌ no such doorbell → execution reverted"| X[🚪]
    B2 -->|"✅ answered"| Y[💬 quote]
```

Same 4 pieces of info — old way you hand them over **loose**, new way you **pack them in a box** (that's what a *struct* is). The wrapping changes the signature, the signature changes the hash, the hash changes the doorbell code.

So "re-wrap params as `QuoteExactSingleParams`" simply means: **put the keeper's arguments in the box** so it presses the doorbell the new contract actually has.

## 4. The upside-down price

A price is always "how much of A per 1 of B" — and every price has a flipped twin:

```text
1 BTC = 81,261 USDT     ←→      1 USDT = 0.0000123 BTC
```

The keeper wants a price in **USDT-per-BTC** (81,261). But when *buying* BTC, you feed USDT in and get BTC out, so out÷in gives the **BTC-per-USDT** twin (0.0000123). Comparing them:

```mermaid
flowchart LR
    Q["estimated price\n0.0000123\n(BTC per USDT 🙃)"] <-->|"vs"| T["target price\n81,261\n(USDT per BTC ✅)"]
    Q & T --> C{{"looks like −100% off\n→ 'this swap can't fix anything'\n→ reject every candidate"}}
```

It's like checking a receipt in **dollars-per-yen** against a price tag in **yen-per-dollars** — even a perfectly-priced trade looks catastrophically wrong, so nothing is ever good enough, and no correction ever fires. The fix is one `if`: divide in the **other direction** when buying (use in÷out), so both sides of the market speak the same price units.