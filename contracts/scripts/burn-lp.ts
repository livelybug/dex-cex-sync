import { ethers } from "hardhat";
import { readFileSync, existsSync } from "fs";
import { join } from "path";

const DEAD_ADDRESS = "0x000000000000000000000000000000000000dEaD";

const ERC20_ABI = [
  "function balanceOf(address) external view returns (uint256)",
  "function transfer(address to, uint256 amount) external returns (bool)",
];

const ERC721_ABI = [
  "function balanceOf(address) external view returns (uint256)",
  "function safeTransferFrom(address from, address to, uint256 tokenId) external",
];

interface ContractsFile {
  tokens: {
    btcBeta: string;
    usdtBeta: string;
    ethBeta: string;
  };
  pools: {
    v2: Record<string, string>;
    v3: Record<string, string>;
    v4: Record<string, string>;
  };
}

function loadContracts(): ContractsFile {
  const contractsPath = join(__dirname, "..", "..", "deploy", "contracts.json");
  if (!existsSync(contractsPath)) {
    throw new Error(
      `contracts.json not found at ${contractsPath}. Run export-config.ts first.`
    );
  }
  return JSON.parse(readFileSync(contractsPath, "utf-8"));
}

async function main(): Promise<void> {
  const [deployer] = await ethers.getSigners();
  console.log("Burning LP tokens with account:", deployer.address);

  const contracts = loadContracts();

  // =========================================================================
  // V2 LP Burn - transfer ERC20 LP tokens to dead address
  // =========================================================================
  console.log("\n========== V2 LP Burn ==========");

  if (contracts.pools.v2) {
    for (const [pair, pairAddr] of Object.entries(contracts.pools.v2)) {
      console.log(`\n--- ${pair} (V2) ---`);
      const pairContract = new ethers.Contract(pairAddr, ERC20_ABI, deployer);
      const balance = await pairContract.balanceOf(deployer.address);

      if (balance === 0n) {
        console.log("  No LP tokens to burn.");
        continue;
      }

      console.log(
        `  LP balance: ${ethers.formatEther(balance)}`
      );

      console.log(`  Transferring LP to dead address...`);
      const tx = await pairContract.transfer(DEAD_ADDRESS, balance);
      await tx.wait();

      const newBalance = await pairContract.balanceOf(deployer.address);
      console.log(`  Burn complete. Balance now: ${ethers.formatEther(newBalance)}`);
    }
  }

  // =========================================================================
  // V3 LP Burn - transfer ERC721 NFT to dead address
  // =========================================================================
  console.log("\n========== V3 LP (NFT) Burn ==========");

  const V3_NFT_MANAGER =
    process.env.V3_NFT_MANAGER || "0x1238536071E1c677A632429e3655c799b22cDA52";

  const nftManager = new ethers.Contract(V3_NFT_MANAGER, ERC721_ABI, deployer);
  const nftBalance = await nftManager.balanceOf(deployer.address);
  console.log(`V3 NFT balance: ${nftBalance.toString()}`);

  if (nftBalance > 0n) {
    const tokenIdsStr = process.env.V3_TOKEN_IDS || "";
    if (tokenIdsStr) {
      const tokenIds = tokenIdsStr.split(",").map((id) => BigInt(id.trim()));
      for (const tokenId of tokenIds) {
        console.log(`  Burning V3 position tokenId: ${tokenId}...`);
        const tx = await nftManager.safeTransferFrom(
          deployer.address,
          DEAD_ADDRESS,
          tokenId
        );
        await tx.wait();
        console.log(`  Burned.`);
      }
    } else {
      console.log("  Set V3_TOKEN_IDS env var with comma-separated token IDs to burn.");
    }
  }

  console.log("\n========== LP Burn Complete ==========");
  console.log("All LP tokens sent to:", DEAD_ADDRESS);
}

main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
