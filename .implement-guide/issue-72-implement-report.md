# Issue #72 implement report (STEP 3)

- Workspace: `/home/burt/orca/workspaces/dex-cex-sync/issue-72`, branch `livelybug/issue-72`
- Base commit: `be1f1ce42733b9086d0b0a71c7e5ffbe93706e89` (`origin/main`; `git fetch origin` showed no new commits, branch already at `origin/main`, no merge/rebase needed; untracked `tests/` and `.implement-guide/` preserved)
- Issue #72 title: "Keeper: replace Binance REST price polling with WebSocket Streams (avoid 418 IP ban)"
- Commits:
  - `0f55f36` feat(keeper): read Binance prices from WebSocket miniTicker stream (#72)
  - `555d5b5` refactor(binance): drop impossible nil-map guard in PriceCache.Set (Standards review follow-up)
- Not pushed; no PR created.

## Files changed (`git diff --name-only be1f1ce..HEAD`)

1. `keeper/internal/config/config.go` — added `BinanceWSURL` (`json:"binance_ws_url"`), default `wss://stream.binance.com:443`
2. `keeper/internal/binance/stream.go` (new) — `PriceCache` (`NewPriceCache`, `Set`, `Prices`, `ErrNoFreshPrice`, `maxPriceAge=5s`), `Stream` (`NewStream`, `Start`, `Stop`, `listen`, `connect`, `handleEvent`, `errServerShutdown`), combined URL `/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker`, explicit `SetPingHandler` pong with same payload + read-deadline refresh, backoff 1s→60s, `serverShutdown` immediate reconnect, `*websocket.CloseError` logged
3. `keeper/internal/binance/stream_test.go` (new) — `TestStreamColdOrStaleCache`, `TestStreamCachesDocumentedMiniTicker`, `TestStreamReconnectsAfterConnectionDrop`, `TestStreamPongsServerPing`
4. `keeper/internal/binance/binance.go` — `errNoRetry`; `doFetch` tags 418/429; `FetchPrice` returns immediately on `errNoRetry` (5xx/400 still 3 retries)
5. `keeper/internal/binance/binance_test.go` — `TestFetchPriceNoRetryOn418And429`
6. `keeper/internal/keeper/keeper.go` — `Keeper.binance` replaced by `cache *binance.PriceCache` + `stream *binance.Stream`; `New` wires them; `Run` does `k.stream.Start()` / `defer k.stream.Stop()`; `fetchBinancePrices` reads `k.cache.Prices()`; `processBlock` logs `WARN: binance stream cache cold/stale: ...; skipping tick at block N` and returns nil on `binance.ErrNoFreshPrice`
7. `keeper/internal/keeper/keeper_test.go` — `seededCache(t)`, 8 Keeper literals rewired, quiet-block zero REST hits + log assertions, new `TestProcessBlockSkipsStaleStreamCache`, `TestProcessBlockV2ScanBackfillsSkippedBlocks` zero-hit assertion, `newMiniTickerWSServer`/`miniTickerEvent` + e2e test `cfg.BinanceWSURL` + zero-hit assertion

Untouched per plan: `keeper/go.mod`, `keeper/go.sum`, `main.go`, `monitor/*`, `e2e/*`, `deploy/config.json*`, `.env*`, `render.yaml`, `cloudflare/`, `tests/*`, `docs/*`.
The dev plan `.implement-guide/issue-72.md` had the green `-v` outputs appended under its "Behavior before" section. Untracked `.implement-guide/` and `tests/` remain untracked (not committed).

## Red/green evidence (all commands run from `keeper/` unless noted)

### Red (captured during TDD cycles, 2026-12-28)
- `go test ./internal/binance -run TestStreamColdOrStaleCache -v` → build failed: `undefined: NewPriceCache`, `undefined: ErrNoFreshPrice`, `undefined: streamSymbols`
- `go test ./internal/binance -run TestStreamCachesDocumentedMiniTicker -v` → build failed: `undefined: NewStream`
- `go test ./internal/binance -run TestStreamReconnectsAfterConnectionDrop -v` → `--- FAIL: TestStreamReconnectsAfterConnectionDrop (3.01s)`, `second connection's price never reached the cache: connections=1 ...`
- `go test ./internal/binance -run TestFetchPriceNoRetryOn418And429 -v` → `calls = 3, want 1 (418/429 must not retry)` for status 418 and 429
- `go test ./internal/keeper -run TestProcessBlockSkipsStaleStreamCache -v` → build failed: `unknown field cache in struct literal of type Keeper`
- Plan "Behavior before" already captured the pre-change REST behavior (`binanceHits == 2*3` / `10*3`, `TestFetchPrice/server_error (2.00s)`, `TestFetchPriceRetry calls == 3`).

### Green (final state, commit `555d5b5`)

`go build ./... && go vet ./... && go test ./... -count=1` (exit 0):
```
ok  	dex-cex-sync/keeper/debug/repro-corrections	0.036s
ok  	dex-cex-sync/keeper/e2e	0.030s
ok  	dex-cex-sync/keeper/internal/api	0.121s
ok  	dex-cex-sync/keeper/internal/binance	14.127s
ok  	dex-cex-sync/keeper/internal/chain	0.137s
ok  	dex-cex-sync/keeper/internal/config	0.041s
ok  	dex-cex-sync/keeper/internal/db	0.053s
ok  	dex-cex-sync/keeper/internal/events	0.037s
ok  	dex-cex-sync/keeper/internal/executor	0.203s
ok  	dex-cex-sync/keeper/internal/keeper	0.770s
ok  	dex-cex-sync/keeper/internal/monitor	1.200s
```
(`go build` and `go vet` produced no output.)

`go test ./internal/binance -run 'TestStream|TestFetchPriceNoRetry|TestFetchPriceRetry' -v -count=1` (exit 0):
```
--- PASS: TestFetchPriceRetry (0.02s)
--- PASS: TestFetchPriceNoRetryOn418And429 (0.00s)
    --- PASS: TestFetchPriceNoRetryOn418And429/status_418 (0.00s)
    --- PASS: TestFetchPriceNoRetryOn418And429/status_429 (0.00s)
--- PASS: TestStreamColdOrStaleCache (0.02s)
--- PASS: TestStreamCachesDocumentedMiniTicker (0.01s)
--- PASS: TestStreamReconnectsAfterConnectionDrop (0.03s)
--- PASS: TestStreamPongsServerPing (0.00s)
ok  	dex-cex-sync/keeper/internal/binance	0.095s
```
Sample log lines: `binance stream connected: ws://127.0.0.1:.../stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker`, `binance stream closed: code=1000 text="drop"`, `binance stream connection ended: read message: websocket: close 1000 (normal): drop; reconnecting in 20ms`.

`go test ./internal/keeper -run 'TestProcessBlock|TestRunV2ScanBackfillEndToEnd|TestRunReturnsSubmitLoopAsyncError' -v -count=1` (exit 0):
```
--- PASS: TestRunReturnsSubmitLoopAsyncError (0.01s)
--- PASS: TestProcessBlockRechecksV4LiquidityAfterQuoteFailures (0.00s)
--- PASS: TestProcessBlockDepthCapBlocksUnreachableCorrection (0.00s)
--- PASS: TestProcessBlockSkipsCorrectionWhileInFlight (0.00s)
--- PASS: TestProcessBlockQuietBlockSkipsAllWork (0.00s)
--- PASS: TestProcessBlockSkipsStaleStreamCache (0.00s)
--- PASS: TestProcessBlockPerPoolIntervalOverride (0.00s)
--- PASS: TestProcessBlockV2ScanBackfillsSkippedBlocks (0.01s)
--- PASS: TestRunV2ScanBackfillEndToEnd (0.69s)
ok  	dex-cex-sync/keeper/internal/keeper	0.741s
```
Key lines: `WARN: binance stream cache cold/stale: no fresh binance stream price: BTCUSDT age=missing (max 5s); skipping tick at block 1`; `binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=4.904µs`; `binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]`; zero occurrences of old `binance price: BTCUSDT=` lines; `binanceHits == 0` assertions pass.

`cd tests && go test -v -count=1 -timeout 30s ./...` (exit 0):
```
--- PASS: TestParseMiniTickerPayload (0.00s)
    ws_price_test.go:64: payload example parsed: stream=bnbusdt@miniTicker symbol=BNBBTC price=0.0025
--- PASS: TestBadStreamSurfacesError (6.59s)
--- PASS: TestBinanceWebSocketLive (0.59s)
    ws_price_test.go:121: live BTCUSDT price=48428.80000000 (48428.8) stream=btcusdt@miniTicker
    ws_price_test.go:121: live ETHUSDT price=1536.55000000 (1536.55) stream=ethusdt@miniTicker
ok  	dex-cex-sync/tests	7.185s
```
Extra sanity: `go test -race` on both changed packages passed (`internal/binance 1.121s`, `internal/keeper 2.339s`).

## /implement code-review verdict (skill from `.agents/skills/code-review/SKILL.md`, two parallel sub-agents, fixed point `be1f1ce`)

### Standards axis
5 documented-standard points + 5 baseline smells.
- Hard-ish: `/home/burt/.claude/CLAUDE.md` §4.1 says timeout retries are configurable; stream backoff/read timeouts are package consts and only `BinanceWSURL` was added to config. Disposition: the dev plan explicitly specifies these consts and the single config field ("add `BinanceWSURL` ... No `validate()` change"), so kept per "implement strictly the plan".
- Judgement: `cfg.BinanceAPIURL = binanceSrv.URL` kept in tests as zero-call REST guard (plan explicitly asks for that guard in the e2e test; extended to quiet-block/stale/v2-backfill). Kept.
- Judgement actionable: `PriceCache.Set` nil-map guard for an impossible state (CLAUDE.md §1) → removed in `555d5b5`.
- Smells noted: `miniTickerEvent`/`miniTickerPayload` duplicated across two packages' tests (can't share unexported test helpers across packages), `fetchBinancePrices` now a thin wrapper (plan says keep signature), string pair-key derivation and `BTCUSDT/ETHUSDT` branch (plan says keep existing derivation/keys), `ErrNoFreshPrice` policy in `processBlock` (plan-specified). None changed.

### Spec axis
3 findings, none requiring code change:
1. Partial: issue's cold-start design choice says "wait briefly for the first miniTicker snapshot, or fall back to one REST call"; implementation skips the tick immediately on `ErrNoFreshPrice` with no wait/fallback. Disposition: the plan's explicit design choice is "cold start = wait for the first miniTicker snapshots, no REST call" and its Implementation Steps prescribe `processBlock` skip-tick with `return nil`; the checkbox says "skip tick or single REST fallback". Kept as plan-specified.
2. Verification gap: manual live-keeper log watch not run (see below).
3. Minor: one missing/stale symbol (e.g. ETHBTC) skips all ticks including direct pairs, whereas old code logged WARN and continued. This matches the plan's "require all three streamSymbols present and fresh".
- Scope creep: none; `Files deliberately NOT touched` list respected.

## Acceptance checkboxes (all 7 checked on GitHub issue #72, one edit per criterion)
1. One WebSocket connection subscribes to the three miniTicker streams and caches each symbol's latest last price — checked after `TestStreamCachesDocumentedMiniTicker` green
2. The keeper reads prices from the cache; steady-state price REST calls are zero — checked after keeper tests green (`binanceHits == 0`)
3. Server ping frames get a pong with the same payload — checked after `TestStreamPongsServerPing` green
4. Connection reconnects after error, `serverShutdown`, or 24 h close, with backoff, no crash and no duplicate concurrent connections — checked after reconnect test green + code inspection
5. Cold start and stale cache handled explicitly; fallback REST calls do not retry 418/429, only transient errors — checked after stale-cache + 418/429 tests green
6. Tests: success case (documented payload -> cached price) and failure case (drop -> reconnect) — checked after both stream tests green
7. Logs show prices come from the stream — checked after quiet-block log assertion green

## Blockers / remaining
- No blockers; all GitHub edits succeeded.
- Not done: the plan's manual live-keeper log watch (`scripts/start-local.sh`, DEPLOYMENT.md §10). It needs the deploy env/keys (not present in this worktree) and a live keeper can submit on-chain corrections, so it was left for a human/maintainer. Hermetic e2e output covers the expected `binance stream connected` / `binance stream price ... source=miniTicker` / cold-stale skip log lines.
- Not pushed, no PR created (later step).
