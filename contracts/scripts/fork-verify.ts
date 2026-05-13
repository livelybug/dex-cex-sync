import { ethers } from "hardhat";

// ---------------------------------------------------------------------------
// Configuration (overridable via env)
// ---------------------------------------------------------------------------

const V3_FACTORY =
  process.env.V3_FACTORY || "0x0227628f3F023bb0B980b67D528571c95c6DaC1c";
const V4_POOL_MANAGER =
  process.env.V4_POOL_MANAGER || "0x1aA6C489651284E92a7a26288cB781Ed94489327";

const BTC_ADDR = process.env.BTC_BETA_ADDR || "";
const USDT_ADDR = process.env.USDT_BETA_ADDR || "";
const ETH_ADDR = process.env.ETH_BETA_ADDR || "";

const THRESHOLD_PCT = parseFloat(process.env.THRESHOLD_PCT || "1.0");

// ---------------------------------------------------------------------------
// ABIs
// ---------------------------------------------------------------------------

const V3_POOL_ABI = [
  "function slot0() external view returns (uint160 sqrtPriceX96, int24 tick, uint16 observationIndex, uint16 observationCardinality, uint16 observationCardinalityNext, uint8 feeProtocol, bool unlocked)",
  "function token0() external view returns (address)",
  "function token1() external view returns (address)",
];

const V3_FACTORY_ABI = [
  "function getPool(address tokenA, address tokenB, uint24 fee) external view returns (address pool)",
];

const V4_POOL_MANAGER_ABI = [
  "function getSlot0((address currency0, address currency1, uint24 fee, int24 tickSpacing, address hooks) key) external view returns (uint160 sqrtPriceX96, int24 tick, uint24 protocolFee, uint24 lpFee)",
];

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface CheckResult {
  label: string;
  version: string;
  poolAddress: string;
  chainPrice: number;
  binancePrice: number;
  deviationPct: number;
  passed: boolean;
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

async function fetchBinancePrice(symbol: string): Promise<number> {
  const url = `https://api.binance.com/api/v3/ticker/price?symbol=${symbol}`;
  const res = await fetch(url);
  const data = (await res.json()) as { price: string };
  return parseFloat(data.price);
}

function sqrtPriceX96ToPrice(
  sqrtPriceX96: bigint,
  decimals0: number,
  decimals1: number
): number {
  const Q96 = BigInt(2) ** BigInt(96);
  const ratio = Number(sqrtPriceX96) / Number(Q96);
  const price = ratio * ratio;
  return price * 10 ** (decimals1 - decimals0);
}

// ---------------------------------------------------------------------------
// Main
// ---------------------------------------------------------------------------

async function main(): Promise<void> {
  const [signer] = await ethers.getSigners();
  console.log("Verifying pool prices post-correction...\n");

  // Fetch Binance reference prices
  const [btcPrice, ethPrice] = await Promise.all([
    fetchBinancePrice("BTCUSDT"),
    fetchBinancePrice("ETHUSDT"),
  ]);
  const ethBtcPrice = btcPrice > 0 ? ethPrice / btcPrice : 0;
  console.log("Binance reference prices:");
  console.log(`  BTC/USDT = ${btcPrice}`);
  console.log(`  ETH/USDT = ${ethPrice}`);
  console.log(`  ETH/BTC  = ${ethBtcPrice.toFixed(8)}\n`);

  const results: CheckResult[] = [];
  const v3Factory = new ethers.Contract(V3_FACTORY, V3_FACTORY_ABI, signer);

  // Check V3 pools
  const v3Pairs: {
    label: string;
    tokenA: string;
    tokenB: string;
    refPrice: number;
  }[] = [];

  if (BTC_ADDR && USDT_ADDR) {
    v3Pairs.push({
      label: "BTC/USDT (V3)",
      tokenA: BTC_ADDR,
      tokenB: USDT_ADDR,
      refPrice: btcPrice,
    });
  }
  if (ETH_ADDR && USDT_ADDR) {
    v3Pairs.push({
      label: "ETH/USDT (V3)",
      tokenA: ETH_ADDR,
      tokenB: USDT_ADDR,
      refPrice: ethPrice,
    });
  }
  if (ETH_ADDR && BTC_ADDR) {
    v3Pairs.push({
      label: "ETH/BTC (V3)",
      tokenA: ETH_ADDR,
      tokenB: BTC_ADDR,
      refPrice: ethBtcPrice,
    });
  }

  for (const pair of v3Pairs) {
    const poolAddr = await v3Factory.getPool(pair.tokenA, pair.tokenB, 3000);
    if (poolAddr === ethers.ZeroAddress) {
      console.log(`  ${pair.label}: pool not found, skipping`);
      continue;
    }

    const pool = new ethers.Contract(poolAddr, V3_POOL_ABI, signer);
    const [slot0, token0, token1] = await Promise.all([
      pool.slot0(),
      pool.token0(),
      pool.token1(),
    ]);

    const sqrtPriceX96 = slot0.sqrtPriceX96 as bigint;
    const isToken0Base = token0.toLowerCase() === pair.tokenA.toLowerCase();
    const price = sqrtPriceX96ToPrice(
      sqrtPriceX96,
      isToken0Base ? 18 : 6,
      isToken0Base ? 6 : 18
    );
    const deviation =
      pair.refPrice > 0
        ? Math.abs((price - pair.refPrice) / pair.refPrice)
        : 0;
    const passed = deviation <= THRESHOLD_PCT / 100;

    results.push({
      label: pair.label,
      version: "V3",
      poolAddress: poolAddr,
      chainPrice: price,
      binancePrice: pair.refPrice,
      deviationPct: deviation * 100,
      passed,
    });

    console.log(
      `  ${pair.label}: chain=${price.toFixed(4)} ref=${pair.refPrice.toFixed(4)} dev=${(deviation * 100).toFixed(4)}% ${passed ? "PASS" : "FAIL"}`
    );
  }

  // Check V4 pools
  const v4Pairs: {
    label: string;
    tokenA: string;
    tokenB: string;
    refPrice: number;
  }[] = [];

  if (BTC_ADDR && USDT_ADDR) {
    v4Pairs.push({
      label: "BTC/USDT (V4)",
      tokenA: BTC_ADDR,
      tokenB: USDT_ADDR,
      refPrice: btcPrice,
    });
  }
  if (ETH_ADDR && USDT_ADDR) {
    v4Pairs.push({
      label: "ETH/USDT (V4)",
      tokenA: ETH_ADDR,
      tokenB: USDT_ADDR,
      refPrice: ethPrice,
    });
  }
  if (ETH_ADDR && BTC_ADDR) {
    v4Pairs.push({
      label: "ETH/BTC (V4)",
      tokenA: ETH_ADDR,
      tokenB: BTC_ADDR,
      refPrice: ethBtcPrice,
    });
  }

  try {
    const v4Manager = new ethers.Contract(
      V4_POOL_MANAGER,
      V4_POOL_MANAGER_ABI,
      signer
    );

    for (const pair of v4Pairs) {
      const sorted =
        pair.tokenA.toLowerCase() < pair.tokenB.toLowerCase()
          ? { c0: pair.tokenA, c1: pair.tokenB }
          : { c0: pair.tokenB, c1: pair.tokenA };
      const poolKey = {
        currency0: sorted.c0,
        currency1: sorted.c1,
        fee: 3000,
        tickSpacing: 60,
        hooks: ethers.ZeroAddress,
      };

      try {
        const slot0 = await v4Manager.getSlot0(poolKey);
        const sqrtPriceX96 = slot0.sqrtPriceX96 as bigint;
        const isToken0Base =
          sorted.c0.toLowerCase() === pair.tokenA.toLowerCase();
        const price = sqrtPriceX96ToPrice(
          sqrtPriceX96,
          isToken0Base ? 18 : 6,
          isToken0Base ? 6 : 18
        );
        const deviation =
          pair.refPrice > 0
            ? Math.abs((price - pair.refPrice) / pair.refPrice)
            : 0;
        const passed = deviation <= THRESHOLD_PCT / 100;

        results.push({
          label: pair.label,
          version: "V4",
          poolAddress: "N/A (PoolManager)",
          chainPrice: price,
          binancePrice: pair.refPrice,
          deviationPct: deviation * 100,
          passed,
        });

        console.log(
          `  ${pair.label}: chain=${price.toFixed(4)} ref=${pair.refPrice.toFixed(4)} dev=${(deviation * 100).toFixed(4)}% ${passed ? "PASS" : "FAIL"}`
        );
      } catch (err: unknown) {
        const msg = err instanceof Error ? err.message : String(err);
        console.log(`  ${pair.label}: query failed: ${msg}`);
      }
    }
  } catch {
    console.log("  V4 PoolManager not available on this fork");
  }

  // Summary
  console.log("\n========== Verification Summary ==========");
  const passedCount = results.filter((r) => r.passed).length;
  const failedCount = results.filter((r) => !r.passed).length;
  console.log(
    `  Checked: ${results.length}, Passed: ${passedCount}, Failed: ${failedCount}`
  );

  if (failedCount > 0) {
    console.log("\nFailed pools:");
    for (const r of results.filter((r) => !r.passed)) {
      console.log(
        `  ${r.label}: deviation ${r.deviationPct.toFixed(4)}% exceeds threshold ${THRESHOLD_PCT}%`
      );
    }
    process.exitCode = 1;
  } else {
    console.log("All pools within threshold. Verification PASSED.");
  }
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
