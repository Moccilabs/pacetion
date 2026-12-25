#!/bin/sh
# Builds the image, starts it with empty volumes under its own project name and
# without internet, and runs the browser test. This image also accepts the test license
# keys. Extra arguments go to Playwright. It deletes the volumes of its project, so it
# ignores COMPOSE_PROJECT_NAME: use E2E_PROJECT, E2E_IMAGE and E2E_PORT.
set -eu
cd "$(dirname "$0")/.."

export COMPOSE_PROJECT_NAME="${E2E_PROJECT:-pacetion-e2e}"
export COMPOSE_ENV_FILES=/dev/null
export COMPOSE_FILE=compose.yaml:e2e/offline.yaml
export PACETION_IMAGE="${E2E_IMAGE:-pacetion:e2e}"
export PACETION_PORT="127.0.0.1:${E2E_PORT:-18480}"
export PACETION_BASE_URL="http://127.0.0.1:${E2E_PORT:-18480}"
export PACETION_SECRET_KEY=e2e-secret-key-e2e-secret-key-e2e
export PACETION_INTERNAL_SECRET=e2e-internal-secret-e2e-internal
export PACETION_DB_OWNER_PASSWORD=e2eowner
export PACETION_DB_APP_PASSWORD=e2eapp

cleanup() {
  status=$?
  [ "$status" -eq 0 ] || docker compose logs --no-color --tail 100
  docker compose down --volumes --timeout 5 >/dev/null 2>&1
  exit "$status"
}
trap cleanup EXIT INT TERM

docker compose down --volumes --timeout 5 >/dev/null 2>&1
docker compose build --build-arg GO_TAGS="ee devkeys"
docker compose up --detach --wait --wait-timeout 120
cd e2e
npx playwright test "$@"
