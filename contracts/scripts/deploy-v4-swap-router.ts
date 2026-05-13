import { ethers } from "hardhat";

const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";

async function main() {
  const [deployer] = await ethers.getSigners();
  console.log("Deployer:", deployer.address);

  // Deploy V4SwapRouter
  console.log("\nDeploying V4SwapRouter...");
  const factory = await ethers.getContractFactory("V4SwapRouter");
  const swapRouter = await factory.deploy(V4_POOL_MANAGER);
  await swapRouter.waitForDeployment();
  const swapRouterAddr = await swapRouter.getAddress();
  console.log(`  V4SwapRouter deployed: ${swapRouterAddr}`);

// Deployer is the owner — no transfer needed since PRIVATE_KEY matches KEEPER_ADDR
  console.log(`\n  Owner (deployer): ${deployer.address}`);
  console.log('\n⚠️  No ownership transfer needed — deployer is the Keeper.');

  console.log("\n=== Deployment Summary ===");
  console.log(`  V4SwapRouter: ${swapRouterAddr}`);
  console.log(`  PoolManager:  ${V4_POOL_MANAGER}`);
  console.log(`  Owner:        ${await swapRouter.owner()}`);
  console.log("\nNext steps:");
  console.log("  1. Add swap_router address to deploy/config.json");
  console.log("  2. Keeper EOA must approve ERC20 tokens to SwapRouter");
  console.log("  3. Restart Keeper with updated config");
}

main().catch((e) => { console.error(e); process.exitCode = 1; });