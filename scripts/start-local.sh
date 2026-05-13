#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

# Load environment variables
source "$PROJECT_DIR/deploy/.env"

export CONFIG_PATH="$PROJECT_DIR/deploy/config.json"
export SQLITE_PATH="$PROJECT_DIR/keeper/data/keeper.db"
export SEPOLIA_RPC_URL SEPOLIA_WS_URL PRIVATE_KEY

# Ensure data directory exists
mkdir -p "$PROJECT_DIR/keeper/data"

echo "=== Starting Keeper Bot ==="
echo "Config: $CONFIG_PATH"
echo "SQLite: $SQLITE_PATH"
echo "RPC:    $SEPOLIA_RPC_URL"
echo ""

cd "$PROJECT_DIR/keeper"
go run ./cmd/keeper