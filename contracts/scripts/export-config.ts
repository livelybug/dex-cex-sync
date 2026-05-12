import { readFileSync, existsSync, writeFileSync, mkdirSync } from "fs";
import { join } from "path";

interface TokensFile {
  tokens: {
    btcBeta: string;
    usdtBeta: string;
    ethBeta: string;
  };
}

interface PoolsFile {
  pools: {
    v2: Record<string, string>;
    v3: Record<string, string>;
    v4: Record<string, string>;
  };
}

interface ContractsOutput {
  tokens: {
    btcBeta: string;
    usdtBeta: string;
    ethBeta: string;
  };
  pools: {
    v2: Record<string, string>;
    v3: Record<string, string>;
    v4: Record<string, string>;
  };
  network: string;
}

function loadTokenAddresses(): { btc: string; usdt: string; eth: string } {
  const tokensPath = join(__dirname, "..", "tokens.json");
  if (existsSync(tokensPath)) {
    const data = JSON.parse(readFileSync(tokensPath, "utf-8")) as TokensFile;
    return {
      btc: data.tokens.btcBeta,
      usdt: data.tokens.usdtBeta,
      eth: data.tokens.ethBeta,
    };
  }

  const btc = process.env.BTC_BETA_ADDR;
  const usdt = process.env.USDT_BETA_ADDR;
  const eth = process.env.ETH_BETA_ADDR;

  if (!btc || !usdt || !eth) {
    throw new Error(
      "Token addresses not found. Set BTC_BETA_ADDR, USDT_BETA_ADDR, ETH_BETA_ADDR env vars or provide tokens.json"
    );
  }

  return { btc, usdt, eth };
}

function loadPoolAddresses(): PoolsFile["pools"] {
  const poolsPath = join(__dirname, "..", "pools.json");
  if (existsSync(poolsPath)) {
    const data = JSON.parse(readFileSync(poolsPath, "utf-8")) as PoolsFile;
    return data.pools;
  }
  return { v2: {}, v3: {}, v4: {} };
}

async function main(): Promise<void> {
  console.log("Exporting contracts configuration...");

  const tokens = loadTokenAddresses();
  const pools = loadPoolAddresses();
  const network = process.env.HARDHAT_NETWORK || process.env.NETWORK || "sepolia";

  // Override pool addresses from env vars if provided
  if (process.env.V2_BTCUSDT) pools.v2["btcUsdt"] = process.env.V2_BTCUSDT;
  if (process.env.V2_ETHUSDT) pools.v2["ethUsdt"] = process.env.V2_ETHUSDT;
  if (process.env.V2_ETHBTC) pools.v2["ethBtc"] = process.env.V2_ETHBTC;
  if (process.env.V3_BTCUSDT) pools.v3["btcUsdt"] = process.env.V3_BTCUSDT;
  if (process.env.V3_ETHUSDT) pools.v3["ethUsdt"] = process.env.V3_ETHUSDT;
  if (process.env.V3_ETHBTC) pools.v3["ethBtc"] = process.env.V3_ETHBTC;
  if (process.env.V4_BTCUSDT) pools.v4["btcUsdt"] = process.env.V4_BTCUSDT;
  if (process.env.V4_ETHUSDT) pools.v4["ethUsdt"] = process.env.V4_ETHUSDT;
  if (process.env.V4_ETHBTC) pools.v4["ethBtc"] = process.env.V4_ETHBTC;

  const output: ContractsOutput = {
    tokens: {
      btcBeta: tokens.btc,
      usdtBeta: tokens.usdt,
      ethBeta: tokens.eth,
    },
    pools,
    network,
  };

  // Write to repo root: deploy/contracts.json
  const worktreeRoot = join(__dirname, "..", "..");
  const deployDir = join(worktreeRoot, "deploy");

  if (!existsSync(deployDir)) {
    mkdirSync(deployDir, { recursive: true });
  }

  const outputPath = join(deployDir, "contracts.json");
  writeFileSync(outputPath, JSON.stringify(output, null, 2));

  console.log(`Contracts configuration exported to: ${outputPath}`);
  console.log(JSON.stringify(output, null, 2));
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
