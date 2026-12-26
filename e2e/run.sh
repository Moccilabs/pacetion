#!/bin/sh
# Builds the image, starts it with empty volumes under its own project name and
# without internet, and runs the browser test. This image also accepts the test license
# keys. A second installation, whose project name ends in -seller, sells licenses, and a third
# one, -sso, has an https address and signs people in with a fake identity provider. A fourth
# one, -demo, is a public demo on the next port. A fifth one, -cloud, is in cloud mode with a
# fake Clerk and a fake payment provider. Extra arguments go to Playwright. It deletes the volumes
# of all five projects, so it ignores COMPOSE_PROJECT_NAME: use E2E_PROJECT, E2E_IMAGE and E2E_PORT.
# Every installation has a fake GitHub and a fake Slack, which only the first one uses.
set -eu
cd "$(dirname "$0")/.."

export COMPOSE_PROJECT_NAME="${E2E_PROJECT:-pacetion-e2e}"
export COMPOSE_ENV_FILES=/dev/null
export COMPOSE_FILE=compose.yaml:e2e/offline.yaml:e2e/github.yaml:e2e/slack.yaml:e2e/outgoing.yaml
export PACETION_IMAGE="${E2E_IMAGE:-pacetion:e2e}"
export PACETION_PORT="127.0.0.1:${E2E_PORT:-18480}"
export PACETION_BASE_URL="http://127.0.0.1:${E2E_PORT:-18480}"
export PACETION_SECRET_KEY=e2e-secret-key-e2e-secret-key-e2e
export PACETION_INTERNAL_SECRET=e2e-internal-secret-e2e-internal
export PACETION_DB_OWNER_PASSWORD=e2eowner
export PACETION_DB_APP_PASSWORD=e2eapp

# e2e/helpers.ts has the same four.
seller() {
  COMPOSE_PROJECT_NAME="$COMPOSE_PROJECT_NAME-seller" COMPOSE_FILE="$COMPOSE_FILE:e2e/sales.yaml" PACETION_PORT=127.0.0.1:0 docker compose "$@"
}
sso() {
  COMPOSE_PROJECT_NAME="$COMPOSE_PROJECT_NAME-sso" PACETION_BASE_URL=https://pacetion.example PACETION_PORT=127.0.0.1:0 docker compose "$@"
}
cloud() {
  COMPOSE_PROJECT_NAME="$COMPOSE_PROJECT_NAME-cloud" COMPOSE_FILE="$COMPOSE_FILE:e2e/cloud.yaml" PACETION_BASE_URL=https://cloud.example PACETION_PORT=127.0.0.1:0 docker compose "$@"
}
# The limits are low enough to reach them. The tests say who the visitor is, like a proxy.
E2E_DEMO_PORT=$((${E2E_PORT:-18480} + 1))
export E2E_DEMO_URL="http://127.0.0.1:$E2E_DEMO_PORT"
demo() {
  COMPOSE_PROJECT_NAME="$COMPOSE_PROJECT_NAME-demo" PACETION_BASE_URL="$E2E_DEMO_URL" PACETION_PORT="127.0.0.1:$E2E_DEMO_PORT" \
    PACETION_DEMO=true PACETION_DEMO_MAX_ACTIVE=13 PACETION_TRUSTED_PROXIES=172.16.0.0/12,192.168.0.0/16 docker compose "$@"
}
remove_all() {
  docker compose down --volumes --timeout 5 >/dev/null 2>&1
  seller down --volumes --timeout 5 >/dev/null 2>&1
  sso down --volumes --timeout 5 >/dev/null 2>&1
  demo down --volumes --timeout 5 >/dev/null 2>&1
  cloud down --volumes --timeout 5 >/dev/null 2>&1
}

E2E_CERTIFICATES=$(mktemp -d)
E2E_TOOLS=$(mktemp -d)
export E2E_CERTIFICATES E2E_TOOLS
cleanup() {
  status=$?
  trap - EXIT INT TERM
  [ "$status" -eq 0 ] || { docker compose logs --no-color --tail 100; seller logs --no-color --tail 100; sso logs --no-color --tail 100; demo logs --no-color --tail 100; cloud logs --no-color --tail 100; } || true
  remove_all || true
  rm -rf "$E2E_CERTIFICATES" "$E2E_TOOLS"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# Pacetion only talks to a mail server whose certificate it trusts.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=mailbox -addext subjectAltName=DNS:mailbox \
  -keyout "$E2E_CERTIFICATES/mailbox.key" -out "$E2E_CERTIFICATES/mailbox.pem" 2>/dev/null

# For https at the installation with SSO and at its identity provider, which also signs with it.
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=idp.example -addext subjectAltName=DNS:idp.example,DNS:pacetion.example \
  -keyout "$E2E_CERTIFICATES/sso.key" -out "$E2E_CERTIFICATES/sso.pem" 2>/dev/null

# The same for the installation in cloud mode, for Clerk and for the payment provider.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=cloud.example -addext subjectAltName=DNS:cloud.example,DNS:clerk.cloud.example,DNS:payments.cloud.example \
  -keyout "$E2E_CERTIFICATES/cloud.key" -out "$E2E_CERTIFICATES/cloud.pem" 2>/dev/null
chmod 755 "$E2E_TOOLS"
CGO_ENABLED=0 go build -o "$E2E_TOOLS/" ./cmd/fake-clerk ./cmd/fake-github ./cmd/fake-slack ./cmd/log-outgoing
CGO_ENABLED=0 go build -tags devkeys -o "$E2E_TOOLS/" ./ee/billing/fake-payments

remove_all || true
docker compose build --build-arg GO_TAGS="ee devkeys"
docker compose up --detach --wait --wait-timeout 120
seller run --rm --no-deps -T --user root --entrypoint sh app -c 'umask 077 && cat >/keys/private.pem && chown pacetion /keys/private.pem' <ee/license/testdata/test-private-key.pem
seller up --detach --wait --wait-timeout 120
sso up --detach --wait --wait-timeout 120
demo up --detach --wait --wait-timeout 120
cloud up --detach --wait --wait-timeout 120
cd e2e
npx playwright test "$@"
