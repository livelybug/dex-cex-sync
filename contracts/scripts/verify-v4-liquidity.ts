import { ethers } from "hardhat";
// Pull in the hardhat-ethers type augmentation so this file also typechecks
// standalone (without hardhat.config.ts in the tsc program)
import "@nomicfoundation/hardhat-ethers";
import { checkPool, loadPools } from "./v4-pools";

// READ-ONLY verification: works with no signer (provider only), e.g. against the
// public RPC: SEPOLIA_RPC_URL=https://ethereum-sepolia-rpc.publicnode.com npx hardhat run ...

// ---------------------------------------------------------------------------
// Fixed addresses / constants
// ---------------------------------------------------------------------------
const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";
const V4_QUOTER = "0x61b3f2011a92d183c7dbadbda940a7555ccf9227";

// ---------------------------------------------------------------------------
// Minimal ABIs
// ---------------------------------------------------------------------------
const PM_ABI = ["function extsload(bytes32 slot) external view returns (bytes32)"];

const QUOTER_ABI = [
  "function quoteExactInputSingle(((address currency0,address currency1,uint24 fee,int24 tickSpacing,address hooks) poolKey,bool zeroForOne,uint128 exactAmount,bytes hookData)) returns (uint256 amountOut, uint256 gasEstimate)",
];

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
