import { ethers } from "hardhat";
// Pull in the hardhat-ethers type augmentation so this file also typechecks
// standalone (without hardhat.config.ts in the tsc program)
import "@nomicfoundation/hardhat-ethers";
import type { Contract } from "ethers";
import { readFileSync } from "fs";
import { join } from "path";

// READ-ONLY verification: works with no signer (provider only), e.g. against the
// public RPC: SEPOLIA_RPC_URL=https://ethereum-sepolia-rpc.publicnode.com npx hardhat run ...

// ---------------------------------------------------------------------------
// Fixed addresses / constants
// ---------------------------------------------------------------------------
const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";
const V4_QUOTER = "0x61b3f2011a92d183c7dbadbda940a7555ccf9227";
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

const QUOTER_ABI = [
  "function quoteExactInputSingle(((address currency0,address currency1,uint24 fee,int24 tickSpacing,address hooks) poolKey,bool zeroForOne,uint128 exactAmount,bytes hookData)) returns (uint256 amountOut, uint256 gasEstimate)",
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
  label: string;
}

function labelOf(key: PoolKey): string {
  const s0 = SYMBOL_BY_ADDRESS[key.currency0.toLowerCase()] ?? key.currency0;
  const s1 = SYMBOL_BY_ADDRESS[key.currency1.toLowerCase()] ?? key.currency1;
  return `${s0}/${s1}`;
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
      const e = raw as Record<string, unknown>;
      key = {
        currency0: String(e.currency0),
        currency1: String(e.currency1),
        fee: Number(e.fee),
        tickSpacing: Number(e.tick_spacing ?? e.tickSpacing),
        hooks: e.hooks ? String(e.hooks) : ethers.ZeroAddress,
      };
    } else if (typeof raw === "string") {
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
    entries.push({ name, key, poolId: derivePoolId(key), label: labelOf(key) });
  }
  return entries;
}

// ---------------------------------------------------------------------------
// Pool state via extsload (draft-era PoolManager has no getters)
// ---------------------------------------------------------------------------
function poolStateBase(poolId: string): bigint {
  return BigInt(
    ethers.solidityPackedKeccak256(["bytes32", "bytes32"], [poolId, "0x" + "6".padStart(64, "0")])
  );
}

function slotAt(base: bigint, offset: number): string {
  return "0x" + (base + BigInt(offset)).toString(16).padStart(64, "0");
}

async function readLiquidity(pm: Contract, poolId: string): Promise<bigint> {
  const word = BigInt(await pm.extsload(slotAt(poolStateBase(poolId), LIQUIDITY_SLOT_OFFSET)));
  return word & ((1n << 128n) - 1n); // uint128 liquidity lives in bits [0:128)
}

// ---------------------------------------------------------------------------
// Per-pool checks: liquidity word > 0 AND quoter succeeds in BOTH directions
// ---------------------------------------------------------------------------
async function checkPool(pm: Contract, quoter: Contract, pool: PoolEntry): Promise<string[]> {
  const failures: string[] = [];

  const liquidity = await readLiquidity(pm, pool.poolId);
  if (liquidity > 0n) {
    console.log(`  liquidity=${liquidity} OK`);
  } else {
    failures.push("liquidity slot is zero");
    console.log(`  liquidity=0 FAIL (pool not seeded)`);
  }

  for (const zeroForOne of [true, false]) {
    try {
      const [amountOut] = await quoter.quoteExactInputSingle.staticCall({
        poolKey: {
          currency0: pool.key.currency0,
          currency1: pool.key.currency1,
          fee: pool.key.fee,
          tickSpacing: pool.key.tickSpacing,
          hooks: pool.key.hooks,
        },
        zeroForOne,
        exactAmount: 1000n,
        hookData: "0x",
      });
      if (!(amountOut >= 0n)) {
        failures.push(`quote zeroForOne=${zeroForOne}: negative amountOut`);
        console.log(`  quote zeroForOne=${zeroForOne}: FAIL (amountOut=${amountOut})`);
      } else {
        console.log(`  quote zeroForOne=${zeroForOne}: amountOut=${amountOut} OK`);
      }
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      failures.push(`quote zeroForOne=${zeroForOne} reverted`);
      console.log(`  quote zeroForOne=${zeroForOne}: REVERTED (${msg.slice(0, 120)})`);
    }
  }

  return failures;
}

async function main() {
  const pm = new ethers.Contract(V4_POOL_MANAGER, PM_ABI, ethers.provider);
  const quoter = new ethers.Contract(V4_QUOTER, QUOTER_ABI, ethers.provider);
  const pools = loadPools();

  console.log(`Verifying ${pools.length} V4 pools (read-only)...`);
  let totalFailures = 0;
  for (const pool of pools) {
    console.log(`\n--- ${pool.name} (${pool.label}) ---`);
    console.log(`  poolId: ${pool.poolId}`);
    const failures = await checkPool(pm, quoter, pool);
    if (failures.length > 0) {
      totalFailures += failures.length;
      console.log(`  -> FAIL: ${failures.join("; ")}`);
    } else {
      console.log(`  -> PASS`);
    }
  }

  if (totalFailures === 0) {
    console.log("\nV4 LIQUIDITY VERIFICATION PASSED");
  } else {
    console.error(`\nV4 LIQUIDITY VERIFICATION FAILED: ${totalFailures} assertion(s) failed`);
    process.exitCode = 1;
  }
}

main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
