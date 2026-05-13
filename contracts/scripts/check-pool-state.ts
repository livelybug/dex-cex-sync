import { ethers } from "hardhat";
import { readFileSync } from "fs";
import { join } from "path";

async function main() {
  const [deployer] = await ethers.getSigners();
  console.log("Deployer:", deployer.address);

  // Read pools.json
  const poolsPath = join(__dirname, "..", "pools.json");
  const pools = JSON.parse(readFileSync(poolsPath, "utf8")).pools;

  // Check V3 pool states
  console.log("\n=== V3 Pool States ===");
  const v3Abi = [
    "function slot0() external view returns (uint160 sqrtPriceX96, int24 tick, uint16 observationIndex, uint16 observationCardinality, uint16 observationCardinalityNext, uint32 feeProtocol, bool unlocked)",
    "function liquidity() external view returns (uint128)",
  ];

  const labels: Record<string, string> = { btcUsdt: "BTCB/USDTB", ethUsdt: "ETHB/USDTB", ethBtc: "ETHB/BTCB" };
  for (const [key, addr] of Object.entries(pools.v3)) {
    if (addr === ethers.ZeroAddress) continue;
    const contract = new ethers.Contract(addr as string, v3Abi, deployer);
    try {
      const [slot0, liq] = await Promise.all([contract.slot0(), contract.liquidity()]);
      const label = labels[key] || key;
      console.log(`${label}: sqrtPriceX96=${slot0.sqrtPriceX96.toString()}, tick=${slot0.tick}, liquidity=${liq.toString()}, unlocked=${slot0.unlocked}`);
    } catch (e: any) {
      console.log(`${key}: ERROR - ${e.message?.substring(0, 80)}`);
    }
  }

  // Check V4 pool states  
  console.log("\n=== V4 Pool States ===");
  const V4_PM = "0xE03A1074c86CFeDd5C142C4F04F1a1536e203543";
  const v4Abi = ["function getPool(address token0, address token1, uint24 fee) external view returns (address)"];
  const tokens = JSON.parse(readFileSync(join(__dirname, "..", "tokens.json"), "utf8")).tokens;
  const pm = new ethers.Contract(V4_PM, v4Abi, deployer);
  const pairs = [
    { t0: tokens.btcBeta, t1: tokens.usdtBeta, label: "BTCB/USDTB" },
    { t0: tokens.ethBeta, t1: tokens.usdtBeta, label: "ETHB/USDTB" },
    { t0: tokens.ethBeta, t1: tokens.btcBeta, label: "ETHB/BTCB" },
  ];
  for (const { t0, t1, label } of pairs) {
    try {
      const addr = await pm.getPool(t0, t1, 3000);
      console.log(`${label}: ${addr}`);
    } catch (e: any) {
      console.log(`${label}: ERROR - ${e.message?.substring(0, 80)}`);
    }
  }
}
main().catch(console.error);
