#!/usr/bin/env bash
set -euo pipefail

# ============================================================
# verify-deploy.sh — Deployment readiness check
# Validates all prerequisites before docker compose up
#
# Usage:
#   ./scripts/verify-deploy.sh
#   ./scripts/verify-deploy.sh --json
# ============================================================

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "$SCRIPT_DIR/.." && pwd)"
DEPLOY_DIR="$REPO_ROOT/deploy"

JSON_OUT=0
EXIT_CODE=0

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; BLUE='\033[0;34m'; NC='\033[0m'

say() { echo -e "$1"; }

usage() {
    cat <<EOF
Usage: $0 [OPTIONS]

Options:
  --json      Output machine-readable JSON
  -h, --help  Show this help
EOF
    exit 0
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --json) JSON_OUT=1 ;;
        -h|--help) usage ;;
        *) echo "Unknown option: $1"; usage ;;
    esac
    shift
done

# --- state ---
PASS=0; FAIL=0; WARN=0
declare -a CHECKS=()

check() {
    local label="$1" result="$2" detail="${3:-}"
    CHECKS+=("$(printf '{"label":"%s","result":"%s","detail":"%s"}' "$label" "$result" "$detail")")
    case "$result" in
        PASS) ((PASS++)) || true ;;
        FAIL) ((FAIL++)) || true; EXIT_CODE=1 ;;
        WARN) ((WARN++)) || true ;;
    esac
}

# ============================================================
say "${BLUE}╔══════════════════════════════════════════════╗${NC}"
say "${BLUE}║     Deployment Readiness Check               ║${NC}"
say "${BLUE}╚══════════════════════════════════════════════╝${NC}"
echo ""

# --- 1. Required files ---
say "${BLUE}[1/5] Required files${NC}"

if [[ -f "$DEPLOY_DIR/docker-compose.yml" ]]; then
    echo -e "  ${GREEN}✓${NC} docker-compose.yml"
    check "docker-compose.yml" "PASS" ""
else
    echo -e "  ${RED}✗${NC} docker-compose.yml (missing)"
    check "docker-compose.yml" "FAIL" "file not found"
fi

if [[ -f "$DEPLOY_DIR/contracts.json" ]]; then
    if jq -e '.tokens' "$DEPLOY_DIR/contracts.json" &>/dev/null && \
       jq -e '.uniswap_v2' "$DEPLOY_DIR/contracts.json" &>/dev/null; then
        echo -e "  ${GREEN}✓${NC} contracts.json (valid)"
        check "contracts.json" "PASS" "valid structure"
    else
        echo -e "  ${YELLOW}⚠${NC} contracts.json (invalid structure)"
        check "contracts.json" "WARN" "invalid or incomplete JSON structure"
    fi
else
    echo -e "  ${RED}✗${NC} contracts.json (missing — run deploy scripts first)"
    check "contracts.json" "FAIL" "not yet deployed"
fi

if [[ -f "$DEPLOY_DIR/.env" ]]; then
    echo -e "  ${GREEN}✓${NC} .env"
    check ".env" "PASS" ""
else
    echo -e "  ${RED}✗${NC} .env (missing — copy from .env.example and fill in)"
    check ".env" "FAIL" "copy from .env.example"
fi

if [[ -f "$DEPLOY_DIR/.env.example" ]]; then
    echo -e "  ${GREEN}✓${NC} .env.example"
    check ".env.example" "PASS" ""
else
    echo -e "  ${YELLOW}⚠${NC} .env.example (missing)"
    check ".env.example" "WARN" "template not found"
fi
echo ""

# --- 2. Environment variables ---
say "${BLUE}[2/5] Environment variables${NC}"

if [[ -f "$DEPLOY_DIR/.env" ]]; then
    for var in SEPOLIA_RPC_URL SEPOLIA_WS_URL PRIVATE_KEY KEEPER_ADDR; do
        if grep -qE "^${var}=.+$" "$DEPLOY_DIR/.env" 2>/dev/null; then
            val=$(grep -E "^${var}=" "$DEPLOY_DIR/.env" | cut -d= -f2-)
            if [[ "$val" =~ ^(your_|change_me|placeholder|example|0x000) ]] || [[ ${#val} -lt 8 ]]; then
                echo -e "  ${YELLOW}⚠${NC} $var (placeholder: ${val:0:20}...)"
                check "$var" "WARN" "placeholder value"
            else
                echo -e "  ${GREEN}✓${NC} $var"
                check "$var" "PASS" ""
            fi
        else
            echo -e "  ${RED}✗${NC} $var (not set)"
            check "$var" "FAIL" "not configured"
        fi
    done
else
    for var in SEPOLIA_RPC_URL SEPOLIA_WS_URL PRIVATE_KEY KEEPER_ADDR; do
        echo -e "  ${YELLOW}⚠${NC} $var (no .env file)"
        check "$var" "WARN" "no .env file"
    done
fi
echo ""

# --- 3. Docker daemon ---
say "${BLUE}[3/5] Docker availability${NC}"

if command -v docker &>/dev/null; then
    echo -e "  ${GREEN}✓${NC} docker CLI ($(docker --version | head -1))"
    check "docker CLI" "PASS" ""
    if docker info &>/dev/null 2>&1; then
        echo -e "  ${GREEN}✓${NC} docker daemon running"
        check "docker daemon" "PASS" ""

        if docker compose version &>/dev/null 2>&1; then
            echo -e "  ${GREEN}✓${NC} docker compose ($(docker compose version | head -1))"
            check "docker compose" "PASS" ""

            echo -n "  docker compose config validation... "
            if docker compose -f "$DEPLOY_DIR/docker-compose.yml" config &>/dev/null 2>&1; then
                echo -e "${GREEN}✓${NC}"
                check "docker compose config" "PASS" ""
            else
                echo -e "${RED}✗${NC}"
                check "docker compose config" "FAIL" "invalid compose file"
            fi
        else
            echo -e "  ${RED}✗${NC} docker compose (not available)"
            check "docker compose" "FAIL" "not installed"
        fi
    else
        echo -e "  ${RED}✗${NC} docker daemon (not running)"
        check "docker daemon" "FAIL" "daemon not running"
    fi
else
    echo -e "  ${RED}✗${NC} docker (not installed)"
    check "docker" "FAIL" "not installed"
fi
echo ""

# --- 4. Dockerfiles ---
say "${BLUE}[4/5] Dockerfiles${NC}"

for df in "keeper/Dockerfile" "ui/Dockerfile"; do
    if [[ -f "$REPO_ROOT/$df" ]]; then
        echo -e "  ${GREEN}✓${NC} $df"
        check "$df" "PASS" ""
    else
        echo -e "  ${RED}✗${NC} $df (missing)"
        check "$df" "FAIL" "file not found"
    fi
done

if [[ -f "$REPO_ROOT/ui/nginx.conf" ]]; then
    echo -e "  ${GREEN}✓${NC} ui/nginx.conf"
    check "ui/nginx.conf" "PASS" ""
else
    echo -e "  ${YELLOW}⚠${NC} ui/nginx.conf (missing)"
    check "ui/nginx.conf" "WARN" "file not found"
fi
echo ""

# --- 5. Keeper config ---
say "${BLUE}[5/5] Keeper config validation${NC}"

CFG="$REPO_ROOT/keeper/config/config.json"
if [[ -f "$CFG" ]]; then
    zero_tokens=$(jq -r '.tokens | to_entries[] | select(.value == "0x0000000000000000000000000000000000000000") | .key' "$CFG" 2>/dev/null || true)
    if [[ -n "$zero_tokens" ]]; then
        echo -e "  ${YELLOW}⚠${NC} token addresses are zero-placeholders: $zero_tokens"
        check "token addresses" "WARN" "zero-placeholders: $zero_tokens"
    else
        echo -e "  ${GREEN}✓${NC} token addresses configured"
        check "token addresses" "PASS" ""
    fi

    v2=$(jq -r '.uniswap_v2.factory' "$CFG")
    if [[ "$v2" == "0x0000000000000000000000000000000000000000" ]]; then
        echo -e "  ${YELLOW}⚠${NC} V2 factory is zero-address"
        check "V2 factory" "WARN" "zero-address"
    else
        echo -e "  ${GREEN}✓${NC} V2 factory: ${v2:0:10}..."
        check "V2 factory" "PASS" "$v2"
    fi

    keeper=$(jq -r '.keeper_address' "$CFG")
    if [[ "$keeper" == "0x0000000000000000000000000000000000000000" ]]; then
        echo -e "  ${RED}✗${NC} keeper_address is zero-address"
        check "keeper_address" "FAIL" "zero-address"
    else
        echo -e "  ${GREEN}✓${NC} keeper_address: ${keeper:0:10}..."
        check "keeper_address" "PASS" "$keeper"
    fi

    port=$(jq -r '.api_port' "$CFG")
    if [[ "$port" =~ ^[0-9]+$ ]] && [[ "$port" -ge 1024 ]] && [[ "$port" -le 65535 ]]; then
        echo -e "  ${GREEN}✓${NC} api_port: $port"
        check "api_port" "PASS" "$port"
    else
        echo -e "  ${RED}✗${NC} api_port: $port (invalid)"
        check "api_port" "FAIL" "invalid port: $port"
    fi
else
    echo -e "  ${RED}✗${NC} keeper/config/config.json (missing)"
    check "keeper config" "FAIL" "file not found"
fi
echo ""

# --- Summary ---
if [[ "$JSON_OUT" == "1" ]]; then
    printf '{\n'
    printf '  "timestamp": "%s",\n' "$(date -Iseconds)"
    printf '  "pass": %d,\n' "$PASS"
    printf '  "fail": %d,\n' "$FAIL"
    printf '  "warn": %d,\n' "$WARN"
    printf '  "ready": %s,\n' "$([[ $FAIL -eq 0 ]] && echo "true" || echo "false")"
    printf '  "items": [\n'
    first=true
    for item in "${CHECKS[@]}"; do
        if [[ "$first" == true ]]; then first=false; else printf ',\n'; fi
        printf '    %s' "$item"
    done
    printf '\n  ]\n}\n'
else
    say "${BLUE}══════════════════════════════════════════════${NC}"
    printf "  PASS: %d  FAIL: %d  WARN: %d\n" "$PASS" "$FAIL" "$WARN"
    if [[ $FAIL -eq 0 ]]; then
        say "  ${GREEN}Deployment ready${NC}"
    else
        say "  ${RED}Fix ${FAIL} issue(s) before deploying${NC}"
    fi
    say "${BLUE}══════════════════════════════════════════════${NC}"
fi

exit $EXIT_CODE
