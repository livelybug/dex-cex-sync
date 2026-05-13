import { ethers } from "hardhat";
import { readFileSync } from "fs";
import { join } from "path";

async function main() {
  const [deployer] = await ethers.getSigners();
  const tokensPath = join(__dirname, "..", "tokens.json");
  const { tokens } = JSON.parse(readFileSync(tokensPath, "utf8"));
  const abi = [
    "function mint(address to, uint256 amount) external",
    "function balanceOf(address) view returns (uint256)",
  ];
  const gasOpts = { gasLimit: 100000 };

  const amounts: Record<string, { addr: string; amount: string }> = {
    btcBeta: { addr: tokens.btcBeta, amount: "0.01" },
    usdtBeta: { addr: tokens.usdtBeta, amount: "2000" },
    ethBeta: { addr: tokens.ethBeta, amount: "0.1" },
  };

  for (const [name, cfg] of Object.entries(amounts)) {
    const c = new ethers.Contract(cfg.addr, abi, deployer);
    const bal = await c.balanceOf(deployer.address);
    const needed = ethers.parseUnits(cfg.amount, 18);
    if (bal < needed) {
      console.log(`Minting ${cfg.amount} ${name} to deployer...`);
      await (await c.mint(deployer.address, needed, gasOpts)).wait();
    }
    console.log(`${name}: ${ethers.formatUnits(await c.balanceOf(deployer.address), 18)}`);
  }
  console.log("Done.");
}
main().catch(e => { console.error(e); process.exitCode = 1; });
