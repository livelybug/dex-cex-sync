#!/usr/bin/env bash
# Manage the Cloudflare Containers deployment of the Go keeper (DEPLOYMENT.md §11).
#
# Usage: deploy/cloudflare-keeper.sh {status|stop|start|restart}
#
#   status   container app + instance state, and the live keeper API status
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

app_id() {
  npx wrangler containers list --json 2>/dev/null | CONTAINER_APP="$CONTAINER_APP" python3 -c '
import json, os, sys
apps = [a for a in json.load(sys.stdin) if a["name"] == os.environ["CONTAINER_APP"]]
print(apps[0]["id"] if apps else "")'
}

print_instances() {
  npx wrangler containers instances "$1" --json 2>/dev/null | python3 -c '
import json, sys
instances = json.load(sys.stdin)
if not instances:
    print("  (no instances — stopped)")
for i in instances:
    print("  instance {name}: {state} ({location}, version {version})".format(**i))'
}

cmd_status() {
  local id
  id="$(app_id)"
  if [[ -z "$id" ]]; then
    echo "container app '$CONTAINER_APP': not deployed (stopped)"
  else
    echo "container app '$CONTAINER_APP' ($id)"
    print_instances "$id"
  fi
  echo "live keeper API ($WORKER_URL):"
  if curl -fsS --max-time 15 "$WORKER_URL/api/keeper-status" | python3 -m json.tool; then
    :
  else
    echo "  unreachable (container stopped, sleeping, or still starting)"
  fi
}

cmd_stop() {
  echo "stopping container instance..."
  curl -fsS --max-time 120 -X POST \
    -H "Authorization: Bearer $(admin_token)" \
    "$WORKER_URL/admin/stop"
  echo "stopped. The container application stays deployed; SQLite history resets on next start (ephemeral disk)."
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
