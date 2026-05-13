import { ethers, NonceManager } from "hardhat";
import { readFileSync, writeFileSync, existsSync } from "fs";
import { join } from "path";

// ---------------------------------------------------------------------------
// Addresses (can be overridden via environment variables)
// ---------------------------------------------------------------------------
const V2_ROUTER_ADDR =
  process.env.V2_ROUTER || "0xeE567Fe1712Faf6149d80dA1E6934E354124CfE3";
const V3_FACTORY_ADDR =
  process.env.V3_FACTORY || "0x0227628f3F023bb0B980b67D528571c95c6DaC1c";
const V3_POSITION_MANAGER_ADDR =
  process.env.V3_NFT_MANAGER || "0x1238536071E1c677A632429e3655c799b22cDA52";
const V4_POOL_MANAGER_ADDR =
  process.env.V4_POOL_MANAGER || "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";

// Fee tier for V3 pools
const V3_FEE = 3000; // 0.30%

// ---------------------------------------------------------------------------
// Minimal ABIs
// ---------------------------------------------------------------------------

const ERC20_ABI = [
  "function approve(address spender, uint256 amount) external returns (bool)",
  "function balanceOf(address account) external view returns (uint256)",
  "function decimals() external view returns (uint8)",
  "function allowance(address owner, address spender) external view returns (uint256)",
];

async function ensureApproval(
  token: ethers.Contract,
  spender: string,
  amount: bigint
): Promise<void> {
  const owner = await token.runner!.getAddress();
  const currentAllowance = await token.allowance(owner, spender);
  if (currentAllowance >= amount) return;
  await (await token.approve(spender, amount)).wait();
}

const V2_FACTORY_ABI = [
  "function getPair(address tokenA, address tokenB) external view returns (address pair)",
  "function createPair(address tokenA, address tokenB) external returns (address pair)",
];

const V2_ROUTER_ABI = [
  "function factory() external view returns (address)",
  "function addLiquidity(address tokenA, address tokenB, uint256 amountADesired, uint256 amountBDesired, uint256 amountAMin, uint256 amountBMin, address to, uint256 deadline) external returns (uint256 amountA, uint256 amountB, uint256 liquidity)",
];

const V3_FACTORY_ABI = [
  "function getPool(address tokenA, address tokenB, uint24 fee) external view returns (address pool)",
  "function createPool(address tokenA, address tokenB, uint24 fee) external returns (address pool)",
];

const V3_POSITION_MANAGER_ABI = [
  "function mint(tuple(address token0, address token1, uint24 fee, int24 tickLower, int24 tickUpper, uint256 amount0Desired, uint256 amount1Desired, uint256 amount0Min, uint256 amount1Min, address recipient, uint256 deadline) params) external payable returns (uint256 tokenId, uint128 liquidity, uint256 amount0, uint256 amount1)",
];

// V4 PoolManager ABI: V4 has NO getPool(address,address,uint24). 
// Pool check uses getSlot0(bytes32 poolId).
const V4_POOL_MANAGER_ABI = [
  "function getSlot0(bytes32 poolId) external view returns (uint160 sqrtPriceX96, int24 tick, uint24, uint24)",
  "function unlock(bytes calldata data) external returns (bytes memory)",
];

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface TokenConfig {
  symbol: string;
  address: string;
}

interface PoolConfig {
  tokenA: TokenConfig;
  tokenB: TokenConfig;
  label: string;
}

interface TokensFile {
  tokens: {
    btcBeta: string;
    usdtBeta: string;
    ethBeta: string;
  };
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function loadTokenAddresses(): TokenConfig[] {
  const tokensPath = join(__dirname, "..", "tokens.json");
  if (existsSync(tokensPath)) {
    const raw = readFileSync(tokensPath, "utf-8");
    const parsed: TokensFile = JSON.parse(raw);
    return [
      { symbol: "BTCB", address: parsed.tokens.btcBeta },
      { symbol: "USDTB", address: parsed.tokens.usdtBeta },
      { symbol: "ETHB", address: parsed.tokens.ethBeta },
    ];
  }

  const btcAddr = process.env.BTC_BETA_ADDR;
  const usdtAddr = process.env.USDT_BETA_ADDR;
  const ethAddr = process.env.ETH_BETA_ADDR;

  if (!btcAddr || !usdtAddr || !ethAddr) {
    throw new Error(
      "Token addresses not found. Set BTC_BETA_ADDR, USDT_BETA_ADDR, ETH_BETA_ADDR env vars, or provide tokens.json"
    );
  }

  return [
    { symbol: "BTCB", address: btcAddr },
    { symbol: "USDTB", address: usdtAddr },
    { symbol: "ETHB", address: ethAddr },
  ];
}

function sortTokens(
  a: string,
  b: string
): { token0: string; token1: string } {
  return a.toLowerCase() < b.toLowerCase()
    ? { token0: a, token1: b }
    : { token0: b, token1: a };
}

async function getBinancePrice(symbol: string): Promise<number> {
  try {
    const url = `https://api.binance.com/api/v3/ticker/price?symbol=${symbol}`;
    const res = await fetch(url);
    const data = (await res.json()) as { price: string };
    return parseFloat(data.price);
  } catch {
    console.warn(`Warning: Could not fetch Binance price for ${symbol}`);
    return 0;
  }
}

function priceToSqrtPriceX96(
  price: number,
  decimals0: number,
  decimals1: number
): bigint {
  const decimalAdjust = 10 ** (decimals1 - decimals0);
  const adjustedPrice = price * decimalAdjust;
  const sqrtPrice = Math.sqrt(adjustedPrice);
  const sqrtPriceScaled = sqrtPrice * 2 ** 96;
  return BigInt(Math.floor(sqrtPriceScaled));
}

function priceToTick(
  price: number,
  decimals0: number,
  decimals1: number
): number {
  const decimalAdjust = 10 ** (decimals1 - decimals0);
  const adjustedPrice = price * decimalAdjust;
  return Math.floor(Math.log(adjustedPrice) / Math.log(1.0001));
}

function alignTick(tick: number, spacing: number): number {
  const snapped = Math.floor(tick / spacing) * spacing;
  const MIN_TICK = -887272;
  const MAX_TICK = 887272;
  if (snapped < MIN_TICK) return MIN_TICK;
  if (snapped > MAX_TICK) return MAX_TICK;
  return snapped;
}

async function main(): Promise<void> {
  const [deployer] = await ethers.getSigners();
  console.log("Deploying pools with account:", deployer.address);

  const tokens = loadTokenAddresses();
  console.log("\nToken addresses:");
  for (const t of tokens) {
    console.log(`  ${t.symbol}: ${t.address}`);
  }

  const decimals: Record<string, number> = {};
  for (const t of tokens) {
    // All tokens use 18 decimals — hardcoded to avoid RPC issues
    decimals[t.symbol] = 18;
  }

  const poolPairs: PoolConfig[] = [
    { tokenA: tokens[0], tokenB: tokens[1], label: "BTCB/USDTB" },
    { tokenA: tokens[2], tokenB: tokens[1], label: "ETHB/USDTB" },
    { tokenA: tokens[2], tokenB: tokens[0], label: "ETHB/BTCB" },
  ];

  const LIQ_AMOUNTS: Record<string, bigint> = {
    BTCB: ethers.parseUnits("0.01", decimals.BTCB),
    USDTB: ethers.parseUnits("2000", decimals.USDTB),
    ETHB: ethers.parseUnits("0.1", decimals.ETHB),
  };

  // =========================================================================
  // V2 POOLS
  // =========================================================================
  console.log("\n========== V2 Pools ==========");

  const v2Router = new ethers.Contract(V2_ROUTER_ADDR, V2_ROUTER_ABI, deployer);
  let v2FactoryAddr: string;

  try {
    v2FactoryAddr = await v2Router.factory();
    console.log("V2 Factory:", v2FactoryAddr);
  } catch {
    console.warn(
      "Could not get V2 Factory from Router. V2 Router may not be deployed on Sepolia."
    );
    v2FactoryAddr = process.env.V2_FACTORY || "";
  }

  const v2PoolAddrs: Record<string, string> = {};
  if (!v2FactoryAddr || v2FactoryAddr === ethers.ZeroAddress) {
    console.warn("V2 Factory address unavailable, skipping V2 pools.");
  } else {
    const v2Factory = new ethers.Contract(v2FactoryAddr, V2_FACTORY_ABI, deployer);

    for (const pair of poolPairs) {
      console.log(`\n--- ${pair.label} (V2) ---`);
    const { token0, token1 } = sortTokens(
      pair.tokenA.address,
      pair.tokenB.address
    );

    let pairAddr = await v2Factory.getPair(token0, token1);
    if (pairAddr !== ethers.ZeroAddress) {
      console.log(`  Pair already exists: ${pairAddr}`);
    } else {
      console.log("  Creating pair...");
      const tx = await v2Factory.createPair(token0, token1);
      await tx.wait();
      pairAddr = await v2Factory.getPair(token0, token1);
      console.log(`  Pair created: ${pairAddr}`);
    }

    const key = pair.label.replace("/", "").toLowerCase();
    v2PoolAddrs[key] = pairAddr;

    const tokenAContract = new ethers.Contract(
      pair.tokenA.address,
      ERC20_ABI,
      deployer
    );
    const tokenBContract = new ethers.Contract(
      pair.tokenB.address,
      ERC20_ABI,
      deployer
    );

    const amountA = LIQ_AMOUNTS[pair.tokenA.symbol];
    const amountB = LIQ_AMOUNTS[pair.tokenB.symbol];

    console.log("  Checking token approvals for V2 Router...");
    await ensureApproval(tokenAContract, V2_ROUTER_ADDR, amountA);
    await ensureApproval(tokenBContract, V2_ROUTER_ADDR, amountB);

    const deadline = Math.floor(Date.now() / 1000) + 1200;
    console.log(
      `  Adding liquidity: ${ethers.formatUnits(amountA, decimals[pair.tokenA.symbol])} ${pair.tokenA.symbol} + ${ethers.formatUnits(amountB, decimals[pair.tokenB.symbol])} ${pair.tokenB.symbol}`
    );

    try {
      const tx = await v2Router.addLiquidity(
        pair.tokenA.address,
        pair.tokenB.address,
        amountA,
        amountB,
        0,
        0,
        deployer.address,
        deadline
      );
      await tx.wait();
      console.log("  Liquidity added.");
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      console.error(`  Failed to add V2 liquidity: ${msg}`);
    }
  }
  }

  // =========================================================================
  // V3 POOLS
  // =========================================================================
  console.log("\n========== V3 Pools ==========");

  const v3Factory = new ethers.Contract(V3_FACTORY_ADDR, V3_FACTORY_ABI, deployer);
  const v3PositionManager = new ethers.Contract(
    V3_POSITION_MANAGER_ADDR,
    V3_POSITION_MANAGER_ABI,
    deployer
  );

  const v3PoolAddrs: Record<string, string> = {};

  const btcPrice = await getBinancePrice("BTCUSDT");
  const ethPrice = await getBinancePrice("ETHUSDT");
  console.log(`\nBinance prices: BTC/USDT = ${btcPrice}, ETH/USDT = ${ethPrice}`);

  const pairPrices: Record<string, number> = {
    btcbusdtb: btcPrice,
    ethbusdtb: ethPrice,
    ethbbtcb: btcPrice > 0 && ethPrice > 0 ? ethPrice / btcPrice : 0,
  };

  for (const pair of poolPairs) {
    console.log(`\n--- ${pair.label} (V3) ---`);
    const { token0, token1 } = sortTokens(
      pair.tokenA.address,
      pair.tokenB.address
    );

    let poolAddr = await v3Factory.getPool(token0, token1, V3_FEE);
    if (poolAddr !== ethers.ZeroAddress) {
      console.log(`  Pool already exists: ${poolAddr}`);
    } else {
      console.log(`  Creating pool with fee tier ${V3_FEE}...`);
      try {
        const tx = await v3Factory.createPool(token0, token1, V3_FEE);
        await tx.wait();
        poolAddr = await v3Factory.getPool(token0, token1, V3_FEE);
        console.log(`  Pool created: ${poolAddr}`);
      } catch (err: unknown) {
        const msg = err instanceof Error ? err.message : String(err);
        console.error(`  Failed to create V3 pool: ${msg}`);
        continue;
      }
    }

    const key = pair.label.replace("/", "").toLowerCase();
    v3PoolAddrs[key] = poolAddr;

    const priceKey = key as keyof typeof pairPrices;
    const currentPrice = pairPrices[priceKey] || 0;

    let tickLower: number;
    let tickUpper: number;
    let sqrtPriceX96: bigint;

    if (currentPrice > 0) {
      const d0 = decimals[pair.tokenA.symbol];
      const d1 = decimals[pair.tokenB.symbol];
      const token0IsA =
        pair.tokenA.address.toLowerCase() === token0.toLowerCase();
      const token0Dec = token0IsA ? d0 : d1;
      const token1Dec = token0IsA ? d1 : d0;
      const priceToken1PerToken0 = token0IsA ? currentPrice : 1 / currentPrice;

      const tick = priceToTick(priceToken1PerToken0, token0Dec, token1Dec);
      const tickRange = Math.floor(Math.log(1.2) / Math.log(1.0001));
      tickLower = tick - tickRange;
      tickUpper = tick + tickRange;

      sqrtPriceX96 = priceToSqrtPriceX96(
        priceToken1PerToken0,
        token0Dec,
        token1Dec
      );
      console.log(`  Current tick: ${tick}, range: [${tickLower}, ${tickUpper}]`);
    } else {
      tickLower = -887272;
      tickUpper = 887272;
      sqrtPriceX96 = BigInt("79228162514264337593543950336"); // 1 * 2^96
      console.log("  Using full-range (no Binance price)");
    }

    // Initialize pool if needed (first mint requires pool to be initialized)
    const poolContract = new ethers.Contract(poolAddr, [
      "function slot0() external view returns (uint160 sqrtPriceX96, int24 tick, uint16 observationIndex, uint16 observationCardinality, uint16 observationCardinalityNext, uint32 feeProtocol, bool unlocked)",
      "function initialize(uint160 sqrtPriceX96) external",
      "function tickSpacing() external view returns (int24)",
    ], deployer);
    const slot0State = await poolContract.slot0();
    if (slot0State.sqrtPriceX96 === 0n) {
      console.log("  Initializing pool...");
      await (await poolContract.initialize(sqrtPriceX96)).wait();
      console.log("  Pool initialized.");
    }

    const tickSpacing = Number(await poolContract.tickSpacing());
    tickLower = alignTick(tickLower, tickSpacing);
    tickUpper = alignTick(tickUpper, tickSpacing);

    const tokenAContract = new ethers.Contract(
      pair.tokenA.address,
      ERC20_ABI,
      deployer
    );
    const tokenBContract = new ethers.Contract(
      pair.tokenB.address,
      ERC20_ABI,
      deployer
    );

    const amountA = LIQ_AMOUNTS[pair.tokenA.symbol];
    const amountB = LIQ_AMOUNTS[pair.tokenB.symbol];

    console.log("  Checking token approvals for V3 Position Manager...");
    await ensureApproval(tokenAContract, V3_POSITION_MANAGER_ADDR, amountA);
    await ensureApproval(tokenBContract, V3_POSITION_MANAGER_ADDR, amountB);

    const deadline = Math.floor(Date.now() / 1000) + 1200;
    console.log(
      `  Minting V3 position: ${ethers.formatUnits(amountA, decimals[pair.tokenA.symbol])} ${pair.tokenA.symbol} + ${ethers.formatUnits(amountB, decimals[pair.tokenB.symbol])} ${pair.tokenB.symbol}`
    );

    try {
      const isToken0A =
        pair.tokenA.address.toLowerCase() === token0.toLowerCase();
      const tx = await v3PositionManager.mint({
        token0: token0,
        token1: token1,
        fee: V3_FEE,
        tickLower: tickLower,
        tickUpper: tickUpper,
        amount0Desired: isToken0A ? amountA : amountB,
        amount1Desired: isToken0A ? amountB : amountA,
        amount0Min: 0,
        amount1Min: 0,
        recipient: deployer.address,
        deadline: deadline,
      });
      const receipt = await tx.wait();
      console.log(`  V3 position minted. Tx: ${receipt.hash}`);
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      console.error(`  Failed to mint V3 position: ${msg}`);
    }
  }

  // =========================================================================
  // V4 POOLS (via unlock callback pattern)
  // =========================================================================
  console.log("\n========== V4 Pools ==========");

  const v4PoolAddrs: Record<string, string> = {};

  // Deploy V4Initializer (minimal contract that calls V4 PoolManager.initialize
  // through the required unlock callback pattern)
  console.log("\nDeploying V4 pool initializer...");
  const V4Initializer = await ethers.getContractFactory("V4Initializer");
  const v4Initializer = await V4Initializer.deploy(V4_POOL_MANAGER_ADDR);
  await v4Initializer.waitForDeployment();
  const v4InitializerAddr = await v4Initializer.getAddress();
  console.log(`  V4 Initializer: ${v4InitializerAddr}`);

  const v4PoolManager = new ethers.Contract(
    V4_POOL_MANAGER_ADDR,
    V4_POOL_MANAGER_ABI,
    deployer
  );

  for (const pair of poolPairs) {
    console.log(`\n--- ${pair.label} (V4) ---`);
    const { token0, token1 } = sortTokens(
      pair.tokenA.address,
      pair.tokenB.address
    );

    const v4Fee = 3000;
    const tickSpacing = 60;
    
    // V4 PoolId = keccak256(abi.encode(currency0, currency1, fee, tickSpacing, hooks))
    // IMPORTANT: V4 uses abi.encode (32-byte padded), NOT abi.encodePacked
    const poolId = ethers.keccak256(
      ethers.AbiCoder.defaultAbiCoder().encode(
        ["address", "address", "uint24", "int24", "address"],
        [token0, token1, v4Fee, tickSpacing, ethers.ZeroAddress]
      )
    );

    // Check if pool already exists via getSlot0 (sqrtPriceX96 != 0)
    try {
      const slot0 = await v4PoolManager.getSlot0(poolId);
      if (slot0.sqrtPriceX96 !== 0n) {
        console.log(`  Pool already initialized (tick=${slot0.tick})`);
        const key = pair.label.replace("/", "").toLowerCase();
        v4PoolAddrs[key] = poolId; // store poolId, not address
        continue;
      }
    } catch {
      // getSlot0 may not be available; proceed to initialize
    }

    const key = pair.label.replace("/", "").toLowerCase();
    v4PoolAddrs[key] = poolId; // store poolId regardless of init outcome
    const priceKey = key as keyof typeof pairPrices;
    const currentPrice = pairPrices[priceKey] || 0;

    let sqrtPriceX96: bigint;
    if (currentPrice > 0) {
      const d0 = decimals[pair.tokenA.symbol];
      const d1 = decimals[pair.tokenB.symbol];
      const token0IsA =
        pair.tokenA.address.toLowerCase() === token0.toLowerCase();
      const token0Dec = token0IsA ? d0 : d1;
      const token1Dec = token0IsA ? d1 : d0;
      const priceToken1PerToken0 = token0IsA
        ? currentPrice
        : 1 / currentPrice;
      sqrtPriceX96 = priceToSqrtPriceX96(
        priceToken1PerToken0,
        token0Dec,
        token1Dec
      );
    } else {
      sqrtPriceX96 = BigInt("79228162514264337593543950336");
    }

    try {
      console.log("  Initializing V4 pool...");
      const tx = await v4Initializer.initializePool(
        token0,
        token1,
        v4Fee,
        60, // tickSpacing for 0.30% fee tier
        sqrtPriceX96
      );
      await tx.wait();
      console.log(`  V4 pool initialized. Tx: ${tx.hash}`);

      // V4: pools identified by PoolId, not address
      v4PoolAddrs[key] = poolId;
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      // PoolAlreadyInitialized (0x7983c051) — pool was initialized in previous run
      if (msg.includes("7983c051") || msg.includes("PoolAlreadyInitialized")) {
        console.log(`  V4 pool already initialized.`);
        v4PoolAddrs[key] = poolId;
      } else {
        console.error(`  V4 pool init failed: ${msg}`);
      }
    }
  }

  // =========================================================================
  // Summary
  // =========================================================================
  console.log("\n========== Pool Deployment Summary ==========");
  console.log("\nV2 Pools:");
  for (const [key, addr] of Object.entries(v2PoolAddrs)) {
    console.log(`  ${key}: ${addr}`);
  }
  console.log("\nV3 Pools:");
  for (const [key, addr] of Object.entries(v3PoolAddrs)) {
    console.log(`  ${key}: ${addr}`);
  }
  console.log("\nV4 Pools:");
  for (const [key, addr] of Object.entries(v4PoolAddrs)) {
    console.log(`  ${key}: ${addr}`);
  }
  // =========================================================================
  // Save pools.json for export-config.ts
  // =========================================================================
  const KEY_MAP: Record<string, string> = {
    btcbusdtb: "btcUsdt",
    ethbusdtb: "ethUsdt",
    ethbbtcb: "ethBtc",
  };

  const remapKeys = (obj: Record<string, string>): Record<string, string> => {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(obj)) {
      out[KEY_MAP[k] || k] = v;
    }
    return out;
  };

  const poolsOutput = {
    pools: {
      v2: remapKeys(v2PoolAddrs),
      v3: remapKeys(v3PoolAddrs),
      v4: remapKeys(v4PoolAddrs),
    },
  };
  const poolsPath = join(__dirname, "..", "pools.json");
  writeFileSync(poolsPath, JSON.stringify(poolsOutput, null, 2));
  console.log(`\nPool addresses saved to: ${poolsPath}`);
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
