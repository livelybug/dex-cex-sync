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

interface V4PoolKey {
  currency0: string;
  currency1: string;
  fee: number;
  tick_spacing: number;
  hooks: string;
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
    v4: Record<string, V4PoolKey>;
  };
  contracts: {
    v2Factory: string;
    v2Router: string;
    v3Factory: string;
    v3Quoter: string;
    v3SwapRouter: string;
    v4PoolManager: string;
    v4Quoter: string;
    v4SwapRouter: string;
  };
  network: string;
}

const UNISWAP_SEPOLIA = {
  v2Factory: "0xF62c03E08ada871A0bEb309762E260a7a6a880E6",
  v2Router: "0xeE567Fe1712Faf6149d80dA1E6934E354124CfE3",
  v3Factory: "0x0227628f3F023bb0B980b67D528571c95c6DaC1c",
  v3Quoter: "0xEd1f6473345F45b75F8179591dd5bA1888cf2FB3",
  v3SwapRouter: "0x3bFA4769FB09eEfC5a80d6E87c3B9C650f7Ae48E",
  v4PoolManager: "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543",
  v4Quoter: "0x61b3f2011a92d183c7dbadbda940a7555ccf9227",
  v4SwapRouter: "0x8F32a565C39e60fa7A0cb4C78d54373b485f9511",
};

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

  const v4Pools: Record<string, V4PoolKey> = {
    btcUsdt: {
      currency0: tokens.btc,
      currency1: tokens.usdt,
      fee: 3000,
      tick_spacing: 60,
      hooks: "0x0000000000000000000000000000000000000000",
    },
    ethUsdt: {
      currency0: tokens.eth,
      currency1: tokens.usdt,
      fee: 3000,
      tick_spacing: 60,
      hooks: "0x0000000000000000000000000000000000000000",
    },
    ethBtc: {
      currency0: tokens.btc,
      currency1: tokens.eth,
      fee: 3000,
      tick_spacing: 60,
      hooks: "0x0000000000000000000000000000000000000000",
    },
  };

  const output: ContractsOutput = {
    tokens: {
      btcBeta: tokens.btc,
      usdtBeta: tokens.usdt,
      ethBeta: tokens.eth,
    },
    pools: {
      v2: pools.v2,
      v3: pools.v3,
      v4: v4Pools,
    },
    contracts: {
      v2Factory: UNISWAP_SEPOLIA.v2Factory,
      v2Router: UNISWAP_SEPOLIA.v2Router,
      v3Factory: UNISWAP_SEPOLIA.v3Factory,
      v3Quoter: UNISWAP_SEPOLIA.v3Quoter,
      v3SwapRouter: UNISWAP_SEPOLIA.v3SwapRouter,
      v4PoolManager: UNISWAP_SEPOLIA.v4PoolManager,
      v4Quoter: UNISWAP_SEPOLIA.v4Quoter,
      v4SwapRouter: UNISWAP_SEPOLIA.v4SwapRouter,
    },
    network,
  };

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
