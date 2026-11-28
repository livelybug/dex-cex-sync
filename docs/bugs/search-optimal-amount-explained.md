# Explainer: how `SearchOptimalAmount` sizes a correction swap

- **Date**: 2026-10-28
- **Scope**: `keeper/internal/executor/search.go` — as reshaped by issues **#34** (bracket
  from 1e12 wei + binary refinement) and **#37** (judge candidates by the post-swap
  marginal price; never accept an unverified landing). Line references are as of commit
  `1e5e07b`.
- **Related**: `keeper-corrections-not-firing.md` (#34's WARN symptom and diagnosis),
  issue #37's oscillation incident, `v4-quote-reverts-and-shutdown-noise.md`, and
  `sqrt-price-limit-fn-never-wired.md` (the execution-side guardrail this search
  complements).
- **This is an explainer, not a bug report** — the bugs are closed; this document is the
  guided tour of the fix for readers new to the search.

## The job in one sentence

When a pool drifts more than ±1% from the Binance price, the keeper must answer:
**"how big a swap brings the pool back?"** The pool is a black box — you can't solve it
with a formula, but you *can* ask it "if I swapped X, what would happen?" for free
(read-only `eth_call`, nothing is signed). So the function searches.

```text
keeper block loop (keeper/internal/keeper/keeper.go:370)
  └─ deviation > ±1%? ──> SearchOptimalAmount   "how big should the correcting swap be?"
        probe ──eth_call──> QuoteSwap (free simulation, nothing signed)
      best candidate ──> executor submits the real swap
```

Inputs: the quoter, pool address, which token goes in, direction (sell/buy base), the
Binance-derived `targetPrice`, and a `reserveLimit` (a fraction of pool reserves — the
max we're willing to trade in one correction). Output: the best in-window
`(AmountIn, Quote)` pair, or one of three honest errors.

## The core idea (#34): the deviation curve is monotone — bracket, then bisect

As the swap grows, the post-swap deviation moves in one direction: selling base pushes
an overpriced pool down through the target; buying base pushes an underpriced pool up.
Exactly one zero-crossing ⇒ binary search is valid.

```text
 deviation
 (where pool LANDS)
    +│ ● un-swapped pool — virtual bracket, costs 0 eth_calls
     │
    0┤━━━━━━━━━━━━━━ target ━━━━━━━━━━━━━━
     │        └─❰ ±1% acceptance window ❱┘
    −│                          ●
     └───┬──────┬──────┬──────┬──────▶ amountIn (wei)
       1e12    ×2     ×4     ×8 … ≤ reserveLimit
         │______│
           sign flipped between two rungs → bisect between
           just those two rungs down to ~0.05% of target
```

Why #34 was needed: the old ladder started at 1e18 = **one whole token** — but the toy
V4 pools hold ~0.01 BTC of depth, and their entire ±1% window lives at 1e13–1e17 wei,
*below the first rung*. Every candidate drained the pool instantly, so the search WARNed
"no swap amount found" every block. The fix dropped the floor to
`searchFloorWei = 1e12` and added the sign-crossing refinement.

## The algorithm, whole

```text
SearchOptimalAmount(quoter, pool, tokenIn, isSellBase, target, reserveLimit):
  best ← none; bestDev ← ∞

  probe(amount):                                  # the only place quotes happen
    quote ← QuoteSwap(amount)                     # on error: count it, return
    dev ← (marginalPriceAfterSwap − target)/target   # where the pool LANDS (#37)
    if |dev| ≤ 1% AND quote verified the landing:
        keep it as best (closest one wins)
    return dev

  prev ← (amount=1, dev = +1 if sell else −1)     # virtual bracket: the pool
                                                  # itself, before any swap
  rungs ← 1e12 doubling while ≤ reserveLimit,     # powers of two…
          then reserveLimit itself                # …plus the cap as the final
                                                  # rung, even below the 1e12
                                                  # floor (#64: a sub-floor cap
                                                  # used to mean zero probes)
  for amount in rungs:
      dev ← probe(amount)
      if prev.dev and dev straddle zero:          # crossed the target
          bisect(prev.amount, amount):            # refineBetween — up to 48
              mid; dev ← probe(mid)               # halvings, stop at 0.05%
              keep the half that still straddles
      if best is within 0.05% of target:          # can't do better; bigger
          return best                             # rungs only overshoot
      prev ← (amount, dev)

  return best, or an honest error (see below)
```

Details worth knowing:

- **The virtual lower bracket** (`prevAmount = 1`, `prevDev = ±1`) stands in for the
  un-swapped pool, whose deviation is on the correction side of zero by construction.
  It bounds the first interval without spending an `eth_call`.
- **The early exit** `bestDev <= refineTolerance` (0.05%) returns as soon as a candidate
  is essentially at the target — larger rungs can only overshoot.
- **Degenerate quotes** (nil/zero amounts, unusable prices) return the
  `degenerateDeviation = 1e18` sentinel: they never trigger the sign-crossing branch,
  so they can't fool the bracket.

## What #37 fixed: grade by the landing, not the average

The subtle bug. A swap's `out/in` is its **average** price; on a constant-product curve
that average is exactly √(p·p′) — the geometric mean of the start and landing prices.
Match the *average* to the target and the pool lands at **target²/p** — the mirror
image of the error:

```text
BEFORE #37 (judged by average out/in):
  pool +111,856% ─sell→ avg ≈ target ✓ fires ─→ lands at −99.91%
  pool  −99.91%  ─buy → avg ≈ target ✓ fires ─→ lands at +111,856%
        ╰────────────────── ping-pong forever, paying fees each hop ──────╯

AFTER #37 (judged by post-swap marginal price):
  pool +111,856% ─probe→ landing price checked ─→ in ±1%? fire : "no candidate"
```

The bias equals the pre-swap deviation (post deviation = target/p − 1), so it was
invisible in the normal ±1–3% drift regime — and catastrophic exactly on the deeply
price-inverted eth_btc pool, which oscillated for hours (see #37's `correction_logs`
table: 9 swaps alternating sell/buy).

Where the marginal price comes from, per version: v3 decodes `sqrtPriceX96After` from
`QuoterV2.quoteExactInputSingle`; v4 probes it with a second ε-larger quote
(`out(X+ε) − out(X)`, `keeper/internal/chain/v4.go:290`).

One safety rule rides along: a quote whose `MarginalPriceOutPerIn` is **nil** (V4's
ε-probe failed, or the draft quoter's output pinned at the pool's balance) may
**steer** the bracketing, but is **never accepted**. The search reports "no candidate"
rather than execute a swap whose landing price is unverified.

## The two issues as one diff

```diff
 SearchOptimalAmount
-  ladder starts at 1e18 (1 whole token)            # #34: toy pools' windows sit
+  ladder starts at 1e12, rungs ×2                  #   at 1e13–1e17 wei — below it
-  step by whole tokens, no refinement
+  on sign crossing between rungs → binary refine to 0.05%
-  judge candidate by average price out/in          # #37: that's √(p·p′); matching
+  judge candidate by post-swap marginal price      #   it lands pool at target²/p
+  never accept a nil-marginal (unverified) quote
-  one vague "no swap amount found" error
+  three honest errors: all quotes reverted / landed outside window / floor > limit
```

## Supporting cast

- **`estimateDeviationAfterSwap`** (`search.go:192`) — quote → deviation number. Uses
  the marginal price when present (inverted when buying base, since the pool reports
  tokenOut-per-tokenIn), falls back to `out/in` only for V2/legacy quoter mocks (a good
  approximation for small deviations only); returns `degenerateDeviation` for
  unpriceable quotes.
- **`refineBetween`** (`search.go:158`) — the bisection loop: halve, probe, keep the
  straddling half; bail if the bracket collapses to adjacent wei or a quote errors
  mid-refine (keeping whatever the ladder already found).
- **The error taxonomy** exists because the draft-era V4 quoter doesn't revert on
  over-sized swaps — it silently returns roughly the pool's entire balance. So
  "0 of N quotes failed" used to be technically true and completely useless; now the
  message distinguishes:
  1. `all N candidate quotes failed` — every `eth_call` errored (quoter/address issue);
  2. `N of M quotes landed outside the window (closest deviation …)` — quotes worked,
     nothing landed in ±1%.
  (A third class — `reserve limit … below the search floor …; no candidates probed` —
  existed until issue #64: a cap below the 1e12 floor left the ladder empty. The cap
  is now always the final rung, so at least one candidate is always probed and a
  sub-floor cap reports the honest "landed outside the window" error instead.)

## Explain like I'm five

Imagine a see-saw that's stuck tilted (the pool price is off). You have a bag of
sand (tokens) and you want to pour **exactly the right amount** on one end so the
see-saw levels out within a hair of perfect.

You can't calculate it — the see-saw is a weird shape. But you have a magic mirror
that shows, for any bucket of sand, where the see-saw *would* end up — without actually
pouring anything (the free `eth_call` quote).

- **#34**: you used to start by pouring a whole truckload, which just slammed the
  see-saw to the other extreme. Now you start with a thimble and keep doubling until
  the mirror says "too much" for the first time — the answer is somewhere between the
  last two buckets, so you split that gap in half, and half again, until you're a
  hair's breadth from level.
- **#37**: the old mirror graded you by the *average tilt during the pour* — pouring
  gently through level looks "level on average" even if you end up slammed to the
  opposite extreme. So the keeper fixed the see-saw perfectly-on-average, then the
  next block fixed it back, forever — a see-saw ping-pong paying fees each hop. The
  new mirror grades only **where you finally land**. And if the mirror can't say where
  you'd land, it refuses to grade at all — no guess-swaps.

## TL;DR

Double from a tiny floor until the deviation flips sign, bisect the crossing to a
hair, and only trust candidates whose *landing price* the quoter actually verified —
cheap simulations in, one honest answer out.
