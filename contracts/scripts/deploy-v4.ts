import { ethers } from "hardhat";
import { readFileSync, writeFileSync } from "fs";
import { join } from "path";

const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";

function sortTokens(a: string, b: string): { token0: string; token1: string } {
  return a.toLowerCase() < b.toLowerCase()
    ? { token0: a, token1: b }
    : { token0: b, token1: a };
}

function priceToSqrtPriceX96(price: number): bigint {
  const sqrtPrice = Math.sqrt(price);
  return BigInt(Math.floor(sqrtPrice * 2 ** 96));
}

async function getBinancePrice(symbol: string): Promise<number> {
  try {
    const url = `https://api.binance.com/api/v3/ticker/price?symbol=${symbol}`;
    const res = await fetch(url);
    const data = (await res.json()) as { price: string };
    return parseFloat(data.price);
  } catch {
    return 0;
  }
}

async function main() {
  const [deployer] = await ethers.getSigners();
  console.log("Deployer:", deployer.address);

  // Load tokens
  const tokensPath = join(__dirname, "..", "tokens.json");
  const tokens = JSON.parse(readFileSync(tokensPath, "utf-8")).tokens;
  const btc = tokens.btcBeta;
  const usdt = tokens.usdtBeta;
  const eth = tokens.ethBeta;

  // Get Binance prices
  const btcPrice = await getBinancePrice("BTCUSDT");
  const ethPrice = await getBinancePrice("ETHUSDT");
  console.log(`\nBinance: BTC=${btcPrice}, ETH=${ethPrice}`);

  // Deploy V4Initializer
  console.log("\nDeploying V4Initializer...");
  const factory = await ethers.getContractFactory("V4Initializer");
  const initializer = await factory.deploy(V4_POOL_MANAGER);
  await initializer.waitForDeployment();
  const initAddr = await initializer.getAddress();
  console.log(`  Deployed: ${initAddr}`);

  // V4 PoolManager ABI: V4 has NO getPool. Use getSlot0 for pool existence check.
  const pmAbi = ["function getSlot0(bytes32) view returns (uint160 sqrtPriceX96, int24 tick, uint24, uint24)"];
  const pm = new ethers.Contract(V4_POOL_MANAGER, pmAbi, deployer);

  // Pairs
  const pairs: Array<{label: string; t0: string; t1: string; price: number}> = [
    { label: "BTCB/USDTB", t0: btc, t1: usdt, price: btcPrice },
    { label: "ETHB/USDTB", t0: eth, t1: usdt, price: ethPrice },
    { label: "ETHB/BTCB", t0: eth, t1: btc, price: btcPrice > 0 ? ethPrice / btcPrice : 0 },
  ];

  const v4Addrs: Record<string, string> = {};
  const fee = 3000;
  const tickSpacing = 60;

  for (const pair of pairs) {
    console.log(`\n--- ${pair.label} (V4) ---`);
    const { token0, token1 } = sortTokens(pair.t0, pair.t1);

    // If sortTokens reordered tokens, invert the price to match the correct
    // token0/token1 ordering. Mirrors the pattern from deploy-pools.ts:357.
    const token0IsT0 = pair.t0.toLowerCase() === token0.toLowerCase();
    const actualPrice = token0IsT0
      ? pair.price
      : (pair.price > 0 ? 1 / pair.price : 0);

    const poolId = ethers.keccak256(
      ethers.AbiCoder.defaultAbiCoder().encode(
        ["address","address","uint24","int24","address"],
        [token0, token1, fee, tickSpacing, ethers.ZeroAddress]
      )
    );
    const key = pair.label.replace("/","").toLowerCase();

    const sqrtPriceX96 = actualPrice > 0
      ? priceToSqrtPriceX96(actualPrice)
      : BigInt("79228162514264337593543950336");

    try {
      console.log(`  Initializing (sqrtPriceX96=${sqrtPriceX96})...`);
      const tx = await initializer.initializePool(token0, token1, fee, tickSpacing, sqrtPriceX96);
      await tx.wait();
      console.log(`  ✅ Initialized. Tx: ${tx.hash}`);
      v4Addrs[key] = poolId;
    } catch (e: any) {
      const msg = e instanceof Error ? e.message : String(e);
      // PoolAlreadyInitialized — already done in previous deployment
      if (msg.includes("7983c051") || msg.includes("PoolAlreadyInitialized")) {
        console.log(`  ✅ Already initialized.`);
        v4Addrs[key] = poolId;
      } else {
        console.error(`  ❌ Failed: ${msg.substring(0, 200)}`);
      }
    }
  }

  // Save pools.json
  console.log("\n=== V4 Pools ===");
  for (const [k, v] of Object.entries(v4Addrs)) {
    console.log(`  ${k}: ${v}`);
  }

  const poolsPath = join(__dirname, "..", "pools.json");
  const existing = JSON.parse(readFileSync(poolsPath, "utf-8"));
  existing.pools.v4 = v4Addrs;
  writeFileSync(poolsPath, JSON.stringify(existing, null, 2));
  console.log(`\nUpdated: ${poolsPath}`);
}

main().catch((e) => { console.error(e); process.exitCode = 1; });
