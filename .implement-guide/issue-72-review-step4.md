# STEP 4 — Independent code review, issue #72

- Fixed point: `be1f1ce42733b9086d0b0a71c7e5ffbe93706e89` (`origin/main`); commits `0f55f36`, `555d5b5`.
- Diff: `git diff --merge-base be1f1ce` (7 files, 759 insertions / 75 deletions) plus untracked `git ls-files --others --exclude-standard` (`.implement-guide/issue-72*.md`, `tests/go.mod`, `tests/go.sum`, `tests/ws_price_test.go`).
- Spec: GitHub issue #72 (`gh issue view 72`), dev plan `.implement-guide/issue-72.md`.
- Standards: `/home/burt/.claude/CLAUDE.md`, repo `CLAUDE.md`, `docs/agents/issue-tracker.md`; no `CODING_STANDARDS.md` / `CONTRIBUTING.md` in repo.
- Method: `code-review` skill, two parallel sub-agents (Standards + Spec), plus independent diff reading and test re-runs by the reviewer. Read-only; no code fixed, no commit/push/PR.

## Verdict: PASS — GO for merge

Both axes pass. All 7 acceptance criteria of issue #72 are implemented and exercised by committed hermetic tests. No blocking defect found: no duplicate-connection path, no steady-state REST price call, no 418/429 retry, no stale-price correction path. The findings below are minor, plan-authorised deviations and doc/test-seam warts; none should gate the merge.

Go/no-go: **GO**. Recommended (optional, non-blocking) follow-ups: fix the misleading `PriceCache.Set` example comment (`stream.go:48`), fix the backoff-reset comparison (`stream.go:249-253`), and decide what to do with the untracked `.implement-guide/` and `tests/` artifacts before the merge (they are not in either commit).

## Top findings by severity (all non-blocking)

1. **Low, actionable — misleading input/output example comment (Standards, §4 of `/home/burt/.claude/CLAUDE.md`).** `keeper/internal/binance/stream.go:48` says `Set("BTCUSDT", 0.0025) then Prices() -> BTCUSDT:0.0025, btc_usdt:0.0025`, but `Prices()` (`stream.go:62-81`) requires all three `streamSymbols` fresh and would return `ErrNoFreshPrice: ETHUSDT age=missing`. `Prices()` itself has correct success/failure examples at `stream.go:58-61`. Fix the comment; no behaviour change.
2. **Low, actionable — backoff reset contradicts its own comment and defeats the injected test backoff (smell baseline, judgement call).** `stream.go:249-253`: `if s.backoff > initialBackoff { s.backoff = initialBackoff }` compares against the const, while the comment says "tests may inject a smaller one". Injected `20ms` (`stream_test.go:165`) doubles to `40ms` and is never reset; once it grows past 1s it is reset to the constant, discarding the test value. Same constant reset at `stream.go:188` for `serverShutdown`. Production is correct (backoff starts at 1s and doubles to 60s, `stream.go:122-127,191-197`); this is a test-seam wart that becomes a real bug if `initialBackoff` ever becomes configurable.
3. **Low, plan-authorised — retry/backoff/read timeouts are not configurable (§4.1).** `stream.go:122-127` hardcodes `readTimeout=30s`, `writeTimeout=5s`, `initialBackoff=1s`, `maxBackoff=60s`; `config.go:24,122` adds only `BinanceWSURL` with default `wss://stream.binance.com:443`. `config.Load` (`config.go:143-145`) unmarshals over `DefaultConfig()`, so existing `deploy/config.json` needs no change. Unbounded reconnect with backoff is required by the issue ("no crash"), so "retry N=3" would be wrong here; plan explicitly prescribes these consts.
4. **Low, plan-authorised — cold start skips the tick immediately instead of waiting briefly.** `keeper.go:276-283` logs `WARN: binance stream cache cold/stale: ...; skipping tick at block N` and returns nil on `ErrNoFreshPrice` (`stream.go:22-28,62-81`). Issue design choice offered "wait briefly ... or fall back to one REST call", acceptance checkbox allows "skip tick or single REST fallback"; plan chose skip-tick. A head in the first ~1s after `Run`/reconnect is skipped; Sepolia ~12s blocks make this negligible.
5. **Low, plan-authorised — one missing/stale symbol halts all pools.** `stream.go:73-81` requires all three symbols fresh, so an ETHBTC gap >5s also stops btc_usdt / eth_usdt / eth_btc checks, whereas the old `keeper.go` logged WARN and continued (removed in the diff). All three share one connection, so risk is low; plan prescribes "require all three streamSymbols present and fresh".
6. **Low — dead parameter and unused test seam (§2).** `keeper.go:525-532` `fetchBinancePrices(ctx)` no longer uses `ctx` (call site `keeper.go:276` still passes it); plan says keep the signature. `Stream.readTimeout` (`stream.go:140,157,223,228`) is a copy of a constant no test mutates (unlike `backoff`/`maxAge`).
7. **Low / residual verification gap — no live-keeper log watch.** The plan's manual `scripts/start-local.sh` log watch was not run (needs deploy env/keys and can submit on-chain corrections). Covered instead by hermetic e2e output and committed log assertions. `serverShutdown` and the 24h-close path have no dedicated test (verified by code reading: `stream.go:186-190,236-240,263-265`); issue criterion 6 requires only success + drop→reconnect tests.
8. **Non-blocking / 4xx retries.** `binance.go:109-112` marks 418/429 `errNoRetry`, `binance.go:86-88` returns immediately; other 4xx (e.g. 400) still retry 3 times. Pre-existing, plan says keep, no ban impact. Only `e2e/*` and `debug/*` still use `binance.Client`, as planned.

Other observations (not findings): `fetchBinancePrices` is now a thin wrapper (Middle Man, plan-prescribed); `strings.ToLower(symbol)+"@miniTicker"` appears at `stream.go:88,148,271`; miniTicker JSON fixture duplicated across `stream_test.go:38-41` and `keeper_test.go:1155-1158` (cross-package, unavoidable for unexported helpers); `keeper_test.go:88-89` gives keeper and stream different caches (harmless fixture mis-wiring); backoff resets after a single event (`stream.go:249-253`, plan-prescribed) so a server that flushes one tick then closes keeps reconnects at 1s. `cfg.BinanceAPIURL` in tests plus `binanceHits == 0` assertions (`keeper_test.go:737,820,1014,1396`) are the intentional zero-REST regression tripwire.

## Standards

Standards axis verdict: **PASS** (with plan-authorised deviations). 4 documented-standard points (one satisfied: §4.1 test-first), 5 baseline smells, all judgement calls, none blocking.

- **S1 (hard-ish, plan-authorised)** §4.1 "On timeout, retry N times. N is default to 3, and configurable": `stream.go:122-127` constants, `config.go:24` only `BinanceWSURL`. Operator cannot tune backoff/read deadline without rebuild. Plan prescribes the consts; unbounded reconnect is required by the issue.
- **S2 (minor hard breach)** §4 "examples as the comment ... implement strictly accordingly": `stream.go:47-48` `Set` example contradicts `Prices()` all-three-symbol precondition; `Prices()` (`:55-61`) and `handleEvent` (`:257-261`) comply. `NewPriceCache` (`:42-45`), `NewStream` (`:143-144`), `connect` (`:201-202`) lack output examples.
- **S3 (minor, plan-authorised)** §2 "Remove ... variables ... that YOUR changes made unused": `keeper.go:525-532` unused `ctx`, call site `:276`.
- **S4 (satisfied)** §4.1 test-first: success `stream_test.go:46`, failure `stream_test.go:118`, plus `stream_test.go:195`, `binance_test.go:124`. Context7 usage documented in the plan (`.implement-guide/issue-72.md:18`).
- Source hygiene clean: `strings` import removed from `keeper.go`, no orphaned helpers, `countingBinanceServer` / `ErrNoFreshPrice` / `errNoRetry` all used, `555d5b5` removed the impossible nil-map guard (§1).
- **B1** comment/code contract mismatch + broken test seam (`stream.go:249-253`, also `:188`).
- **B2** Middle Man `fetchBinancePrices` (`keeper.go:525-532`).
- **B3** Duplicated Code: stream-name construction (`stream.go:88,148,271`) and miniTicker fixture (`stream_test.go:38-41`, `keeper_test.go:1155-1158`).
- **B4** Speculative Generality: `Stream.readTimeout` (`stream.go:140,157,223,228`) never mutated by tests.
- **B5** test fixture mis-wiring: `keeper_test.go:88-89` two different caches.
- gofmt flags only pre-existing defects (missing trailing newline at base, pre-existing `V4Quoter` alignment); skipped as tooling-enforced.

Worst within Standards: **S1** (hardcoded reconnect/read timings vs §4.1 configurability), runner-up **B1** (backoff reset contradicts its comment).

## Spec

Spec axis verdict: **PASS**. 7/7 acceptance criteria met, no scope creep, no blocking findings.

1. One combined WS connection, three miniTicker streams, cache — `stream.go:145-159` builds `/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker`; `PriceCache` `:31-95`; `handleEvent` `:262-280` parses `{"stream":...,"data":{"s":...,"c":...}}`.
2. Keeper reads cache, zero steady-state REST — `keeper.go:525-532`; no `FetchPrice`/`ticker/price` in non-test `internal/keeper`; `binanceHits == 0` in `keeper_test.go:737,820,1014,1396`. Only planned `e2e`/`debug` callers keep REST.
3. Ping → pong with same payload — `stream.go:222-225` `SetPingHandler` + `WriteControl(PongMessage, []byte(appData), ...)` and read-deadline refresh; `TestStreamPongsServerPing` (`stream_test.go:195`).
4. Reconnect with backoff, single connection — single owner goroutine `listen` (`:173-199`) → `connect` (`:203-255`) serially; `serverShutdown` (`:263-265` → `:186-190`) immediate; close error logged (`:236-240`), backoff 1s→60s (`:191-197`). Verified by code reading and `-race`.
5. Cold/stale explicit, no 418/429 retry — `ErrNoFreshPrice`, `maxPriceAge=5s` (`stream.go:22-28,62-81`), skip with WARN (`keeper.go:276-283`), `errNoRetry` (`binance.go:86-88,109-112`), tests `binance_test.go:124`, `keeper_test.go:770`, `stream_test.go:19`.
6. Required tests — success `stream_test.go:46`, failure `stream_test.go:118` (asserts 2 connections, max 1 concurrent), documented payload shape.
7. Stream-sourced logs — `stream.go:87-88` `binance stream price: ... source=miniTicker age=...`; `keeper_test.go:761` asserts old `binance price: BTCUSDT=` REST line is gone.

`BinanceWSURL` field + default (`config.go:24,122`) merged by `config.Load`, so `deploy/config.json` needs no change. No SUBSCRIBE traffic, 3 streams ≪ 1024 limit; only pongs outbound.

Low findings (all plan-sanctioned): cold-start skip vs "wait briefly" (`stream.go:22-28,62-78`, `keeper.go:276-282`); one missing/stale symbol halts all pools (`stream.go:73-81`); non-418/429 4xx still retried (`binance.go:109-112`); backoff resets after a single event (`stream.go:249-253`); `serverShutdown`/24h-close paths have no dedicated test. Scope creep: none — exactly the seven planned files; `go.mod`/`go.sum`, `main.go`, `monitor/*`, `e2e/*`, `deploy/config.json*`, `render.yaml`, `cloudflare/`, `docs/*`, `tests/*` untouched.

Worst within Spec: cold start skips the tick instead of waiting briefly — explicitly allowed by the acceptance checkbox and chosen in the plan.

Axis summary: Standards 4 documented-standard points (3 minor/authorised deviations) + 5 smells, worst S1; Spec 5 low/observations + 0 blocking, worst cold-start skip.

## Confirmed test evidence (re-run by reviewer, 2026-12-28)

**Green — `cd keeper && go build ./... && go vet ./... && go test ./... -count=1` (exit 0).** `go build` and `go vet` silent. All packages ok, including `internal/binance 14.106s`, `internal/keeper 0.921s`; extra `[no test files]` lines for `cmd/keeper` and `debug/*` (report abbreviated these). Matches report.

**Green — `cd tests && go test -v -count=1 -timeout 30s ./...` (exit 0).**
```
--- PASS: TestParseMiniTickerPayload (0.00s)
    ws_price_test.go:64: payload example parsed: stream=bnbusdt@miniTicker symbol=BNBBTC price=0.0025
--- PASS: TestBadStreamSurfacesError (6.42s)
    ws_price_test.go:87: bad stream surfaced error: read tcp ...: i/o timeout
--- PASS: TestBinanceWebSocketLive (0.93s)
    ws_price_test.go:121: live BTCUSDT price=48482.88000000 (48482.88) stream=btcusdt@miniTicker
    ws_price_test.go:121: live ETHUSDT price=1539.11000000 (1539.11) stream=ethusdt@miniTicker
ok  	dex-cex-sync/tests	7.354s
```
Matches report (live prices/times differ, as expected).

**Green — focused `-v` runs from report (exit 0).** `go test ./internal/binance -run 'TestStream|TestFetchPriceNoRetry|TestFetchPriceRetry' -v -count=1`: all 6 tests PASS (`ok ... 0.093s`), logs show `binance stream connected: ws://127.0.0.1:.../stream?streams=btcusdt@miniTicker/...`, `binance stream closed: code=1000 text="drop"`, `binance stream connection ended: ...; reconnecting in 20ms`, and `binance stream price: BTCUSDT=... source=miniTicker age=...`. `go test ./internal/keeper -run 'TestProcessBlock|TestRunV2ScanBackfillEndToEnd|TestRunReturnsSubmitLoopAsyncError' -v -count=1`: all 9 PASS (`ok ... 1.037s`), logs show `binance prices (stream cache) map: map[BTCUSDT:100.5 ...]` and stream-sourced price lines.

**Red evidence:** the report's red TDD captures are historical (build failures on undefined `NewPriceCache` / `ErrNoFreshPrice` / `streamSymbols`, `TestStreamReconnectsAfterConnectionDrop` fail 3.01s, `calls = 3, want 1` for 418/429, `unknown field cache`). They were not re-run (they require reverting to pre-commit states); the corresponding green tests pass and the assertions are present in the committed test files. No contradictions found between report and code/tests; nothing needed re-running beyond the above.

Note: `tests/` and `.implement-guide/` remain untracked, so the live probe and the dev/report docs are NOT part of the two commits; a push/PR would carry only the 7 keeper files. Working tree after this review: only those pre-existing untracked paths; no commit, push, or PR.
