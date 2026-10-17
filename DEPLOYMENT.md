# Simple DEX on Sepolia — E2E Deployment Guide

Complete step-by-step guide to deploy and verify the full DEX stack.

---

## 0. Prerequisites

- **Node.js** ≥ 18, **npm**
- **Go** ≥ 1.21 (for keeper)
- **Docker** + **docker-compose**
- Sepolia ETH in deployer wallet (~0.1 ETH)
- Sepolia RPC: HTTPS + WebSocket endpoints

---

## 1. Configure Environment

```bash
cp deploy/.env.example deploy/.env
```

Edit `deploy/.env`:

| Variable | Description |
|----------|-------------|
| `SEPOLIA_RPC_URL` | HTTPS RPC (Infura / Alchemy / drpc) |
| `SEPOLIA_WS_URL` | WebSocket RPC |
| `PRIVATE_KEY` | Deployer private key (no `0x`). Keeper address is derived from this key automatically. |

Hardhat auto-loads env from `../deploy/.env`.

---

## 2. Install Dependencies

```bash
cd contracts && npm install
```

---

## 3. Deploy Tokens

```bash
npx hardhat run scripts/deploy.ts --network sepolia
```

Deploys BTC-Beta, USDT-Beta, ETH-Beta (18 decimals). Output → `contracts/tokens.json`.

---

## 4. Distribute Tokens to Keeper

```bash
npx hardhat run scripts/distribute-tokens.ts --network sepolia
```

Mints to keeper: 8M BTCB, 400M ETHB, 400M USDTB. Also mints deployer LP amounts.

---

## 5. Deploy Pools

```bash
npx hardhat run scripts/deploy-pools.ts --network sepolia
```

| Version | Pairs | Mechanism |
|---------|-------|-----------|
| V2 | BTCB/USDTB, ETHB/USDTB, ETHB/BTCB | `createPair` + `addLiquidity` |
| V3 | BTCB/USDTB, ETHB/USDTB, ETHB/BTCB | `createPool` + `initialize` + `mint` (fee 0.30%, ±20% range) |
| V4 | BTCB/USDTB, ETHB/USDTB, ETHB/BTCB | V4Initializer → `unlock` → `initialize` |

Initial liquidity: 0.01 BTCB + 2000 USDTB per pair (or 0.1 ETHB equivalent).

Output → `contracts/pools.json`.

---

## 6. Export Configuration

```bash
npx hardhat run scripts/export-config.ts --network sepolia
```

Generates `deploy/contracts.json` with all chain addresses (tokens, pools, contracts). This is the single source of truth for on-chain addresses.

```bash
npx hardhat run scripts/export-keeper-config.ts --network sepolia
```

Generates `deploy/config.json` with runtime settings only (sqlite_path, api_port, binance_api_url, contracts_path). Chain addresses are loaded from `contracts.json` at startup, not duplicated here.

> **Architecture**: `contracts.json` is a deployment artifact with all on-chain addresses. `config.json` is runtime-only settings. The keeper address is derived from `PRIVATE_KEY` at runtime — no manual `KEEPER_ADDR` needed.

---

## 7. Deploy V4SwapRouter

```bash
npx hardhat run scripts/deploy-v4-swap-router.ts --network sepolia
```

Deploys V4SwapRouter contract that wraps Uniswap V4 PoolManager's unlock/settle/take pattern. The keeper uses this contract to execute V4 swaps because calling PoolManager directly from EOA is not supported.

Output: Console logs the deployed address. Update `deploy/contracts.json` → `contracts.v4SwapRouter`.

> **Note**: The deployer address must match the keeper's private key (0x338c). No ownership transfer is needed since deployer = keeper.

---

## 8. Burn LP Tokens

```bash
npx hardhat run scripts/burn-lp.ts --network sepolia
```

Burns all LP to `0x000000000000000000000000000000000000dEaD`:
- V2: ERC20 `transfer(dead, balance)`
- V3: ERC721 `safeTransferFrom(deployer, dead, tokenId)` (auto-discovered)

---

## 9. Verify Deployment

```bash
npx hardhat run scripts/check-balances.ts --network sepolia
npx hardhat run scripts/check-pool-state.ts --network sepolia
```

Check: LP balance → 0, V3 NFTs → 0, pools unlocked → true, liquidity > 0.

---

## 10. Run Keeper + UI (Docker)

```bash
cd deploy
docker compose up --build -d
```

| Service | Port | Check |
|---------|------|-------|
| Keeper API | 8080 | `curl http://localhost:8080/api/keeper-status` |
| UI | 3000 | `http://localhost:3000/` |


### nginx

No — nginx isn't a standalone service here, and in the TEST_ENV.md flow it doesn't run at all. It exists in exactly one place: baked inside the `ui` Docker image ([Dockerfile:16-19](ui/Dockerfile#L16-L19) — `FROM nginx:alpine`, with [nginx.conf](ui/nginx.conf) copied in). The container that serves the UI *is* nginx; there's no separate nginx service.

**What TEST_ENV.md actually starts** (confirmed in the scripts):

| Process | Started by | Listens on |
|---|---|---|
| Keeper (Go binary) | [start-local.sh:23](scripts/start-local.sh#L23) → `go run ./cmd/keeper` | `:8080` |
| UI | [start-ui.sh:13](scripts/start-ui.sh#L13) → `npm run dev` (Vite dev server) | `:5173` |

Two bare processes on your machine. No Docker, no nginx, and [nginx.conf](ui/nginx.conf) is read by nothing — in this mode it's not even "dead config", it simply isn't deployed.

So the connection path when you follow TEST_ENV.md:

```
browser (localhost:5173) ──► http://localhost:8080/api/...   ← keeper.ts:62 fallback
```

Cross-origin (5173 → 8080), allowed by keeper's `CORS: *`. The `VITE_KEEPER_API_URL` comment in [start-ui.sh:11](scripts/start-ui.sh#L11) says the code default already covers it, so nothing is set.

The only deployment that involves nginx is `docker compose up` in [deploy/](deploy/), where the single `ui` container runs nginx serving the built files on `:3000` (with the `/api/` proxy still unreachable, and `keeper` in `proxy_pass` resolving via the compose network). The two flows share no infrastructure — same code, completely different serving stacks.

---

## Script Reference

```
contracts/scripts/
  deploy.ts                 → Step 3: token deployment
  distribute-tokens.ts      → Step 4: fund keeper
  deploy-pools.ts           → Step 5: V2/V3/V4 pool creation
  export-config.ts          → Step 6: write contracts.json (chain addresses)
  export-keeper-config.ts   → Step 6: write config.json (runtime settings)
  deploy-v4-swap-router.ts → Step 7: V4SwapRouter deployment
  burn-lp.ts                → Step 8: LP burn
  check-balances.ts         → Step 9: verify token/LP balances
  check-pool-state.ts       → Step 9: verify pool initialization
```

---

## Troubleshooting

| Error | Cause | Fix |
|-------|-------|-----|
| `replacement transaction underpriced` | Stuck pending tx | Wait 1-2 min or send self-transfer |
| `LOK` on V3 mint | Pool not initialized | Fixed in script — `pool.initialize()` called first |
| V4 `execution reverted` | Called PoolManager directly from EOA | Use V4SwapRouter contract instead |
| V4 swap `Insufficient allowance` | Tokens not approved to SwapRouter | Keeper auto-approves on startup (approve.go) |
| Keeper crashes (ETH < 0.1) | Insufficient gas | Fund keeper from Sepolia faucet |
| Keeper container crash-loops on Cloudflare | RPC 429 at startup (keeper `log.Fatalf`s, no retry) | Use an RPC endpoint without a tight per-second limit (e.g. publicnode); set the `SEPOLIA_RPC_URL`/`SEPOLIA_WS_URL` secrets accordingly |

---

## Deployed Addresses (Current)

```
Tokens:
  BTC-Beta  0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B
  USDT-Beta 0x921368666E8BeaD92fE8548C1F95004e3f1AF07e
  ETH-Beta  0x6406e1F75E487bDb1bCE15AB5274DAA4c1f9Eb14

V2:
  BTCB/USDTB  0xF12Ff16672469b6F8bc8EAF6179f231B752eCAd4
  ETHB/USDTB  0x55E172BCCf03ac78B8D658f31Be59F0177E0B299
  ETHB/BTCB   0x560f84fEe784b27D6660D0A6424732dbC413CdEA

V3:
  BTCB/USDTB  0xe2F57390C759065159DA0fe8391C0c88964C8085
  ETHB/USDTB  0x2D616A6409E9cb3345b0C97711A57c69c77b2247
  ETHB/BTCB   0x3562a2cBdD65999fC3e112Dd67eEFb0e78ac213e

V4:
  PoolManager  0xE03A1074c86CFeDd5C142C4F04F1a1536e203543
  Quoter        0x52f0A55671Be5e9F27b0eeB4de1D78898fdf5e0B
  SwapRouter    0x8F32a565C39e60fa7A0cb4C78d54373b485f9511

Keeper:
  Address  0x338cC641Ef5c36B13A5425b25778E802b9cd51d3
```

## 11. Deploy Keeper to Cloudflare Containers

Always-awake hosted keeper at `https://dex-keeper.livelybug.workers.dev`. Requires the Workers Paid plan (Containers have no free tier), `npx wrangler login`, and a running Docker daemon (wrangler builds the keeper image locally).

```bash
cd cloudflare
npm install
npx wrangler deploy   # one command: builds ../keeper/Dockerfile, pushes the image, deploys the Worker
```

First deploy only — set the three Worker secrets (values from `deploy/.env`), then hit the URL once so the container starts with them:

```bash
printf '%s' "$PRIVATE_KEY"      | npx wrangler secret put PRIVATE_KEY
printf '%s' "$SEPOLIA_RPC_URL"  | npx wrangler secret put SEPOLIA_RPC_URL
printf '%s' "$SEPOLIA_WS_URL"   | npx wrangler secret put SEPOLIA_WS_URL
curl https://dex-keeper.livelybug.workers.dev/api/keeper-status
```

How it works:

- `cloudflare/src/index.ts` proxies every request to the single container instance (`max_instances: 1`; the keeper holds a private key and must never run twice) and overrides `onActivityExpired()` so the container never sleeps — the keeper's outbound WebSocket does not count as inbound activity.
- The Worker secrets are passed into the container as env vars and override the baked `deploy/config.json` (same precedence as docker-compose).
- `deploy/config.json` + `deploy/contracts.json` are baked into the image (`keeper/Dockerfile`); the local docker-compose flow still volume-mounts its own copies over them.
- SQLite lives on the container's ephemeral disk (`/data/keeper.db`); Cloudflare Containers have no volumes. Data persists while the instance runs and resets on image redeploy or host migration (accepted tradeoff, 2026-10-13).

Managing the deployed container — `deploy/cloudflare-keeper.sh`:

| Command | Action |
|---------|--------|
| `./deploy/cloudflare-keeper.sh status` | Show container app + instance state and the live `/api/keeper-status` output (probes the API only when an instance is running — status never wakes a stopped container) |
| `./deploy/cloudflare-keeper.sh stop` | Stop the running instance via the authenticated `/admin/stop` endpoint — the container application stays deployed |
| `./deploy/cloudflare-keeper.sh start` | Wake the container (any request auto-starts it) and wait until the keeper answers |
| `./deploy/cloudflare-keeper.sh restart` | stop + start |

`stop` authenticates with the `ADMIN_TOKEN` Worker secret, read from `deploy/.env` (or the `ADMIN_TOKEN` environment variable); set it once with `openssl rand -hex 32` and `wrangler secret put ADMIN_TOKEN`. `status` needs `npx wrangler login`. Stop/start needs no Docker or image rebuild, but every stop→start cycle resets SQLite history (ephemeral disk, see above); Worker secrets survive, and the instance may come back in a different Cloudflare location (e.g. hkg01 → nrt15). Note: Durable Objects keep running old class code until restarted, so a shim code change only takes effect after a container restart (stop, then start).

Rotating `ADMIN_TOKEN` — Cloudflare secrets are write-only (the dashboard/API never shows them back), so `deploy/.env` is the only readable copy:

```bash
openssl rand -hex 32                          # new token
# 1. replace the ADMIN_TOKEN= line in deploy/.env with it
# 2. update the Worker secret:
cd cloudflare && npx wrangler secret put ADMIN_TOKEN   # paste when prompted
```

The live Durable Object pins the Worker version — and its secrets — that it started with, so the new token only takes effect after a container restart (`./deploy/cloudflare-keeper.sh restart`); until then the old token still works.

---

## 12. Deploy UI to Cloudflare (Workers static assets)

The UI is hosted as a Worker with static assets at `https://dex-cex-sync.livelybug.workers.dev` — the same `*.livelybug.workers.dev` zone as the keeper. It was created through the dashboard's Git-connected flow (Workers & Pages → Create → import `livelybug/dex-cex-sync`, building `ui/` with `npm run build`), not as a classic Pages project: the flow lands on Workers static assets, Cloudflare's current static-hosting path, so there is no pages.dev URL (deliberate, 2026-10-13). Every push to `main` triggers a rebuild. Build settings and variables live in the dashboard (Worker → dex-cex-sync → Settings → Build):

| Variable | Value | Why |
|----------|-------|-----|
| `VITE_KEEPER_API_URL` | `https://dex-keeper.livelybug.workers.dev` | Baked into the bundle at build time ([keeper.ts:62](ui/src/api/keeper.ts#L62)); without it the UI calls `localhost:8080` |

Setting or changing `VITE_KEEPER_API_URL` — it is a **build-time** variable: Vite bakes the value into the JS bundle during `npm run build`, so changing it always requires a rebuild+redeploy; editing the deployed Worker alone does nothing.

- **Cloudflare Git builds:** dashboard → Worker `dex-cex-sync` → Settings → Build → Variables → set `VITE_KEEPER_API_URL` = `https://dex-keeper.livelybug.workers.dev`, then rebuild (push to `main`, or run `./deploy/cloudflare-ui.sh`).
- **Manual build from `ui/`:** `VITE_KEEPER_API_URL=https://dex-keeper.livelybug.workers.dev npm run build`
- **Unset (local dev, §10):** the UI falls back to `http://localhost:8080`.

The keeper answers cross-origin with `CORS: *` ([api.go:73](keeper/internal/api/api.go#L73)), so the browser on the workers.dev origin calls the keeper API directly. Verify a deployment:

```bash
curl -sI https://dex-cex-sync.livelybug.workers.dev/    # 200 → UI is up
```

To confirm the build variable is baked in, fetch the page's `/assets/index-*.js` bundle and grep it for `dex-keeper.livelybug.workers.dev` (a miss means the UI will call `localhost:8080` instead).

Manual redeploy — `deploy/cloudflare-ui.sh`:

```bash
./deploy/cloudflare-ui.sh
```

Builds `ui/` with `VITE_KEEPER_API_URL` baked in, deploys via `npx wrangler deploy` (`ui/wrangler.jsonc`, static assets only), then verifies the served bundle — keeper URL present, no `localhost:8080` fallback — retrying up to 30 s while the fresh version propagates (a new version can 404 briefly at the edge). Needs `npx wrangler login`; no Docker (no image build, unlike the keeper §11). Pushes to `main` normally redeploy via the Git-connected build — the script is the escape hatch.

---

## 13 Re-deploy to Cloudflare after Unscribe

Short answer: **yes, everything comes back after resubscribing — but with one correction and one command distinction.**

**The correction:** `deploy/cloudflare-keeper.sh` doesn't *deploy* anything — it only manages an already-deployed container (`status`/`stop`/`start`/`restart`). The command that recreates the deployment is `cd cloudflare && npx wrangler deploy` (DEPLOYMENT.md §11). After a months-long gap, that's the one you'd run first.

So the full recovery runbook after resubscribing is:

```bash
colima start --vz-rosetta        # Docker daemon (wrangler builds the keeper image locally)
cd cloudflare && npx wrangler deploy
npx wrangler secret list         # confirm the 4 secrets; re-set any missing from deploy/.env
./deploy/cloudflare-keeper.sh start   # or just curl the keeper-status URL
```

Then `cloudflare-keeper.sh` works exactly as before. The only things truly lost are the SQLite price history (gone either way) and any minutes the plan was inactive.