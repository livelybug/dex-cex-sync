# Bug: Keeper corrections not firing despite deviations exceeding ±1% threshold

- **Date observed**: 2026-10-13
- **Status**: Undiagnosed (found while fixing the V2 chart price line bug, branch `livelybug/fix-chart-price-lines`)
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

## Related

- [v2-pool-price-out-of-sync.md](v2-pool-price-out-of-sync.md) — the V2 pool's -90%
  deviation is by design (not corrected), documented separately with remediation options.
