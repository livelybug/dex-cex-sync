import { ethers } from "ethers";
import type { Contract, ContractTransactionReceipt } from "ethers";
import { readFileSync } from "fs";
import { join } from "path";
import { readLiquidity } from "./v4-fork-harness";

// Shared V4 pool loading + per-pool checks for the V4 liquidity scripts
// (seed-v4-liquidity.ts / verify-v4-liquidity.ts / e2e-fork-v4-liquidity.ts).
// The extsload pool-state readers and fullRangeLiquidity live in
// ./v4-fork-harness (single home) — imported here, never re-defined.

// All tokens use 18 decimals
export const TOKENS: Record<string, string> = {
  BTCB: "0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B",
  USDTB: "0x921368666E8BeaD92fE8548C1F95004e3f1AF07e",
  ETHB: "0x6406e1F75E487bDb1bCE15AB5274DAA4c1f9Eb14",
};

const SYMBOL_BY_ADDRESS: Record<string, string> = Object.fromEntries(
  Object.entries(TOKENS).map(([sym, addr]) => [addr.toLowerCase(), sym])
);

// Fallback pair config for the legacy pools.json shape (poolId strings only)
export const KNOWN_PAIRS: Record<string, [string, string]> = {
  btcUsdt: ["BTCB", "USDTB"],
  ethUsdt: ["ETHB", "USDTB"],
  ethBtc: ["ETHB", "BTCB"],
};

// ---------------------------------------------------------------------------
// Types / pool loading
// ---------------------------------------------------------------------------
export interface PoolKey {
  currency0: string;
  currency1: string;
  fee: number;
  tickSpacing: number;
  hooks: string;
}

export interface PoolEntry {
  name: string;
  key: PoolKey;
  poolId: string;
  symbol0: string;
  symbol1: string;
  label: string;
}

// Strict resolver (seed/e2e): an unknown token is a hard error
export function symbolOf(addr: string): string {
  const sym = SYMBOL_BY_ADDRESS[addr.toLowerCase()];
  if (!sym) throw new Error(`pools.json references unknown token ${addr}`);
  return sym;
}

// Lenient resolver (verify display): falls back to the raw address
export function labelOf(key: PoolKey): string {
  const s0 = SYMBOL_BY_ADDRESS[key.currency0.toLowerCase()] ?? key.currency0;
  const s1 = SYMBOL_BY_ADDRESS[key.currency1.toLowerCase()] ?? key.currency1;
  return `${s0}/${s1}`;
}

export function derivePoolId(key: PoolKey): string {
  return ethers.keccak256(
    ethers.AbiCoder.defaultAbiCoder().encode(
      ["address", "address", "uint24", "int24", "address"],
      [key.currency0, key.currency1, key.fee, key.tickSpacing, key.hooks]
    )
  );
}

export function loadPools(): PoolEntry[] {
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
      // The poolId hashes the whole key, so a swapped pair silently targets a
      // nonexistent pool — reject misordered (or equal) currencies up front
      if (key.currency0.toLowerCase() >= key.currency1.toLowerCase())
        throw new Error(`pools.json v4.${name}: currency0 must sort before currency1 (got ${key.currency0} / ${key.currency1})`);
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
      label: labelOf(key),
    });
  }
  return entries;
}

// ---------------------------------------------------------------------------
// Per-pool checks: liquidity word > 0 AND quoter succeeds in BOTH directions
// ---------------------------------------------------------------------------
export async function checkPool(pm: Contract, quoter: Contract, pool: PoolEntry): Promise<string[]> {
  const failures: string[] = [];

  const liquidity = await readLiquidity(pm, pool.poolId);
  if (liquidity > 0n) {
    console.log(`  liquidity=${liquidity} OK`);
  } else {
    failures.push("liquidity slot is zero");
    console.log(`  liquidity=0 FAIL (pool not seeded)`);
  }

  // 1000-raw-unit probes round to 0 in the reverse direction of pools whose raw price ratio is far from 1
  const probeAmount = 1000n * 10n ** 18n;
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
        exactAmount: probeAmount,
        hookData: "0x",
      });
      if (amountOut <= 0n) {
        failures.push(`quote zeroForOne=${zeroForOne}: non-positive amountOut`);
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

// ---------------------------------------------------------------------------
// LiquidityAdded log parsing (seed + e2e seeding loops)
// ---------------------------------------------------------------------------
export function printLiquidityAdded(
  receipt: ContractTransactionReceipt,
  router: Contract,
  routerAddr: string
): void {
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
