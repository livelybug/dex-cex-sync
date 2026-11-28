import { ethers } from "hardhat";
// Pull in the hardhat-ethers type augmentation so this file also typechecks
// standalone (without hardhat.config.ts in the tsc program)
import "@nomicfoundation/hardhat-ethers";
import type { Signer } from "ethers";

// One-time repair for the btc_usdt V3 pool stranded at the price floor
// (issue #63): its Oct-minted ±20% band [67.3k, 96.9k] sits entirely above
// the Binance reference, so no swap can land within ±1% of target and the
// keeper (correctly) refuses to fire — the Part-1 balanceOf fallback unblocks
// the depth read, but landing is geometrically impossible while the only
// liquidity lives above the target. This script:
//
//   1. mints a ±20% band around the Binance price (0.01 BTC desired). With
//      the pool at the floor, price < band, so the mint deposits token0 only
//      with a healthy L (~1e19). A full-range mint is impossible here: at the
//      floor it is ~all token0 with L = amount0·sA/2^96 < 1 wei → the pool
//      reverts on zero liquidity (full range only becomes capital-efficient
//      once the price sits inside it).
//   2. bisection-searches QuoterV2 (eth_call, free) for the USDT buy that
//      lands the pool at the Binance price, then swaps — uncapped, because
//      the pool's idle-USDT balance (162) would cap the keeper at 16 USDT.
//      Crossing the empty gap below the band costs ~zero, so the swap pays
//      only for the band's BTC between entry and target.
//   3. mints the full-range position (0.01 BTC + 2000 USDT desired — the
//      deploy-pools.ts LIQ_AMOUNTS scale) at the landed price, where it
//      deposits both sides (~equal value), so the price can never leave the
//      range again (the Part-2 policy).
//
// The stale ±20% position is left untouched one band above; it is ordinary
// liquidity if the price ever trades up into it.

const POOL = "0xe2F57390C759065159DA0fe8391C0c88964C8085";
const TOKEN0 = "0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B"; // BTCB (sorts low)
const TOKEN1 = "0x921368666E8BeaD92fE8548C1F95004e3f1AF07e"; // USDTB
const POSITION_MANAGER = "0x1238536071E1c677A632429e3655c799b22cDA52";
const QUOTER_V2 = "0xEd1f6473345F45b75F8179591dd5bA1888cf2FB3";
const SWAP_ROUTER = "0x3bFA4769FB09eefC5a80d6E87c3B9C650f7Ae48E";
const FEE = 3000;
const TICK_SPACING = 60;
const TICK_LOWER = -887220; // full range for tick spacing 60
const TICK_UPPER = 887220;
// ±20% in ticks — the same band width deploy-pools.ts used before #63.
const BAND_TICKS = Math.floor(Math.log(1.2) / Math.log(1.0001));

// TickMath.MAX_SQRT_RATIO - 1: the price limit for a USDT(token1)->BTC(token0)
// buy; pools reject limits outside (MIN, MAX).
const MAX_SQRT_RATIO_MINUS_1 =
  1461446703485210103287273052203988822378723970341n;

const ERC20_ABI = [
  "function approve(address spender, uint256 amount) external returns (bool)",
  "function allowance(address owner, address spender) external view returns (uint256)",
  "function balanceOf(address account) external view returns (uint256)",
];

const POOL_ABI = [
  "function slot0() external view returns (uint160 sqrtPriceX96, int24 tick, uint16 observationIndex, uint16 observationCardinality, uint16 observationCardinalityNext, uint32 feeProtocol, bool unlocked)",
];

const NPM_ABI = [
  "function mint(tuple(address token0, address token1, uint24 fee, int24 tickLower, int24 tickUpper, uint256 amount0Desired, uint256 amount1Desired, uint256 amount0Min, uint256 amount1Min, address recipient, uint256 deadline) params) external payable returns (uint256 tokenId, uint128 liquidity, uint256 amount0, uint256 amount1)",
];

const QUOTER_ABI = [
  "function quoteExactInputSingle((address tokenIn, address tokenOut, uint256 amountIn, uint24 fee, uint160 sqrtPriceLimitX96) params) external returns (uint256 amountOut, uint160 sqrtPriceX96After, uint32 initializedTicksCrossed, uint256 gasEstimate)",
];

const ROUTER_ABI = [
  "function exactInputSingle((address tokenIn, address tokenOut, uint24 fee, address recipient, uint256 amountIn, uint256 amountOutMinimum, uint160 sqrtPriceLimitX96) params) external payable returns (uint256 amountOut)",
];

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

async function getBinancePrice(symbol: string): Promise<number> {
  const url = `https://api.binance.com/api/v3/ticker/price?symbol=${symbol}`;
  const res = await fetch(url);
  const data = (await res.json()) as { price: string };
  return parseFloat(data.price);
}

// price1Per0 from sqrtPriceX96: (s / 2^96)^2 as a float.
function priceFromSqrt(sqrtPriceX96: bigint): number {
  return Number(sqrtPriceX96 * sqrtPriceX96) / 2 ** 192;
}

function priceToTick(price: number): number {
  return Math.floor(Math.log(price) / Math.log(1.0001));
}

function alignTick(tick: number, spacing: number): number {
  const snapped = Math.floor(tick / spacing) * spacing;
  if (snapped < -887220) return -887220;
  if (snapped > 887220) return 887220;
  return snapped;
}

async function main(): Promise<void> {
  const [signer] = await ethers.getSigners();
  const me = await signer.getAddress();
  console.log("Rescue signer:", me);

  const pool = new ethers.Contract(POOL, POOL_ABI, ethers.provider);
  const token0 = new ethers.Contract(TOKEN0, ERC20_ABI, ethers.provider);
  const token1 = new ethers.Contract(TOKEN1, ERC20_ABI, ethers.provider);
  const npm = new ethers.Contract(POSITION_MANAGER, NPM_ABI, signer);
  const quoter = new ethers.Contract(QUOTER_V2, QUOTER_ABI, ethers.provider);
  const router = new ethers.Contract(SWAP_ROUTER, ROUTER_ABI, signer);

  const before = await pool.slot0();
  console.log(
    `Pool before: sqrtPriceX96=${before.sqrtPriceX96} tick=${before.tick} price1Per0=${priceFromSqrt(before.sqrtPriceX96)}`
  );
  console.log(
    `Wallet: ${ethers.formatUnits(await token0.balanceOf(me), 18)} BTCB, ` +
      `${ethers.formatUnits(await token1.balanceOf(me), 18)} USDTB`
  );

  const backdropBTC = ethers.parseUnits("0.01", 18);
  const desiredUSDT = ethers.parseUnits("2000", 18);
  const deadline = Math.floor(Date.now() / 1000) + 1200;

  // --- Step 1: ±20% band around the target, single-sided BTC from below ---
  const target = await getBinancePrice("BTCUSDT");
  const bandLower = alignTick(priceToTick(target) - BAND_TICKS, TICK_SPACING);
  const bandUpper = alignTick(priceToTick(target) + BAND_TICKS, TICK_SPACING);
  console.log(
    `\n[1/3] Minting ±20% band around target ${target}: ticks [${bandLower}, ${bandUpper}] (0.01 BTC desired)...`
  );
  await ensureApproval(TOKEN0, me, POSITION_MANAGER, backdropBTC, signer);
  await ensureApproval(TOKEN1, me, POSITION_MANAGER, desiredUSDT, signer);
  const mint1 = await npm.mint({
    token0: TOKEN0,
    token1: TOKEN1,
    fee: FEE,
    tickLower: bandLower,
    tickUpper: bandUpper,
    amount0Desired: backdropBTC,
    amount1Desired: desiredUSDT,
    amount0Min: 0,
    amount1Min: 0,
    recipient: me,
    deadline: deadline,
  });
  const rc1 = await mint1.wait();
  console.log(
    `  Band minted. Tx: ${rc1.hash} (gas used ${rc1.gasUsed})`
  );

  // --- Step 2: uncapped quoter bisection to land at the Binance price ------
  console.log("\n[2/3] Searching the landing swap size...");
  console.log(`  Target (Binance BTCUSDT): ${target}`);

  const quote = async (amountIn: bigint) => {
    const [amountOut, sqrtPriceX96After] = await quoter.quoteExactInputSingle.staticCall({
      tokenIn: TOKEN1,
      tokenOut: TOKEN0,
      amountIn: amountIn,
      fee: FEE,
      sqrtPriceLimitX96: 0,
    });
    return { amountOut, sqrtPriceX96After };
  };
  const priceAfter = async (amountIn: bigint) =>
    priceFromSqrt((await quote(amountIn)).sqrtPriceX96After);

  const lo = ethers.parseUnits("0.0001", 18);
  const hi = ethers.parseUnits("5000", 18);
  const pLo = await priceAfter(lo);
  const pHi = await priceAfter(hi);
  console.log(
    `  Quote bracket: ${ethers.formatUnits(lo, 18)} USDT -> price ${pLo}, ` +
      `${ethers.formatUnits(hi, 18)} USDT -> price ${pHi}`
  );
  if (!(pLo < target && pHi >= 0.99 * target)) {
    throw new Error(
      `landing price not bracketed by [${pLo}, ${pHi}] for target ${target}; aborting before swap`
    );
  }

  // priceAfter is monotonic in amountIn; bisect toward the target.
  let a = lo;
  let b = hi;
  for (let i = 0; i < 80; i++) {
    const mid = (a + b) / 2n;
    if ((await priceAfter(mid)) < target) a = mid;
    else b = mid;
  }
  const amountIn = b;
  const finalQuote = await quote(amountIn);
  const landed = priceFromSqrt(finalQuote.sqrtPriceX96After);
  const deviation = (landed / target - 1) * 100;
  console.log(
    `  Landing swap: ${ethers.formatUnits(amountIn, 18)} USDT -> ` +
      `${ethers.formatUnits(finalQuote.amountOut, 18)} BTCB, price ${landed} ` +
      `(deviation ${deviation.toFixed(3)}%)`
  );
  if (Math.abs(deviation) > 1) {
    throw new Error(`landed deviation ${deviation.toFixed(3)}% exceeds ±1%; aborting before swap`);
  }

  await ensureApproval(TOKEN1, me, SWAP_ROUTER, amountIn, signer);
  const swap = await router.exactInputSingle({
    tokenIn: TOKEN1,
    tokenOut: TOKEN0,
    fee: FEE,
    recipient: me,
    amountIn: amountIn,
    amountOutMinimum: (finalQuote.amountOut * 98n) / 100n,
    sqrtPriceLimitX96: MAX_SQRT_RATIO_MINUS_1,
  });
  const rc2 = await swap.wait();
  console.log(`  Swap sent. Tx: ${rc2.hash} (gas used ${rc2.gasUsed})`);

  // --- Step 3: full-range mint at the landed price -------------------------
  console.log("\n[3/3] Minting full-range depth at the landed price...");
  const now = await pool.slot0();
  const nowPrice = priceFromSqrt(now.sqrtPriceX96);
  console.log(
    `  Pool after swap: tick=${now.tick} price1Per0=${nowPrice} ` +
      `(deviation ${((nowPrice / target - 1) * 100).toFixed(3)}%)`
  );
  await ensureApproval(TOKEN0, me, POSITION_MANAGER, backdropBTC, signer);
  const mint2 = await npm.mint({
    token0: TOKEN0,
    token1: TOKEN1,
    fee: FEE,
    tickLower: TICK_LOWER,
    tickUpper: TICK_UPPER,
    amount0Desired: backdropBTC,
    amount1Desired: desiredUSDT,
    amount0Min: 0,
    amount1Min: 0,
    recipient: me,
    deadline: deadline,
  });
  const rc3 = await mint2.wait();
  console.log(`  Depth minted. Tx: ${rc3.hash} (gas used ${rc3.gasUsed})`);

  const after = await pool.slot0();
  console.log(
    `\nFinal: sqrtPriceX96=${after.sqrtPriceX96} tick=${after.tick} price1Per0=${priceFromSqrt(after.sqrtPriceX96)}`
  );
  console.log(
    `Pool balances: ${ethers.formatUnits(await token0.balanceOf(POOL), 18)} BTCB, ` +
      `${ethers.formatUnits(await token1.balanceOf(POOL), 18)} USDTB`
  );
  console.log("\nRESCUE-OK");
}

main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
