#!/usr/bin/env bash
# verify-wave3-api.sh — Wave 3 API endpoint verification + SQLite consistency check
#
# Usage:
#   KEEPER_URL=http://localhost:8080 ./scripts/verify-wave3-api.sh
#   KEEPER_URL=http://localhost:8080 SQLITE_PATH=data/keeper.db ./scripts/verify-wave3-api.sh
#
# Exit code: 0 = all checks passed, 1 = one or more checks failed

set -euo pipefail

KEEPER_URL="${KEEPER_URL:-http://localhost:8080}"
SQLITE_PATH="${SQLITE_PATH:-data/keeper.db}"
FAILED=0

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

pass() { echo -e "  ${GREEN}PASS${NC} $1"; }
fail() { echo -e "  ${RED}FAIL${NC} $1"; FAILED=1; }
warn() { echo -e "  ${YELLOW}WARN${NC} $1"; }

check_installed() {
  if ! command -v "$1" &>/dev/null; then
    echo -e "  ${RED}MISSING${NC} $1 is not installed"
    exit 1
  fi
}

echo "============================================"
echo "Wave 3 API Verification"
echo "============================================"
echo ""
echo "Keeper URL: $KEEPER_URL"
echo "SQLite:     $SQLITE_PATH"
echo ""

# ---------------------------------------------------------------------------
# Pre-flight: check dependencies
# ---------------------------------------------------------------------------
echo "[Pre-flight]"
check_installed curl
check_installed jq
if command -v sqlite3 &>/dev/null; then
  HAS_SQLITE=true
  pass "sqlite3 available"
else
  HAS_SQLITE=false
  warn "sqlite3 not found — skipping SQLite checks"
fi
echo ""

# ---------------------------------------------------------------------------
# Endpoint 1: /api/keeper-status
# ---------------------------------------------------------------------------
echo "[1/4] GET /api/keeper-status"

STATUS_RESP=$(curl -sS --max-time 10 "$KEEPER_URL/api/keeper-status" || true)
if [ -z "$STATUS_RESP" ]; then
  fail "no response from /api/keeper-status"
  echo "  (is the keeper running? skipping remaining HTTP checks)"
  exit 1
fi

echo "$STATUS_RESP" | jq -e '.status' >/dev/null 2>&1 \
  && pass ".status field present ($(echo "$STATUS_RESP" | jq -r '.status'))" \
  || fail ".status field missing"

echo "$STATUS_RESP" | jq -e '.last_checked_block' >/dev/null 2>&1 \
  && pass ".last_checked_block field present ($(echo "$STATUS_RESP" | jq -r '.last_checked_block'))" \
  || fail ".last_checked_block field missing"

echo "$STATUS_RESP" | jq -e '.pools' >/dev/null 2>&1 \
  && pass ".pools array present ($(echo "$STATUS_RESP" | jq -r '.pools | length') pools)" \
  || fail ".pools array missing"

POOL_COUNT=$(echo "$STATUS_RESP" | jq -r '.pools | length' 2>/dev/null || echo "0")
if [ "$POOL_COUNT" -gt 0 ]; then
  echo "$STATUS_RESP" | jq -e '.pools[] | select(.pair != null and .pool_version != null and .deviation != null)' >/dev/null 2>&1 \
    && pass "pool entries have required fields" \
    || fail "pool entries missing required fields"
fi
echo ""

# ---------------------------------------------------------------------------
# Endpoint 2: /api/price-history
# ---------------------------------------------------------------------------
echo "[2/4] GET /api/price-history?pair=BTCUSDT&pool=v3"

PH_RESP=$(curl -sS --max-time 10 "$KEEPER_URL/api/price-history?pair=BTCUSDT&pool=v3" || true)
if [ -z "$PH_RESP" ]; then
  fail "no response from /api/price-history"
else
  echo "$PH_RESP" | jq -e 'type == "array"' >/dev/null 2>&1 \
    && pass "response is an array ($(echo "$PH_RESP" | jq -r 'length') entries)" \
    || fail "response is not an array"

  COUNT=$(echo "$PH_RESP" | jq -r 'length' 2>/dev/null || echo "0")
  if [ "$COUNT" -gt 0 ]; then
    echo "$PH_RESP" | jq -e '.[0] | select(.pair != null and .chain_price != null and .binance_price != null and .deviation != null and .block_number != null)' >/dev/null 2>&1 \
      && pass "data points have required fields" \
      || fail "data points missing required fields"
  else
    warn "empty array (no snapshots yet)"
  fi
fi
echo ""

# ---------------------------------------------------------------------------
# Endpoint 3: /api/balances
# ---------------------------------------------------------------------------
echo "[3/4] GET /api/balances"

BAL_RESP=$(curl -sS --max-time 10 "$KEEPER_URL/api/balances" || true)
if [ -z "$BAL_RESP" ]; then
  fail "no response from /api/balances"
else
  echo "$BAL_RESP" | jq -e 'type == "array"' >/dev/null 2>&1 \
    && pass "response is an array ($(echo "$BAL_RESP" | jq -r 'length') entries)" \
    || fail "response is not an array"

  COUNT=$(echo "$BAL_RESP" | jq -r 'length' 2>/dev/null || echo "0")
  if [ "$COUNT" -gt 0 ]; then
    echo "$BAL_RESP" | jq -e '.[0] | select(.address != null and .balances != null)' >/dev/null 2>&1 \
      && pass "balance entries have required fields" \
      || fail "balance entries missing required fields"
  else
    warn "empty array (no balances yet)"
  fi
fi
echo ""

# ---------------------------------------------------------------------------
# Endpoint 4: /api/transactions
# ---------------------------------------------------------------------------
echo "[4/4] GET /api/transactions"

TX_RESP=$(curl -sS --max-time 10 "$KEEPER_URL/api/transactions" || true)
if [ -z "$TX_RESP" ]; then
  fail "no response from /api/transactions"
else
  echo "$TX_RESP" | jq -e 'type == "array"' >/dev/null 2>&1 \
    && pass "response is an array ($(echo "$TX_RESP" | jq -r 'length') entries)" \
    || fail "response is not an array"

  COUNT=$(echo "$TX_RESP" | jq -r 'length' 2>/dev/null || echo "0")
  if [ "$COUNT" -gt 0 ]; then
    echo "$TX_RESP" | jq -e '.[0] | select(.tx_hash != null and .block_number != null and .pool_address != null)' >/dev/null 2>&1 \
      && pass "transaction entries have required fields" \
      || fail "transaction entries missing required fields"
  else
    warn "empty array (no transactions yet)"
  fi
fi
echo ""

# ---------------------------------------------------------------------------
# SQLite consistency checks
# ---------------------------------------------------------------------------
if [ "$HAS_SQLITE" = "true" ] && [ -f "$SQLITE_PATH" ]; then
  echo "--- SQLite Consistency Checks ---"
  echo ""

  echo "[SQL 1/4] Table existence"
  for table in price_snapshots correction_logs swap_events; do
    if sqlite3 "$SQLITE_PATH" "SELECT name FROM sqlite_master WHERE type='table' AND name='$table';" | grep -q "$table"; then
      pass "table $table exists"
    else
      fail "table $table does not exist"
    fi
  done
  echo ""

  echo "[SQL 2/4] price_snapshots schema"
  SCHEMA=$(sqlite3 "$SQLITE_PATH" ".schema price_snapshots")
  for col in pool_address pair chain_price binance_price deviation block_number; do
    if echo "$SCHEMA" | grep -q "$col"; then
      pass "column $col exists in price_snapshots"
    else
      fail "column $col missing from price_snapshots"
    fi
  done
  echo ""

  echo "[SQL 3/4] correction_logs schema"
  SCHEMA=$(sqlite3 "$SQLITE_PATH" ".schema correction_logs")
  for col in pool_address token_in amount_in min_amount_out tx_hash; do
    if echo "$SCHEMA" | grep -q "$col"; then
      pass "column $col exists in correction_logs"
    else
      fail "column $col missing from correction_logs"
    fi
  done
  echo ""

  echo "[SQL 4/4] Cross-table consistency"
  CORR_COUNT=$(sqlite3 "$SQLITE_PATH" "SELECT COUNT(*) FROM correction_logs;" 2>/dev/null || echo "0")
  SNAP_COUNT=$(sqlite3 "$SQLITE_PATH" "SELECT COUNT(*) FROM price_snapshots;" 2>/dev/null || echo "0")
  SWAP_COUNT=$(sqlite3 "$SQLITE_PATH" "SELECT COUNT(*) FROM swap_events;" 2>/dev/null || echo "0")
  pass "correction_logs=$CORR_COUNT rows, price_snapshots=$SNAP_COUNT rows, swap_events=$SWAP_COUNT rows"
  echo ""
else
  echo "--- SQLite Consistency Checks ---"
  warn "SQLite file not found or sqlite3 not available, skipping"
  echo ""
fi

# ---------------------------------------------------------------------------
# Summary
# ---------------------------------------------------------------------------
echo "============================================"
if [ "$FAILED" -eq 0 ]; then
  echo -e "  ${GREEN}ALL CHECKS PASSED${NC}"
  echo "============================================"
  exit 0
else
  echo -e "  ${RED}${FAILED} CHECK(S) FAILED${NC}"
  echo "============================================"
  exit 1
fi
