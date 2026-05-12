import { ethers } from "hardhat";
import { writeFileSync } from "fs";
import { join } from "path";

async function main(): Promise<void> {
  const [deployer] = await ethers.getSigners();
  console.log("Deploying contracts with account:", deployer.address);
  console.log(
    "Account balance:",
    ethers.formatEther(await ethers.provider.getBalance(deployer.address)),
    "ETH"
  );

  // Deploy BTC-Beta
  const BTCBeta = await ethers.getContractFactory("BTCBeta");
  const btcBeta = await BTCBeta.deploy();
  await btcBeta.waitForDeployment();
  const btcBetaAddr = await btcBeta.getAddress();
  console.log("BTC-Beta (BTCB) deployed to:", btcBetaAddr);

  // Deploy USDT-Beta
  const USDTBeta = await ethers.getContractFactory("USDTBeta");
  const usdtBeta = await USDTBeta.deploy();
  await usdtBeta.waitForDeployment();
  const usdtBetaAddr = await usdtBeta.getAddress();
  console.log("USDT-Beta (USDTB) deployed to:", usdtBetaAddr);

  // Deploy ETH-Beta
  const ETHBeta = await ethers.getContractFactory("ETHBeta");
  const ethBeta = await ETHBeta.deploy();
  await ethBeta.waitForDeployment();
  const ethBetaAddr = await ethBeta.getAddress();
  console.log("ETH-Beta (ETHB) deployed to:", ethBetaAddr);

  console.log("\n=== Token Deployment Summary ===");
  console.log("BTC-Beta: ", btcBetaAddr);
  console.log("USDT-Beta:", usdtBetaAddr);
  console.log("ETH-Beta: ", ethBetaAddr);

  // Save token addresses to tokens.json for use by other scripts
  const tokensOutput = {
    tokens: {
      btcBeta: btcBetaAddr,
      usdtBeta: usdtBetaAddr,
      ethBeta: ethBetaAddr,
    },
  };
  const tokensPath = join(__dirname, "..", "tokens.json");
  writeFileSync(tokensPath, JSON.stringify(tokensOutput, null, 2));
  console.log("\nToken addresses saved to:", tokensPath);
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
