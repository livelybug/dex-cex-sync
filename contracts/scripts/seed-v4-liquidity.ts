import { ethers } from "hardhat";
// Pull in the hardhat-ethers type augmentation so this file also typechecks
// standalone (without hardhat.config.ts in the tsc program)
import "@nomicfoundation/hardhat-ethers";
import type { Signer } from "ethers";
import { readFileSync } from "fs";
import { join } from "path";
import { fullRangeLiquidity, readLiquidity, readSlot0 } from "./v4-fork-harness";
import { loadPools, printLiquidityAdded } from "./v4-pools";

// ---------------------------------------------------------------------------
// Fixed addresses / constants
// ---------------------------------------------------------------------------
const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";
const TICK_LOWER = -887220; // full range for tick spacing 60
const TICK_UPPER = 887220;

// Desired seed amounts per side (mirrors the V2/V3 LIQ_AMOUNTS in deploy-pools.ts)
const LIQ_AMOUNTS: Record<string, bigint> = {
  BTCB: ethers.parseUnits("0.01", 18),
  ETHB: ethers.parseUnits("0.1", 18),
  USDTB: ethers.parseUnits("2000", 18),
};

// ---------------------------------------------------------------------------
// Minimal ABIs
// ---------------------------------------------------------------------------
const PM_ABI = ["function extsload(bytes32 slot) external view returns (bytes32)"];

const ROUTER_ABI = [
  "function owner() external view returns (address)",
  "function addLiquidity((address currency0,address currency1,uint24 fee,int24 tickSpacing,address hooks) key, int24 tickLower, int24 tickUpper, uint256 liquidity, uint256 amount0Max, uint256 amount1Max) external returns (int256 delta)",
  "event LiquidityAdded(address indexed currency0, address indexed currency1, uint24 fee, int24 tickSpacing, int24 tickLower, int24 tickUpper, uint256 liquidity, int256 delta)",
];

const ERC20_ABI = [
  "function approve(address spender, uint256 amount) external returns (bool)",
  "function allowance(address owner, address spender) external view returns (uint256)",
];

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------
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

function loadRouterAddress(): string {
  const contractsPath = join(__dirname, "..", "..", "deploy", "contracts.json");
  let parsed: { contracts?: { v4LiquidityRouter?: unknown } };
  try {
    parsed = JSON.parse(readFileSync(contractsPath, "utf-8"));
  } catch (err) {
    throw new Error(`${contractsPath} missing or unreadable: ${err instanceof Error ? err.message : String(err)}`);
  }
  const addr = parsed.contracts?.v4LiquidityRouter;
  if (typeof addr !== "string" || !ethers.isAddress(addr)) {
    throw new Error(
      "deploy/contracts.json has no contracts.v4LiquidityRouter — deploy the router first " +
        "(npm run deploy-v4-liquidity-router) and record its address there"
    );
  }
  return ethers.getAddress(addr);
}

async function main() {
  const [signer] = await ethers.getSigners();
  console.log("Seeder:", signer.address);

  const routerAddr = loadRouterAddress();
  if ((await ethers.provider.getCode(routerAddr)) === "0x") {
    throw new Error(`router ${routerAddr} has no bytecode on chain`);
  }

  const router = new ethers.Contract(routerAddr, ROUTER_ABI, signer);
  const owner = await router.owner();
  if (owner.toLowerCase() !== (await signer.getAddress()).toLowerCase()) {
    throw new Error(
      `router owner ${owner} != signer — addLiquidity would revert "only owner"`
    );
  }
  console.log("Router:", routerAddr);

  const pm = new ethers.Contract(V4_POOL_MANAGER, PM_ABI, ethers.provider);
  const pools = loadPools();

  for (const pool of pools) {
    console.log(`\n--- ${pool.name} (${pool.symbol0}/${pool.symbol1}) ---`);
    console.log(`  poolId: ${pool.poolId}`);

    const liquidity = await readLiquidity(pm, pool.poolId);
    if (liquidity > 0n) {
      console.log(`  already seeded (liquidity=${liquidity}), skipping`);
      continue;
    }

    const sqrtP = await readSlot0(pm, pool.poolId);
    const amount0Desired = LIQ_AMOUNTS[pool.symbol0];
    const amount1Desired = LIQ_AMOUNTS[pool.symbol1];
    const liquidityToAdd = fullRangeLiquidity(sqrtP, amount0Desired, amount1Desired);
    const amount0Max = (amount0Desired * 11n) / 10n;
    const amount1Max = (amount1Desired * 11n) / 10n;
    console.log(
      `  desired: ${ethers.formatUnits(amount0Desired, 18)} ${pool.symbol0} + ` +
        `${ethers.formatUnits(amount1Desired, 18)} ${pool.symbol1} -> L=${liquidityToAdd}`
    );

    await ensureApproval(pool.key.currency0, await signer.getAddress(), routerAddr, amount0Max, signer);
    await ensureApproval(pool.key.currency1, await signer.getAddress(), routerAddr, amount1Max, signer);

    const tx = await router.addLiquidity(
      [pool.key.currency0, pool.key.currency1, pool.key.fee, pool.key.tickSpacing, pool.key.hooks],
      TICK_LOWER,
      TICK_UPPER,
      liquidityToAdd,
      amount0Max,
      amount1Max
    );
    const receipt = await tx.wait();
    console.log(`  Seeded. Tx: ${receipt.hash}`);
    printLiquidityAdded(receipt, router, routerAddr);
  }

  // Final marker only if every pool is (now) seeded
  let allSeeded = true;
  for (const pool of pools) {
    const liquidity = await readLiquidity(pm, pool.poolId);
    if (liquidity === 0n) {
      console.error(`${pool.name}: liquidity is still zero`);
      allSeeded = false;
    }
  }
  if (allSeeded) {
    console.log("\nSEED-V4-LIQUIDITY-OK");
  } else {
    console.error("\nV4 seeding incomplete");
    process.exitCode = 1;
  }
}

main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
