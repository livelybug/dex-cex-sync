# Simple DEX on Sepolia

A comprehensive decentralized exchange system built on the Sepolia testnet. This project features custom token issuance, multi-version Uniswap liquidity pools (V2, V3, and V4), a Go-based price synchronization keeper bot, and a React-based Web UI.

## Project Overview

The system maintains price parity between Uniswap pools and real-world Binance prices.
- **Tokens**: BTC-Beta, USDT-Beta, and ETH-Beta (all 18 decimals).
- **Price Synchronization**: A Keeper bot monitors price deviations and executes corrective swaps when the difference between Sepolia pools and Binance exceeds ±1%.
- **Multi-Version Pools**: Support for Uniswap V2 (manual trading), V3 (concentrated liquidity), and V4 (next-gen liquidity).
- **Web UI**: Provides real-time price charts, user balance tracking, and swap functionality.

## Architecture

The project consists of three main components managed via Docker Compose:
1. **Solidity Contracts**: ERC20 tokens and Uniswap pool management deployed using Hardhat.
2. **Keeper Bot**: A Go application that handles price monitoring, corrective swaps, and event indexing (using SQLite).
3. **Web UI**: A React application built with Vite, TypeScript, and ethers.js for interacting with the DEX.

## Environment Requirements

- Docker & Docker Compose
- Node.js 22+ (for contract deployment and local UI development)
- Go 1.22+ (for local keeper development)
- MetaMask browser extension
- Sepolia testnet ETH (at least 1 ETH recommended for gas)

## Quick Start

Follow these steps to deploy and run the system:

### 1. Clone the Repository
```bash
git clone <repository-url>
cd test-pro
```

### 2. Configure Environment Variables
Copy the example environment file and fill in your credentials:
```bash
cp deploy/.env.example deploy/.env
```
Edit `deploy/.env` with:
- `SEPOLIA_RPC_URL`: Your Sepolia provider URL (e.g., Infura/Alchemy).
- `SEPOLIA_WS_URL`: Your Sepolia WebSocket URL (for the Keeper bot).
- `PRIVATE_KEY`: Your deployment private key (without 0x prefix).

No `KEEPER_ADDR` is needed: the keeper address is derived from `PRIVATE_KEY` at runtime (see DEPLOYMENT.md §6). That one derived address is also the `owner()` of all three Beta tokens — it signs every correction swap and is the only account that can `mint()` — so it is the address to fund with Sepolia ETH. A `KEEPER_ADDR` line in a legacy `.env` points at an old, unused account; do not fund it.

### 3. Deploy Contracts
Install dependencies and run the deployment scripts:
```bash
cd contracts
npm install
npx hardhat run scripts/deploy.ts --network sepolia
```
After deployment, copy the generated `contracts.json` (found in `contracts/deploy/contracts.json`) to the `deploy/` directory if it hasn't been updated automatically.

### 4. Configure the Keeper
Ensure `deploy/config.json` contains the correct contract addresses exported from the deployment step.

### 5. Launch with Docker Compose
```bash
cd deploy
docker compose up -d --build
```

### 6. Access the Web UI
Open your browser and navigate to:
[http://localhost:3000](http://localhost:3000)

## Configuration

### Environment Variables (deploy/.env)
- `SEPOLIA_RPC_URL`: HTTP endpoint for blockchain interaction.
- `SEPOLIA_WS_URL`: WebSocket endpoint for real-time block monitoring.
- `PRIVATE_KEY`: The key used by the Keeper bot to sign corrective transactions.

### Keeper Configuration (deploy/config.json)
This file maps token symbols and Uniswap versions to their respective contract addresses. It is critical for the bot's ability to locate pools and execute swaps.

It also controls how often the Keeper checks prices (issue #53):
- `check_interval_blocks`: check interval in blocks (~12s per Sepolia block) for all pools. Defaults to `2` when omitted.
- `check_interval_overrides`: optional per-pool overrides keyed by `<version>_<pair>`. Valid keys: `v2_btc_usdt`, `v3_btc_usdt`, `v4_btc_usdt`, `v4_eth_usdt`, `v4_eth_btc`. Pools not listed use the global default.

Invalid values (≤ 0) or unknown pool names abort startup with an error naming the field. On blocks where no pool is due, the Keeper skips Binance polling, pool-price queries, and snapshots; V2 swap events from skipped blocks are backfilled by a range scan on the pool's next due block.

### Data Persistence
The Keeper bot uses a SQLite database to store price snapshots and transaction logs. This data is persisted in a Docker volume named `keeper-data`.

## Getting Sepolia ETH

The Keeper bot and deployment scripts require Sepolia ETH for transaction gas. Send it to the address derived from `PRIVATE_KEY` — current deployment: `0x338cC641Ef5c36B13A5425b25778E802b9cd51d3` (keeper signer, Beta-token owner, and the account used for manual pool manipulation; full registry in DEPLOYMENT.md "Deployed Addresses"). You can obtain test ETH from these faucets:
- [Sepolia Faucet by Alchemy](https://sepoliafaucet.com/)
- [Infura Sepolia Faucet](https://www.infura.io/faucet/sepolia)
- [Google Cloud Sepolia Faucet](https://cloud.google.com/application/web3/faucet/ethereum/sepolia)

## Contract Verification

Ensure that the token contracts match the expected behavior:
- **BTC-Beta**: 21,000,000 supply, 18 decimals.
- **USDT-Beta**: 1,000,000,000 supply, 18 decimals.
- **ETH-Beta**: 1,000,000,000 supply, 18 decimals.

## Troubleshooting

- **RPC/WebSocket Connection**: Ensure your provider keys are active and support the Sepolia network.
- **Insufficient ETH**: If the Keeper bot stops unexpectedly, check its logs for "insufficient funds" errors.
- **MetaMask Network**: Ensure your MetaMask is set to the Sepolia Test Network.
- **Docker Logs**: Use `docker compose logs -f` to monitor service health.

## Development

### Contracts
```bash
cd contracts
npx hardhat test # Run Hardhat tests
forge test       # Run Foundry tests
```

### Local Development (Recommended)

Use the provided startup scripts (run in separate terminals):

```bash
# Terminal 1 — Keeper Bot
./scripts/start-local.sh

# Terminal 2 — Web UI
./scripts/start-ui.sh
```

### Manual Start

If startup scripts don't work

#### Keeper Bot
```bash
cd keeper
source ../deploy/.env
export SEPOLIA_RPC_URL SEPOLIA_WS_URL PRIVATE_KEY
CONFIG_PATH=../deploy/config.json SQLITE_PATH=keeper/data/keeper.db go run ./cmd/keeper
```

#### Web UI
```bash
cd ui
npm install
npm run dev
```

### E2E Correction Test (live Sepolia)

A regression guard for the keeper's correction loop: the test manually shocks each monitored non-V2 pool (0.90× down, then 1.15× up) and verifies the keeper restores the price within ±1% of Binance inside a 5N-block window (N = the pool's `check_interval` override). Manual runs only — behind the `integration` build tag and an env gate, so the hermetic `go test ./...` suite is unaffected.

```bash
cd keeper

# Single pool, both directions
go test -tags integration ./e2e/ -run TestE2ECorrectionV3BTCUSDT -v -timeout 25m
go test -tags integration ./e2e/ -run TestE2ECorrectionV4BTCUSDT -v -timeout 25m

# Full run: v3_btc_usdt → v4_btc_usdt → v4_eth_usdt → v4_eth_btc, both directions each
go test -tags integration ./e2e/ -run TestE2ECorrectionFullRun -v -timeout 50m
```

Requirements:
- `SEPOLIA_RPC_URL` and `PRIVATE_KEY` (or a populated `deploy/.env`) — the key is the keeper EOA, which signs the shock swaps; the keeper signs the corrections.
- Keeper EOA holds ≥ 0.05 ETH for gas (≥ 0.1 ETH for the full run); the test fails fast below the floor.
- A keeper to correct the shock: the deployed one at `KEEPER_API_URL` (default the Cloudflare container) is used when healthy; if none is reachable, the harness builds and starts a local one from `deploy/config.json`. Force the local fallback with `KEEPER_API_URL=http://127.0.0.1:1`.

The first failure aborts the run (non-zero exit) and prints a per-block price trace plus the pool's correction log. Pre-flight checks, keeper health policy, and the known first-in-band limitation are documented in [`keeper/e2e/RUNBOOK.md`](keeper/e2e/RUNBOOK.md).

## Project Structure

```text
.
├── contracts/          # Solidity source, Hardhat scripts, and Foundry tests
├── keeper/             # Go source for the sync bot and API
├── ui/                 # React frontend source
├── deploy/             # Docker Compose and environment configuration
├── docs/               # Project documentation (PRD, PLAN, etc.)
├── scripts/            # Integration and verification scripts
└── README.md           # This file
```
