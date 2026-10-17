import { ethers } from "ethers";
import { artifacts } from "hardhat";
import type { ChildProcess } from "child_process";
import { spawn } from "child_process";
import net from "net";
import { readFileSync } from "fs";
import { join } from "path";
import type { Contract } from "ethers";

// End-to-end fork harness (no real key, no broadcast to Sepolia):
// spawns a local anvil fork of Sepolia and proves the full V4 liquidity flow
// on the real PoolManager bytecode.

// ---------------------------------------------------------------------------
// Fixed addresses / constants
// ---------------------------------------------------------------------------
const PUBLIC_RPC = "https://ethereum-sepolia-rpc.publicnode.com";
const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";
const V4_QUOTER = "0x61b3f2011a92d183c7dbadbda940a7555ccf9227";
// EOA holding all Beta tokens — impersonated on the fork
const TOKEN_OWNER = "0x338cC641Ef5c36B13A5425b25778E802b9cd51d3";
const TEN_ETH = "0x8ac7230489e80000";

const MIN_SQRT_RATIO = 4295128739n;
const MAX_SQRT_RATIO = 1461446703485210103287273052203988822378723970342n;
const Q96 = 1n << 96n;
const TICK_LOWER = -887220; // full range for tick spacing 60
const TICK_UPPER = 887220;
// Draft-era Pool.State layout: {slot0, feeGrowth0, feeGrowth1, liquidity}.
// Pinned empirically below by scanning base+0..base+5 for the submitted L.
const EXPECTED_LIQUIDITY_SLOT_OFFSET = 3;
const PIN_POOL = "btcUsdt";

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
// Types / pool loading (same shapes as seed/verify scripts)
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

async function readWord(pm: Contract, poolId: string, offset: number): Promise<bigint> {
  return BigInt(await pm.extsload(slotAt(poolStateBase(poolId), offset)));
}

async function readLiquidity(pm: Contract, poolId: string): Promise<bigint> {
  return (await readWord(pm, poolId, EXPECTED_LIQUIDITY_SLOT_OFFSET)) & ((1n << 128n) - 1n);
}

// ---------------------------------------------------------------------------
// Full-range liquidity math (all BigInt, no floats) — same as seed script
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

// ---------------------------------------------------------------------------
// anvil fork process management
// ---------------------------------------------------------------------------
function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address() as net.AddressInfo;
      const port = addr.port;
      srv.close(() => resolve(port));
    });
  });
}

async function waitRpc(url: string, timeoutMs: number, isDead: () => boolean): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (isDead()) throw new Error("anvil exited before its RPC answered");
    try {
      const res = await fetch(url, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "eth_chainId", params: [] }),
      });
      if (res.ok) {
        await res.json();
        return;
      }
    } catch {
      // not up yet
    }
    await new Promise((r) => setTimeout(r, 500));
  }
  throw new Error(`anvil RPC at ${url} did not answer within ${timeoutMs}ms`);
}

async function stopAnvil(anvil: ChildProcess, anvilExited: () => boolean): Promise<void> {
  if (anvilExited()) {
    console.log("anvil already stopped");
    return;
  }
  anvil.kill("SIGTERM");
  await new Promise<void>((resolve) => {
    const killTimer = setTimeout(() => {
      try {
        anvil.kill("SIGKILL");
      } catch {
        // already gone
      }
      resolve();
    }, 5000);
    anvil.on("exit", () => {
      clearTimeout(killTimer);
      resolve();
    });
  });
  console.log("anvil stopped");
}

interface AnvilFork {
  proc: ChildProcess;
  rpcUrl: string;
  isDead: () => boolean;
  output: () => string;
}

async function startAnvilFork(): Promise<AnvilFork> {
  // SEPOLIA_RPC_URL first (matches live-run configuration); the public RPC is
  // the fallback when the env RPC refuses the fork (e.g. HTTP 429 rate limit)
  const candidates =
    process.env.SEPOLIA_RPC_URL && process.env.SEPOLIA_RPC_URL !== PUBLIC_RPC
      ? [process.env.SEPOLIA_RPC_URL, PUBLIC_RPC]
      : [PUBLIC_RPC];

  // Log the host only — the env RPC URL can carry an API key
  const hostOf = (url: string) => {
    try {
      return new URL(url).host;
    } catch {
      return url;
    }
  };

  let lastFailure = "";
  for (const forkUrl of candidates) {
    const port = await freePort();
    const rpcUrl = `http://127.0.0.1:${port}`;
    console.log(`Forking ${hostOf(forkUrl)} with anvil on port ${port}...`);

    let output = "";
    let dead = false;
    const track = (d: Buffer) => {
      output += d.toString();
      if (output.length > 4000) output = output.slice(-4000);
    };
    // Pin the fork to a pre-seed block so the red control (verification must
    // fail before seeding) stays reproducible now that the live pools are
    // seeded: forking latest state would inherit non-zero liquidity. First
    // live seeding tx landed at block 11933765 (issue #16, 2026-10-17).
    const proc = spawn("anvil", ["--fork-url", forkUrl, "--fork-block-number", "11933764", "--port", String(port), "--quiet"], {
      stdio: ["ignore", "pipe", "pipe"],
    });
    proc.stdout?.on("data", track);
    proc.stderr?.on("data", track);
    proc.on("exit", () => {
      dead = true;
    });
    proc.on("error", (err) => {
      dead = true;
      output += `\nspawn error: ${err.message}`;
    });

    const fork: AnvilFork = { proc, rpcUrl, isDead: () => dead, output: () => output };
    try {
      await waitRpc(rpcUrl, 120_000, fork.isDead);
      return fork;
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      console.log(`anvil fork from ${hostOf(forkUrl)} failed (${msg}); output tail:\n${output.trim()}`);
      await stopAnvil(proc, () => dead);
      lastFailure = `${hostOf(forkUrl)}: ${msg}`;
    }
  }
  throw new Error(`could not start an anvil fork from any RPC (last failure: ${lastFailure})`);
}

async function main() {
  const anvil = await startAnvilFork();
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
