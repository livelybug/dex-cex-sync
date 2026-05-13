#!/usr/bin/env bash
set -euo pipefail

# ============================================================
# Wave 4 Verification Script
# Validates full Sepolia deployment pipeline readiness:
# Docker/Deploy, Contracts, Keeper, UI, Documentation
# ============================================================

# --- defaults ---
THREAD="all"
JSON_OUT=0

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "$SCRIPT_DIR/.." && pwd)"

# project roots (configurable via env)
CONTRACTS_PATH="${CONTRACTS_PATH:-$REPO_ROOT/contracts}"
KEEPER_PATH="${KEEPER_PATH:-$REPO_ROOT/keeper}"
UI_PATH="${UI_PATH:-$REPO_ROOT/ui}"
DEPLOY_PATH="${DEPLOY_PATH:-$REPO_ROOT/deploy}"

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
  --thread a|b|c|d|e|all   Verify specific section (default: all)
  --json                   Output machine-readable JSON summary
  -h, --help               Show this help

Sections:
  a  Docker & Deployment
  b  Contracts
  c  Keeper
  d  UI
  e  Documentation

Environment:
  CONTRACTS_PATH   Path to contracts project (default: ${CONTRACTS_PATH})
  KEEPER_PATH      Path to keeper project   (default: ${KEEPER_PATH})
  UI_PATH          Path to ui project       (default: ${UI_PATH})
  DEPLOY_PATH      Path to deploy directory (default: ${DEPLOY_PATH})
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

# ---- Section A: Docker & Deployment ----
verify_docker() {
    section_header "Section A: Docker & Deployment"

    cd "$REPO_ROOT"

    if docker info &>/dev/null; then
        check  "A1 docker compose config parses"        "docker compose -f $DEPLOY_PATH/docker-compose.yml config"
    else
        skip_check "A1 docker compose config"           "docker daemon not available"
    fi
    check_file "A2 keeper/Dockerfile"                   "$KEEPER_PATH/Dockerfile"
    check_file "A3 ui/Dockerfile"                       "$UI_PATH/Dockerfile"
    check_file "A4 ui/nginx.conf"                       "$UI_PATH/nginx.conf"
    check_file "A5 deploy/.env.example"                 "$DEPLOY_PATH/.env.example"
}

# ---- Section B: Contracts ----
verify_contracts() {
    section_header "Section B: Contracts"
    local dir="$CONTRACTS_PATH"

    if [[ ! -d "$dir" ]]; then
        echo -e "  ${RED}Contracts directory not found: $dir${NC}"
        ((FAIL++)) || true
        FAIL_ITEMS+=("Contracts directory not found: $dir")
        return
    fi

    cd "$dir"

    check      "B1 forge build"                         "forge build"
    check      "B2 forge test"                          "forge test"
    check_file "B3 contracts/BTCBeta.sol"               "$dir/contracts/BTCBeta.sol"
    check_file "B4 contracts/USDTBeta.sol"              "$dir/contracts/USDTBeta.sol"
    check_file "B5 contracts/ETHBeta.sol"               "$dir/contracts/ETHBeta.sol"
    check      "B6 hardhat compile"                     "npx hardhat compile"
    check_file "B7 scripts/deploy.ts"                   "$dir/scripts/deploy.ts"
    check_file "B8 scripts/deploy-pools.ts"             "$dir/scripts/deploy-pools.ts"
    check_file "B9 scripts/distribute-tokens.ts"        "$dir/scripts/distribute-tokens.ts"
    check_file "B10 scripts/burn-lp.ts"                 "$dir/scripts/burn-lp.ts"
    check_file "B11 scripts/export-config.ts"           "$dir/scripts/export-config.ts"
    check_file "B12 contracts/.env.example"             "$dir/.env.example"
}

# ---- Section C: Keeper ----
verify_keeper() {
    section_header "Section C: Keeper"
    local dir="$KEEPER_PATH"

    if [[ ! -d "$dir" ]]; then
        echo -e "  ${RED}Keeper directory not found: $dir${NC}"
        ((FAIL++)) || true
        FAIL_ITEMS+=("Keeper directory not found: $dir")
        return
    fi

    cd "$dir"

    check "C1 go build ./..."                           "go build ./..."
    check "C2 go vet ./..."                             "go vet ./..."

    # go test: skip if no test files
    if find . -name '*_test.go' -maxdepth 5 | grep -q .; then
        check "C3 go test ./..."                        "go test ./..."
    else
        skip_check "C3 go test ./..."                   "no test files found"
    fi

    check_file "C4 keeper/config/config.json"           "$dir/config/config.json"
    check      "C5 ETH balance check in main.go"        "grep -qE 'BalanceAt|minSepoliaETHWei' $dir/cmd/keeper/main.go"
    check      "C6 internal packages compile"           "go build ./internal/..."
}

# ---- Section D: UI ----
verify_ui() {
    section_header "Section D: UI"
    local dir="$UI_PATH"

    if [[ ! -d "$dir" ]]; then
        echo -e "  ${RED}UI directory not found: $dir${NC}"
        ((FAIL++)) || true
        FAIL_ITEMS+=("UI directory not found: $dir")
        return
    fi

    cd "$dir"

    # install deps if needed
    if [[ ! -d "node_modules" ]]; then
        check "D1 npm ci"                               "npm ci"
    fi

    check      "D1 npm run build"                       "npm run build"
    warn_check "D2 npm run lint"                        "npm run lint"
    check_file "D3 vite.config.ts"                      "$dir/vite.config.ts"
    check_file "D4 index.html"                          "$dir/index.html"
}

# ---- Section E: Documentation ----
verify_docs() {
    section_header "Section E: Documentation"

    check_file "E1 README.md"                           "$REPO_ROOT/README.md"
    check_file "E2 docs/PLAN.md"                        "$REPO_ROOT/docs/PLAN.md"
    check_file "E3 docs/PRD.md"                         "$REPO_ROOT/docs/PRD.md"
}

# --- main ---
case "$THREAD" in
    a) verify_docker ;;
    b) verify_contracts ;;
    c) verify_keeper ;;
    d) verify_ui ;;
    e) verify_docs ;;
    all)
        verify_docker
        verify_contracts
        verify_keeper
        verify_ui
        verify_docs
        ;;
    *)
        echo "Invalid thread: $THREAD (use a, b, c, d, e, or all)"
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
