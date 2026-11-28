import { ethers } from "hardhat";
// Pull in the hardhat-ethers type augmentation so this file also typechecks
// standalone (without hardhat.config.ts in the tsc program)
import "@nomicfoundation/hardhat-ethers";
import type { Signer, Contract } from "ethers";
import { readFileSync } from "fs";
import { join } from "path";
import { readLiquidity, readSlot0 } from "./v4-fork-harness";
import { loadPools, type PoolEntry } from "./v4-pools";

// One-time repair for the two V4 pools stranded far above the Binance price
// (issue #64). Root cause (Swap-event scan, 2026-11-28): escalating Universal
// Router buys signed by the keeper EOA — the last one paid 74,792,306 USDTB
// for 0.000081 BTCB — walked btc_usdt up to tick 341657 (6.87e14 USDT/BTC);
// eth_usdt sat +36%. At a runaway price the liquidity-derived input-side
// reserve is dust, so the keeper's 10% cap is below the search floor and no
// correction can even probe, let alone land — and for deviations > ~21% a
// 10%-of-depth cap can never land ±1% in one swap anyway (it needs 16.75% of
// depth for the +36% pool). So, like the #63 V3 rescue, the landing swap must
// be UNCAPPED and run off-chain:
//
//   1. read slot0 + liquidity via extsload (draft-era PoolManager has no
//      getters); skip pools already within ±1% (idempotent re-runs);
//   2. bisection-search the draft V4 quoter (eth_call, free) for the base
//      sell whose ε-probe marginal price — the post-swap pool price, the same
//      derivation keeper/internal/chain/v4.go uses for its quotes — lands on
//      the Binance price;
//   3. executeSwap through the recorded V4SwapRouter (owner-only; NEGATIVE
//      amountSpecified = exact-input on this draft bytecode, issue #16),
//      then re-read state and verify: price within ±1% AND liquidity
//      unchanged — the pools keep their full-range positions (±887220,
//      seed-v4-liquidity.ts), only the price was ever broken.
//
// Unlike the #63 V3 rescue there is no band mint and no post-landing mint:
// both pools already hold their full-range seed positions (L matches the
// pinned seed values), so landing the price restores sane depth by itself.

const PAIRS_TO_RESCUE = ["btcUsdt", "ethUsdt"];

const BINANCE_SYMBOL: Record<string, string> = {
  BTCB: "BTCUSDT",
  ETHB: "ETHUSDT",
};

// TickMath.MIN_SQRT_RATIO + 1: the price limit for a currency0->currency1
// sell (zeroForOne=true), mirroring the keeper's ExecuteSwap packing.
const MIN_SQRT_RATIO_PLUS_1 = 4295128740n;

const PM_ABI = ["function extsload(bytes32 slot) external view returns (bytes32)"];

const QUOTER_ABI = [
  "function quoteExactInputSingle(((address currency0,address currency1,uint24 fee,int24 tickSpacing,address hooks) poolKey,bool zeroForOne,uint128 exactAmount,bytes hookData)) returns (uint256 amountOut, uint256 gasEstimate)",
];

const SWAP_ROUTER_ABI = [
  "function owner() external view returns (address)",
  "function executeSwap((address currency0,address currency1,uint24 fee,int24 tickSpacing,address hooks) key, bool zeroForOne, int256 amountSpecified, uint160 sqrtPriceLimitX96, uint256 amountOutMinimum) external returns (int256 delta)",
];

const ERC20_ABI = [
  "function approve(address spender, uint256 amount) external returns (bool)",
  "function allowance(address owner, address spender) external view returns (uint256)",
  "function balanceOf(address account) external view returns (uint256)",
];

// price1Per0 (currency1 per currency0 — USDT per base here) from sqrtPriceX96.
function priceFromSqrt(sqrtPriceX96: bigint): number {
  return Number(sqrtPriceX96 * sqrtPriceX96) / 2 ** 192;
}

async function getBinancePrice(symbol: string): Promise<number> {
  const url = `https://api.binance.com/api/v3/ticker/price?symbol=${symbol}`;
  const res = await fetch(url);
  const data = (await res.json()) as { price: string };
  return parseFloat(data.price);
}

async function ensureApproval(
  tokenAddr: string,
  owner: string,
  spender: string,
  amount: bigint,
  signer: Signer
): Promise<void> {
  const token = new ethers.Contract(tokenAddr, ERC20_ABI, signer.provider);
  const current = await token.allowance(owner, spender);
  if (current >= amount) return;
  const tokenWritable = new ethers.Contract(tokenAddr, ERC20_ABI, signer);
  await (await tokenWritable.approve(spender, amount)).wait();
}

async function rescuePool(
  pool: PoolEntry,
  pm: Contract,
  quoter: Contract,
  router: Contract,
  signer: Signer
): Promise<boolean> {
  const me = await signer.getAddress();
  console.log(`\n=== ${pool.name} (${pool.label}) ===`);
  if (pool.symbol1 !== "USDTB") {
    console.log(`  quote side is ${pool.symbol1}, not USDTB — outside this script's scope; skipping`);
    return false;
  }

  const sqrtNow = await readSlot0(pm, pool.poolId);
  const liqBefore = await readLiquidity(pm, pool.poolId);
  const price = priceFromSqrt(sqrtNow);
  const target = await getBinancePrice(BINANCE_SYMBOL[pool.symbol0]);
  const deviation = (price / target - 1) * 100;
  console.log(
    `  Before: tick-price=${price.toPrecision(6)} target(Binance ${BINANCE_SYMBOL[pool.symbol0]})=${target} deviation=${deviation.toFixed(2)}% liquidity=${liqBefore}`
  );

  if (liqBefore === 0n) {
    console.log("  liquidity is ZERO — pool is unseeded, not runaway; run npm run seed-v4-liquidity instead");
    return false;
  }
  if (Math.abs(deviation) <= 1) {
    console.log("  already within ±1% of target; nothing to do");
    return true;
  }
  if (price < target) {
    console.log("  pool is UNDER target — this script only sells base (overpriced pools); skipping");
    return false;
  }

  // Draft quoter returns only (amountOut, gasEstimate) — no post-swap price —
  // so the landed price comes from the ε-probe marginal, exactly like the
  // keeper's QuoteSwap: marginal(out per in) after a base sell IS the pool's
  // post-swap quote-per-base price.
  const quote = async (amountIn: bigint): Promise<bigint> => {
    const [amountOut] = await quoter.quoteExactInputSingle.staticCall({
      poolKey: {
        currency0: pool.key.currency0,
        currency1: pool.key.currency1,
        fee: pool.key.fee,
        tickSpacing: pool.key.tickSpacing,
        hooks: pool.key.hooks,
      },
      zeroForOne: true,
      exactAmount: amountIn,
      hookData: "0x",
    });
    return amountOut;
  };
  const priceAfter = async (amountIn: bigint): Promise<number> => {
    let epsilon = amountIn >> 12n;
    if (epsilon === 0n) epsilon = 1n;
    const out = await quote(amountIn);
    const outProbe = await quote(amountIn + epsilon);
    return Number(outProbe - out) / Number(epsilon);
  };

  const base = new ethers.Contract(pool.key.currency0, ERC20_ABI, signer.provider);
  const wallet = await base.balanceOf(me);

  let amountIn: bigint;
  let quotedOut: bigint;
  const lo = 10n ** 12n; // search-floor-sized dust
  // Upper bracket: 2x the closed-form full-range landing amount
  // L*(1/sqrt(target) - 1/sqrt(price)), capped at the wallet balance. Floats
  // are fine here — this only brackets the bisection, which then converges on
  // quoter answers; the margin keeps the oversized-quote regime (where the
  // draft quoter clamps at the pool's balance) out of the probe range.
  const landing = Number(liqBefore) * (1 / Math.sqrt(target) - 1 / Math.sqrt(price));
  const hi = wallet < BigInt(Math.floor(landing * 2)) ? wallet : BigInt(Math.floor(landing * 2));
  const pLo = await priceAfter(lo);
  const pHi = await priceAfter(hi);
  console.log(
    `  Bracket: sell ${ethers.formatUnits(lo, 18)} ${pool.symbol0} -> lands ${pLo}, sell ${ethers.formatUnits(hi, 18)} -> lands ${pHi}`
  );

  if (pLo >= target && pHi <= target) {
    // priceAfter is monotone decreasing in amountIn (selling base pushes the
    // price down); bisect toward the target.
    let a = lo;
    let b = hi;
    for (let i = 0; i < 80; i++) {
      const mid = (a + b) / 2n;
      if ((await priceAfter(mid)) > target) a = mid;
      else b = mid;
    }
    amountIn = b;
    const landed = await priceAfter(amountIn);
    const landedDev = (landed / target - 1) * 100;
    quotedOut = await quote(amountIn);
    console.log(
      `  Landing swap: sell ${ethers.formatUnits(amountIn, 18)} ${pool.symbol0} -> ${ethers.formatUnits(quotedOut, 18)} ${pool.symbol1}, lands ${landed.toPrecision(6)} (deviation ${landedDev.toFixed(3)}%)`
    );
    if (Math.abs(landedDev) > 1) {
      console.log(`  landed deviation ${landedDev.toFixed(3)}% exceeds ±1%; aborting before swap`);
      return false;
    }
  } else {
    // Quoter-saturation fallback (the btc_usdt runaway shape): once the input
    // dwarfs the dust-side reserve, the draft quoter returns "roughly the
    // pool's entire balance" for every size, so its ε-marginal is noise and
    // the bracket check above refuses. Size the swap from the on-chain state
    // instead: full-range exact input L*2^96*(1/s_target - 1/s_now), scaled by
    // 1/0.997 so the 0.3% lp fee still lands the TRUE price on target (the
    // same fee offset that made the eth_usdt bisection land +0.304%). The
    // on-chain slot0 re-read after the swap is the real verification.
    const Q96 = 1n << 96n;
    const sTarget = BigInt(Math.floor(Math.sqrt(target) * 2 ** 96));
    amountIn = (liqBefore * Q96 * (sqrtNow - sTarget)) / (sTarget * sqrtNow);
    amountIn = (amountIn * 10000n) / 9970n;
    quotedOut = await quote(amountIn);
    console.log(
      `  Bracket unusable (quoter saturated at the pool's ${pool.symbol1} claim); closed-form sizing: sell ${ethers.formatUnits(amountIn, 18)} ${pool.symbol0} (quote says out ${ethers.formatUnits(quotedOut, 18)} ${pool.symbol1})`
    );
  }
  if (amountIn <= 0n || amountIn > wallet) {
    console.log(
      `  sized amount ${amountIn} is not tradable from a wallet holding ${wallet}; aborting before swap`
    );
    return false;
  }

  const routerAddr = await router.getAddress();
  await ensureApproval(pool.key.currency0, me, routerAddr, amountIn, signer);
  const tx = await router.executeSwap(
    [pool.key.currency0, pool.key.currency1, pool.key.fee, pool.key.tickSpacing, pool.key.hooks],
    true, // sell base (zeroForOne)
    -amountIn, // draft bytecode: NEGATIVE amountSpecified = exact-input (#16)
    MIN_SQRT_RATIO_PLUS_1,
    (quotedOut * 98n) / 100n
  );
  const rc = await tx.wait();
  console.log(`  Swap sent. Tx: ${rc.hash} (gas used ${rc.gasUsed})`);

  const sqrtAfter = await readSlot0(pm, pool.poolId);
  const liqAfter = await readLiquidity(pm, pool.poolId);
  const afterPrice = priceFromSqrt(sqrtAfter);
  const afterDev = (afterPrice / target - 1) * 100;
  console.log(
    `  After: tick-price=${afterPrice.toPrecision(6)} deviation=${afterDev.toFixed(3)}% liquidity=${liqAfter}`
  );
  if (Math.abs(afterDev) > 1) {
    console.log(`  post-swap deviation ${afterDev.toFixed(3)}% still exceeds ±1%`);
    return false;
  }
  if (liqAfter !== liqBefore) {
    console.log(`  liquidity changed ${liqBefore} -> ${liqAfter}; expected untouched full-range position`);
    return false;
  }
  console.log("  full-range liquidity intact; landed within ±1%");
  return true;
}

async function main(): Promise<void> {
  const [signer] = await ethers.getSigners();
  const me = await signer.getAddress();
  console.log("Rescue signer:", me);

  const cfg = JSON.parse(
    readFileSync(join(__dirname, "..", "..", "deploy", "contracts.json"), "utf-8")
  ).contracts;
  const pm = new ethers.Contract(cfg.v4PoolManager, PM_ABI, ethers.provider);
  const quoter = new ethers.Contract(cfg.v4Quoter, QUOTER_ABI, ethers.provider);
  const router = new ethers.Contract(cfg.v4SwapRouter, SWAP_ROUTER_ABI, signer);

  // executeSwap is owner-only (V4RouterBase); refuse to run as anyone else.
  const owner = await router.owner();
  if (owner.toLowerCase() !== me.toLowerCase()) {
    throw new Error(`router owner ${owner} != signer ${me}; aborting`);
  }

  const pools = loadPools().filter((p) => PAIRS_TO_RESCUE.includes(p.name));
  if (pools.length !== PAIRS_TO_RESCUE.length) {
    throw new Error(
      `expected pools ${PAIRS_TO_RESCUE.join(", ")} in pools.json, found ${pools.map((p) => p.name).join(", ")}`
    );
  }

  let allOk = true;
  for (const pool of pools) {
    const ok = await rescuePool(pool, pm, quoter, router, signer);
    allOk = allOk && ok;
  }
  console.log(allOk ? "\nRESCUE-V4-OK" : "\nRESCUE-V4-INCOMPLETE");
  if (!allOk) process.exitCode = 1;
}

main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
