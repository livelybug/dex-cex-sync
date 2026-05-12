#!/usr/bin/env bash
set -euo pipefail

# ============================================================
# Wave 1 Verification Script
# Validates all three Wave 1 threads: contracts, keeper, ui
# ============================================================

# --- defaults ---
THREAD="all"
JSON_OUT=0

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "$SCRIPT_DIR/.." && pwd)"

# worktree project roots (configurable via env)
CONTRACTS_PATH="${CONTRACTS_PATH:-$REPO_ROOT/contracts}"
KEEPER_PATH="${KEEPER_PATH:-$REPO_ROOT/keeper}"
UI_PATH="${UI_PATH:-$REPO_ROOT/ui}"

# --- colors ---
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
GRAY='\033[0;90m'
NC='\033[0m'

# --- state ---
PASS=0
FAIL=0
WARN=0
SKIP=0
declare -a FAIL_ITEMS=()

# --- helpers ---
check() {
    local desc="$1"
    local cmd="$2"
    printf "  %-50s " "${desc}..."
    if eval "$cmd" &>/dev/null; then
        echo -e "${GREEN}PASS${NC}"
        ((PASS++)) || true
    else
        echo -e "${RED}FAIL${NC}"
        ((FAIL++)) || true
        FAIL_ITEMS+=("$desc")
    fi
}

check_file() {
    local desc="$1"
    local filepath="$2"
    printf "  %-50s " "${desc}..."
    if [[ -f "$filepath" ]]; then
        echo -e "${GREEN}PASS${NC}"
        ((PASS++)) || true
    else
        echo -e "${RED}FAIL${NC}"
        ((FAIL++)) || true
        FAIL_ITEMS+=("$desc")
    fi
}

warn_check() {
    local desc="$1"
    local cmd="$2"
    printf "  %-50s " "${desc}..."
    if eval "$cmd" &>/dev/null; then
        echo -e "${GREEN}PASS${NC}"
        ((PASS++)) || true
    else
        echo -e "${YELLOW}WARN${NC}"
        ((WARN++)) || true
    fi
}

skip_check() {
    local desc="$1"
    local reason="$2"
    printf "  %-50s " "${desc}..."
    echo -e "${GRAY}SKIP (${reason})${NC}"
    ((SKIP++)) || true
}

section_header() {
    echo ""
    echo -e "============================================================"
    echo -e "  $1"
    echo -e "============================================================"
}

print_summary() {
    local total=$((PASS + FAIL + WARN + SKIP))
    echo ""
    echo -e "============================================================"
    echo -e "  Summary"
    echo -e "============================================================"
    echo -e "  ${GREEN}PASS${NC}: ${PASS}  ${RED}FAIL${NC}: ${FAIL}  ${YELLOW}WARN${NC}: ${WARN}  ${GRAY}SKIP${NC}: ${SKIP}  Total: ${total}"
    echo ""

    if [[ ${#FAIL_ITEMS[@]} -gt 0 ]]; then
        echo -e "${RED}Failed checks:${NC}"
        for item in "${FAIL_ITEMS[@]}"; do
            echo -e "  ${RED}✗${NC} $item"
        done
        echo ""
    fi

    if [[ $FAIL -gt 0 ]]; then
        echo -e "${RED}Verification FAILED${NC}"
    else
        echo -e "${GREEN}All checks passed${NC}"
    fi
}

json_summary() {
    local total=$((PASS + FAIL + WARN + SKIP))
    local result="pass"
    [[ $FAIL -gt 0 ]] && result="fail"

    printf '{\n'
    printf '  "result": "%s",\n' "$result"
    printf '  "pass": %d,\n' "$PASS"
    printf '  "fail": %d,\n' "$FAIL"
    printf '  "warn": %d,\n' "$WARN"
    printf '  "skip": %d,\n' "$SKIP"
    printf '  "total": %d,\n' "$total"
    printf '  "failed_items": [\n'
    local count=${#FAIL_ITEMS[@]}
    for i in "${!FAIL_ITEMS[@]}"; do
        local comma=","
        [[ $i -eq $((count - 1)) ]] && comma=""
        printf '    "%s"%s\n' "${FAIL_ITEMS[$i]}" "$comma"
    done
    printf '  ]\n'
    printf '}\n'
}

# --- usage ---
usage() {
    cat <<EOF
Usage: $0 [OPTIONS]

Options:
  --thread a|b|c|all   Verify specific thread (default: all)
  --json               Output machine-readable JSON summary
  -h, --help           Show this help

Environment:
  CONTRACTS_PATH       Path to contracts project (default: ${CONTRACTS_PATH})
  KEEPER_PATH          Path to keeper project   (default: ${KEEPER_PATH})
  UI_PATH              Path to ui project       (default: ${UI_PATH})
EOF
    exit 0
}

# --- parse args ---
while [[ $# -gt 0 ]]; do
    case "$1" in
        --thread)
            THREAD="$2"
            shift 2
            ;;
        --json)
            JSON_OUT=1
            shift
            ;;
        -h|--help)
            usage
            ;;
        *)
            echo "Unknown option: $1"
            usage
            ;;
    esac
done

# ---- Thread A: Contracts ----
verify_contracts() {
    section_header "Thread A: Contracts & Deployment"
    local dir="$CONTRACTS_PATH"

    if [[ ! -d "$dir" ]]; then
        echo -e "  ${RED}Contracts directory not found: $dir${NC}"
        ((FAIL++)) || true
        FAIL_ITEMS+=("Contracts directory not found: $dir")
        return
    fi

    cd "$dir"

    check "A1 forge build"                          "forge build"
    check "A2 forge test"                           "forge test"
    check_file "A3 contracts/BTCBeta.sol"            "$dir/contracts/BTCBeta.sol"
    check_file "A3 contracts/USDTBeta.sol"           "$dir/contracts/USDTBeta.sol"
    check_file "A3 contracts/ETHBeta.sol"            "$dir/contracts/ETHBeta.sol"
    check_file "A4 test/BTCBeta.t.sol"               "$dir/test/BTCBeta.t.sol"
    check_file "A4 test/USDTBeta.t.sol"              "$dir/test/USDTBeta.t.sol"
    check_file "A4 test/ETHBeta.t.sol"               "$dir/test/ETHBeta.t.sol"
    check "A5 hardhat compile"                      "npx hardhat compile"
    check_file "A6 scripts/deploy.ts"                "$dir/scripts/deploy.ts"
    check_file "A7 scripts/deploy-pools.ts"          "$dir/scripts/deploy-pools.ts"
}

# ---- Thread B: Keeper ----
verify_keeper() {
    section_header "Thread B: Keeper Skeleton"
    local dir="$KEEPER_PATH"

    if [[ ! -d "$dir" ]]; then
        echo -e "  ${RED}Keeper directory not found: $dir${NC}"
        ((FAIL++)) || true
        FAIL_ITEMS+=("Keeper directory not found: $dir")
        return
    fi

    cd "$dir"

    check "B1 go build"                             "go build ./..."
    check "B2 go vet"                               "go vet ./..."

    # go test: skip if no test files
    if find . -name '*_test.go' -maxdepth 3 | grep -q .; then
        check "B3 go test"                          "go test ./..."
    else
        skip_check "B3 go test"                     "no test files found"
    fi

    check_file "B4 internal/chain/interface.go"      "$dir/internal/chain/interface.go"
    check_file "B5 internal/chain/v2.go"             "$dir/internal/chain/v2.go"
    check_file "B6 internal/chain/v3.go"             "$dir/internal/chain/v3.go"
    check_file "B7 internal/chain/v4.go"             "$dir/internal/chain/v4.go"
    check_file "B8 internal/db/db.go"                "$dir/internal/db/db.go"
    check_file "B9 internal/events/scanner.go"       "$dir/internal/events/scanner.go"
    check_file "B10 internal/monitor/wsclient.go"    "$dir/internal/monitor/wsclient.go"
    check_file "B11 internal/config/config.go"       "$dir/internal/config/config.go"
    check_file "B12 cmd/keeper/main.go"              "$dir/cmd/keeper/main.go"
}

# ---- Thread C: UI ----
verify_ui() {
    section_header "Thread C: UI Skeleton"
    local dir="$UI_PATH"

    if [[ ! -d "$dir" ]]; then
        echo -e "  ${RED}UI directory not found: $dir${NC}"
        ((FAIL++)) || true
        FAIL_ITEMS+=("UI directory not found: $dir")
        return
    fi

    cd "$dir"

    # dependencies
    if [[ -d "node_modules" ]]; then
        check "C1 node_modules exists"              "true"
    else
        check "C1 npm ci"                           "npm ci"
    fi

    check "C2 npm run build"                        "npm run build"
    warn_check "C3 npm run lint"                    "npm run lint"

    check_file "C4 WalletButton.tsx"                 "$dir/src/components/wallet/WalletButton.tsx"
    check_file "C5 WalletProvider.tsx"               "$dir/src/components/wallet/WalletProvider.tsx"
    check_file "C6 useWallet.ts"                     "$dir/src/hooks/useWallet.ts"
    check_file "C7 contracts.ts"                     "$dir/src/config/contracts.ts"
}

# --- main ---
case "$THREAD" in
    a) verify_contracts ;;
    b) verify_keeper ;;
    c) verify_ui ;;
    all)
        verify_contracts
        verify_keeper
        verify_ui
        ;;
    *)
        echo "Invalid thread: $THREAD (use a, b, c, or all)"
        exit 2
        ;;
esac

if [[ $JSON_OUT -eq 1 ]]; then
    json_summary
else
    print_summary
fi

# exit code: 0 = all pass, 1 = some fail
[[ $FAIL -eq 0 ]] && exit 0 || exit 1
