# Bug: V4 pools far above Binance — sub-floor cap never probes; runaway traced to EOA-signed Universal Router buys

- **Date observed**: 2026-11-28 (issue #64, from the #63 verification keeper run)
- **Status**: Keeper fixed + both pools rescued as far as physically possible
  (2026-11-28) — `SearchOptimalAmount` now always probes the cap rung, even
  below the 1e12 search floor (red→green
  `TestSearchOptimalAmountProbesSubFloorCap`); `eth_usdt` landed +0.30% via the
  new `contracts/scripts/rescue-v4-pools.ts` and a live keeper run then fired a
  real correction that landed within ±1% (evidence below). `btc_usdt` was
  landed from 6.87e14 to 199,462 (+233%) and then blocked by the keeper EOA's
  own 149.58M-USDT concentrated band — resolved later the same day when the
  key holder burned the band and the pool was migrated to a fresh spacing-10
  key seeded at Binance (verified −0.04%, see "What is left open"). Issue
  [#64](https://github.com/livelybug/dex-cex-sync/issues/64).
- **Environment**: Sepolia; shared draft-era PoolManager
  `0xE03A1074c86CFeDd5C142C4F04F1a1536e203543`; v4 btc_usdt poolId
  `0xee5774ed937a22a336ba15ba064a69bdc3952dcdc6def23de150fd8b0be6995d`
  (displayed as address `0x064A69bDC3952DcDc6deF23DE150FD8B0BE6995D` — the
  last 20 bytes of the id), v4 eth_usdt poolId `0xd13ec0a9…6ef2a0`.
- **Related**: `docs/bugs/v3-out-of-range-uncorrectable.md` (#63 — the same
  day's V3 incident; this pool was found during its verification),
  `docs/bugs/search-optimal-amount-explained.md` (the sizing search's
  explainer, updated by this fix).

## Symptom

v4 btc_usdt deviation pinned at +1.1e12%; every cycle the keeper logs the
deviation, computes the cap, and aborts before probing a single quote:

```text
deviation debug: pair=btc_usdt version=v4 binancePrice=59958.05 chainPrice=687482929158671.0000000000 deviation=1146606550911.367188%
reserve limit: pair=btc_usdt tokenIn side reserve=108610472434 wei fraction=0.1 cap=10861047243 wei
WARN: search optimal amount for btc_usdt: reserve limit 10861047243 wei is below the search floor 1000000000000 wei; no candidates probed
```

v4 eth_usdt meanwhile sat at +36% with corrections that never landed.

## Root cause

**How the pools got there** (Swap-event scan over the PoolManager,
2026-11-28): not the stale deployed keeper, as #64 guessed — the runaway was
signed by the keeper EOA (`0x338c…51d3`) through **Universal Router**
deployments (`execute(bytes32,bytes[])`, selector `0x3593564c`), not through
the repo's `V4SwapRouter` the keeper uses. Escalating same-day buys walked
btc_usdt tick 86263 → 133060 → 209321 → 341657:

| block | tx | flow |
|---|---|---|
| 12226897 | … | buy with 2,000 USDT |
| 12226936 | `0xfea5c65e…` | sell back (tick 86563) |
| 12227037 | … | buy with 100,000 USDT |
| 12227147 | `0x4ba8b570…` | **mint** concentrated band ticks [99060, 122040] (prices ≈ [20k, 200k]), L = 4.9036e23, funded by a real **149.58M USDTB** transfer into the vault — tx `from = to =` the EOA (EIP-7702 delegation, delegate `0x633c…ae32b`) |
| 12227160 | `0x36632dd8…` | **killer**: 74,792,306 USDTB in → 81,057 wei-ish BTCB dust out; tick → 341657 |

eth_usdt simply drifted (no band, L untouched).

**Why the keeper could not respond** (the actual code defect):

1. At a runaway price the liquidity-derived input-side reserve is dust
   (108,610,472,434 wei = 1.09e-7 BTC), so the #47 cap (10% of depth) fell
   below `searchFloorWei` (1e12). The ladder in `SearchOptimalAmount` builds
   rungs from the floor upward and only appended the cap when the last rung
   differed — with the cap below the floor the ladder was empty, `attempts`
   stayed 0, and the search errored out without a single `eth_call`.
2. Separately, for deviations > ~21% no 10%-of-depth swap can land ±1% in one
   go (moving a constant-product price by >21% needs >10% of the input-side
   reserve) — that is why eth_usdt's +36% "corrections don't land" class is
   geometrically impossible under the cap, not a search bug. The cap is a
   deliberate guardrail (#47); deep deviations are a rescue-script concern,
   the same policy #63 settled for V3.

## Fix and live verification (2026-11-28)

1. **Unit (red→green)**: `TestSearchOptimalAmountProbesSubFloorCap`
   (`keeper/internal/executor/search_subfloor_test.go`) — a tiny pool 21% over
   target whose 9e11-wei cap sits below the 1e12 floor; failed pre-fix with
   the exact WARN error, passes post-fix. The change is one condition in
   `search.go`: the cap is now always the final rung (extending the #59 rule
   to sub-floor caps), and the now-unreachable `attempts == 0` error branch is
   gone. A sub-floor cap that lands in-window now fires a correction; one
   that cannot reports the honest "N of N quotes landed outside the window"
   error instead of "no candidates probed".
2. **Rescue** (`contracts/scripts/rescue-v4-liquidity` sibling:
   `npm run rescue-v4-pools`, per-pool, idempotent, owner-checked):
   - eth_usdt: quoter-bisection sell of 0.016712 ETHB → 32.43 USDTB out,
     tx `0x128a0915fa01d2799a0a566e8c78fe32930ab149a8cc614f9a9f9aa9ec67f435`,
     landed +0.304%, full-range L untouched.
   - btc_usdt: the draft quoter's outputs **saturate at the pool's currency1
     claim** once the input dwarfs the dust-side reserve (measured: every size
     ≥ ~1e14 returns ≈74.67M USDTB), so the ε-probe marginal is noise and the
     script's bracket guard refused. Closed-form fallback sized the swap from
     on-chain `L` and `sqrtPriceX96` (fee-adjusted ×1/0.997): sold
     0.011660785 BTCB → 74,667,621 USDTB out, tx
     `0x6296ec90717793916d8d4e852ab062955e8bfd9b44d8145384f18d8caafce245`,
     landing 6.87e14 → 199,462 — into the top edge of the EOA's own band.
  (Issue
  [#66](https://github.com/livelybug/dex-cex-sync/issues/66) tracks the band.)
3. **Live keeper verification** (local run of the fixed build, fresh SQLite):
   pushed eth_usdt to −3.21% (0.002 ETHB sell), keeper fired `buy_base`
   2.883584 USDTB → 0.001764 ETHB, tx
   `0xef5a881f91c8a6b30781f01ec3a79a5ea893cc675daea45f9c8901edbb5099ff`
   (correction_logs status 1); next cycle read −0.304% → "within threshold".
   btc_usdt now logs `28 of 28 quotes landed outside the window (closest
   deviation +174.48%), 0 quotes failed` every cycle — probed, honest, and
   correctly refusing to fire.

### Operator error during verification (for the record)

The −3% push was first typed as 2e18 instead of 2e15 wei: 2 ETHB sold into
the 0.117-ETH-deep pool crashed eth_usdt to 5.15 (−99.7%), paying out 185
USDTB. Repaired by a closed-form 185.033-USDTB buy (tx
`0x6ba4d2db700e14089029562ec072fbf59cc134ec3c65f412a571f65250f09c7a`)
landing −0.000% against the live Binance price; the vault held the mistyped
2 ETH so the correction was self-funding. Lesson: size every manual swap from
computed integers, never hand-typed zero-runs.

## What is left open

- ~~btc_usdt stays +233%…~~ **Resolved 2026-11-28, later the same day** (issue
  [#66](https://github.com/livelybug/dex-cex-sync/issues/66)): the key holder
  burned the band (tx `0xf49bd4f0…`, block 12230119, −4.9036e23 over ticks
  [99060, 122040]) and btc_usdt was migrated to a **fresh pool key — fee
  3000, tickSpacing 10** — on the same PoolManager, initialized at the Binance
  price (tx `0xa90d906d…`) and seeded full range ±887220 with
  L = 2,433,483,100,413,890,302 (tx `0x3d459d3a…`). Both configs
  (`deploy/contracts.json`, `contracts/pools.json`) point at it; verified
  59,218.40 vs Binance 59,244.44 = −0.04% with the keeper tracking. The old
  spacing-60 pool (`0xee5774ed…0be6995d`, price 199,462) is abandoned and
  unmonitored. The UI needed no change — it addresses V4 pools through the
  PoolManager and the keeper API, never the pool key.
- The >21%-per-swap cap limitation stands by design; deep deviations go
  through `rescue-v4-pools.ts`.
