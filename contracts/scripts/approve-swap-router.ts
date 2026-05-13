import { ethers } from "hardhat";
import { readFileSync } from "fs";
import { join } from "path";

const SWAP_ROUTER = "0x6aaECF1F047e0C7e089d039cF6FE63Aa45F2eBc5";
const KEEPER_ADDRESS = "0x347a8539dfeC1f900B5030b13e4ed89b922dc3D7";

const ERC20_ABI = [
  "function approve(address spender, uint256 amount) returns (bool)",
  "function allowance(address owner, address spender) view returns (uint256)",
];

async function main() {
  const [signer] = await ethers.getSigners();
  console.log("Signer:", signer.address);

  const configPath = join(__dirname, "..", "..", "deploy", "config.json");
  const config = JSON.parse(readFileSync(configPath, "utf-8"));

  const tokens = [
    { name: "BTC-Beta", addr: config.tokens.btc_beta },
    { name: "ETH-Beta", addr: config.tokens.eth_beta },
    { name: "USDT-Beta", addr: config.tokens.usdt_beta },
  ];

  const MAX_APPROVAL = ethers.MaxUint256;

  for (const token of tokens) {
    const contract = new ethers.Contract(token.addr, ERC20_ABI, signer);
    const allowance = await contract.allowance(signer.address, SWAP_ROUTER);
    console.log(`\n${token.name} (${token.addr}):`);
    console.log(`  Current allowance: ${ethers.formatUnits(allowance, 18)}`);

    if (allowance > 0n) {
      console.log(`  Already approved, skipping.`);
      continue;
    }

    console.log(`  Approving max to SwapRouter (${SWAP_ROUTER})...`);
    const tx = await contract.approve(SWAP_ROUTER, MAX_APPROVAL);
    await tx.wait();
    console.log(`  ✅ Approved. Tx: ${tx.hash}`);
  }

  console.log("\n=== Done ===");
}

main().catch((e) => { console.error(e); process.exitCode = 1; });