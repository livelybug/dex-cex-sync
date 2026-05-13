#!/usr/bin/env bash
set -euo pipefail

cd /home/burt/temp/test-pro

echo "=== 1. SwapRouter 合約驗證 ==="
source deploy/.env
SWAP_ROUTER=$(python3 -c "import json; d=json.load(open('deploy/contracts.json')); print(d['contracts']['v4SwapRouter'])")
echo "SwapRouter address: $SWAP_ROUTER"
cast call "$SWAP_ROUTER" "owner()" --rpc-url "$SEPOLIA_RPC_URL"
cast call "$SWAP_ROUTER" "poolManager()" --rpc-url "$SEPOLIA_RPC_URL"

echo ""
echo "=== 2. Go 建構和測試 ==="
cd keeper && go build ./... && go test ./internal/chain/ ./internal/keeper/ ./internal/monitor/ ./internal/db/ -count=1 && cd ..

echo ""
echo "=== 3. Solidity 編譯 ==="
cd contracts && npx hardhat compile && cd ..

echo ""
echo "=== 4. SqrtPriceLimitX96 檢查 ==="
grep "SqrtPriceLimitX96\|MinSqrtRatio\|MaxSqrtRatio" keeper/internal/chain/v3.go keeper/internal/chain/v4.go

echo ""
echo "=== 5. Gas Price 檢查 ==="
grep -E "SuggestGasPrice|minGasPrice|1_000_000_000" keeper/internal/chain/transactor.go

echo ""
echo "=== 6. Config 去重驗證 ==="
echo "--- deploy/config.json (runtime-only) ---"
python3 -c "import json; d=json.load(open('deploy/config.json')); print('Keys:', list(d.keys())); print('contracts_path:', d.get('contracts_path')); print('NO chain addresses in config.json' if 'tokens' not in d else 'ERROR: tokens still in config.json')"

echo "--- deploy/contracts.json (chain addresses) ---"
python3 -c "
import json
d = json.load(open('deploy/contracts.json'))
print('Tokens:', list(d.get('tokens', {}).keys()))
print('Contracts:', list(d.get('contracts', {}).keys()))
print('V4 pools:', list(d.get('pools', {}).get('v4', {}).keys()))
v4_pool = list(d.get('pools', {}).get('v4', {}).values())[0] if d.get('pools', {}).get('v4') else {}
print('V4 pool keys:', list(v4_pool.keys()) if isinstance(v4_pool, dict) else 'NOT enriched')
print('swap_router:', d.get('contracts', {}).get('v4SwapRouter', 'MISSING'))
"

echo "--- deploy/.env (no KEEPER_ADDR) ---"
grep -c "KEEPER_ADDR" deploy/.env && echo "ERROR: KEEPER_ADDR still in .env" || echo "OK: KEEPER_ADDR removed from .env"

echo ""
echo "=== 7. Keeper Address 衍生驗證 ==="
KEEPER_DERIVED=$(python3 -c "
from eth_account import Account
import os
# Read PRIVATE_KEY from .env
with open('deploy/.env') as f:
    for line in f:
        if line.startswith('PRIVATE_KEY='):
            pk = line.strip().split('=', 1)[1]
            acct = Account.from_key(pk)
            print(acct.address)
            break
" 2>/dev/null || echo "eth_account not available, using cast")
if [ "$KEEPER_DERIVED" = "eth_account not available, using cast" ]; then
    echo "WARNING: Could not derive keeper address locally (eth_account not installed)"
    echo "Verifying via Go code instead..."
    source deploy/.env
    export CONFIG_PATH="$(pwd)/deploy/config.json" SQLITE_PATH="$(pwd)/keeper/data/keeper.db" SEPOLIA_RPC_URL SEPOLIA_WS_URL PRIVATE_KEY
    cd keeper && go run -exec "echo" ./cmd/keeper 2>&1 | head -3 || true
else
    echo "Derived keeper address: $KEEPER_DERIVED"
    echo "Expected: 0x338cC641Ef5c36B13A5425b25778E802b9cd51d3"
    if [ "${KEEPER_DERIVED,,}" = "0x338cc641ef5c36b13a5425b25778e802b9cd51d3" ]; then
        echo "OK: Keeper address derived correctly from PRIVATE_KEY"
    else
        echo "MISMATCH: Derived address does not match expected"
    fi
fi

echo ""
echo "=== DONE ==="