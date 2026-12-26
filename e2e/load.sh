#!/bin/sh
# Measures how fast Pacetion answers 50 people who read a workspace with 100,000 work items, on
# a server with 2 cores and 4 GB of memory (OKR-5). It fails if the p95 is above the limit or
# something goes wrong. It starts its own installation with empty volumes, fills the database
# with load.sql and deletes the volumes again. Extra arguments go to cmd/loadtest. The server
# gets the first two cores, so a fair result needs at least two others and nothing else running.
set -eu
cd "$(dirname "$0")/.."

export COMPOSE_PROJECT_NAME="${LOAD_PROJECT:-pacetion-e2e-load}"
export COMPOSE_ENV_FILES=/dev/null COMPOSE_FILE=compose.yaml:e2e/load.compose.yaml COMPOSE_PROGRESS=quiet
export PACETION_IMAGE="${LOAD_IMAGE:-pacetion:load}"
export PACETION_PORT="127.0.0.1:${LOAD_PORT:-18492}"
export PACETION_BASE_URL="http://127.0.0.1:${LOAD_PORT:-18492}"
export PACETION_SECRET_KEY=load-secret-key-load-secret-key-load
export PACETION_INTERNAL_SECRET=load-internal-secret-load-internal
export PACETION_DB_OWNER_PASSWORD=loadowner PACETION_DB_APP_PASSWORD=loadapp
# A line for every request would be written by the cores that are measured.
export PACETION_LOG_LEVEL=warn

work=$(mktemp -d)
cleanup() {
  status=$?
  trap - EXIT INT TERM
  [ "$status" -eq 0 ] || docker compose logs --no-color --tail 40 || true
  docker compose down --volumes --timeout 5 >/dev/null 2>&1 || true
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT INT TERM

go build -o "$work/loadtest" ./cmd/loadtest
docker compose down --volumes --timeout 5 >/dev/null 2>&1
docker compose build
docker compose up --detach --wait --wait-timeout 120
echo "Filling the database …"
docker compose exec -T postgres psql -U pacetion_owner -d pacetion -v ON_ERROR_STOP=1 < e2e/load.sql
# Start like after a restart, without what filling left in memory.
docker compose restart --timeout 30
docker compose up --detach --wait --wait-timeout 120

cores=$(nproc)
[ "$cores" -gt 2 ] || echo "Warning: the generator shares the two cores with the server."
echo "Machine: $(uname -m), $cores cores. Load average before: $(cut -d' ' -f1-3 /proc/loadavg)"
[ "$cores" -gt 2 ] && set -- taskset -c "2-$((cores - 1))" "$work/loadtest" "$@" || set -- "$work/loadtest" "$@"
result=0
"$@" -url "$PACETION_BASE_URL" || result=$?
echo "Load average after: $(cut -d' ' -f1-3 /proc/loadavg)"
# The search has to begin with its indexes, and never read a whole table (REQ-05 of the search).
docker compose exec -T postgres psql -U pacetion_owner -d pacetion -v ON_ERROR_STOP=1 -q < e2e/load-search.sql || result=1
exit "$result"
