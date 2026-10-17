import { ethers } from "hardhat";
// Pull in the hardhat-ethers type augmentation so this file also typechecks
// standalone (without hardhat.config.ts in the tsc program)
import "@nomicfoundation/hardhat-ethers";
import type { Contract, Signer } from "ethers";
import { readFileSync } from "fs";
import { join } from "path";

// ---------------------------------------------------------------------------
// Fixed addresses / constants
// ---------------------------------------------------------------------------
const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";
const MIN_SQRT_RATIO = 4295128739n;
const MAX_SQRT_RATIO = 1461446703485210103287273052203988822378723970342n;
const Q96 = 1n << 96n;
const TICK_LOWER = -887220; // full range for tick spacing 60
const TICK_UPPER = 887220;
// Draft-era Pool.State layout: {slot0, feeGrowth0, feeGrowth1, liquidity}
const LIQUIDITY_SLOT_OFFSET = 3;

// All tokens use 18 decimals
const TOKENS: Record<string, string> = {
  BTCB: "0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B",
  USDTB: "0x921368666E8BeaD92fE8548C1F95004e3f1AF07e",
  ETHB: "0x6406e1F75E487bDb1bCE15AB5274DAA4c1f9Eb14",
};

const SYMBOL_BY_ADDRESS: Record<string, string> = Object.fromEntries(
  Object.entries(TOKENS).map(([sym, addr]) => [addr.toLowerCase(), sym])
);

// Desired seed amounts per side (mirrors the V2/V3 LIQ_AMOUNTS in deploy-pools.ts)
const LIQ_AMOUNTS: Record<string, bigint> = {
  BTCB: ethers.parseUnits("0.01", 18),
  ETHB: ethers.parseUnits("0.1", 18),
  USDTB: ethers.parseUnits("2000", 18),
};

// Fallback pair config for the legacy pools.json shape (poolId strings only)
const KNOWN_PAIRS: Record<string, [string, string]> = {
  btcUsdt: ["BTCB", "USDTB"],
  ethUsdt: ["ETHB", "USDTB"],
  ethBtc: ["ETHB", "BTCB"],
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
// Types / pool loading
// ---------------------------------------------------------------------------
interface PoolKey {
  currency0: string;
  currency1: string;
  fee: number;
  tickSpacing: number;
  hooks: string;
}

interface PoolEntry {
  name: string;
  key: PoolKey;
  poolId: string;
  symbol0: string;
  symbol1: string;
}

function symbolOf(addr: string): string {
  const sym = SYMBOL_BY_ADDRESS[addr.toLowerCase()];
  if (!sym) throw new Error(`pools.json references unknown token ${addr}`);
  return sym;
}

function derivePoolId(key: PoolKey): string {
  return ethers.keccak256(
    ethers.AbiCoder.defaultAbiCoder().encode(
      ["address", "address", "uint24", "int24", "address"],
      [key.currency0, key.currency1, key.fee, key.tickSpacing, key.hooks]
    )
  );
}

function loadPools(): PoolEntry[] {
  const poolsPath = join(__dirname, "..", "pools.json");
  const v4 = JSON.parse(readFileSync(poolsPath, "utf-8")).pools.v4;
  const entries: PoolEntry[] = [];
  for (const [name, raw] of Object.entries(v4) as [string, unknown][]) {
    let key: PoolKey;
    if (raw && typeof raw === "object") {
      // Full shape: fields used verbatim
      const e = raw as Record<string, unknown>;
      key = {
        currency0: String(e.currency0),
        currency1: String(e.currency1),
        fee: Number(e.fee),
        tickSpacing: Number(e.tick_spacing ?? e.tickSpacing),
        hooks: e.hooks ? String(e.hooks) : ethers.ZeroAddress,
      };
    } else if (typeof raw === "string") {
      // Legacy shape: raw is the poolId — reconstruct the key from the fixed
      // pair config and verify the derivation matches the stored poolId
      const pair = KNOWN_PAIRS[name];
      if (!pair) throw new Error(`pools.json v4.${name}: string entry with no known pair config`);
      const [a, b] = pair.map((sym) => TOKENS[sym]);
      const [currency0, currency1] =
        a.toLowerCase() < b.toLowerCase() ? [a, b] : [b, a];
      key = { currency0, currency1, fee: 3000, tickSpacing: 60, hooks: ethers.ZeroAddress };
      const derived = derivePoolId(key);
      if (derived.toLowerCase() !== raw.toLowerCase()) {
        throw new Error(`pools.json v4.${name}: stored poolId ${raw} != derived ${derived}`);
      }
    } else {
      throw new Error(`pools.json v4.${name}: unrecognized entry`);
    }
    entries.push({
      name,
      key,
      poolId: derivePoolId(key),
      symbol0: symbolOf(key.currency0),
      symbol1: symbolOf(key.currency1),
    });
  }
  return entries;
}

// ---------------------------------------------------------------------------
// Pool state via extsload (draft-era PoolManager has no getters)
// base = keccak256(poolId . bytes32(uint256(6)))
// ---------------------------------------------------------------------------
function poolStateBase(poolId: string): bigint {
  return BigInt(
    ethers.solidityPackedKeccak256(["bytes32", "bytes32"], [poolId, "0x" + "6".padStart(64, "0")])
  );
}

function slotAt(base: bigint, offset: number): string {
  return "0x" + (base + BigInt(offset)).toString(16).padStart(64, "0");
}

async function readSlot0(pm: Contract, poolId: string): Promise<bigint> {
  const word = BigInt(await pm.extsload(slotAt(poolStateBase(poolId), 0)));
  return word & ((1n << 160n) - 1n); // sqrtPriceX96 lives in bits [0:160)
}

async function readLiquidity(pm: Contract, poolId: string): Promise<bigint> {
  const word = BigInt(await pm.extsload(slotAt(poolStateBase(poolId), LIQUIDITY_SLOT_OFFSET)));
  return word & ((1n << 128n) - 1n); // uint128 liquidity lives in bits [0:128)
}

// ---------------------------------------------------------------------------
// Full-range liquidity math (all BigInt, no floats)
// With sqrtRatioX96 fixed point: amount0 = L·2^96·(sqrtPb−sqrtP)/(sqrtP·sqrtPb)
// and amount1 = L·(sqrtP−sqrtPa)/2^96, hence:
//   L0 = a0·sqrtP·sqrtPb / (2^96·(sqrtPb−sqrtP))
//   L1 = a1·2^96 / (sqrtP−sqrtPa)
// ---------------------------------------------------------------------------
function fullRangeLiquidity(sqrtP: bigint, a0: bigint, a1: bigint): bigint {
  if (sqrtP <= MIN_SQRT_RATIO || sqrtP >= MAX_SQRT_RATIO) {
    throw new Error(`sqrtPriceX96 out of range: ${sqrtP}`);
  }
  const L0 = (a0 * sqrtP * MAX_SQRT_RATIO) / (Q96 * (MAX_SQRT_RATIO - sqrtP));
  const L1 = (a1 * Q96) / (sqrtP - MIN_SQRT_RATIO);
  return L0 < L1 ? L0 : L1;
}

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
  } catch {
    throw new Error(`${contractsPath} missing or unreadable`);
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
    for (const log of receipt.logs) {
      if (log.address.toLowerCase() !== routerAddr.toLowerCase()) continue;
      try {
        const parsed = router.interface.parseLog({ topics: [...log.topics], data: log.data });
        if (parsed && parsed.name === "LiquidityAdded") {
          console.log(
            `  LiquidityAdded: liquidity=${parsed.args.liquidity} delta=${parsed.args.delta}`
          );
        }
      } catch {
        // not a router event
      }
    }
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
