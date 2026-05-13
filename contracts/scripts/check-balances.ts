import { ethers } from "hardhat";
import { readFileSync } from "fs";
import { join } from "path";

async function main() {
  const [deployer] = await ethers.getSigners();
  console.log("Deployer:", deployer.address);
  const ethBal = await ethers.provider.getBalance(deployer.address);
  console.log("ETH:", ethers.formatEther(ethBal));

  const tokensPath = join(__dirname, "..", "tokens.json");
  const tokens = JSON.parse(readFileSync(tokensPath, "utf8")).tokens;
  const keeper = "0x347a8539dfeC1f900B5030b13e4ed89b922dc3D7";
  const erc20Abi = ["function balanceOf(address) view returns (uint256)"];

  for (const [name, addr] of Object.entries(tokens)) {
    const c = new ethers.Contract(addr as string, erc20Abi, deployer);
    const dBal = await c.balanceOf(deployer.address);
    const kBal = await c.balanceOf(keeper);
    console.log(`${name}: deployer=${ethers.formatUnits(dBal, 18)} keeper=${ethers.formatUnits(kBal, 18)}`);
  }
}
main().catch(console.error);
