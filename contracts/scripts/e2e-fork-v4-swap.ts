import { ethers } from "ethers";
import { artifacts } from "hardhat";
import type { ChildProcess } from "child_process";
import { spawn } from "child_process";
import net from "net";
import type { Contract } from "ethers";

// End-to-end fork harness (no real key, no broadcast to Sepolia):
// spawns a local anvil fork of Sepolia, seeds ONLY the btcUsdt pool, and proves
// on the real PoolManager bytecode that the DEPLOYED old V4SwapRouter's swap
// reverts with CurrencyNotSettled (0x5212cba1) while the FIXED router's
// executeSwap succeeds. A second swap with NEGATIVE amountSpecified then
// measures the draft-era sign convention (exact-input vs exact-output) —
// the outcome is labeled empirically, never assumed.

// ---------------------------------------------------------------------------
// Fixed addresses / constants
// ---------------------------------------------------------------------------
const PUBLIC_RPC = "https://ethereum-sepolia-rpc.publicnode.com";
const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";
// EOA holding all Beta tokens — impersonated on the fork
const TOKEN_OWNER = "0x338cC641Ef5c36B13A5425b25778E802b9cd51d3";
// The already-deployed (draft-era settle) swap router — the red control target
const OLD_V4_SWAP_ROUTER = "0x8F32a565C39e60fa7A0cb4C78d54373b485f9511";
const TEN_ETH = "0x8ac7230489e80000";

const MIN_SQRT_RATIO = 4295128739n;
const MAX_SQRT_RATIO = 1461446703485210103287273052203988822378723970342n;
const Q96 = 1n << 96n;
const TICK_LOWER = -887220; // full range for tick spacing 60
const TICK_UPPER = 887220;
// Draft-era Pool.State layout: {slot0, feeGrowth0, feeGrowth1, liquidity}
// (pinned by the e2e-fork-v4-liquidity harness).
const LIQUIDITY_SLOT_OFFSET = 3;

// btcUsdt pool: BTCB < USDTB, so currency0 = BTCB, currency1 = USDTB
const BTCB = "0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B";
const USDTB = "0x921368666E8BeaD92fE8548C1F95004e3f1AF07e";
const POOL_KEY = [BTCB, USDTB, 3000, 60, ethers.ZeroAddress] as const;

// Seed amounts (mirrors the V2/V3 LIQ_AMOUNTS in deploy-pools.ts)
const AMOUNT_BTCB = ethers.parseUnits("0.01", 18);
const AMOUNT_USDTB = ethers.parseUnits("2000", 18);

// The swap under test: 0.0001 BTCB -> USDTB, POSITIVE amountSpecified = exact-output on this draft bytecode (exact-input is covered by the CONVENTION PROBE below), no slippage guard
const SWAP_AMOUNT = 1e14; // 0.0001 BTCB
const SQRT_PRICE_LIMIT = 4295128740; // MIN_SQRT_RATIO + 1

// Draft-era PoolManager CurrencyNotSettled selector
const CURRENCY_NOT_SETTLED = "5212cba1";

// ---------------------------------------------------------------------------
// Minimal ABIs
// ---------------------------------------------------------------------------
const PM_ABI = ["function extsload(bytes32 slot) external view returns (bytes32)"];

const LIQ_ROUTER_ABI = [
  "function owner() external view returns (address)",
  "function addLiquidity((address currency0,address currency1,uint24 fee,int24 tickSpacing,address hooks) key, int24 tickLower, int24 tickUpper, uint256 liquidity, uint256 amount0Max, uint256 amount1Max) external returns (int256 delta)",
];

const SWAP_ROUTER_ABI = [
  "function owner() external view returns (address)",
  "function executeSwap((address currency0,address currency1,uint24 fee,int24 tickSpacing,address hooks) key, bool zeroForOne, int256 amountSpecified, uint160 sqrtPriceLimitX96, uint256 amountOutMinimum) external returns (int256 delta)",
  "event SwapExecuted(address indexed currency0, address indexed currency1, uint24 fee, int24 tickSpacing, bool zeroForOne, int256 amountSpecified, uint160 sqrtPriceLimitX96, uint256 amountOutMinimum, int256 delta)",
];

const ERC20_ABI = [
  "function approve(address spender, uint256 amount) external returns (bool)",
  "function allowance(address owner, address spender) external view returns (uint256)",
  "function balanceOf(address account) external view returns (uint256)",
];

// ---------------------------------------------------------------------------
// Pool state via extsload (draft-era PoolManager has no getters)
// base = keccak256(poolId . bytes32(uint256(6)))
// ---------------------------------------------------------------------------
function derivePoolId(): string {
  return ethers.keccak256(
    ethers.AbiCoder.defaultAbiCoder().encode(
      ["address", "address", "uint24", "int24", "address"],
      [POOL_KEY[0], POOL_KEY[1], POOL_KEY[2], POOL_KEY[3], POOL_KEY[4]]
    )
  );
}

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
// BalanceDelta decode: upper 128 bits = amount0, lower 128 bits = amount1,
// each signed (negative = owed to the pool, positive = received from it)
// ---------------------------------------------------------------------------
function unpackDelta(delta: bigint): [bigint, bigint] {
  const amount0 = delta >> 128n; // BigInt >> is arithmetic, sign-preserving
  const raw1 = delta & ((1n << 128n) - 1n);
  const amount1 = raw1 >= 1n << 127n ? raw1 - (1n << 128n) : raw1;
  return [amount0, amount1];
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
    const proc = spawn("anvil", ["--fork-url", forkUrl, "--port", String(port), "--quiet"], {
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

// ---------------------------------------------------------------------------
// Revert-data extraction (ethers v6 hides it in nested info.error.data)
// ---------------------------------------------------------------------------
function revertDataOf(e: unknown): string {
  const err = e as { info?: { error?: { data?: unknown } }; data?: unknown; message?: string };
  const raw = err?.info?.error?.data ?? err?.data;
  if (typeof raw === "string") return raw;
  return `<no revert data: ${err?.message ?? String(e)}>`;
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
    const poolId = derivePoolId();
    console.log(`btcUsdt poolId: ${poolId}`);

    // Impersonate the token owner and fund it with gas ETH
    await provider.send("anvil_impersonateAccount", [TOKEN_OWNER]);
    await provider.send("anvil_setBalance", [TOKEN_OWNER, TEN_ETH]);
    const owner = await provider.getSigner(TOKEN_OWNER);
    console.log(`Impersonated token owner ${TOKEN_OWNER} (funded with 10 ETH)`);

    // -----------------------------------------------------------------------
    // Seed ONLY the btcUsdt pool via the (already fixed) V4LiquidityRouter
    // -----------------------------------------------------------------------
    console.log("\n=== Seeding btcUsdt with V4LiquidityRouter ===");
    const liqArtifact = await artifacts.readArtifact("V4LiquidityRouter");
    const liqFactory = new ethers.ContractFactory(liqArtifact.abi, liqArtifact.bytecode, owner);
    const liqDeployment = await liqFactory.deploy(V4_POOL_MANAGER);
    await liqDeployment.waitForDeployment();
    const liqRouterAddr = await liqDeployment.getAddress();
    const liqRouter = new ethers.Contract(liqRouterAddr, LIQ_ROUTER_ABI, owner);
    console.log(`  Deployed V4LiquidityRouter: ${liqRouterAddr}`);

    const btcb = new ethers.Contract(BTCB, ERC20_ABI, owner);
    const usdtb = new ethers.Contract(USDTB, ERC20_ABI, owner);
    await (await btcb.approve(liqRouterAddr, ethers.MaxUint256)).wait();
    await (await usdtb.approve(liqRouterAddr, ethers.MaxUint256)).wait();
    console.log("  Approved BTCB + USDTB to the liquidity router");

    const sqrtP = await readSlot0(pm, poolId);
    const liquidityToAdd = fullRangeLiquidity(sqrtP, AMOUNT_BTCB, AMOUNT_USDTB);
    const amount0Max = (AMOUNT_BTCB * 11n) / 10n;
    const amount1Max = (AMOUNT_USDTB * 11n) / 10n;
    console.log(
      `  desired: ${ethers.formatUnits(AMOUNT_BTCB, 18)} BTCB + ` +
        `${ethers.formatUnits(AMOUNT_USDTB, 18)} USDTB at sqrtP=${sqrtP} -> L=${liquidityToAdd}`
    );
    await (
      await liqRouter.addLiquidity(
        [POOL_KEY[0], POOL_KEY[1], POOL_KEY[2], POOL_KEY[3], POOL_KEY[4]],
        TICK_LOWER,
        TICK_UPPER,
        liquidityToAdd,
        amount0Max,
        amount1Max
      )
    ).wait();

    const liquidity = await readLiquidity(pm, poolId);
    if (liquidity <= 0n) {
      throw new Error(`SEED FAILED: liquidity slot (base+${LIQUIDITY_SLOT_OFFSET}) is 0 after addLiquidity`);
    }
    console.log(`  Seeded. liquidity slot (base+${LIQUIDITY_SLOT_OFFSET}) = ${liquidity} (> 0 OK)`);

    // -----------------------------------------------------------------------
    // RED CONTROL: the DEPLOYED old router must revert with CurrencyNotSettled
    // -----------------------------------------------------------------------
    console.log("\n=== RED CONTROL: deployed old V4SwapRouter swap must revert ===");
    if ((await provider.getCode(OLD_V4_SWAP_ROUTER)) === "0x") {
      throw new Error(`old router ${OLD_V4_SWAP_ROUTER} has no bytecode on the fork`);
    }
    const oldRouter = new ethers.Contract(OLD_V4_SWAP_ROUTER, SWAP_ROUTER_ABI, provider);
    const oldOwner = await oldRouter.owner();
    console.log(`  old router owner: ${oldOwner}`);
    if (oldOwner.toLowerCase() !== TOKEN_OWNER.toLowerCase()) {
      throw new Error(
        `old router owner ${oldOwner} != token owner ${TOKEN_OWNER} — cannot fund/approve from the impersonated owner`
      );
    }
    const oldRouterRW = new ethers.Contract(OLD_V4_SWAP_ROUTER, SWAP_ROUTER_ABI, owner);
    await (await btcb.approve(OLD_V4_SWAP_ROUTER, ethers.MaxUint256)).wait();
    await (await usdtb.approve(OLD_V4_SWAP_ROUTER, ethers.MaxUint256)).wait();
    console.log("  Approved BTCB + USDTB to the old router");

    let redReverted = false;
    try {
      const delta = await oldRouterRW.executeSwap.staticCall(
        [POOL_KEY[0], POOL_KEY[1], POOL_KEY[2], POOL_KEY[3], POOL_KEY[4]],
        true,
        SWAP_AMOUNT,
        SQRT_PRICE_LIMIT,
        0
      );
      console.log(`  UNEXPECTED SUCCESS: executeSwap returned delta=${delta}`);
    } catch (e) {
      redReverted = true;
      const data = revertDataOf(e);
      console.log(`  Reverted as predicted. Revert data: ${data}`);
      if (!data.toLowerCase().includes(CURRENCY_NOT_SETTLED)) {
        throw new Error(
          `RED CONTROL FAILED: reverted but not with ${CURRENCY_NOT_SETTLED} (CurrencyNotSettled): ${data}`
        );
      }
    }
    if (!redReverted) {
      throw new Error(
        "RED CONTROL FAILED: the deployed old V4SwapRouter swap succeeded — the draft-era settle defect is not reproducing"
      );
    }

    // -----------------------------------------------------------------------
    // GREEN: the FIXED router's executeSwap must succeed
    // -----------------------------------------------------------------------
    console.log("\n=== GREEN: fixed V4SwapRouter executeSwap ===");
    const swapArtifact = await artifacts.readArtifact("V4SwapRouter");
    const swapFactory = new ethers.ContractFactory(swapArtifact.abi, swapArtifact.bytecode, owner);
    const swapDeployment = await swapFactory.deploy(V4_POOL_MANAGER);
    await swapDeployment.waitForDeployment();
    const swapRouterAddr = await swapDeployment.getAddress();
    const swapRouter = new ethers.Contract(swapRouterAddr, SWAP_ROUTER_ABI, owner);
    console.log(`  Deployed fixed V4SwapRouter: ${swapRouterAddr}`);
    await (await btcb.approve(swapRouterAddr, ethers.MaxUint256)).wait();
    await (await usdtb.approve(swapRouterAddr, ethers.MaxUint256)).wait();
    console.log("  Approved BTCB + USDTB to the fixed router");

    const usdtBefore = await usdtb.balanceOf(TOKEN_OWNER);
    const btcBefore = await btcb.balanceOf(TOKEN_OWNER);
    const tx = await swapRouter.executeSwap(
      [POOL_KEY[0], POOL_KEY[1], POOL_KEY[2], POOL_KEY[3], POOL_KEY[4]],
      true,
      SWAP_AMOUNT,
      SQRT_PRICE_LIMIT,
      0
    );
    const receipt = await tx.wait();
    if (receipt === null) throw new Error("executeSwap receipt is null");
    console.log(`  Swap tx mined: ${receipt.hash}`);

    let sawEvent = false;
    for (const log of receipt.logs) {
      if (log.address.toLowerCase() !== swapRouterAddr.toLowerCase()) continue;
      try {
        const parsed = swapRouter.interface.parseLog({ topics: [...log.topics], data: log.data });
        if (parsed && parsed.name === "SwapExecuted") {
          sawEvent = true;
          console.log(
            `  SwapExecuted: zeroForOne=${parsed.args.zeroForOne} ` +
              `amountSpecified=${parsed.args.amountSpecified} delta=${parsed.args.delta}`
          );
        }
      } catch {
        // not a router event
      }
    }
    if (!sawEvent) {
      throw new Error("GREEN FAILED: no SwapExecuted event in the swap receipt");
    }

    const usdtAfter = await usdtb.balanceOf(TOKEN_OWNER);
    const btcAfter = await btcb.balanceOf(TOKEN_OWNER);
    console.log(
      `  Owner balances: USDTB ${usdtBefore} -> ${usdtAfter} (+${usdtAfter - usdtBefore}), ` +
        `BTCB ${btcBefore} -> ${btcAfter} (${btcAfter - btcBefore})`
    );
    if (!(usdtAfter > usdtBefore)) {
      throw new Error(
        `GREEN FAILED: owner USDTB balance did not increase (${usdtBefore} -> ${usdtAfter})`
      );
    }

    // -----------------------------------------------------------------------
    // CONVENTION PROBE: negative amountSpecified (-1e14), same key/limit/min.
    // Measures whether this draft-era bytecode treats NEGATIVE as exact input
    // (modern v4 convention) or something else. The outcome is labeled from
    // the observed balances/delta — a revert is a labeled "other", never an
    // unclassified death. The fixed router already holds MaxUint256 approvals.
    // -----------------------------------------------------------------------
    console.log("\n=== CONVENTION PROBE: negative amountSpecified (-1e14) ===");
    // BigInt() wraps are no-ops at runtime (ethers already returns bigint) but
    // pin the type: the dynamic balanceOf method infers as number under tsc.
    const usdtBeforeNeg = BigInt(await usdtb.balanceOf(TOKEN_OWNER));
    const btcBeforeNeg = BigInt(await btcb.balanceOf(TOKEN_OWNER));
    let negDelta: bigint | null = null;
    let convention: string;
    try {
      const negTx = await swapRouter.executeSwap(
        [POOL_KEY[0], POOL_KEY[1], POOL_KEY[2], POOL_KEY[3], POOL_KEY[4]],
        true,
        -SWAP_AMOUNT,
        SQRT_PRICE_LIMIT,
        0
      );
      const negReceipt = await negTx.wait();
      if (negReceipt === null) throw new Error("negative-leg receipt is null");
      for (const log of negReceipt.logs) {
        if (log.address.toLowerCase() !== swapRouterAddr.toLowerCase()) continue;
        try {
          const parsed = swapRouter.interface.parseLog({ topics: [...log.topics], data: log.data });
          if (parsed && parsed.name === "SwapExecuted") {
            negDelta = BigInt(parsed.args.delta);
            console.log(
              `  SwapExecuted: amountSpecified=${parsed.args.amountSpecified} delta=${negDelta}`
            );
          }
        } catch {
          // not a router event
        }
      }
      if (negDelta !== null) {
        const [amount0, amount1] = unpackDelta(negDelta);
        console.log(`  Event delta decoded: amount0=${amount0}, amount1=${amount1}`);
      }

      const usdtAfterNeg = BigInt(await usdtb.balanceOf(TOKEN_OWNER));
      const btcAfterNeg = BigInt(await btcb.balanceOf(TOKEN_OWNER));
      const owedBtc = btcBeforeNeg - btcAfterNeg; // > 0 = owner paid BTCB (input)
      const outUsdt = usdtAfterNeg - usdtBeforeNeg; // > 0 = owner received USDTB (output)
      console.log(
        `  Owner balances: BTCB ${btcBeforeNeg} -> ${btcAfterNeg} (owed input ${owedBtc}), ` +
          `USDTB ${usdtBeforeNeg} -> ${usdtAfterNeg} (output ${outUsdt})`
      );

      if (owedBtc === BigInt(SWAP_AMOUNT) && outUsdt > 0n) {
        convention = "negative=exact-input";
      } else {
        convention =
          `other: owed BTCB ${owedBtc} wei, received USDTB ${outUsdt} wei ` +
          `(pool-given output), event delta=${negDelta ?? "<no event decoded>"}`;
      }
    } catch (e) {
      convention = `other: negative leg reverted (${revertDataOf(e)})`;
    }
    console.log(`SWAP-CONVENTION ${convention}`);

    console.log("\nFORK-V4-SWAP-PASSED");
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
