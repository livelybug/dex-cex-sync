import { writeFileSync, existsSync, mkdirSync } from "fs";
import { join } from "path";

// Generates the runtime-only config.json for the Keeper.
// Chain addresses are read from contracts.json by the Go code at startup.
// keeper_address is derived from PRIVATE_KEY by the Go code.

interface RuntimeConfig {
  contracts_path: string;
  sqlite_path: string;
  api_port: number;
  binance_api_url: string;
}

function main(): void {
  const config: RuntimeConfig = {
    contracts_path: "./contracts.json",
    sqlite_path: "/data/keeper.sqlite",
    api_port: 8080,
    binance_api_url: "https://api.binance.com",
  };

  const worktreeRoot = join(__dirname, "..", "..");
  const deployDir = join(worktreeRoot, "deploy");

  if (!existsSync(deployDir)) {
    mkdirSync(deployDir, { recursive: true });
  }

  const outputPath = join(deployDir, "config.json");
  writeFileSync(outputPath, JSON.stringify(config, null, 2));

  console.log(`Runtime config written to: ${outputPath}`);
  console.log("Note: Chain addresses are loaded from contracts.json by the Keeper at startup.");
  console.log("Note: keeper_address is derived from PRIVATE_KEY — not stored in config.");
}

main();