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
| `PRIVATE_KEY` | Deployer private key (no `0x`) |
| `KEEPER_ADDR` | Keeper address to receive tokens |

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

Merges `tokens.json` + `pools.json` → `deploy/contracts.json`. Used by keeper + UI.

---

## 7. Burn LP Tokens

```bash
npx hardhat run scripts/burn-lp.ts --network sepolia
```

Burns all LP to `0x000000000000000000000000000000000000dEaD`:
- V2: ERC20 `transfer(dead, balance)`
- V3: ERC721 `safeTransferFrom(deployer, dead, tokenId)` (auto-discovered)

---

## 8. Verify Deployment

```bash
npx hardhat run scripts/check-balances.ts --network sepolia
npx hardhat run scripts/check-pool-state.ts --network sepolia
```

Check: LP balance → 0, V3 NFTs → 0, pools unlocked → true, liquidity > 0.

---

## 9. Run Keeper + UI (Docker)

```bash
cd deploy
docker compose up --build -d
```

| Service | Port | Check |
|---------|------|-------|
| Keeper API | 8080 | `curl http://localhost:8080/api/keeper-status` |
| UI | 3000 | `http://localhost:3000/` |

---

## Script Reference

```
contracts/scripts/
  deploy.ts             → Step 3: token deployment
  distribute-tokens.ts  → Step 4: fund keeper
  deploy-pools.ts       → Step 5: V2/V3/V4 pool creation
  export-config.ts      → Step 6: write contracts.json
  burn-lp.ts            → Step 7: LP burn
  check-balances.ts     → Step 8: verify token/LP balances
  check-pool-state.ts   → Step 8: verify pool initialization
```

---

## Troubleshooting

| Error | Cause | Fix |
|-------|-------|-----|
| `replacement transaction underpriced` | Stuck pending tx | Wait 1-2 min or send self-transfer |
| `LOK` on V3 mint | Pool not initialized | Fixed in script — `pool.initialize()` called first |
| V4 `execution reverted` | Sepolia PoolManager broken | Accept limitation; V4 works on mainnet |
| Keeper crashes (ETH < 0.1) | Insufficient gas | Fund keeper from Sepolia faucet |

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
```
