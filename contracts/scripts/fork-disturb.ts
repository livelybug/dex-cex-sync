import { ethers } from "hardhat";

// ---------------------------------------------------------------------------
// Configuration (overridable via env)
// ---------------------------------------------------------------------------

const V3_SWAP_ROUTER =
  process.env.V3_SWAP_ROUTER || "0x3bFA4769FB09eEfC5a80D6E87c3BAe16895fD085";
const V4_POOL_MANAGER =
  process.env.V4_POOL_MANAGER || "0x1aA6C489651284E92a7a26288cB781Ed94489327";

const BTC_ADDR = process.env.BTC_BETA_ADDR || "";
const USDT_ADDR = process.env.USDT_BETA_ADDR || "";
const ETH_ADDR = process.env.ETH_BETA_ADDR || "";

// ---------------------------------------------------------------------------
// ABIs
// ---------------------------------------------------------------------------

const ERC20_ABI = [
  "function approve(address spender, uint256 amount) external returns (bool)",
  "function balanceOf(address account) external view returns (uint256)",
  "function decimals() external view returns (uint8)",
];

const V3_SWAP_ROUTER_ABI = [
  "function exactInputSingle((address tokenIn, address tokenOut, uint24 fee, address recipient, uint256 deadline, uint256 amountIn, uint256 amountOutMin, uint160 sqrtPriceLimitX96)) external payable returns (uint256 amountOut)",
];

const V4_POOL_MANAGER_ABI = [
  "function swap((address currency0, address currency1, uint24 fee, int24 tickSpacing, address hooks) key, (bool zeroForOne, int256 amountSpecified, uint160 sqrtPriceLimitX96) params, bytes hookData) external payable returns (int256 delta)",
];

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface PoolTarget {
  label: string;
  tokenIn: string;
  tokenOut: string;
  fee: number;
  tickSpacing: number;
  version: "V3" | "V4";
  amountIn: bigint;
}

// ---------------------------------------------------------------------------
// Main
// ---------------------------------------------------------------------------

async function main(): Promise<void> {
  const [signer] = await ethers.getSigners();
  console.log("Disturbing pools with account:", signer.address);

  // Resolve token decimals
  const btcDec = Number(
    await new ethers.Contract(BTC_ADDR, ERC20_ABI, signer).decimals()
  );
  const usdtDec = Number(
    await new ethers.Contract(USDT_ADDR, ERC20_ABI, signer).decimals()
  );
  const ethDec = Number(
    await new ethers.Contract(ETH_ADDR, ERC20_ABI, signer).decimals()
  );

  // Build disturbance targets
  const targets: PoolTarget[] = [];

  if (BTC_ADDR && USDT_ADDR) {
    targets.push({
      label: "BTC/USDT (V3)",
      tokenIn: USDT_ADDR,
      tokenOut: BTC_ADDR,
      fee: 3000,
      tickSpacing: 60,
      version: "V3",
      amountIn: ethers.parseUnits("5000", usdtDec),
    });
    targets.push({
      label: "BTC/USDT (V4)",
      tokenIn: USDT_ADDR,
      tokenOut: BTC_ADDR,
      fee: 3000,
      tickSpacing: 60,
      version: "V4",
      amountIn: ethers.parseUnits("5000", usdtDec),
    });
  }

  if (ETH_ADDR && USDT_ADDR) {
    targets.push({
      label: "ETH/USDT (V3)",
      tokenIn: USDT_ADDR,
      tokenOut: ETH_ADDR,
      fee: 3000,
      tickSpacing: 60,
      version: "V3",
      amountIn: ethers.parseUnits("10000", usdtDec),
    });
    targets.push({
      label: "ETH/USDT (V4)",
      tokenIn: USDT_ADDR,
      tokenOut: ETH_ADDR,
      fee: 3000,
      tickSpacing: 60,
      version: "V4",
      amountIn: ethers.parseUnits("10000", usdtDec),
    });
  }

  if (ETH_ADDR && BTC_ADDR) {
    targets.push({
      label: "ETH/BTC (V3)",
      tokenIn: ETH_ADDR,
      tokenOut: BTC_ADDR,
      fee: 3000,
      tickSpacing: 60,
      version: "V3",
      amountIn: ethers.parseUnits("0.5", ethDec),
    });
    targets.push({
      label: "ETH/BTC (V4)",
      tokenIn: ETH_ADDR,
      tokenOut: BTC_ADDR,
      fee: 3000,
      tickSpacing: 60,
      version: "V4",
      amountIn: ethers.parseUnits("0.5", ethDec),
    });
  }

  if (targets.length === 0) {
    console.log("No pool targets configured. Set token addresses via env vars.");
    return;
  }

  console.log(`\nDisturbing ${targets.length} pool(s)...\n`);

  const v3Router = new ethers.Contract(V3_SWAP_ROUTER, V3_SWAP_ROUTER_ABI, signer);
  const v4Manager = new ethers.Contract(V4_POOL_MANAGER, V4_POOL_MANAGER_ABI, signer);

  for (const t of targets) {
    console.log(`--- ${t.label} ---`);

    const token = new ethers.Contract(t.tokenIn, ERC20_ABI, signer);
    const spender = t.version === "V3" ? V3_SWAP_ROUTER : V4_POOL_MANAGER;
    const approveTx = await token.approve(spender, t.amountIn);
    await approveTx.wait();
    console.log(`  Approved tokens for ${t.version}`);

    const deadline = Math.floor(Date.now() / 1000) + 1200;

    try {
      if (t.version === "V3") {
        const tx = await v3Router.exactInputSingle({
          tokenIn: t.tokenIn,
          tokenOut: t.tokenOut,
          fee: t.fee,
          recipient: signer.address,
          deadline,
          amountIn: t.amountIn,
          amountOutMin: 0,
          sqrtPriceLimitX96: 0,
        });
        const receipt = await tx.wait();
        console.log(`  V3 swap tx: ${receipt.hash}`);
      } else {
        const poolKey = {
          currency0: t.tokenIn < t.tokenOut ? t.tokenIn : t.tokenOut,
          currency1: t.tokenIn < t.tokenOut ? t.tokenOut : t.tokenIn,
          fee: t.fee,
          tickSpacing: t.tickSpacing,
          hooks: ethers.ZeroAddress,
        };
        const zeroForOne =
          t.tokenIn.toLowerCase() === poolKey.currency0.toLowerCase();
        const tx = await v4Manager.swap(
          poolKey,
          {
            zeroForOne,
            amountSpecified: t.amountIn,
            sqrtPriceLimitX96: 0,
          },
          "0x"
        );
        const receipt = await tx.wait();
        console.log(`  V4 swap tx: ${receipt.hash}`);
      }
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      console.error(`  Swap failed: ${msg}`);
    }
  }

  console.log("\nDisturbance complete.");
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
