import type { ChildProcess } from "child_process";
import { spawn } from "child_process";
import net from "net";
import { ethers } from "ethers";
import type { Contract } from "ethers";

// Shared anvil-fork harness for the V4 end-to-end scripts
// (e2e-fork-v4-liquidity.ts / e2e-fork-v4-swap.ts): fork process management
// plus extsload pool-state readers. No hardhat imports on purpose — the
// scripts' relative `./v4-fork-harness` import must resolve under
// `npx hardhat run scripts/...`.

const PUBLIC_RPC = "https://ethereum-sepolia-rpc.publicnode.com";

const MIN_SQRT_RATIO = 4295128739n;
const MAX_SQRT_RATIO = 1461446703485210103287273052203988822378723970342n;
const Q96 = 1n << 96n;
// Draft-era Pool.State layout: {slot0, feeGrowth0, feeGrowth1, liquidity}
// (pinned by the e2e-fork-v4-liquidity harness).
const LIQUIDITY_SLOT_OFFSET = 3;

// ---------------------------------------------------------------------------
// Pool state via extsload (draft-era PoolManager has no getters)
// base = keccak256(poolId . bytes32(uint256(6)))
// ---------------------------------------------------------------------------
export function poolStateBase(poolId: string): bigint {
  return BigInt(
    ethers.solidityPackedKeccak256(["bytes32", "bytes32"], [poolId, "0x" + "6".padStart(64, "0")])
  );
}

export function slotAt(base: bigint, offset: number): string {
  return "0x" + (base + BigInt(offset)).toString(16).padStart(64, "0");
}

export async function readSlot0(pm: Contract, poolId: string): Promise<bigint> {
  const word = BigInt(await pm.extsload(slotAt(poolStateBase(poolId), 0)));
  return word & ((1n << 160n) - 1n); // sqrtPriceX96 lives in bits [0:160)
}

export async function readLiquidity(pm: Contract, poolId: string): Promise<bigint> {
  const word = BigInt(await pm.extsload(slotAt(poolStateBase(poolId), LIQUIDITY_SLOT_OFFSET)));
  return word & ((1n << 128n) - 1n); // uint128 liquidity lives in bits [0:128)
}

// ---------------------------------------------------------------------------
// Full-range liquidity math (all BigInt, no floats) — same as seed script
// ---------------------------------------------------------------------------
export function fullRangeLiquidity(sqrtP: bigint, a0: bigint, a1: bigint): bigint {
  if (sqrtP <= MIN_SQRT_RATIO || sqrtP >= MAX_SQRT_RATIO) {
    throw new Error(`sqrtPriceX96 out of range: ${sqrtP}`);
  }
  const L0 = (a0 * sqrtP * MAX_SQRT_RATIO) / (Q96 * (MAX_SQRT_RATIO - sqrtP));
  const L1 = (a1 * Q96) / (sqrtP - MIN_SQRT_RATIO);
  return L0 < L1 ? L0 : L1;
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

export async function stopAnvil(anvil: ChildProcess, anvilExited: () => boolean): Promise<void> {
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

export interface AnvilFork {
  proc: ChildProcess;
  rpcUrl: string;
  isDead: () => boolean;
  output: () => string;
}

export async function startAnvilFork(opts: { forkBlockNumber?: number } = {}): Promise<AnvilFork> {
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
    const args = ["--fork-url", forkUrl];
    if (opts.forkBlockNumber !== undefined) {
      args.push("--fork-block-number", String(opts.forkBlockNumber));
    }
    args.push("--port", String(port), "--quiet");
    const proc = spawn("anvil", args, {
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
