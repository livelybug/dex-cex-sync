#!/usr/bin/env bash
# Manually redeploy the Cloudflare Workers static-assets deployment of the
# UI (DEPLOYMENT.md §12).
#
# Usage: deploy/cloudflare-ui.sh
#
# Builds ui/ with the keeper URL baked in and deploys it as the dex-cex-sync
# Worker, then verifies the served bundle. Pushes to main normally redeploy
# via the Git-connected build; this script is the manual escape hatch.
set -euo pipefail

UI_URL="https://dex-cex-sync.livelybug.workers.dev"
KEEPER_URL="https://dex-keeper.livelybug.workers.dev"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
UI_DIR="$SCRIPT_DIR/../ui"

die() { echo "error: $*" >&2; exit 1; }

[[ -f "$UI_DIR/wrangler.jsonc" ]] || die "ui/wrangler.jsonc missing"
command -v npx >/dev/null 2>&1 || die "npx not found (need Node.js)"

echo "building ui/ (VITE_KEEPER_API_URL=$KEEPER_URL baked at build time)..."
cd "$UI_DIR"
[[ -d node_modules ]] || npm ci
VITE_KEEPER_API_URL="$KEEPER_URL" npm run build

echo "deploying Worker 'dex-cex-sync'..."
npx wrangler deploy

echo "verifying $UI_URL ..."
bundle="$(mktemp)"
asset=""
for i in $(seq 1 6); do # a fresh version can 404 briefly after deploy
  asset="$(curl -fsS --max-time 30 "$UI_URL/" 2>/dev/null | grep -o '/assets/index-[^"]*\.js' | head -1)"
  [[ -n "$asset" ]] && break
  sleep 5
done
[[ -n "$asset" ]] || die "no JS bundle found on $UI_URL after 30 s (deploy may have failed)"
curl -fsS --max-time 30 "$UI_URL$asset" -o "$bundle"
grep -q "$KEEPER_URL" "$bundle" || die "keeper URL missing from the bundle — build ran without VITE_KEEPER_API_URL"
if grep -q 'localhost:8080' "$bundle"; then
  die "bundle contains the localhost:8080 fallback — build ran without VITE_KEEPER_API_URL"
fi
rm -f "$bundle"
echo "OK: $UI_URL serves $asset with the keeper URL baked in"
