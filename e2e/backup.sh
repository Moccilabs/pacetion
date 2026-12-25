#!/bin/sh
# Fills an installation, backs it up while it is written to, and restores it into empty
# volumes in a folder that has nothing but compose.yaml, like on another server. Also checks
# what a restore refuses, interrupted backups and daily backups. Needs Go to build the tests
# and a "next version" of Pacetion.
set -eu
cd "$(dirname "$0")/.."
root=$PWD

# This script deletes the volumes of its project, so it ignores COMPOSE_PROJECT_NAME.
export COMPOSE_PROJECT_NAME="${E2E_PROJECT:-pacetion-e2e-backup}"
export COMPOSE_ENV_FILES=/dev/null
export COMPOSE_PROGRESS=quiet
export COMPOSE_PROFILES=
export PACETION_IMAGE="${E2E_IMAGE:-pacetion:e2e-backup}"
export PACETION_PORT="127.0.0.1:${E2E_PORT:-18580}"
export PACETION_BASE_URL="http://127.0.0.1:${E2E_PORT:-18580}"
export PACETION_SECRET_KEY=e2e-secret-key-e2e-secret-key-e2e
export PACETION_INTERNAL_SECRET=e2e-internal-secret-e2e-internal
export PACETION_DB_OWNER_PASSWORD=e2eownerpassword
export PACETION_DB_APP_PASSWORD=e2eapppassword

work=$(mktemp -d)
backups=$work/backups
export PACETION_BACKUP_DIR="$backups"
mkdir "$backups" "$work/server" "$work/next"
api=$PACETION_BASE_URL/api/v1
password="correct horse battery"

remove_all() { docker compose --profile backup down --volumes --remove-orphans --timeout 5 >/dev/null 2>&1; }

cleanup() {
  status=$?
  trap - EXIT INT TERM
  touch "$work/stop"
  if [ "$status" -ne 0 ]; then
    cat "$work/output" 2>/dev/null || true
    docker compose --profile backup logs --no-color --tail 50 || true
  fi
  remove_all || true
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

step() { printf '\n== %s\n' "$*"; }
fail() { printf 'FAILED: %s\n' "$*" >&2; exit 1; }
same() { diff "$1" "$2" >&2 || fail "$3"; }

sql() { docker compose exec -T postgres psql -U pacetion_owner -d pacetion -v ON_ERROR_STOP=1 -At; }
in_data() { docker compose run --rm -T --no-deps --entrypoint sh backup -c "cd /var/lib/pacetion && $1"; }

# pacetion runs a command in the backup container and shows and keeps what it prints.
pacetion() {
  code=0
  docker compose run --rm -T $next backup "$@" >"$work/last" 2>&1 || code=$?
  cat "$work/last"
  cat "$work/last" >>"$work/output"
  return "$code"
}
next= # options that replace the binary by the next version

# state prints the rows and a checksum of every table, and every local file with its owner.
state() {
  sql <<'SQL'
SELECT format('SELECT %L, count(*), md5(coalesce(string_agg(t::text, E''\n'' ORDER BY t::text), '''')) FROM public.%I t', relname, relname)
FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind IN ('r', 'p') ORDER BY relname \gexec
SELECT rolname, rolsuper, rolbypassrls FROM pg_roles WHERE rolname LIKE 'pacetion%' ORDER BY 1;
SQL
  in_data 'find . -mindepth 1 -exec stat -c "%F %u %n" {} \; | sort; find . -type f -exec sha256sum {} \; | sort'
}

# refused checks that a restore fails with a message and changes nothing.
refused() {
  message=$1; shift
  state >"$work/before"
  if pacetion restore "$@"; then fail "the restore was not refused"; fi
  grep -q -- "$message" "$work/last" || fail "the refusal does not say: $message"
  state >"$work/after"
  same "$work/before" "$work/after" "the refused restore changed something"
}

empty_server() {
  remove_all
  docker compose up --detach --wait postgres
}

sign_in() {
  curl -fsS -o /dev/null -c "$work/cookies" -H 'Content-Type: application/json' \
    -d "{\"email\":\"rafi@company.com\",\"password\":\"$password\"}" "$api/auth/login"
}

step "build the image, the tests and a next version with one more migration"
remove_all || true
docker compose build
cat >"$work/next/migration.sql" <<'SQL'
-- +goose Up
CREATE TABLE from_the_next_version AS SELECT count(*) AS users FROM users;
SQL
printf '{"Replace":{"%s/migrations/99999_next.sql":"%s/next/migration.sql"}}' "$root" "$work" >"$work/next/overlay.json"
export CGO_ENABLED=0
go build -overlay "$work/next/overlay.json" -o "$work/next/pacetion" \
  -ldflags "-X github.com/Moccilabs/pacetion/internal/platform/version.Version=99.0.0" ./cmd/pacetion
go test -c -o "$work/next/backup.test" ./internal/platform/backup
docker compose up --detach --wait --wait-timeout 120
client=$(docker compose exec -T app pg_dump --version | sed 's/.* \([0-9]*\)\..*/\1/')
server=$(echo "SHOW server_version" | sql | cut -d. -f1)
[ "$client" = "$server" ] || fail "the image has the client programs of PostgreSQL $client, the server is $server"

step "tests that dump and restore, inside the image"
docker run --rm --network "${COMPOSE_PROJECT_NAME}_default" --volume "$work/next:/next:ro" --entrypoint /next/backup.test \
  -e PACETION_TEST_IN_IMAGE=1 \
  -e PACETION_TEST_DATABASE_URL="postgres://pacetion_owner:$PACETION_DB_OWNER_PASSWORD@postgres:5432/postgres?sslmode=disable" \
  "$PACETION_IMAGE" >"$work/tests" 2>&1 || { cat "$work/tests"; fail "tests in the image"; }
tail -1 "$work/tests"

step "fill the installation"
token=$(docker compose logs --no-color --no-log-prefix app | sed -n 's/.*"setup_token":"\([^"]*\)".*/\1/p' | tail -1)
curl -fsS -o /dev/null -c "$work/cookies" -H 'Content-Type: application/json' \
  -d "{\"token\":\"$token\",\"name\":\"Rafi\",\"email\":\"rafi@company.com\",\"password\":\"$password\"}" "$api/setup"
cp "$work/cookies" "$work/old-cookies"
create_workspace() {
  curl -sS -o /dev/null -w '%{http_code}\n' -b "$work/cookies" -H 'Content-Type: application/json' \
    -d "{\"name\":\"$1\",\"slug\":\"$1\"}" "$api/workspaces"
}
[ "$(create_workspace first)" = 201 ] || fail "cannot create a workspace"
sql <<'SQL'
INSERT INTO events (id, workspace_id, type, subject_type, subject_id, changes)
SELECT gen_random_uuid(), w.id, 'test.filled', 'workspace', w.id, jsonb_build_object('text', repeat(md5(n::text), 10))
FROM workspaces w, generate_series(1, 100000) n;
SQL
docker compose exec -T app sh -c 'cd /var/lib/pacetion && mkdir -p files/01 files/02 &&
  head -c 3000000 /dev/urandom >files/01/large && printf "" >files/01/empty && printf "a\0b" >files/02/small'

step "E05-REQ-01, E05-REQ-02: back up while workspaces are created"
(
  n=0
  while [ ! -e "$work/stop" ]; do
    n=$((n + 1))
    create_workspace "during-$n"
  done
) >"$work/writes" &
writer=$!
while [ "$(wc -l <"$work/writes")" -lt 3 ]; do sleep 0.1; done
writes_before=$(wc -l <"$work/writes")
pacetion backup
writes_after=$(wc -l <"$work/writes")
touch "$work/stop"
wait "$writer"
! grep -v '^201$' "$work/writes" || fail "the app refused a request during the backup"
[ "$writes_after" -gt "$((writes_before + 3))" ] || fail "only $((writes_after - writes_before)) writes during the backup"
echo "$((writes_after - writes_before)) workspaces were created during the backup"
grep -q "does not contain PACETION_SECRET_KEY" "$work/last" || fail "no reminder about the key"
[ "$(ls -A "$backups" | wc -l)" = 1 ] || fail "the folder should contain one file"
busy=$(ls "$backups")
[ "$(stat -c '%a %u' "$backups/$busy")" = "600 $(id -u)" ] || fail "owner or mode of $busy"
mkdir "$work/content"
tar -xzf "$backups/$busy" -C "$work/content"
docker run --rm -i --entrypoint pg_restore "$PACETION_IMAGE" --file=- <"$work/content/database.dump" >"$work/content/plain.sql"
grep -q "during-1" "$work/content/plain.sql" || fail "the dump has no data"
for secret in "$PACETION_SECRET_KEY" "$PACETION_DB_OWNER_PASSWORD" "$PACETION_DB_APP_PASSWORD"; do
  ! grep -rqaF "$secret" "$work/content" || fail "the backup contains a secret"
done

step "E05-REQ-01: interrupted backups leave no file"
only_busy() { [ "$(ls "$backups")" = "$busy" ] || fail "an interrupted backup left $(ls "$backups")"; }
# pg_dump waits for this lock, so the backup is certainly not finished when it is stopped.
echo "BEGIN; LOCK TABLE events IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(60);" | sql >/dev/null 2>&1 &
locker=$!
for signal in TERM KILL; do
  container=$(docker compose run --detach -T backup backup)
  for _ in $(seq 100); do
    docker top "$container" -o pid,args >"$work/processes"
    ! grep -q pg_dump "$work/processes" || break
    sleep 0.1
  done
  grep -q pg_dump "$work/processes" || fail "pg_dump is not running"
  ! grep -qF "$PACETION_DB_OWNER_PASSWORD" "$work/processes" || fail "a process argument contains the password"
  docker kill --signal "$signal" "$container" >/dev/null
  [ "$(docker wait "$container")" -ne 0 ] || fail "an interrupted backup reports success"
  docker logs "$container" >>"$work/output" 2>&1
  docker rm "$container" >/dev/null
  only_busy
  [ "$signal" = KILL ] || [ "$(ls -A "$backups")" = "$busy" ] || fail "a stopped backup left $(ls -A "$backups")"
done
rm -r "$backups"/.pacetion-backup-* # the killed one, which its admin can delete
echo "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query LIKE '%pg_sleep(60)%' AND pid <> pg_backend_pid();" | sql >/dev/null
wait "$locker" || true

if docker run --rm --network "${COMPOSE_PROJECT_NAME}_default" --user root --tmpfs /backups:size=1m -e PACETION_SECRET_KEY \
  -e PACETION_OWNER_DATABASE_URL="postgres://pacetion_owner:$PACETION_DB_OWNER_PASSWORD@postgres:5432/pacetion?sslmode=disable" \
  "$PACETION_IMAGE" backup >"$work/last" 2>&1; then fail "a full disk was not noticed"; fi
cat "$work/last" | tee -a "$work/output"
grep -q "No space left" "$work/last" || fail "the error does not mention the full disk"

step "E05-REQ-03: restore on another server"
docker compose stop app
state >"$work/source"
pacetion backup
quiet=$(ls "$backups" | grep -v "$busy")
remove_all
cp compose.yaml "$work/server/"
cd "$work/server"
pacetion restore "$quiet"
state >"$work/restored"
same "$work/source" "$work/restored" "the restored installation is different"
grep -c '|' "$work/restored" | sed 's/$/ tables and roles are the same, and all files/'
docker compose up --detach --wait --wait-timeout 60
[ "$(curl -sS -o /dev/null -w '%{http_code}' -b "$work/old-cookies" "$api/me")" = 200 ] || fail "the session from before the backup ended"
sign_in
[ "$(curl -sS -o /dev/null -w '%{http_code}' -b "$work/cookies" "$api/workspaces/first")" = 200 ] || fail "the workspace is missing"
[ "$(create_workspace after-restore)" = 201 ] || fail "the restored installation does not accept data"
docker compose exec -T app cat /var/lib/pacetion/files/02/small >/dev/null || fail "the app cannot read a restored file"

step "E05-REQ-04: refuse a target that is in use"
if pacetion restore "$quiet"; then fail "restored while the app is running"; fi
grep -q "stop it first" "$work/last" || fail "unhelpful refusal"
docker compose stop app
refused "already contains data" "$quiet"

step "E05-REQ-04: refuse damaged files"
empty_server
head -c 100000 "$backups/$quiet" >"$backups/truncated.tar.gz"
refused "damaged" truncated.tar.gz
cp "$backups/$quiet" "$backups/flipped.tar.gz"
printf 'XXXX' | dd of="$backups/flipped.tar.gz" bs=1 seek=200000 conv=notrunc 2>/dev/null
refused "damaged" flipped.tar.gz
refused "damaged" /etc/passwd
in_data 'mkdir -p files && echo mine >files/mine'
refused "already contains files" "$quiet"
in_data 'rm -r files'

step "E05-REQ-05: another key"
key=$PACETION_SECRET_KEY
export PACETION_SECRET_KEY=another-secret-key-another-secret
refused "accept-other-key" "$quiet"
pacetion restore --accept-other-key "$busy"
grep -q "cannot be read" "$work/last" || fail "the restore does not say what stops working"

step "E05-REQ-01: the backup made during writes is consistent"
result=$(sql <<'SQL'
SELECT count(*) || ' ' || count(*) FILTER (
  WHERE EXISTS (SELECT FROM memberships m WHERE m.workspace_id = w.id)
    AND EXISTS (SELECT FROM events e WHERE e.workspace_id = w.id AND e.type LIKE 'workspace.%'))
FROM workspaces w;
SQL
)
echo "workspaces, and those with their member and event: $result"
total=${result% *}
[ "$total" = "${result#* }" ] || fail "some workspaces are incomplete"
[ "$total" -gt "$writes_before" ] && [ "$total" -le "$((writes_after + 2))" ] || fail "$total workspaces, expected $writes_before to $writes_after"
docker compose up --detach --wait --wait-timeout 60
sign_in || fail "cannot sign in with another key"
export PACETION_SECRET_KEY="$key"

step "E05-REQ-03: an older backup is migrated by the next version"
empty_server
next="--volume $work/next/pacetion:/usr/local/bin/pacetion:ro"
pacetion restore "$quiet"
[ "$(echo "SELECT users FROM from_the_next_version" | sql)" = 1 ] || fail "the migration did not run on the restored data"
pacetion backup
newer=$(ls "$backups" | grep '^pacetion-' | tail -1)
next=

step "E05-REQ-04: refuse a newer backup"
empty_server
refused "99.0.0" "$newer"

step "E05-REQ-06: daily backups"
! docker compose config --services | grep -q backup || fail "daily backups are on by default"
docker compose up --detach --wait --wait-timeout 60
ls "$backups" >"$work/others"
for day in 1 2 3 4 5 6 7; do echo old >"$backups/pacetion-daily-2026010$day-030000Z.tar.gz"; done
COMPOSE_PROFILES=backup docker compose up --detach
for _ in $(seq 100); do
  [ -e "$backups/pacetion-daily-20260101-030000Z.tar.gz" ] || break
  sleep 0.2
done
daily=$(ls "$backups" | grep daily)
echo "$daily"
[ "$(echo "$daily" | wc -l)" = 7 ] && [ "$(echo "$daily" | head -1)" = pacetion-daily-20260102-030000Z.tar.gz ] || fail "not the 7 newest files"
ls "$backups" | grep -v daily >"$work/others-after"
same "$work/others" "$work/others-after" "retention touched other files"
docker compose --profile backup restart backup
sleep 2
[ "$(ls "$backups" | grep daily)" = "$daily" ] || fail "a restart made another backup"

step "no secrets in the output or the logs"
docker compose --profile backup logs --no-color >>"$work/output"
for secret in "$PACETION_SECRET_KEY" another-secret-key "$PACETION_DB_OWNER_PASSWORD" "$PACETION_DB_APP_PASSWORD"; do
  ! grep -qF "$secret" "$work/output" || fail "the output contains a secret"
done
printf '\nAll backup and restore checks passed.\n'
