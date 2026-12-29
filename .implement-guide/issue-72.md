# Issue #72 dev plan — Keeper: replace Binance REST price polling with WebSocket Streams (avoid 418 IP ban)

## Objective

**Before.** `keeper/internal/keeper/keeper.go:517-543` (`fetchBinancePrices`) calls `binance.Client.FetchPrice` for BTCUSDT, ETHUSDT and ETHBTC on every due block; `processBlock` calls it at line 272. `binance.Client.FetchPrice` (`keeper/internal/binance/binance.go:65-83`) retries every non-200 status 3 times, so a 418/429 ban gets three requests per symbol per tick and makes the ban worse. `deploy/config.json` sets `check_interval_blocks: 10` with 3-block overrides, so a running keeper issues several REST `GET /api/v3/ticker/price?symbol=...` calls per minute from one IP. Observed production failure, quoted from the issue body:

```
block 12416989 processing error: fetch binance prices: fetch BTCUSDT: fetch price for BTCUSDT failed after 3 retries: binance API returned status 418: {"code":-1003,"msg":"Way too much request weight used; IP banned until 1798301878466. Please use WebSocket Streams for live updates to avoid bans."}
```

**After.** One `wss://stream.binance.com:443/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker` connection feeds an in-memory price cache (symbol -> last price + timestamp). `processBlock` reads that cache and logs the stream name and price age; no REST price call happens in steady state, at cold start, or with a stale cache (cold/stale -> skip tick, no correction). The connection is owned by one goroutine started/stopped with `Keeper.Run`, replies to server pings with a pong carrying the same payload, has a read deadline, and reconnects serially with backoff after error, `serverShutdown`, or the 24-hour close. `binance.Client.FetchPrice` remains for the e2e harness only, and never retries 418/429.

**Explicit input reference: PRE_TASK probe result (2026-12-28, succeeded).** These facts constrain the implementation; do not re-research or invent alternatives.
- `tests/` is a separate, self-contained Go module (`tests/go.mod`, `tests/go.sum`, `tests/ws_price_test.go`) on `github.com/gorilla/websocket v1.4.2`, the same version already in `keeper/go.mod` as a direct dependency. No new dependency, no go.mod/go.sum change.
- PRE_TASK command: `cd tests && go test -v -count=1 -timeout 30s ./...` passed in ~6.5s. That live combined stream reached `wss://stream.binance.com:443` from this machine: `wss://stream.binance.com:9443` and `wss://stream.binance.com:443` are the documented base endpoints; combined URL is `/stream?streams=<stream1>/<stream2>`; PRE_TASK printed `BTCUSDT price=48222.19000000` and `ETHUSDT price=1533.14000000`. **The probe under `tests/` is the evidence that live WS works from this machine**; leave `tests/` untouched and out of the keeper test suite.
- Stream names are lowercase while payload `s` is uppercase. REST symbol `BTCUSDT` maps to `btcusdt@miniTicker` = `strings.ToLower(symbol)+"@miniTicker"`. Combined events are wrapped: `{"stream":"<streamName>","data":<rawPayload>}`. PRE_TASK documented payload: `{"e":"24hrMiniTicker","E":1672515782136,"s":"BNBBTC","c":"0.0025","o":"0.0010","h":"0.0025","l":"0.0010","v":"10000","q":"18"}`; `c` is the last price as a string; PRE_TASK parsed it to 0.0025.
- Server sends a ping every 20s and disconnects within 1 minute without a pong that copies the ping payload; gorilla replies to pings automatically by default (`PingHandler` default sends a `PongMessage` with the same payload; `WriteControl(websocket.PongMessage, ...)` lets us do it explicitly and test it).
- An unknown stream name completed the handshake then stayed silent, and PRE_TASK's bad-stream case got `read tcp ...: i/o timeout` on its 5s deadline instead of hanging. **Readers need a deadline.** Context7 checks: `/websites/developers_binance_en` (general WSS info, combined stream, `WSS {symbol}@miniTicker`) and `/gorilla/websocket` (`SetPingHandler`, `SetReadDeadline`, `WriteControl`); gorilla docs note that after a read timeout the websocket connection state is corrupt, so a deadline hit must close the connection and reconnect.
- Binance docs (issue context + Context7): `<symbol>@miniTicker` pushes every 1000ms; a connection lasts 24h; a `serverShutdown` event precedes a planned close; 5 incoming messages/s and 1024 streams per connection are the limits (three 1/s streams are far below both).

## Implementation Steps

1. **Behavior**
    * **Behavior before: captured error results from the red test cases** (run 2026-12-28 on branch `livelybug/issue-72`, before any change):
      - `cd keeper && go test ./internal/keeper -run TestProcessBlockQuietBlockSkipsAllWork -count=1 -v` — two due blocks, three REST fetches each, logs:
        ```
        2026/12/28 20:37:42 binance price: BTCUSDT=100.50
        2026/12/28 20:37:42 binance price: ETHUSDT=100.50
        2026/12/28 20:37:42 binance price: ETHBTC=100.50000000
        2026/12/28 20:37:42 binance prices map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 20:37:42 binance price: BTCUSDT=100.50
        2026/12/28 20:37:42 binance price: ETHUSDT=100.50
        2026/12/28 20:37:42 binance price: ETHBTC=100.50000000
        2026/12/28 20:37:42 binance prices map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        --- PASS: TestProcessBlockQuietBlockSkipsAllWork (0.00s)
        ```
        `TestProcessBlockQuietBlockSkipsAllWork` asserts `binanceHits == 2*3` (`keeper/internal/keeper/keeper_test.go:733-736`); `TestRunV2ScanBackfillEndToEnd` asserts `binanceHits == 10*3` (`:1268-1270`).
      - `cd keeper && go test ./internal/binance -run TestFetchPrice -v -count=1` — the `server_error` (HTTP 400) subtest takes `2.00s`, i.e. three attempts with the 1s retry delay; `TestFetchPriceRetry` passes with `calls == 3` on HTTP 500. Any non-200, including 418/429, is retried 3 times:
        ```
        --- PASS: TestFetchPrice/server_error (2.00s)
        --- PASS: TestFetchPriceRetry (0.02s)
        ```
      - `cd keeper && go test ./... -count=1` — green baseline: all packages `ok`, including `dex-cex-sync/keeper/internal/binance 14.039s`, `dex-cex-sync/keeper/internal/keeper 0.966s`, `dex-cex-sync/keeper/e2e 0.067s` (the live e2e tests are behind the `integration` build tag). `.github/workflows/verify.yml:62-69` runs `go build ./...`, `go vet ./...`, `go test ./...` from `keeper/`.
      - `cd tests && go test -v -count=1 -timeout 30s ./...` — PRE_TASK probe re-run:
        ```
        --- PASS: TestParseMiniTickerPayload (0.00s)
            ws_price_test.go:64: payload example parsed: stream=bnbusdt@miniTicker symbol=BNBBTC price=0.0025
        --- PASS: TestBadStreamSurfacesError (5.56s)
            ws_price_test.go:87: bad stream surfaced error: read tcp 198.18.0.1:54706->198.18.1.11:443: i/o timeout
        --- PASS: TestBinanceWebSocketLive (0.67s)
            ws_price_test.go:121: live BTCUSDT price=48314.38000000 (48314.38) stream=btcusdt@miniTicker
            ws_price_test.go:121: live ETHUSDT price=1535.38000000 (1535.38) stream=ethusdt@miniTicker
        ok  	dex-cex-sync/tests	6.234s
        ```
      - There is no cache or WS stream code in `keeper/internal/binance/` today: `binance.go` is 115 lines of REST client only, and `keeper/internal/monitor/wsclient.go` is the Sepolia **newHeads** client, not a Binance price source. So the issue's success test ("documented payload -> cached price") and failure test ("connection drop -> reconnect") currently have no implementation to run against — they are the red cases in step 3/Verification.
    * **Behavior after: the same test cases get correct results.**
      - The keeper test above prints no `binance price:` line, instead `binance stream price: BTCUSDT=100.50 stream=btcusdt@miniTicker source=miniTicker age=<...>` (and ETHUSDT, ETHBTC), and `binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]`. `binanceHits` assertions become `0` and `0`.
      - `TestStreamCachesDocumentedMiniTicker`: `{"stream":"btcusdt@miniTicker","data":{"e":"24hrMiniTicker","E":1672515782136,"s":"BTCUSDT","c":"0.0025",...}}` -> cache `BTCUSDT = 0.0025` and lowercase `btc_usdt = 0.0025`; combined URL seen by the test server is `/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker`.
      - `TestStreamReconnectsAfterConnectionDrop`: first server connection sends one ticker then closes; `connections == 2` inside the (shrunken) backoff deadline, max active connections `== 1`, second connection's price lands in the cache; no panic, no duplicate dial.
      - `TestStreamPongsServerPing`: server sends `PingMessage` with payload `keepalive` and receives a `PongMessage` with payload `keepalive`.
      - `TestFetchPriceNoRetryOn418And429`: 418 and 429 each produce exactly **1** HTTP call and an error containing that status; `TestFetchPriceRetry` (500) still produces 3 calls.
      - `TestProcessBlockSkipsStaleStreamCache`: empty/aged cache -> log `WARN: binance stream cache cold/stale: ...; skipping tick at block N`, zero pool price queries, zero snapshots, zero corrections, zero REST calls; `processBlock` returns nil.
      - `go build ./...`, `go vet ./...`, `go test ./... -count=1` in `keeper/` stay green; CI is hermetic (no live Binance needed).
    * **Save both error and correct results.** The "before" outputs above are saved in this section. When the implementation lands, append the `-v` output of `go test ./internal/binance -run 'TestStream|TestFetchPriceNoRetry'` and `go test ./internal/keeper -run 'TestProcessBlockQuietBlockSkipsAllWork|TestProcessBlockSkipsStaleStreamCache|TestRunV2ScanBackfillEndToEnd'` to this section, plus the keeper startup log lines from Verification, so the red/green pair stays with the plan.
    * **Behavior after: captured green results (2026-12-28 on branch `livelybug/issue-72`).**
      - `cd keeper && go test ./internal/binance -run 'TestStream|TestFetchPriceNoRetry' -v -count=1` (exit 0):
        ```
        === RUN   TestFetchPriceNoRetryOn418And429
        === RUN   TestFetchPriceNoRetryOn418And429/status_418
        === RUN   TestFetchPriceNoRetryOn418And429/status_429
        --- PASS: TestFetchPriceNoRetryOn418And429 (0.00s)
            --- PASS: TestFetchPriceNoRetryOn418And429/status_418 (0.00s)
            --- PASS: TestFetchPriceNoRetryOn418And429/status_429 (0.00s)
        === RUN   TestStreamColdOrStaleCache
        --- PASS: TestStreamColdOrStaleCache (0.02s)
        === RUN   TestStreamCachesDocumentedMiniTicker
        2026/12/28 22:17:51 binance stream connected: ws://127.0.0.1:38299/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker
        2026/12/28 22:17:51 binance stream price: BTCUSDT=0.00250000 stream=btcusdt@miniTicker source=miniTicker age=9.996547ms
        2026/12/28 22:17:51 binance stream price: ETHUSDT=1533.14000000 stream=ethusdt@miniTicker source=miniTicker age=9.968019ms
        2026/12/28 22:17:51 binance stream price: ETHBTC=0.02950000 stream=ethbtc@miniTicker source=miniTicker age=9.956681ms
        --- PASS: TestStreamCachesDocumentedMiniTicker (0.01s)
        === RUN   TestStreamReconnectsAfterConnectionDrop
        2026/12/28 22:17:51 binance stream connected: ws://127.0.0.1:46323/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker
        2026/12/28 22:17:51 binance stream closed: code=1000 text="drop"
        2026/12/28 22:17:51 binance stream connection ended: read message: websocket: close 1000 (normal): drop; reconnecting in 20ms
        2026/12/28 22:17:51 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=10.349994ms
        2026/12/28 22:17:51 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=10.33048ms
        2026/12/28 22:17:51 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=10.321685ms
        2026/12/28 22:17:51 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=20.529965ms
        2026/12/28 22:17:51 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=20.510451ms
        2026/12/28 22:17:51 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=20.501656ms
        2026/12/28 22:17:51 binance stream connected: ws://127.0.0.1:46323/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker
        2026/12/28 22:17:51 binance stream price: BTCUSDT=200.50000000 stream=btcusdt@miniTicker source=miniTicker age=10.247513ms
        2026/12/28 22:17:51 binance stream price: ETHUSDT=200.50000000 stream=ethusdt@miniTicker source=miniTicker age=10.234916ms
        2026/12/28 22:17:51 binance stream price: ETHBTC=200.50000000 stream=ethbtc@miniTicker source=miniTicker age=10.221306ms
        --- PASS: TestStreamReconnectsAfterConnectionDrop (0.03s)
        === RUN   TestStreamPongsServerPing
        2026/12/28 22:17:51 binance stream connected: ws://127.0.0.1:38903/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker
        --- PASS: TestStreamPongsServerPing (0.00s)
        PASS
        ok  	dex-cex-sync/keeper/internal/binance	0.073s
        ```
      - `cd keeper && go test ./internal/keeper -run 'TestProcessBlockQuietBlockSkipsAllWork|TestProcessBlockSkipsStaleStreamCache|TestRunV2ScanBackfillEndToEnd' -v -count=1` (exit 0):
        ```
        === RUN   TestProcessBlockQuietBlockSkipsAllWork
        --- PASS: TestProcessBlockQuietBlockSkipsAllWork (0.00s)
        === RUN   TestProcessBlockSkipsStaleStreamCache
            keeper_test.go:806: processBlock log:
                2026/12/28 22:17:52 WARN: binance stream cache cold/stale: no fresh binance stream price: BTCUSDT age=missing (max 5s); skipping tick at block 1
        --- PASS: TestProcessBlockSkipsStaleStreamCache (0.00s)
        === RUN   TestRunV2ScanBackfillEndToEnd
        2026/12/28 22:17:52 Startup check passed: ETH balance = 1000000000000000000 wei
        2026/12/28 22:17:52 binance stream connected: ws://127.0.0.1:39721/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker
        2026/12/28 22:17:52 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=24.400938ms
        2026/12/28 22:17:52 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=24.32931ms
        2026/12/28 22:17:52 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=24.29966ms
        2026/12/28 22:17:52 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:52 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:52 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:52 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:52 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:52 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=20.253872ms
        2026/12/28 22:17:52 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=20.236269ms
        2026/12/28 22:17:52 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=20.214947ms
        2026/12/28 22:17:52 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:52 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:52 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:52 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:52 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:52 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=30.40132ms
        2026/12/28 22:17:52 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=30.383717ms
        2026/12/28 22:17:52 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=30.362395ms
        2026/12/28 22:17:52 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:52 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:52 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:52 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:52 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:52 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=67.247553ms
        2026/12/28 22:17:52 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=67.22995ms
        2026/12/28 22:17:52 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=67.208628ms
        2026/12/28 22:17:52 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:52 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:52 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:52 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:52 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:52 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=76.288425ms
        2026/12/28 22:17:52 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=76.270822ms
        2026/12/28 22:17:52 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=76.2495ms
        2026/12/28 22:17:52 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:52 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:52 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:52 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:52 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:52 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:53 Startup check passed: ETH balance = 1000000000000000000 wei
        2026/12/28 22:17:53 binance stream connected: ws://127.0.0.1:39721/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker
        2026/12/28 22:17:53 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=23.507203ms
        2026/12/28 22:17:53 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=23.492577ms
        2026/12/28 22:17:53 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=23.485099ms
        2026/12/28 22:17:53 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:53 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:53 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:53 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:53 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:53 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=51.464985ms
        2026/12/28 22:17:53 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=51.45379ms
        2026/12/28 22:17:53 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=51.445539ms
        2026/12/28 22:17:53 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:53 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:53 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:53 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:53 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:53 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=95.497132ms
        2026/12/28 22:17:53 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=95.485937ms
        2026/12/28 22:17:53 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=95.477686ms
        2026/12/28 22:17:53 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:53 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:53 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:53 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:53 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:53 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=76.225067ms
        2026/12/28 22:17:53 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=76.203496ms
        2026/12/28 22:17:53 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=76.161832ms
        2026/12/28 22:17:53 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:53 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:53 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:53 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:53 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        2026/12/28 22:17:53 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=95.711652ms
        2026/12/28 22:17:53 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=95.690081ms
        2026/12/28 22:17:53 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=95.648417ms
        2026/12/28 22:17:53 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:53 poolPriceToFloat: pair=btc_usdt baseToken=0x0000000000000000000000000000000000000000!=token0(0x00000000000000000000000000000000000000B1) → using price1Per0=0.0099502488
        2026/12/28 22:17:53 price debug: pair=btc_usdt version=v3 pool=0x00000000000000000000000000000000000000D3 token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000 chainPrice=0.0099502488 price0Per1=100.5000000000 price1Per0=0.0099502488
        2026/12/28 22:17:53 deviation debug: pair=btc_usdt version=v3 binanceSymbol=BTCUSDT binancePrice=100.5000000000 chainPrice=0.0099502488 deviation=-99.990099% baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 deviation -99.9901% for btc_usdt exceeds threshold, will correct
        2026/12/28 22:17:53 WARN: tokenIn 0x0000000000000000000000000000000000000000 is not a side of pool btc_usdt; skipping correction
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt token0=0x00000000000000000000000000000000000000B1 token1=0x00000000000000000000000000000000000000c2 baseToken=0x0000000000000000000000000000000000000000
        2026/12/28 22:17:53 snapshot poolPriceToFloat: pair=btc_usdt baseToken!=token0 → price1Per0=0.0099502488
        --- PASS: TestRunV2ScanBackfillEndToEnd (0.72s)
        PASS
        ok  	dex-cex-sync/keeper/internal/keeper	0.748s
        ```
      - Keeper startup / steady-state log lines (from the hermetic `TestRunV2ScanBackfillEndToEnd` keeper run above; the manual live-keeper watch in Verification was NOT run in this worktree because it needs the deploy env/keys and can submit on-chain corrections):
        ```
        2026/12/28 22:17:52 Startup check passed: ETH balance = 1000000000000000000 wei
        2026/12/28 22:17:52 binance stream connected: ws://127.0.0.1:39721/stream?streams=btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker
        2026/12/28 22:17:52 binance stream price: BTCUSDT=100.50000000 stream=btcusdt@miniTicker source=miniTicker age=24.400938ms
        2026/12/28 22:17:52 binance stream price: ETHUSDT=100.50000000 stream=ethusdt@miniTicker source=miniTicker age=24.32931ms
        2026/12/28 22:17:52 binance stream price: ETHBTC=100.50000000 stream=ethbtc@miniTicker source=miniTicker age=24.29966ms
        2026/12/28 22:17:52 binance prices (stream cache) map: map[BTCUSDT:100.5 ETHBTC:100.5 ETHUSDT:100.5 btc_usdt:100.5 eth_usdt:100.5]
        2026/12/28 22:17:52 WARN: binance stream cache cold/stale: no fresh binance stream price: BTCUSDT age=missing (max 5s); skipping tick at block 1
        ```
        The cold/stale WARN line is from `TestProcessBlockSkipsStaleStreamCache`; the test asserts `cold/stale` and `skipping tick` in its captured log buffer.

2. **Analyse and identify the Key Changes. Mark the lines to be changed; and where to add new lines/functions.**

    * **New functions** — all in new file `keeper/internal/binance/stream.go` (package `binance`):
      - `const streamSymbols = []string{"BTCUSDT", "ETHUSDT", "ETHBTC"}` and `const maxPriceAge = 5 * time.Second` (1000ms pushes, 5 missed pushes tolerated), `const readTimeout = 30 * time.Second` (covers the 20s ping; bounds silent/unknown streams as PRE_TASK found), `writeTimeout = 5 * time.Second`, `initialBackoff = 1 * time.Second`, `maxBackoff = 60 * time.Second` (same ladder as `monitor.WSClient.listen` at `keeper/internal/monitor/wsclient.go:78-109`).
      - `type miniTicker struct { Symbol string `json:"s"`; Close string `json:"c"` }` and `type combinedEvent struct { Stream string `json:"stream"`; Data miniTicker `json:"data"` }` — put the wrapped event example and the PRE_TASK payload example in comments above them; note in a comment that `stream` is lowercase (`strings.ToLower(symbol)+"@miniTicker"`) while `s` is uppercase, and `c` is the last price.
      - `type PriceCache struct { mu sync.RWMutex; entries map[string]priceSample; maxAge time.Duration }`, `type priceSample struct { price float64; at time.Time }`.
        - `func NewPriceCache() *PriceCache` — empty cache, `maxAge = maxPriceAge`.
        - `func (c *PriceCache) Set(symbol string, price float64)` — store `{price, time.Now()}` under `c.mu.Lock()`; called by the stream reader and by keeper tests.
        - `func (c *PriceCache) Prices() (map[string]float64, error)` — under `RLock`, require all three `streamSymbols` present and `time.Since(at) <= maxAge`; on success return **the exact map shape the current `fetchBinancePrices` returns** (needed by callers): `{"BTCUSDT":x, "ETHUSDT":y, "ETHBTC":z, "btc_usdt":x, "eth_usdt":y}`. Uppercase keys feed `monitor.DerivedPrice` / `binancePairMap` lookups (`keeper.go:320-321`, `:343-344`, `:351-358`, `:391-402`); lowercase `btc_usdt`/`eth_usdt` pair keys feed `monitor.WriteSnapshots` (`keeper/internal/monitor/snapshot.go:76`, `cfg.Pair`). Keep the existing `lower[:3]+"_"+lower[3:]` derivation from `keeper.go:527-528` for BTCUSDT/ETHUSDT only; do not add keys nobody reads. On failure return `fmt.Errorf("%w: %s age=%s (max %s)", ErrNoFreshPrice, symbol, age, maxAge)` with `var ErrNoFreshPrice = errors.New("no fresh binance stream price")`. Log here, once per symbol per tick: `log.Printf("binance stream price: %s=%.8f stream=%s source=miniTicker age=%s", symbol, price, strings.ToLower(symbol)+"@miniTicker", age)` — this is the criterion-7 "prices come from the stream" log.
        - Document input/output examples as comments: `Set("BTCUSDT", 0.0025)` then `Prices()` -> `BTCUSDT:0.0025, btc_usdt:0.0025`; a cache with no ETHBTC -> `ErrNoFreshPrice: ETHBTC ...`.
      - `type Stream struct { url string; cache *PriceCache; ctx context.Context; cancel context.CancelFunc; wg sync.WaitGroup; backoff, readTimeout time.Duration }`.
        - `func NewStream(wsBaseURL string, cache *PriceCache) *Stream` — build the combined URL once: `wsBaseURL + "/stream?streams=" + strings.Join(lowercaseNames, "/")` from `streamSymbols` using `strings.ToLower(s)+"@miniTicker"`; create `context.WithCancel(context.Background())`; set `backoff = initialBackoff`. Default base comes from config (below), tests pass `ws://127.0.0.1:port`.
        - `func (s *Stream) Start()` — one `s.wg.Add(1); go s.listen()` (copy `monitor.WSClient.Start`, `wsclient.go:65-68`). Called exactly once from `Run`.
        - `func (s *Stream) Stop()` — `s.cancel(); s.wg.Wait()`.
        - `func (s *Stream) listen()` — the **single owner** of the connection: `for { select ctx.Done() -> return; connect() -> log; on errServerShutdown log "binance stream serverShutdown; reconnecting now" and reconnect immediately (reset backoff); on other error log "binance stream connection ended: <err>; reconnecting in <backoff>" and wait ctx.Done()/time.After(backoff); backoff = min(backoff*2, maxBackoff); reset backoff to initialBackoff after a connection that delivered at least one event }`. `connect()` is called only from this goroutine and never concurrently, which is the "no duplicate concurrent connections" guarantee; no extra mutex/dial guard needed.
        - `func (s *Stream) connect() error` — `(&websocket.Dialer{HandshakeTimeout: 5 * time.Second}).Dial(s.url, nil)` (PRE_TASK used `Dial` with `HandshakeTimeout`); `defer conn.Close()`; launch one watcher `go func(){ <-s.ctx.Done(); conn.Close() }()` so `Stop()` unblocks a pending read; install `conn.SetPingHandler(func(appData string) error { conn.SetReadDeadline(time.Now().Add(s.readTimeout)); return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(writeTimeout)) })` — explicit pong with the same payload, also refreshes the read deadline (docs say the default handler already echoes the payload; this makes it visible and testable); loop `conn.SetReadDeadline(time.Now().Add(s.readTimeout))` then `_, msg, err := conn.ReadMessage()`, return on `ctx.Done()`, on `*websocket.CloseError` log the close code/text (this is the 24h close path), and otherwise `s.handleEvent(msg)`. A read deadline error is fatal per gorilla docs: close and let `listen()` reconnect.
        - `func (s *Stream) handleEvent(msg []byte) error` — if `bytes.Contains(msg, []byte("serverShutdown"))` return `errServerShutdown` (Binance sends this before a planned close); unmarshal `combinedEvent`; require `ev.Stream == strings.ToLower(ev.Data.Symbol)+"@miniTicker"` and `ev.Data.Symbol` in `streamSymbols` (ignores malformed/unknown-stream noise); `price, err := strconv.ParseFloat(ev.Data.Close, 64)`; `s.cache.Set(symbol, price)`; return nil. Comment with the success example (`{"stream":"btcusdt@miniTicker","data":{...,"s":"BTCUSDT","c":"0.0025",...}}` -> cache `BTCUSDT=0.0025`) and failure examples (`"c":"oops"` -> parse error; `serverShutdown` -> `errServerShutdown`).
        - `var errServerShutdown = errors.New("binance serverShutdown")` (unexported, used inside `listen`/`connect`).
    * **New test functions** — `keeper/internal/binance/stream_test.go` (package `binance`, hermetic `httptest.NewServer` + `websocket.Upgrader`, following `keeper/internal/monitor/wsclient_test.go:15-95`; shrink `s.backoff`, `s.readTimeout`, `c.maxAge` directly since tests share the package):
      - `TestStreamCachesDocumentedMiniTicker` — **success case**: server asserts `r.URL.Path == "/stream"` and `r.URL.Query().Get("streams") == "btcusdt@miniTicker/ethusdt@miniTicker/ethbtc@miniTicker"`, writes the three wrapped documented payloads, then keeps the connection open; poll `cache.Prices()` until `BTCUSDT == 0.0025`, `ETHUSDT`, `ETHBTC`, `btc_usdt`, `eth_usdt` all present. This also pins the lowercase-name/uppercase-symbol mapping.
      - `TestStreamReconnectsAfterConnectionDrop` — **failure case**: server sends one valid event then closes the first connection; count connections with `atomic.Int64` and track active connections to assert max 1; assert a second connection arrives within the shrunken backoff and its price reaches the cache; `defer stream.Stop()`; `ts.CloseClientConnections()` before `ts.Close()` as in `wsclient_test.go:92-95`.
      - `TestStreamPongsServerPing` — server writes `PingMessage` payload `keepalive`, uses `SetPongHandler` to capture the payload on a channel; assert it equals `keepalive`.
      - `TestStreamColdOrStaleCache` (optional unit guard) — `Prices()` on an empty cache and on a cache whose `maxAge` was shrunk and left alone returns `errors.Is(err, ErrNoFreshPrice)`.
    * **Modified functions**:
      - `keeper/internal/config/config.go`: add `BinanceWSURL string `json:"binance_ws_url"`` after line 23 (`BinanceAPIURL`); add `"wss://stream.binance.com:443"` to `DefaultConfig()` (lines 117-124). No `validate()` change: the default is always set, mirroring `BinanceAPIURL`. `deploy/config.json` stays unchanged (the code default applies); the field exists so `keeper.New`-based tests can inject a local `ws://` URL without a second constructor or a global override.
      - `keeper/internal/binance/binance.go`: `doFetch` (lines 85-115) — at the non-200 branch (99-102), if `resp.StatusCode == http.StatusTeapot` (418) or `http.StatusTooManyRequests` (429), return `fmt.Errorf("binance API returned status %d: %s: %w", ..., errNoRetry)`; add unexported `var errNoRetry = errors.New("not retryable")`. `FetchPrice` (65-83) — after `price, err := c.doFetch(...)` (76) and before the loop continues, `if errors.Is(err, errNoRetry) { return 0, lastErr }` so 418/429 are single-shot; 5xx/timeout keep the 3-attempt retry. This protects the only remaining REST price calls, `keeper/e2e/harness.go:872-886` (`liveRef`), used by `go test -tags integration`.
      - `keeper/internal/binance/binance_test.go`: append `TestFetchPriceNoRetryOn418And429` (table of 418/429 against a `httptest` counting server; assert `calls == 1` for each). Keep `TestFetchPriceRetry` unchanged.
      - `keeper/internal/keeper/keeper.go`:
        - struct `Keeper` (lines 38-58): remove `binance *binance.Client` (line 43), add `cache *binance.PriceCache` and `stream *binance.Stream`.
        - `New` (61-98): delete the `binanceClient := binance.NewClient(...)` block (70-72); add `cache := binance.NewPriceCache()` and `stream := binance.NewStream(cfg.BinanceWSURL, cache)`; put both in the returned struct (88-97). Signature unchanged.
        - `Run` (205-248): after `checkStartup` (206-208), add `k.stream.Start()` and `defer k.stream.Stop()` alongside `k.submitLoop.Start(); defer k.submitLoop.Stop()` (210-211) — the existing precedent for loop-owned Start/Stop. `Run` returns on `ctx.Done()` (main.go:225 cancels), so the defer stops the stream; one goroutine, one connection.
        - `fetchBinancePrices` (517-543): replace the three `FetchPrice` calls and log lines with `prices, err := k.cache.Prices(); if err != nil { return nil, err }; log.Printf("binance prices (stream cache) map: %+v", prices)`; keep the signature and map shape. The per-symbol `source=miniTicker` log lives in `PriceCache.Prices`.
        - `processBlock` (250-450): at lines 271-275, handle the cold/stale case explicitly: `if errors.Is(err, binance.ErrNoFreshPrice) { log.Printf("WARN: binance stream cache cold/stale: %v; skipping tick at block %d", err, blockNumber); return nil }`; other errors keep `fmt.Errorf("fetch binance prices: %w", err)`. Returning nil means `Run` calls `k.resetFailures()` (line 239), so a WS outage does not drive the 100-failure crash guard; no correction, no snapshot, no REST fallback. (The V2 event scan at 263-269 already ran; it is block-head bookkeeping, not a price correction.)
        - remove the now-unused `strings` import (line 9) if the lowercase-key derivation moved into `PriceCache.Prices`; keep the `binance` import; add `errors`.
      - `keeper/internal/keeper/keeper_test.go`:
        - Add helper `seededCache(t)` next to `countingBinanceServer` (670-681): `c := binance.NewPriceCache(); for _, s := range []string{"BTCUSDT","ETHUSDT","ETHBTC"} { c.Set(s, 100.5) }; return c` — matches the flat 100.5 reference of `countingBinanceServer`.
        - Replace `binance: binance.NewClient(...)` in the eight `Keeper` literals (`:83-90`, `:413-418`, `:563-568`, `:637-643`, `:719-724`, `:782-790`, `:915-920`) with `cache: seededCache(t)`; remove the now-unused `binanceSrv`/`countingBinanceServer` setup where it only fed that field. For `TestRunReturnsSubmitLoopAsyncError` (`:59-105`, its `Run` reaches `k.stream.Start()`), also add `stream: binance.NewStream("ws://127.0.0.1:1", binance.NewPriceCache())` (a failed dial inside the 200ms test is harmless).
        - `TestRunV2ScanBackfillEndToEnd` (`:1098-1271`): build a `newMiniTickerWSServer(t)` helper beside `newHeadsWSServer` (`:958`) that upgrades with `websocket.Upgrader` and pushes the three wrapped miniTicker events every ~100ms so the cache stays fresh across both `runKeeper` phases; set `cfg.BinanceWSURL = "ws://" + ts.Listener.Addr().String()` in `newCfg()` (`:1125-1133`); change the final assertion (`:1268-1270`) to `binanceHits != 0` (keep `countingBinanceServer` pointed at `cfg.BinanceAPIURL` purely as the zero-call guard).
        - `TestProcessBlockQuietBlockSkipsAllWork` (`:699-754`): change `wantHits` to 0 and capture logs with the existing `log.SetOutput(&logs)` pattern (`:420-422`); assert the output contains `binance stream price` and `stream=btcusdt@miniTicker`, and does not contain `binance price: BTCUSDT=`.
        - Add `TestProcessBlockSkipsStaleStreamCache`: `Keeper` with `cache: binance.NewPriceCache()` (empty), one due block, `cpPoolClient` and store as in `TestProcessBlockQuietBlockSkipsAllWork`; assert `processBlock` returns nil, log contains `cold/stale` and `skipping tick`, zero `priceCalls`, zero `price_history` rows, zero REST hits.
    * **Files deliberately NOT touched** (minimum change): `keeper/go.mod`, `keeper/go.sum` (gorilla v1.4.2 already direct), `keeper/cmd/keeper/main.go` (Start/Stop live inside `Run`, no new shutdown wiring), `keeper/internal/monitor/*` (snapshot/deviation callers consume the same map shape), `keeper/e2e/*` (integration-tagged harness keeps its own REST reads), `deploy/config.json*`, `.env*`, `render.yaml`, `cloudflare/`, `tests/*` (PRE_TASK evidence only), `docs/*`.

3. **Reviewer easy readness: chained implementation order.** Do these in order; each step compiles after the previous one:
    1. `config.go` (add `BinanceWSURL` + default) -> `binance/stream.go` (`PriceCache`, `Stream`) -> `keeper.go` (`New`, `Run`, `fetchBinancePrices`, `processBlock`) -> `binance.go` (418/429 classification). This is the runtime chain: `main.go:178` `keeper.New` builds cache+stream -> `k.Run(ctx)` starts the single `listen()` goroutine -> `listen`/`connect` dials the combined URL -> `handleEvent` parses wrapped `c` -> `PriceCache.Set` -> block head arrives on `k.ws.Blocks()` -> `processBlock` -> `cache.Prices()` -> `monitor.CalculateDeviation` / `DerivedPrice` / `WriteSnapshots` with the unchanged map keys -> correction path unchanged. Cold/stale short-circuits at `Prices()` -> `processBlock` skip tick.
    2. Then tests: `binance/stream_test.go`, `binance_test.go` retry case, `keeper_test.go` cache injection + zero-hit assertions + skip-tick log test.
    3. Acceptance-criteria map:
       | Issue #72 checkbox | Where |
       |---|---|
       | One WS connection, three miniTicker streams, in-memory cache | `Stream.listen`/`connect`/`handleEvent`, `NewStream` combined URL, `PriceCache` |
       | Keeper reads cache, zero steady-state REST price calls | `fetchBinancePrices`, `processBlock:272`; `keeper_test.go` zero-hit assertions; skip-tick choice means no REST fallback exists in the keeper path |
       | Ping -> pong with same payload | `SetPingHandler` + `WriteControl(PongMessage, []byte(appData), ...)`; `TestStreamPongsServerPing` |
       | Reconnect after error/`serverShutdown`/24h close, backoff, no crash, no duplicate connections | single `listen` goroutine; `errServerShutdown` immediate reconnect; `*websocket.CloseError` and read-deadline errors -> backoff; `Run` Start/Stop; `TestStreamReconnectsAfterConnectionDrop` |
       | Cold start / stale cache explicit; fallback REST never retries 418/429 | `maxPriceAge`, `ErrNoFreshPrice`, `processBlock` "skipping tick" log, `TestProcessBlockSkipsStaleStreamCache`; `doFetch`/`FetchPrice` 418/429 terminal, `TestFetchPriceNoRetryOn418And429` (the only remaining REST price calls are e2e `liveRef`) |
       | One success test (documented payload -> cached price) and one failure test (drop -> reconnect) | `TestStreamCachesDocumentedMiniTicker`, `TestStreamReconnectsAfterConnectionDrop` |
       | Logs show stream-sourced prices | `PriceCache.Prices` `binance stream price: ... stream=... source=miniTicker age=...`, plus `binance stream connected` / `reconnecting` lines; `TestProcessBlockQuietBlockSkipsAllWork` log assertion |

    Design choices made explicit (as the issue requires): **cold start** = wait for the first miniTicker snapshots, no REST call; **freshness** = `maxPriceAge = 5s` against the 1s push interval, stale -> skip the tick; **reconnect** = 1s doubling to 60s, reset after a healthy connection, `serverShutdown` -> immediate, one goroutine owns one connection, `Run`-scoped Start/Stop.

## Verification

- `cd keeper && go build ./... && go vet ./... && go test ./... -count=1` — expect green for every package (same as the captured baseline); this is what `.github/workflows/verify.yml` runs. No test may require network access.
- `cd keeper && go test ./internal/binance -run 'TestStream|TestFetchPriceNoRetry|TestFetchPriceRetry' -v -count=1` — expect `TestStreamCachesDocumentedMiniTicker`, `TestStreamReconnectsAfterConnectionDrop`, `TestStreamPongsServerPing`, `TestFetchPriceNoRetryOn418And429` PASS, and `TestFetchPriceRetry` still 3 calls on 500. Reconnect test logs `binance stream connection ended` / `reconnecting`.
- `cd keeper && go test ./internal/keeper -run 'TestProcessBlock|TestRunV2ScanBackfillEndToEnd|TestRunReturnsSubmitLoopAsyncError' -v -count=1` — expect `binance stream price:` lines with `source=miniTicker`, no `binance price: BTCUSDT=` line, `binanceHits == 0` in both the quiet-block and end-to-end tests, and `WARN: binance stream cache cold/stale ... skipping tick` with no snapshot rows in the stale-cache test.
- `cd tests && go test -v -count=1 -timeout 30s ./...` — separate PRE_TASK module, live Binance WS; expect the captured PASS lines (BNBBTC 0.0025, bad-stream i/o timeout, live prices). It is evidence the machine can reach the combined endpoint, not part of keeper CI.
- Manual log check: start the keeper locally (`scripts/start-local.sh`, DEPLOYMENT.md §10) and watch its logs for ~1 minute. Expect `binance stream connected` plus repeating `binance stream price: ... stream=btcusdt@miniTicker source=miniTicker age=...`; **no** `binance API returned status 418` and no old `binance price:` REST lines. To see the reconnect path, drop the outbound WS (or cut the network briefly): expect `binance stream connection ended` -> `reconnecting in 1s` -> `binance stream connected` and `binance stream cache cold/stale ... skipping tick` while the cache is cold, then normal `binance stream price` lines again; no crash and no correction submitted on stale prices. A `serverShutdown` event should log `binance stream serverShutdown; reconnecting now`.
- Acceptance check: re-read the seven checkboxes in `gh issue view 72` and match each to the criteria map in step 3; nothing outside `keeper/internal/binance/`, `keeper/internal/config/config.go`, `keeper/internal/keeper/keeper.go` and the two test files should change. No code, commit, or push belongs to this plan step.
