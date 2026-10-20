import { ethers } from "ethers";
import { artifacts } from "hardhat";
import type { Contract } from "ethers";
import {
  fullRangeLiquidity,
  poolStateBase,
  readSlot0,
  slotAt,
  startAnvilFork,
  stopAnvil,
} from "./v4-fork-harness";
import { TOKENS, checkPool, loadPools, printLiquidityAdded } from "./v4-pools";

// End-to-end fork harness (no real key, no broadcast to Sepolia):
// spawns a local anvil fork of Sepolia and proves the full V4 liquidity flow
// on the real PoolManager bytecode.

// ---------------------------------------------------------------------------
// Fixed addresses / constants
// ---------------------------------------------------------------------------
const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";
const V4_QUOTER = "0x61b3f2011a92d183c7dbadbda940a7555ccf9227";
// EOA holding all Beta tokens — impersonated on the fork
const TOKEN_OWNER = "0x338cC641Ef5c36B13A5425b25778E802b9cd51d3";
const TEN_ETH = "0x8ac7230489e80000";

const TICK_LOWER = -887220; // full range for tick spacing 60
const TICK_UPPER = 887220;
// Draft-era Pool.State layout: {slot0, feeGrowth0, feeGrowth1, liquidity}.
// Pinned empirically below by scanning base+0..base+5 for the submitted L.
const EXPECTED_LIQUIDITY_SLOT_OFFSET = 3;
const PIN_POOL = "btcUsdt";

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

const QUOTER_ABI = [
  "function quoteExactInputSingle(((address currency0,address currency1,uint24 fee,int24 tickSpacing,address hooks) poolKey,bool zeroForOne,uint128 exactAmount,bytes hookData)) returns (uint256 amountOut, uint256 gasEstimate)",
];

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
// Pool state via extsload (draft-era PoolManager has no getters)
// ---------------------------------------------------------------------------
async function readWord(pm: Contract, poolId: string, offset: number): Promise<bigint> {
  return BigInt(await pm.extsload(slotAt(poolStateBase(poolId), offset)));
}

async function main() {
  const anvil = await startAnvilFork({ forkBlockNumber: 11933764 });
  const rpcUrl = anvil.rpcUrl;
  const anvilOutput = anvil.output;
  const anvilExited = anvil.isDead;
  // Belt and braces: never leak anvil even on a hard process exit
  process.on("exit", () => {
    if (!anvilExited()) {
      try {
        anvil.proc.kill("SIGKILL");
      } catch {
        // already gone
      }
    }
  });

  try {
    const provider = new ethers.JsonRpcProvider(rpcUrl);
    const pm = new ethers.Contract(V4_POOL_MANAGER, PM_ABI, provider);
    const quoter = new ethers.Contract(V4_QUOTER, QUOTER_ABI, provider);
    const pools = loadPools();
    console.log(`Loaded ${pools.length} V4 pools from pools.json`);

    // Impersonate the token owner and fund it with gas ETH
    await provider.send("anvil_impersonateAccount", [TOKEN_OWNER]);
    await provider.send("anvil_setBalance", [TOKEN_OWNER, TEN_ETH]);
    const owner = await provider.getSigner(TOKEN_OWNER);
    console.log(`Impersonated token owner ${TOKEN_OWNER} (funded with 10 ETH)`);

    // RED CONTROL: verification must fail before seeding (issue #16 state)
    console.log("\n=== RED CONTROL: verify must fail before seeding ===");
    const redUnexpected: string[] = [];
    for (const pool of pools) {
      console.log(`--- ${pool.name} (${pool.symbol0}/${pool.symbol1}) ---`);
      const failures = await checkPool(pm, quoter, pool);
      if (failures.length === 0) redUnexpected.push(pool.name);
      else console.log(`  -> fails as expected (${failures.join("; ")})`);
    }
    if (redUnexpected.length > 0) {
      throw new Error(
        `RED CONTROL FAILED: verification unexpectedly passed for ${redUnexpected.join(", ")} ` +
          "— fork state already has liquidity"
      );
    }

    // Deploy V4LiquidityRouter from the impersonated owner so router.owner == token owner
    console.log("\n=== Deploying V4LiquidityRouter from the impersonated owner ===");
    const routerArtifact = await artifacts.readArtifact("V4LiquidityRouter");
    const factory = new ethers.ContractFactory(routerArtifact.abi, routerArtifact.bytecode, owner);
    const deployment = await factory.deploy(V4_POOL_MANAGER);
    await deployment.waitForDeployment();
    const routerAddr = await deployment.getAddress();
    const router = new ethers.Contract(routerAddr, ROUTER_ABI, owner);
    const routerOwner = await router.owner();
    if (routerOwner.toLowerCase() !== TOKEN_OWNER.toLowerCase()) {
      throw new Error(`router owner ${routerOwner} != token owner ${TOKEN_OWNER}`);
    }
    console.log(`  Deployed: ${routerAddr} (owner: ${routerOwner})`);

    // Approve all three Beta tokens to the router (fork only: max allowance)
    for (const [symbol, tokenAddr] of Object.entries(TOKENS)) {
      const token = new ethers.Contract(tokenAddr, ERC20_ABI, owner);
      await (await token.approve(routerAddr, ethers.MaxUint256)).wait();
      console.log(`  Approved ${symbol} to router`);
    }

    // Seed all pools (same logic as seed-v4-liquidity.ts)
    console.log("\n=== Seeding pools ===");
    const submittedLiquidity: Record<string, bigint> = {};
    for (const pool of pools) {
      console.log(`--- ${pool.name} (${pool.symbol0}/${pool.symbol1}) ---`);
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
      const tx = await router.addLiquidity(
        [pool.key.currency0, pool.key.currency1, pool.key.fee, pool.key.tickSpacing, pool.key.hooks],
        TICK_LOWER,
        TICK_UPPER,
        liquidityToAdd,
        amount0Max,
        amount1Max
      );
      const receipt = await tx.wait();
      submittedLiquidity[pool.name] = liquidityToAdd;
      console.log(`  Seeded. Tx: ${receipt.hash}`);
      printLiquidityAdded(receipt, router, routerAddr);
    }

    // PIN THE OFFSET: scan pool-state words base+0..base+5 for the submitted L
    console.log(`\n=== Pinning liquidity slot offset on ${PIN_POOL} ===`);
    const pinPool = pools.find((p) => p.name === PIN_POOL);
    if (!pinPool) throw new Error(`pools.json has no ${PIN_POOL} entry`);
    const pinL = submittedLiquidity[PIN_POOL];
    let matchedOffset = -1;
    for (let off = 0; off <= 5; off++) {
      const word = await readWord(pm, pinPool.poolId, off);
      console.log(`  base+${off}: ${word}`);
      if (matchedOffset === -1 && word === pinL) matchedOffset = off;
    }
    if (matchedOffset === -1) {
      throw new Error(
        `LIQUIDITY-SLOT-OFFSET: no offset 0..5 stores the submitted L=${pinL} for ${PIN_POOL} ` +
          "(pool-state layout differs from the assumed draft-era Pool.State)"
      );
    }
    if (matchedOffset !== EXPECTED_LIQUIDITY_SLOT_OFFSET) {
      console.log(`LIQUIDITY-SLOT-OFFSET ${matchedOffset}`);
      throw new Error(
        `liquidity slot offset pinned at ${matchedOffset}, not ${EXPECTED_LIQUIDITY_SLOT_OFFSET} ` +
          "— contract amendment required (driver handles non-3 pin)"
      );
    }
    // offset 3 confirmed — quoter must now be green in both directions
    const pinFailures = await checkPool(pm, quoter, pinPool);
    if (pinFailures.length > 0) {
      throw new Error(`${PIN_POOL} still failing after seed: ${pinFailures.join("; ")}`);
    }
    console.log(`LIQUIDITY-SLOT-OFFSET ${matchedOffset}`);

    // Full verification across all pools
    console.log("\n=== GREEN: verify all pools after seeding ===");
    let totalFailures = 0;
    for (const pool of pools) {
      console.log(`--- ${pool.name} (${pool.symbol0}/${pool.symbol1}) ---`);
      const failures = await checkPool(pm, quoter, pool);
      if (failures.length > 0) {
        totalFailures += failures.length;
        console.log(`  -> FAIL: ${failures.join("; ")}`);
      } else {
        console.log(`  -> PASS`);
      }
    }
    if (totalFailures > 0) {
      throw new Error(`post-seed verification failed (${totalFailures} assertion(s))`);
    }

    console.log(`\nFORK-V4-E2E-PASSED offset=${matchedOffset}`);
  } finally {
    await stopAnvil(anvil.proc, anvilExited);
    const out = anvilOutput().trim();
    if (out.length > 0) {
      console.log(`anvil output tail:\n${out}`);
    }
  }
}

main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
