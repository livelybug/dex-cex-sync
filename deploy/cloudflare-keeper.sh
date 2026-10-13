#!/usr/bin/env bash
# Manage the Cloudflare Containers deployment of the Go keeper (DEPLOYMENT.md §11).
#
# Usage: deploy/cloudflare-keeper.sh {status|stop|start|restart}
#
#   status   container app + instance state, and the live keeper API status
#   stop     delete the container application (Worker stays up, /api/* goes dark
#            until `start`; SQLite history resets on next start — ephemeral disk)
#   start    deploy Worker + container from cloudflare/wrangler.jsonc, wait for keeper
#   restart  stop + start
set -euo pipefail

CONTAINER_APP="dex-keeper-keepercontainer"
WORKER_URL="https://dex-keeper.livelybug.workers.dev"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
CF_DIR="$SCRIPT_DIR/../cloudflare"

die() { echo "error: $*" >&2; exit 1; }

app_id() {
  npx wrangler containers list --json 2>/dev/null | CONTAINER_APP="$CONTAINER_APP" python3 -c '
import json, os, sys
apps = [a for a in json.load(sys.stdin) if a["name"] == os.environ["CONTAINER_APP"]]
print(apps[0]["id"] if apps else "")'
}

print_instances() {
  npx wrangler containers instances "$1" --json 2>/dev/null | python3 -c '
import json, sys
for i in json.load(sys.stdin):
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
  local id
  id="$(app_id)"
  if [[ -z "$id" ]]; then
    echo "already stopped"
    return
  fi
  echo "deleting container app '$CONTAINER_APP' ($id)..."
  npx wrangler containers delete "$id"
  echo "stopped. SQLite history will reset on next start (ephemeral disk)."
}

ensure_docker() {
  if docker info >/dev/null 2>&1; then
    return
  fi
  command -v colima >/dev/null || die "Docker is not running and colima is not installed"
  echo "starting colima (--vz-rosetta)..."
  colima start --vz-rosetta
  for _ in $(seq 1 30); do
    docker info >/dev/null 2>&1 && return
    sleep 3
  done
  die "docker did not become ready"
}

cmd_start() {
  [[ -f "$CF_DIR/wrangler.jsonc" ]] || die "$CF_DIR/wrangler.jsonc not found"
  ensure_docker
  (cd "$CF_DIR" && npx wrangler deploy)
  echo "waiting for keeper to come online..."
  local i
  for i in $(seq 1 48); do # 4 min
    if curl -fsS --max-time 10 "$WORKER_URL/api/keeper-status" >/dev/null 2>&1; then
      echo "keeper is online: $WORKER_URL"
      return
    fi
    sleep 5
  done
  die "keeper did not come online within 4 min (check: npx wrangler tail dex-keeper)"
}

case "${1:-}" in
  status)  cmd_status ;;
  stop)    cmd_stop ;;
  start)   cmd_start ;;
  restart) cmd_stop; cmd_start ;;
  *)       die "usage: $0 {status|stop|start|restart}" ;;
esac
