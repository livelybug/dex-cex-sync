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

  // Transfer ownership to Keeper EOA
  const keeperAddr = process.env.KEEPER_ADDR;
  if (keeperAddr && keeperAddr !== deployer.address) {
    console.log(`\nTransferring ownership to Keeper: ${keeperAddr}`);
    const tx = await swapRouter.transferOwnership(keeperAddr);
    await tx.wait();
    console.log(`  ✅ Ownership transferred`);
  } else {
    console.log(`\n⚠️  Deployer is the owner. Transfer ownership to Keeper manually:`);
    console.log(`  await swapRouter.transferOwnership("${keeperAddr || "KEEPER_ADDRESS"}")`);
  }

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