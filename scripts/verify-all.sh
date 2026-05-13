#!/usr/bin/env bash
set -euo pipefail

# ============================================================
# verify-all.sh — Master verification script
# Runs all verification layers: build, test, API, deploy, docs
#
# Usage:
#   ./scripts/verify-all.sh              # Full verification (default)
#   ./scripts/verify-all.sh --quick      # Build + vet only
#   ./scripts/verify-all.sh --ci         # CI mode (no Docker, JSON output)
#   ./scripts/verify-all.sh --layer build|api|deploy|docs
# ============================================================

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "$SCRIPT_DIR/.." && pwd)"

MODE="full"
LAYER="all"
JSON_OUT=0
EXIT_CODE=0

# --- colors ---
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
CYAN='\033[0;36m'
NC='\033[0m'

say() { echo -e "$1"; }
header() { echo -e "${BLUE}━━━ $1 ━━━${NC}"; }

# --- usage ---
usage() {
    cat <<EOF
Usage: $0 [OPTIONS]

Options:
  --quick              Build + vet only (fast path, < 2 min)
  --full               Full verification (default, includes deploy checks)
  --ci                 CI mode (no Docker, JSON output to stdout)
  --layer build|api|deploy|docs  Run a specific layer only
  --json               Output machine-readable JSON summary
  -h, --help           Show this help

Environment:
  SKIP_DOCKER=1        Skip Docker-related checks
  KEEPER_URL           Keeper API URL for API checks (default: http://localhost:8080)
EOF
    exit 0
}

# --- parse args ---
while [[ $# -gt 0 ]]; do
    case "$1" in
        --quick) MODE="quick" ;;
        --full)  MODE="full" ;;
        --ci)    MODE="ci"; JSON_OUT=1 ;;
        --layer) LAYER="$2"; shift ;;
        --json)  JSON_OUT=1 ;;
        -h|--help) usage ;;
        *) echo "Unknown option: $1"; usage ;;
    esac
    shift
done

# --- state ---
declare -A LAYER_RESULTS
declare -A LAYER_TIMES

# ============================================================
# Layer 1: Build Verification (compile + vet + test)
# ============================================================
run_build() {
    header "Layer 1: Build Verification"
    local fail=0

    # --- Contracts ---
    echo -e "${CYAN}[contracts]${NC} Building and testing..."
    if [[ -d "$REPO_ROOT/contracts" ]]; then
        cd "$REPO_ROOT/contracts"
        echo -n "  forge build... "
        if forge build &>/dev/null; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC}"; fail=1; fi

        echo -n "  forge test... "
        if forge test &>/dev/null; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC}"; fail=1; fi

        echo -n "  hardhat compile... "
        if npx hardhat compile &>/dev/null; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC}"; fail=1; fi
    else
        echo -e "  ${YELLOW}SKIP${NC} (contracts directory not found)"
    fi
    LAYER_RESULTS["contracts"]=$([[ $fail -eq 0 ]] && echo "PASS" || echo "FAIL")
    [[ $fail -ne 0 ]] && EXIT_CODE=1

    # --- Keeper ---
    echo -e "${CYAN}[keeper]${NC} Building and vetting..."
    local kfail=0
    if [[ -d "$REPO_ROOT/keeper" ]]; then
        cd "$REPO_ROOT/keeper"
        echo -n "  go build ./... "
        if go build ./... &>/dev/null; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC}"; kfail=1; fi

        echo -n "  go vet ./... "
        if go vet ./... &>/dev/null; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC}"; kfail=1; fi

        if find . -name '*_test.go' -maxdepth 5 | grep -q .; then
            echo -n "  go test ./... "
            if go test ./... &>/dev/null; then echo -e "${GREEN}PASS${NC}"
            else echo -e "${RED}FAIL${NC}"; kfail=1; fi
        else
            echo -e "  go test ${YELLOW}SKIP${NC} (no test files)"
        fi
    else
        echo -e "  ${YELLOW}SKIP${NC} (keeper directory not found)"
    fi
    LAYER_RESULTS["keeper"]=$([[ $kfail -eq 0 ]] && echo "PASS" || echo "FAIL")
    [[ $kfail -ne 0 ]] && EXIT_CODE=1

    # --- UI ---
    echo -e "${CYAN}[ui]${NC} Building and linting..."
    local ufail=0
    if [[ -d "$REPO_ROOT/ui" ]]; then
        cd "$REPO_ROOT/ui"
        if [[ ! -d "node_modules" ]]; then
            echo -n "  npm ci... "
            if npm ci &>/dev/null; then echo -e "${GREEN}PASS${NC}"
            else echo -e "${RED}FAIL${NC}"; ufail=1; fi
        fi
        echo -n "  npm run build... "
        if npm run build &>/dev/null; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC}"; ufail=1; fi

        echo -n "  npm run lint... "
        if npm run lint &>/dev/null; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${YELLOW}WARN${NC} (lint issues found)"; fi
    else
        echo -e "  ${YELLOW}SKIP${NC} (ui directory not found)"
    fi
    LAYER_RESULTS["ui"]=$([[ $ufail -eq 0 ]] && echo "PASS" || echo "FAIL")
    [[ $ufail -ne 0 ]] && EXIT_CODE=1
    echo ""
}

# ============================================================
# Layer 2: API Verification (requires running keeper)
# ============================================================
run_api() {
    header "Layer 2: API Verification"
    local api_script="$SCRIPT_DIR/verify-wave3-api.sh"
    if [[ -f "$api_script" ]]; then
        bash "$api_script" || { LAYER_RESULTS["api"]="FAIL"; EXIT_CODE=1; return; }
        LAYER_RESULTS["api"]="PASS"
    else
        echo -e "  ${YELLOW}SKIP${NC} (verify-wave3-api.sh not found)"
        LAYER_RESULTS["api"]="SKIP"
    fi
    echo ""
}

# ============================================================
# Layer 3: Deployment Readiness
# ============================================================
run_deploy() {
    header "Layer 3: Deployment Readiness"
    if [[ "${SKIP_DOCKER:-0}" == "1" ]]; then
        echo -e "  ${YELLOW}SKIP${NC} (SKIP_DOCKER=1)"
        LAYER_RESULTS["deploy"]="SKIP"
        return
    fi
    local fail=0

    # Directory structure
    echo -e "${CYAN}[deploy]${NC} Directory structure..."
    for f in "docker-compose.yml" ".env.example"; do
        echo -n "  deploy/$f... "
        if [[ -f "$REPO_ROOT/deploy/$f" ]]; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC} (missing)"; fail=1; fi
    done

    # contracts.json
    echo -n "  deploy/contracts.json... "
    if [[ -f "$REPO_ROOT/deploy/contracts.json" ]]; then
        if jq -e '.tokens' "$REPO_ROOT/deploy/contracts.json" &>/dev/null; then
            echo -e "${GREEN}PASS${NC}"
        else
            echo -e "${YELLOW}WARN${NC} (invalid JSON or missing .tokens)"
        fi
    else
        echo -e "${YELLOW}WARN${NC} (not yet deployed)"
    fi

    # .env configuration
    echo -e "${CYAN}[deploy]${NC} Environment configuration..."
    if [[ -f "$REPO_ROOT/deploy/.env" ]]; then
        for var in SEPOLIA_RPC_URL SEPOLIA_WS_URL PRIVATE_KEY; do
            echo -n "  $var... "
            if grep -qE "^${var}=.+$" "$REPO_ROOT/deploy/.env" 2>/dev/null; then
                local val
                val=$(grep -E "^${var}=" "$REPO_ROOT/deploy/.env" | cut -d= -f2-)
                if [[ "$val" =~ ^(your_|change_me|placeholder|example) ]] || [[ ${#val} -lt 8 ]]; then
                    echo -e "${YELLOW}WARN${NC} (placeholder value)"
                else
                    echo -e "${GREEN}PASS${NC}"
                fi
            else
                echo -e "${RED}FAIL${NC} (not set)"; fail=1
            fi
        done
    else
        echo -e "  ${YELLOW}WARN${NC} (deploy/.env not found — copy from .env.example)"
    fi

    # Dockerfiles
    echo -e "${CYAN}[deploy]${NC} Dockerfiles..."
    for df in "keeper/Dockerfile" "ui/Dockerfile"; do
        echo -n "  $df... "
        if [[ -f "$REPO_ROOT/$df" ]]; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC} (missing)"; fail=1; fi
    done

    # docker compose config
    echo -n "  docker compose config... "
    if command -v docker &>/dev/null && docker info &>/dev/null 2>&1; then
        if docker compose -f "$REPO_ROOT/deploy/docker-compose.yml" config &>/dev/null 2>&1; then
            echo -e "${GREEN}PASS${NC}"
        else
            echo -e "${RED}FAIL${NC}"; fail=1
        fi
    else
        echo -e "${YELLOW}SKIP${NC} (docker not available)"
    fi

    # Keeper config zero-address check
    echo -e "${CYAN}[deploy]${NC} Keeper config validation..."
    local cfg="$REPO_ROOT/keeper/config/config.json"
    if [[ -f "$cfg" ]]; then
        local zero_addrs
        zero_addrs=$(jq -r '.tokens | to_entries[] | select(.value == "0x0000000000000000000000000000000000000000") | .key' "$cfg" 2>/dev/null || true)
        if [[ -n "$zero_addrs" ]]; then
            echo -e "  ${YELLOW}WARN${NC} Token addresses are zero-placeholders: $zero_addrs"
        else
            echo -n "  token addresses... "; echo -e "${GREEN}PASS${NC}"
        fi
    fi

    LAYER_RESULTS["deploy"]=$([[ $fail -eq 0 ]] && echo "PASS" || echo "FAIL")
    [[ $fail -ne 0 ]] && EXIT_CODE=1
    echo ""
}

# ============================================================
# Layer 4: Documentation
# ============================================================
run_docs() {
    header "Layer 4: Documentation"
    local fail=0
    for doc in "README.md" "CLAUDE.md" "docs/PRD.md" "docs/PLAN.md"; do
        echo -n "  $doc... "
        if [[ -f "$REPO_ROOT/$doc" ]]; then echo -e "${GREEN}PASS${NC}"
        else echo -e "${RED}FAIL${NC} (missing)"; fail=1; fi
    done
    LAYER_RESULTS["docs"]=$([[ $fail -eq 0 ]] && echo "PASS" || echo "FAIL")
    [[ $fail -ne 0 ]] && EXIT_CODE=1
    echo ""
}

# ============================================================
# JSON Summary
# ============================================================
json_summary() {
    local pass=0 fail=0 skip=0
    for layer in contracts keeper ui api deploy docs; do
        case "${LAYER_RESULTS[$layer]:-SKIP}" in
            PASS) ((pass++)) || true ;;
            FAIL) ((fail++)) || true ;;
            SKIP) ((skip++)) || true ;;
        esac
    done
    local overall="pass"
    [[ $fail -gt 0 ]] && overall="fail"

    printf '{\n'
    printf '  "timestamp": "%s",\n' "$(date -Iseconds)"
    printf '  "mode": "%s",\n' "$MODE"
    printf '  "overall": "%s",\n' "$overall"
    printf '  "summary": {"pass": %d, "fail": %d, "skip": %d},\n' "$pass" "$fail" "$skip"
    printf '  "layers": {\n'
    local first=true
    for layer in contracts keeper ui api deploy docs; do
        local result="${LAYER_RESULTS[$layer]:-SKIP}"
        local elapsed="${LAYER_TIMES[$layer]:-0}"
        if [[ "$first" == true ]]; then first=false; else printf ',\n'; fi
        printf '    "%s": {"result": "%s", "elapsed_s": %d}' "$layer" "$result" "$elapsed"
    done
    printf '\n  }\n}\n'
}

# ============================================================
# Text Summary
# ============================================================
text_summary() {
    echo ""
    say "${BLUE}════════════════════════════════════════════════════════${NC}"
    say "${BLUE}  Verification Summary (mode: $MODE)${NC}"
    say "${BLUE}════════════════════════════════════════════════════════${NC}"
    echo ""
    for layer in contracts keeper ui api deploy docs; do
        local result="${LAYER_RESULTS[$layer]:-SKIP}"
        local elapsed="${LAYER_TIMES[$layer]:-0}"
        local icon=""
        case "$result" in
            PASS) icon="${GREEN}✓${NC}" ;;
            FAIL) icon="${RED}✗${NC}" ;;
            SKIP) icon="${YELLOW}○${NC}" ;;
        esac
        printf "  %s %-12s %4ss\n" "$icon" "$layer" "$elapsed"
    done
    echo ""
    if [[ $EXIT_CODE -eq 0 ]]; then
        say "  ${GREEN}All verifications passed${NC}"
    else
        say "  ${RED}Some verifications failed${NC}"
    fi
    say "${BLUE}════════════════════════════════════════════════════════${NC}"
}

# ============================================================
# Main
# ============================================================
main() {
    say "${BLUE}╔════════════════════════════════════════════════════════╗${NC}"
    say "${BLUE}║     dex-cex-sync  Automated Verification Suite        ║${NC}"
    say "${BLUE}╚════════════════════════════════════════════════════════╝${NC}"
    echo ""

    case "$MODE" in
        quick) run_build ;;
        full)  run_build; run_api; run_deploy; run_docs ;;
        ci)    run_build; run_docs ;;
    esac

    if [[ "$JSON_OUT" == "1" ]]; then json_summary; else text_summary; fi
    return $EXIT_CODE
}

main "$@"
