import { ethers } from "hardhat";
// Pull in the hardhat-ethers type augmentation so this file also typechecks
// standalone (without hardhat.config.ts in the tsc program)
import "@nomicfoundation/hardhat-ethers";
import { existsSync, readFileSync } from "fs";
import { join } from "path";

const V4_POOL_MANAGER = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";

const ROUTER_ABI = ["function owner() external view returns (address)"];

// deploy/contracts.json at the repo root (owned by leaf 1.3.1 — this script only reads it)
function loadRecordedRouter(): string | undefined {
  const contractsPath = join(__dirname, "..", "..", "deploy", "contracts.json");
  if (!existsSync(contractsPath)) return undefined;
  const contracts = JSON.parse(readFileSync(contractsPath, "utf-8"));
  const addr = contracts?.contracts?.v4LiquidityRouter;
  if (typeof addr === "string" && ethers.isAddress(addr)) {
    return ethers.getAddress(addr);
  }
  return undefined;
}

async function main() {
  const [deployer] = await ethers.getSigners();
  console.log("Deployer:", deployer.address);

  // Idempotent: if deploy/contracts.json records a router that has bytecode, reuse it
  const recorded = loadRecordedRouter();
  if (recorded) {
    const code = await ethers.provider.getCode(recorded);
    if (code !== "0x") {
      console.log(`V4LiquidityRouter already deployed at ${recorded} (bytecode present), skipping deploy`);
      console.log(`V4LIQUIDITYROUTER-DEPLOYED ${recorded}`);
      return;
    }
    console.log(`Recorded router ${recorded} has no bytecode on chain, redeploying`);
  }

  console.log(`Deploying V4LiquidityRouter (PoolManager ${V4_POOL_MANAGER})...`);
  const factory = await ethers.getContractFactory("V4LiquidityRouter");
  const router = await factory.deploy(V4_POOL_MANAGER);
  await router.waitForDeployment();
  const routerAddr = await router.getAddress();
  const owner = await new ethers.Contract(routerAddr, ROUTER_ABI, ethers.provider).owner();
  console.log(`  Deployed: ${routerAddr} (owner: ${owner})`);
  console.log(`V4LIQUIDITYROUTER-DEPLOYED ${routerAddr}`);
  console.log(
    "NOTE: record this address as contracts.v4LiquidityRouter in ../deploy/contracts.json" +
      " (this script does not write that file)."
  );
}

main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
