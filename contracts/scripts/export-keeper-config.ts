import { readFileSync, writeFileSync, existsSync } from "fs";
import { join } from "path";

interface ContractsFile {
  tokens: { btcBeta: string; usdtBeta: string; ethBeta: string };
  pools: {
    v2: Record<string, string>;
    v3: Record<string, string>;
    v4: Record<string, string>;
  };
}

interface KeeperV4Pool {
  currency0: string;
  currency1: string;
  fee: number;
  tick_spacing: number;
  hooks: string;
}

interface KeeperConfig {
  sqlite_path: string;
  api_port: number;
  binance_api_url: string;
  keeper_address: string;
  tokens: { btc_beta: string; eth_beta: string; usdt_beta: string };
  uniswap_v2: { factory: string; router: string; pools: Record<string, string> };
  uniswap_v3: { factory: string; quoter_v2: string; swap_router: string; pools: Record<string, string> };
  uniswap_v4: { pool_manager: string; quoter: string; swap_router: string; pools: Record<string, KeeperV4Pool> };
}

// Hardcoded Uniswap Sepolia addresses
const UNISWAP = {
  v2Factory: "0xF62c03CD08c05CfEC106c068a2A4aA3f34E6f8aA",
  v2Router: "0xeE567Fe1712Faf6149d80dA1E6934E354124CfE3",
  v3Factory: "0x0227628f3F023bb0B980b67D528571c95c6DaC1c",
  v3Quoter: "0xEd1f6473345F45C75F73595904aE21656d7c3b86",
  v3SwapRouter: "0x3bFA4769FB09eEfC5a80d6E87c3B9C650f7Ae48E",
  v4PoolManager: "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543",
  v4Quoter: "0x52f0A55671Be5e9F27b0eeB4de1D78898fdf5e0B",
  v4SwapRouter: "0x8F32a565C39e60fa7A0cb4C78d54373b485f9511",
};

// V4 poolKey ingredients for computing full pool config
const V4_POOL_KEYS: Record<string, { currency0: string; currency1: string }> = {
  btcUsdt: {
    currency0: "",
    currency1: "",
  },
  ethUsdt: {
    currency0: "",
    currency1: "",
  },
  ethBtc: {
    currency0: "",
    currency1: "",
  },
};

function loadContracts(): ContractsFile {
  const path = join(__dirname, "..", "..", "deploy", "contracts.json");
  if (!existsSync(path)) {
    throw new Error(`contracts.json not found at ${path}. Run export-config.ts first.`);
  }
  return JSON.parse(readFileSync(path, "utf-8"));
}

function main(): void {
  const contracts = loadContracts();
  const env = process.env;

  // Build V4 pool configs from token addresses
  const tokenAddrs = {
    btc: contracts.tokens.btcBeta.toLowerCase(),
    usdt: contracts.tokens.usdtBeta.toLowerCase(),
    eth: contracts.tokens.ethBeta.toLowerCase(),
  };

  const v4Pools: Record<string, KeeperV4Pool> = {
    btc_usdt: {
      currency0: contracts.tokens.btcBeta,
      currency1: contracts.tokens.usdtBeta,
      fee: 3000,
      tick_spacing: 60,
      hooks: "0x0000000000000000000000000000000000000000",
    },
    eth_usdt: {
      currency0: contracts.tokens.ethBeta,
      currency1: contracts.tokens.usdtBeta,
      fee: 3000,
      tick_spacing: 60,
      hooks: "0x0000000000000000000000000000000000000000",
    },
    eth_btc: {
      currency0: contracts.tokens.btcBeta,
      currency1: contracts.tokens.ethBeta,
      fee: 3000,
      tick_spacing: 60,
      hooks: "0x0000000000000000000000000000000000000000",
    },
  };

  const config: KeeperConfig = {
    sqlite_path: "/data/keeper.sqlite",
    api_port: 8080,
    binance_api_url: "https://api.binance.com",
    keeper_address: env.KEEPER_ADDR || "",
    tokens: {
      btc_beta: contracts.tokens.btcBeta,
      eth_beta: contracts.tokens.ethBeta,
      usdt_beta: contracts.tokens.usdtBeta,
    },
    uniswap_v2: {
      factory: UNISWAP.v2Factory,
      router: UNISWAP.v2Router,
      pools: {
        btc_usdt: contracts.pools.v2.btcUsdt || "",
        eth_usdt: contracts.pools.v2.ethUsdt || "",
        eth_btc: contracts.pools.v2.ethBtc || "",
      },
    },
    uniswap_v3: {
      factory: UNISWAP.v3Factory,
      quoter_v2: UNISWAP.v3Quoter,
      swap_router: UNISWAP.v3SwapRouter,
      pools: {
        btc_usdt: contracts.pools.v3.btcUsdt || "",
        eth_usdt: contracts.pools.v3.ethUsdt || "",
        eth_btc: contracts.pools.v3.ethBtc || "",
      },
    },
    uniswap_v4: {
      pool_manager: UNISWAP.v4PoolManager,
      quoter: UNISWAP.v4Quoter,
      swap_router: UNISWAP.v4SwapRouter,
      pools: v4Pools,
    },
  };

  const outputPath = join(__dirname, "..", "..", "deploy", "config.json");
  writeFileSync(outputPath, JSON.stringify(config, null, 2));
  console.log(`Keeper config written to: ${outputPath}`);
}

main();
