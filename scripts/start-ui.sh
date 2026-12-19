#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
BASE_URL="${VITE_KEEPER_API_URL:-http://localhost:8080}"

echo "=== Starting Web UI ==="
echo "Keeper API: $BASE_URL"
echo ""

# Set Keeper API URL for local dev (default in code is already localhost:8080)
cd "$PROJECT_DIR/ui"
npm run dev