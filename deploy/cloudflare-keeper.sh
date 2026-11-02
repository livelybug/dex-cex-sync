#!/usr/bin/env bash
# Manage the Cloudflare Containers deployment of the Go keeper (DEPLOYMENT.md §11).
#
# Usage: deploy/cloudflare-keeper.sh {status|stop|start|restart}
#
#   status   container app + instance state, and the live keeper API status
#            (probes the API only when an instance is running — status never
#            wakes a stopped container)
#   stop     stop the running instance via POST /admin/stop (Worker secret
#            ADMIN_TOKEN); the container application stays deployed
#   start    wake the container — any request auto-starts it — and wait for
#            the keeper to answer
#   restart  stop + start
set -euo pipefail

CONTAINER_APP="dex-keeper-keepercontainer"
WORKER_URL="https://dex-keeper.livelybug.workers.dev"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$SCRIPT_DIR/.env"

die() { echo "error: $*" >&2; exit 1; }

admin_token() {
  if [[ -n "${ADMIN_TOKEN:-}" ]]; then
    echo "$ADMIN_TOKEN"
  elif [[ -f "$ENV_FILE" ]] && grep -q '^ADMIN_TOKEN=' "$ENV_FILE"; then
    grep '^ADMIN_TOKEN=' "$ENV_FILE" | cut -d= -f2-
  else
    die "ADMIN_TOKEN not set (env var or $ENV_FILE)"
  fi
}

wrangler_json() {
  # npx wrangler "$@" --json, with a readable error when wrangler itself fails
  # (e.g. not authenticated) instead of a json.load traceback downstream
  local out
  out="$(npx wrangler "$@" --json 2>/dev/null)" \
    || die "wrangler $* failed — not authenticated? run: npx wrangler login (or set CLOUDFLARE_API_TOKEN)"
  printf '%s' "$out"
}

app_id() {
  local json
  json="$(wrangler_json containers list)" || exit 1
  printf '%s' "$json" | CONTAINER_APP="$CONTAINER_APP" python3 -c '
import json, os, sys
apps = [a for a in json.load(sys.stdin) if a["name"] == os.environ["CONTAINER_APP"]]
print(apps[0]["id"] if apps else "")'
}

instance_state() {
  local id json
  id="$(app_id)" || exit 1
  [[ -z "$id" ]] && return 0
  json="$(wrangler_json containers instances "$id")" || exit 1
  printf '%s' "$json" | python3 -c '
import json, sys
instances = json.load(sys.stdin)
print(instances[0]["state"] if instances else "")'
}

print_instances() {
  local json
  json="$(wrangler_json containers instances "$1")" || exit 1
  printf '%s' "$json" | python3 -c '
import json, sys
instances = json.load(sys.stdin)
if not instances:
    print("  (no instances — stopped)")
for i in instances:
    print("  instance {name}: {state} ({location}, version {version})".format(**i))'
}

cmd_status() {
  local id state
  id="$(app_id)" || exit 1
  if [[ -z "$id" ]]; then
    echo "container app '$CONTAINER_APP': not deployed (stopped)"
  else
    echo "container app '$CONTAINER_APP' ($id)"
    print_instances "$id"
  fi
  state="$(instance_state)" || exit 1
  if [[ "$state" == "running" ]]; then
    echo "live keeper API ($WORKER_URL):"
    if curl -fsS --max-time 15 "$WORKER_URL/api/keeper-status" | python3 -m json.tool; then
      :
    else
      echo "  unreachable (container stopped, sleeping, or still starting)"
    fi
  else
    echo "container stopped — start with: $0 start"
  fi
}

cmd_stop() {
  local state i
  echo "stopping container instance..."
  curl -fsS --max-time 120 -X POST \
    -H "Authorization: Bearer $(admin_token)" \
    "$WORKER_URL/admin/stop" >/dev/null \
    || die "stop request failed (is ADMIN_TOKEN correct?)"
  state=running
  for i in $(seq 1 18); do # up to 90 s
    state="$(instance_state)"
    [[ "$state" != "running" ]] && break
    sleep 5
  done
  if [[ "$state" == "running" ]]; then
    echo "warning: instance still reports running after 90 s (state may lag; check: $0 status)"
  else
    echo "stopped (instance state: ${state:-none}). The container application stays deployed;"
    echo "SQLite history resets on next start (ephemeral disk)."
  fi
}

cmd_start() {
  echo "waiting for keeper to come online..."
  local i
  for i in $(seq 1 24); do # 2 min
    if curl -fsS --max-time 10 "$WORKER_URL/api/keeper-status" >/dev/null 2>&1; then
      echo "keeper is online: $WORKER_URL"
      return
    fi
    sleep 5
  done
  die "keeper did not come online within 2 min (if the container app was deleted, redeploy: cd cloudflare && npx wrangler deploy)"
}

case "${1:-}" in
  status)  cmd_status ;;
  stop)    cmd_stop ;;
  start)   cmd_start ;;
  restart) cmd_stop; cmd_start ;;
  *)       die "usage: $0 {status|stop|start|restart}" ;;
esac
