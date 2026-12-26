#!/bin/sh
# Attaches files in a browser and restores them from a backup: once with files on the disk, and
# once with files in S3, whose contents no backup has. Also stops the server during an upload,
# takes S3 away and fills the disk, and runs the Go tests that need S3. Needs Go and Node.
set -eu
cd "$(dirname "$0")/.."
. e2e/lib.sh

# This script deletes the volumes of its project, so it ignores COMPOSE_PROJECT_NAME.
export COMPOSE_PROJECT_NAME="${E2E_PROJECT:-pacetion-e2e-storage}"
export COMPOSE_ENV_FILES=/dev/null
export COMPOSE_PROGRESS=quiet
export COMPOSE_PROFILES=
export PACETION_IMAGE="${E2E_IMAGE:-pacetion:e2e-storage}"
export PACETION_PORT="127.0.0.1:${E2E_PORT:-18680}"
export PACETION_BASE_URL="http://127.0.0.1:${E2E_PORT:-18680}"
export PACETION_SECRET_KEY=e2e-secret-key-e2e-secret-key-e2e
export PACETION_INTERNAL_SECRET=e2e-internal-secret-e2e-internal
export PACETION_DB_OWNER_PASSWORD=e2eownerpassword
export PACETION_DB_APP_PASSWORD=e2eapppassword
export E2E_STORAGE_NETWORK="$COMPOSE_PROJECT_NAME-s3"
files=compose.yaml:e2e/storage.yaml
export COMPOSE_FILE="$files"

# Only for tests: a server for S3 that keeps its files in memory (Apache-2.0).
s3_image=versity/versitygw:v1.12.0@sha256:6c597c8e9f7aa4ea25ebc1c414349949d1b385a08eac84705e1ec2a876bb8158
s3=$COMPOSE_PROJECT_NAME-s3
s3_key=e2eaccesskey
s3_secret=e2esecretaccesskey

work=$(mktemp -d)
export PACETION_BACKUP_DIR="$work/backups"
mkdir "$PACETION_BACKUP_DIR"
api=$PACETION_BASE_URL/api/v1
password="correct horse battery"

cleanup() {
  status=$?
  trap - EXIT INT TERM
  if [ "$status" -ne 0 ]; then
    cat "$work/last" "$work/answer" 2>/dev/null || true
    docker compose --profile backup logs --no-color --tail 50 || true
    docker logs --tail 20 "$s3" || true
  fi
  COMPOSE_FILE="$files" remove_all || true
  docker rm --force "$s3" >/dev/null 2>&1 || true
  docker network rm "$E2E_STORAGE_NETWORK" >/dev/null 2>&1 || true
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# pacetion runs a command in the backup container and shows and keeps what it prints.
pacetion() {
  code=0
  docker compose run --rm -T backup "$@" >"$work/last" 2>&1 || code=$?
  cat "$work/last"
  return "$code"
}
start() { docker compose up --detach --wait --wait-timeout 120; }
browser() { (cd e2e && npx playwright test storage.spec.ts); }

# upload sends a file to the first work item and prints the HTTP status. More arguments go to curl.
upload() {
  file=$1; shift
  curl -sS -o "$work/answer" -w '%{http_code}\n' -b "$work/cookies" -H 'Content-Type: application/octet-stream' \
    --data-binary "@$file" "$@" "$api/workspaces/first/work-items/FIL-1/attachments?name=$(basename "$file")"
}
# attached prints the names of the files of the first work item.
attached() {
  curl -fsS -b "$work/cookies" "$api/workspaces/first/work-items/FIL-1/attachments" | grep -o '"name":"[^"]*\.[a-z]*"' | cut -d'"' -f4
}
create_work_item() {
  for request in 'projects {"name":"Files","identifier":"FIL"}' 'projects/FIL/work-items {"title":"Keep everything"}'; do
    curl -fsS -o /dev/null -b "$work/cookies" -H 'Content-Type: application/json' -d "${request#* }" "$api/workspaces/first/${request%% *}"
  done
}

# back_up_and_restore moves the installation to empty volumes and compares it.
back_up_and_restore() {
  docker compose stop app
  # What is left of a broken upload stays behind.
  state | grep -v '\.part$' >"$work/source"
  rm -f "$PACETION_BACKUP_DIR"/*
  pacetion backup
  cp "$work/last" "$work/backup-output"
  remove_all
  pacetion restore "$(ls "$PACETION_BACKUP_DIR")"
  state >"$work/restored"
  same "$work/source" "$work/restored" "the restored installation is different"
  start
}

step "build the image, and start a server for S3"
remove_all || true
docker rm --force "$s3" >/dev/null 2>&1 || true
docker network rm "$E2E_STORAGE_NETWORK" >/dev/null 2>&1 || true
docker compose build
docker network create "$E2E_STORAGE_NETWORK" >/dev/null
docker run --detach --name "$s3" --network "$E2E_STORAGE_NETWORK" --network-alias s3 --tmpfs /data -p 127.0.0.1::7070 \
  -e ROOT_ACCESS_KEY="$s3_key" -e ROOT_SECRET_KEY="$s3_secret" "$s3_image" posix /data >/dev/null
s3_address=$(docker port "$s3" 7070)
s3_request() { curl -fsS --aws-sigv4 aws:amz:us-east-1:s3 --user "$s3_key:$s3_secret" "$@"; }
for _ in $(seq 50); do
  ! s3_request -o /dev/null "http://$s3_address/" 2>/dev/null || break
  sleep 0.2
done
s3_request -X PUT "http://$s3_address/pacetion"

step "the Go tests that need S3"
docker compose up --detach --wait postgres
PACETION_TEST_S3_URL="http://$s3_key:$s3_secret@$s3_address"
PACETION_TEST_DATABASE_URL="postgres://pacetion_owner:$PACETION_DB_OWNER_PASSWORD@$(docker compose port postgres 5432)/postgres?sslmode=disable"
export PACETION_TEST_S3_URL PACETION_TEST_DATABASE_URL
tests=$(sed -n 's/^func \(Test[A-Za-z0-9]*\)(.*/\1/p' cmd/pacetion/files_test.go | paste -sd '|')
go test -count=1 ./internal/platform/storage
go test -count=1 -v -run "^($tests)\$" ./cmd/pacetion >"$work/last" || fail "the tests of files"
grep -c '^--- PASS' "$work/last" | sed 's/$/ tests of files passed/'
! grep -q 'PACETION_TEST_S3_URL is not set' "$work/last" || fail "some tests did not find the server for S3"
unset PACETION_TEST_S3_URL PACETION_TEST_DATABASE_URL
remove_all

step "E08-REQ-01, E08-REQ-03: files on the disk"
export E2E_STORAGE="$work/attached-disk.json"
start
create_account
[ "$(create_workspace first)" = 201 ] || fail "cannot create a workspace"
browser

step "E08-REQ-08: the server is killed during an upload"
head -c 20000000 /dev/urandom >"$work/half.bin"
upload "$work/half.bin" --limit-rate 2M >"$work/status" 2>/dev/null &
uploading=$!
sleep 2
in_data 'ls -R' | grep -q '\.part' || fail "nothing of the upload has arrived"
docker compose kill app
wait "$uploading" || true
start
[ "$(attached)" = plan.pdf ] || fail "a part of a file is visible"

step "E08-REQ-10: a backup has the contents, and a restore brings them back"
back_up_and_restore
! grep -q "S3" "$work/backup-output" || fail "a note about S3 without S3"
tar -tzf "$PACETION_BACKUP_DIR"/* >"$work/names"
grep -q '/files/' "$work/names" || grep -q '^files/' "$work/names" || fail "the backup has no contents"
browser
remove_all

step "E08-REQ-06: files in S3"
export E2E_STORAGE="$work/attached-s3.json"
export PACETION_S3_ENDPOINT=http://s3:7070 PACETION_S3_BUCKET=pacetion PACETION_S3_ACCESS_KEY="$s3_key" PACETION_S3_SECRET_KEY="$s3_secret"
start
create_account
[ "$(create_workspace first)" = 201 ] || fail "cannot create a workspace"
browser
in_data 'find . -type f' >"$work/names"
[ ! -s "$work/names" ] || fail "a file is on the disk: $(cat "$work/names")"
objects() { s3_request "http://$s3_address/pacetion?list-type=2" | grep -o '<Key>[^<]*' | wc -l; }
[ "$(objects)" = 2 ] || fail "$(objects) files in S3 instead of 2"

step "E08-REQ-06: S3 does not answer"
echo small >"$work/small.txt"
docker network disconnect "$E2E_STORAGE_NETWORK" "$s3"
[ "$(upload "$work/small.txt")" = 503 ] || fail "not refused with 503"
grep -q "Everything else still works" "$work/answer" || fail "unhelpful refusal"
[ "$(attached)" = plan.pdf ] || fail "the work item does not work without S3"
docker network connect --alias s3 "$E2E_STORAGE_NETWORK" "$s3"
s3_address=$(docker port "$s3" 7070) # Docker has chosen another port
[ "$(upload "$work/small.txt")" = 201 ] || fail "S3 is back, but files are still refused"
small=$(sed 's/.*"id":"\([^"]*\)".*/\1/' "$work/answer")
curl -fsS -X DELETE -b "$work/cookies" "$api/workspaces/first/attachments/$small"

step "E08-REQ-10: a backup says that the contents are in S3"
back_up_and_restore
grep -q "S3" "$work/backup-output" || fail "the backup does not mention S3"
grep -q "S3" "$work/last" || fail "the restore does not mention S3"
! tar -tzf "$PACETION_BACKUP_DIR"/* | grep -E 'files/.*[^/]$' || fail "the backup has contents"
browser
for _ in $(seq 100); do
  [ "$(objects)" -gt 2 ] || break
  sleep 0.3
done
[ "$(objects)" = 2 ] || fail "$(objects) files in S3 instead of 2"
remove_all
unset PACETION_S3_ENDPOINT PACETION_S3_BUCKET PACETION_S3_ACCESS_KEY PACETION_S3_SECRET_KEY

step "E08-REQ-08: a full disk"
export COMPOSE_FILE="$files:e2e/small-disk.yaml"
start
create_account
[ "$(create_workspace first)" = 201 ] || fail "cannot create a workspace"
create_work_item
[ "$(upload "$work/half.bin")" = 507 ] || fail "not refused with 507"
grep -q "no space left" "$work/answer" || fail "unhelpful refusal"
[ -z "$(attached)" ] || fail "a part of a file is visible"
in_app() { docker compose exec -T app sh -c "$1"; }
[ -z "$(in_app 'find /var/lib/pacetion -type f')" ] || fail "the refused file takes space"
[ "$(upload "$work/small.txt")" = 201 ] || fail "a file that fits is refused"
[ "$(attached)" = small.txt ] || fail "the file that fits is missing"

printf '\nAll checks of files passed.\n'
