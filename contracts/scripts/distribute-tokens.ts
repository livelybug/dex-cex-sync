import { ethers } from "hardhat";
import { readFileSync, existsSync } from "fs";
import { join } from "path";

interface TokensFile {
  tokens: {
    btcBeta: string;
    usdtBeta: string;
    ethBeta: string;
  };
}

function loadTokenAddresses(): { btc: string; usdt: string; eth: string } {
  const tokensPath = join(__dirname, "..", "tokens.json");
  if (existsSync(tokensPath)) {
    const raw = readFileSync(tokensPath, "utf-8");
    const parsed: TokensFile = JSON.parse(raw);
    return {
      btc: parsed.tokens.btcBeta,
      usdt: parsed.tokens.usdtBeta,
      eth: parsed.tokens.ethBeta,
    };
  }

  const btc = process.env.BTC_BETA_ADDR;
  const usdt = process.env.USDT_BETA_ADDR;
  const eth = process.env.ETH_BETA_ADDR;

  if (!btc || !usdt || !eth) {
    throw new Error(
      "Token addresses not found. Set BTC_BETA_ADDR, USDT_BETA_ADDR, ETH_BETA_ADDR env vars, or provide tokens.json"
    );
  }

  return { btc, usdt, eth };
}

async function main(): Promise<void> {
  const [deployer] = await ethers.getSigners();
  console.log("Distributing tokens with account:", deployer.address);

  const keeperAddr = process.env.KEEPER_ADDR;
  if (!keeperAddr) {
    throw new Error("KEEPER_ADDR environment variable is required");
  }
  console.log("Keeper address:", keeperAddr);

  const testAddr = process.env.TEST_ADDR || "";
  if (testAddr) {
    console.log("Test account:", testAddr);
  }

  const addrs = loadTokenAddresses();

  const TOKEN_ABI = [
    "function mint(address to, uint256 amount) external",
    "function balanceOf(address) external view returns (uint256)",
  ];

  const btcContract = new ethers.Contract(addrs.btc, TOKEN_ABI, deployer);
  const usdtContract = new ethers.Contract(addrs.usdt, TOKEN_ABI, deployer);
  const ethContract = new ethers.Contract(addrs.eth, TOKEN_ABI, deployer);

  // Mint amounts for Keeper
  const BTCB_KEEPER = ethers.parseUnits("4999000", 18);
  const ETHB_KEEPER = ethers.parseUnits("400000000", 18);
  const USDTB_KEEPER = ethers.parseUnits("400000000", 18);

  // Mint amounts for test account
  const BTCB_TEST = ethers.parseUnits("0.1", 18);
  const ETHB_TEST = ethers.parseUnits("10", 18);
  const USDTB_TEST = ethers.parseUnits("20000", 18);

  // Mint amounts for deployer (for pool liquidity)
  const DEPLOYER_BTC = ethers.parseUnits("10", 18);
  const DEPLOYER_USDT = ethers.parseUnits("100000", 18);
  const DEPLOYER_ETH = ethers.parseUnits("100", 18);

  // =========================================================================
  // Mint to Keeper
  // =========================================================================
  console.log("\n========== Minting to Keeper ==========");

  const gasOpts = { gasLimit: 200000 };

  console.log(`Minting 4,999,000 BTCB to keeper...`);
  await (await btcContract.mint(keeperAddr, BTCB_KEEPER, gasOpts)).wait();
  console.log(`  Balance: ${ethers.formatUnits(await btcContract.balanceOf(keeperAddr), 18)}`);

  console.log(`Minting 400,000,000 USDTB to keeper...`);
  await (await usdtContract.mint(keeperAddr, USDTB_KEEPER, gasOpts)).wait();
  console.log(`  Balance: ${ethers.formatUnits(await usdtContract.balanceOf(keeperAddr), 18)}`);

  console.log(`Minting 400,000,000 ETHB to keeper...`);
  await (await ethContract.mint(keeperAddr, ETHB_KEEPER, gasOpts)).wait();
  console.log(`  Balance: ${ethers.formatUnits(await ethContract.balanceOf(keeperAddr), 18)}`);

  // =========================================================================
  // Mint to test account
  // =========================================================================
  if (testAddr) {
    console.log("\n========== Minting to Test Account ==========");

    console.log(`Minting 0.1 BTCB to test account...`);
    await (await btcContract.mint(testAddr, BTCB_TEST, gasOpts)).wait();
    console.log(`  Balance: ${ethers.formatUnits(await btcContract.balanceOf(testAddr), 18)}`);

    console.log(`Minting 20,000 USDTB to test account...`);
    await (await usdtContract.mint(testAddr, USDTB_TEST, gasOpts)).wait();
    console.log(`  Balance: ${ethers.formatUnits(await usdtContract.balanceOf(testAddr), 18)}`);

    console.log(`Minting 10 ETHB to test account...`);
    await (await ethContract.mint(testAddr, ETHB_TEST, gasOpts)).wait();
    console.log(`  Balance: ${ethers.formatUnits(await ethContract.balanceOf(testAddr), 18)}`);
  }

  // =========================================================================
  // Mint to deployer for pool creation
  // =========================================================================
  console.log("\n========== Minting to Deployer ==========");

  const deployerBtc = await btcContract.balanceOf(deployer.address);
  if (deployerBtc < DEPLOYER_BTC) {
    await (await btcContract.mint(deployer.address, DEPLOYER_BTC, gasOpts)).wait();
    console.log(`Deployer BTCB: ${ethers.formatUnits(await btcContract.balanceOf(deployer.address), 18)}`);
  }

  const deployerUsdt = await usdtContract.balanceOf(deployer.address);
  if (deployerUsdt < DEPLOYER_USDT) {
    await (await usdtContract.mint(deployer.address, DEPLOYER_USDT, gasOpts)).wait();
    console.log(`Deployer USDTB: ${ethers.formatUnits(await usdtContract.balanceOf(deployer.address), 18)}`);
  }

  const deployerEth = await ethContract.balanceOf(deployer.address);
  if (deployerEth < DEPLOYER_ETH) {
    await (await ethContract.mint(deployer.address, DEPLOYER_ETH, gasOpts)).wait();
    console.log(`Deployer ETHB: ${ethers.formatUnits(await ethContract.balanceOf(deployer.address), 18)}`);
  }

  console.log("\n========== Distribution Complete ==========");
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
