#!/bin/sh
# The recovery of the cloud: runs deploy/cloud with two servers for S3, kills PostgreSQL while people
# write, throws its volume away and restores it on empty "servers". It prints how much was lost and how
# long it took, and fails when that is over 5 minutes or 4 hours. Also a bucket that is away, an upgrade
# that fails, a restore to a moment, also twice in a row, a hole in the archive, and the metrics with their alarms. Takes
# about 20 minutes. Needs Go and curl.
#
# RECOVERY_MB is how much data there is (default 300), for measuring the speed.
set -eu
cd "$(dirname "$0")/.."
root=$PWD
. e2e/lib.sh

# This script deletes the volumes of its projects, so it ignores COMPOSE_PROJECT_NAME.
project="${E2E_PROJECT:-pacetion-e2e-recovery}"
image=${E2E_IMAGE:-pacetion:e2e-recovery}
port=${E2E_PORT:-18780}
megabytes=${RECOVERY_MB:-300}
most_lost=300                # seconds, E17-REQ-10
longest=$((4 * 60 * 60))     # seconds
unset COMPOSE_ENV_FILES COMPOSE_PROFILES
for name in $(env | sed -n 's/^\(PACETION_[A-Z_0-9]*\)=.*/\1/p'); do unset "$name"; done
export COMPOSE_PROGRESS=quiet COMPOSE_PROJECT_NAME="$project"
export COMPOSE_FILE="compose.yaml:$root/e2e/recovery.yaml"
export E2E_STORAGE_NETWORK="$project-s3"

# Only for tests: servers for S3 that keep their files in memory (Apache-2.0), and Prometheus (Apache-2.0).
s3_image=versity/versitygw:v1.12.0@sha256:6c597c8e9f7aa4ea25ebc1c414349949d1b385a08eac84705e1ec2a876bb8158
prometheus_image=prom/prometheus:v3.17.0@sha256:a6f2ddb4d32d78318cb4b13444db5bc15121785be19b74599ae1067a9a20761c
first=$project-first second=$project-second prometheus=$project-prometheus archiving=$project-archiving
s3_key=e2eaccesskey s3_secret=e2esecretaccesskey

work=$(mktemp -d)
api=http://127.0.0.1:$port/api/v1
password="correct horse battery"
servers="old new again past hole"
touch "$work/output"

on() { cd "$work/$1"; export COMPOSE_PROJECT_NAME="$project-$1"; }

remove_everything() {
  # First the containers that are in the networks of the servers.
  docker rm --force "$first" "$second" "$prometheus" "$archiving" >/dev/null 2>&1 || true
  for server in $servers; do
    [ ! -e "$work/$server/.env" ] || (on "$server" && remove_all) || true
  done
  docker network rm "$E2E_STORAGE_NETWORK" >/dev/null 2>&1 || true
  docker image rm "$image-broken" "$image-next" >/dev/null 2>&1 || true
}
cleanup() {
  status=$?
  trap - EXIT INT TERM
  touch "$work/stop"
  if [ "$status" -ne 0 ]; then
    tail -100 "$work/output"
    [ ! -e .env ] || docker compose logs --no-color --tail 40 || true
  fi
  remove_everything
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# keep runs a command, and keeps what it prints in $work/last.
keep() {
  code=0
  "$@" >"$work/last" 2>&1 </dev/null || code=$?
  cat "$work/last" >>"$work/output"
  return "$code"
}
start() { keep docker compose up --detach --wait --wait-timeout 180 || fail "the server does not start"; }
in_data() { :; } # nothing that lasts is on the disk of the app
s3_request() { curl -fsS --aws-sigv4 aws:amz:us-east-1:s3 --user "$s3_key:$s3_secret" "$@"; }

# add_server makes a folder with what docs/cloud.md says to copy to a server.
add_server() {
  mkdir "$work/$1"
  cp -r "$root/deploy/cloud/." "$work/$1/"
  sed -e "s|^PACETION_IMAGE=.*|PACETION_IMAGE=$image|" -e "s|^PACETION_BASE_URL=.*|PACETION_BASE_URL=http://127.0.0.1:$port|" \
    -e "s|^PACETION_PORT=.*|PACETION_PORT=127.0.0.1:$port|" "$root/deploy/cloud/.env.example" >"$work/$1/.env"
  for setting in PACETION_S3_ENDPOINT=http://first:7070 PACETION_S3_BUCKET=files PACETION_S3_ACCESS_KEY=$s3_key PACETION_S3_SECRET_KEY=$s3_secret \
    PACETION_BACKUP_S3_ENDPOINT=http://second:7070 PACETION_BACKUP_S3_BUCKET=backup PACETION_BACKUP_S3_ACCESS_KEY=$s3_key PACETION_BACKUP_S3_SECRET_KEY=$s3_secret \
    PACETION_SECRET_KEY=e2e-secret-key-e2e-secret-key-e2e PACETION_INTERNAL_SECRET=e2e-internal-secret-e2e-internal \
    PACETION_DB_OWNER_PASSWORD="ownerpasswordof$1" PACETION_DB_APP_PASSWORD="apppasswordof$1" PACETION_BACKUP_KEY=e2e-backup-key-e2e-backup-key-e2e; do
    set_on "$1" "$setting"
  done
  echo "PACETION_POSTGRES_IMAGE=$image-postgres" >>"$work/$1/.env"
}
set_on() {
  grep -q "^${2%%=*}=" "$work/$1/.env" || fail ".env.example does not have ${2%%=*}"
  sed -i "s|^${2%%=*}=.*|$2|" "$work/$1/.env"
}

numbers() { docker compose exec -T app wget -q -O - http://127.0.0.1:8090/metrics; }
number() { numbers | sed -n "s/^$1 //p" | awk '{ printf "%d\n", $1 }'; }
# wait_for runs a command until it succeeds, for so many seconds.
wait_for() {
  what=$1 until=$(($(date +%s) + $2))
  shift 2
  until "$@" 2>/dev/null; do
    [ "$(date +%s)" -lt "$until" ] || fail "$what"
    sleep 1
  done
}
# archived checks that a segment of the log is at the second provider, and not only that PostgreSQL thinks so.
segment() { echo "SELECT pg_walfile_name(pg_current_wal_lsn())" | sql; }
has_base_backup() { [ "$(number 'pacetion_backup_last_success_timestamp_seconds{part="database"}')" -gt 0 ]; }
# follows checks that a later segment is there, too.
follows() { docker exec "$second" sh -c "ls /data/backup/database/archive/pacetion/18-1/*/" | grep -o '^[0-9A-F]\{24\}-' | sort | tail -1 | awk -v part="$1-" '{ exit !($0 > part) }'; }
archived() { docker exec "$second" sh -c "ls /data/backup/database/archive/pacetion/18-1/*/ 2>/dev/null" | grep -q "^$1-"; }
# base_timeline prints the timeline of the newest base backup, and has_base_of_now checks that it is the
# one that PostgreSQL is on.
base_timeline() { docker compose run --rm -T --no-deps --entrypoint sh backup -c 'pgbackrest info --output=json | jq -r ".[0].backup[-1].archive.start[0:8]"'; }
has_base_of_now() { [ "$(base_timeline)" = "$(segment | cut -c1-8)" ]; }
create_item() {
  curl -sS -o "$work/item" -w '%{http_code}' -b "$work/cookies" -H 'Content-Type: application/json' \
    -d "{\"title\":\"$1\"}" "$api/workspaces/first/projects/HAN/work-items" 2>/dev/null || true
}
attach() { curl -fsS -b "$work/cookies" -H 'Content-Type: application/octet-stream' --data-binary "$2" "$api/workspaces/first/work-items/HAN-1/attachments?name=$1" | id_in; }
download() { curl -sS -b "$work/cookies" "$api/workspaces/first/attachments/$1/file"; }
titles() { echo "SELECT title FROM work_items WHERE title LIKE '$1-%'" | sql | sort; }
backup_listing() { docker exec "$second" sh -c 'cd /data && find . -type f -exec stat -c "%n %s %Y" {} + | sort'; }

# write adds work items one after the other and notes which ones the app has confirmed, and when. Every
# tenth time it also writes the number into a page, which goes through the collab service.
write() {
  n=0
  while [ ! -e "$work/stop" ]; do
    n=$((n + 1))
    status=$(create_item "during-$n")
    [ "$status" != 201 ] || echo "$(date +%s) during-$n"
    if [ "$((n % 10))" = 0 ] && write_text "$n" 2>/dev/null; then echo "$n" >>"$work/pages"; fi
  done
}

step "the example alarms"
rules=$work/rules
mkdir "$rules"
chmod 755 "$work" "$rules"
cp deploy/cloud/alarms.yaml deploy/cloud/prometheus.yaml e2e/alarms.test.yaml "$rules/"
chmod 644 "$rules"/*
promtool() { docker run --rm --volume "$rules:/rules:ro" --workdir /rules --entrypoint promtool "$prometheus_image" "$@"; }
promtool check config prometheus.yaml
promtool test rules alarms.test.yaml

step "build the images, and versions with one more migration: one that works and one that fails"
remove_everything
docker build --quiet --tag "$image" . >/dev/null
docker build --quiet --tag "$image-postgres" deploy/cloud/backup >/dev/null
mkdir "$work/next"
export CGO_ENABLED=0
next_version() {
  printf -- '-- +goose Up\n%s\n' "$2" >"$work/next/migration.sql"
  printf '{"Replace":{"%s/migrations/99999_next.sql":"%s/next/migration.sql"}}' "$root" "$work" >"$work/next/overlay.json"
  go build -overlay "$work/next/overlay.json" -o "$work/next/pacetion" ./cmd/pacetion
  printf 'FROM %s\nCOPY pacetion /usr/local/bin/pacetion\n' "$image" >"$work/next/Dockerfile"
  docker build --quiet --tag "$image-$1" "$work/next" >/dev/null
}
next_version broken "UPDATE work_items SET title = 'changed'; DROP TABLE memberships CASCADE; SELECT 1 / 0;"
next_version next "CREATE TABLE from_the_next_version (id int);"

step "the Go tests that need a PostgreSQL with an archive"
docker run --detach --name "$archiving" --tmpfs /var/lib/postgresql -e POSTGRES_PASSWORD=postgres -p 127.0.0.1::5432 \
  postgres:18.7-alpine -c fsync=off -c archive_mode=on >/dev/null
wait_for "the database for the tests does not start" 60 docker exec "$archiving" pg_isready -q -h 127.0.0.1 -U postgres
docker exec "$archiving" psql -q -U postgres -c "ALTER SYSTEM SET archive_command = 'true'" -c "SELECT pg_reload_conf()" >/dev/null
for package in metrics backup; do
  PACETION_TEST_DATABASE_URL="postgres://postgres:postgres@$(docker port "$archiving" 5432)/postgres?sslmode=disable" \
    go test -count=1 -v -run '^(TestArchiveStops|TestRestorePointInARealArchive)$' "./internal/platform/$package" >"$work/last" 2>&1 || { cat "$work/last"; fail "the tests of $package"; }
  ! grep -e '^--- SKIP' "$work/last" || fail "a test did not find the archive"
  grep '^--- PASS' "$work/last"
done
docker rm --force "$archiving" >/dev/null

step "start two providers and a server"
docker network create "$E2E_STORAGE_NETWORK" >/dev/null
for side in first second; do
  docker run --detach --name "$project-$side" --network "$E2E_STORAGE_NETWORK" --network-alias "$side" --tmpfs /data -p 127.0.0.1::7070 \
    -e ROOT_ACCESS_KEY="$s3_key" -e ROOT_SECRET_KEY="$s3_secret" "$s3_image" posix /data >/dev/null
  address=$(docker port "$project-$side" 7070)
  wait_for "the server for S3 does not start" 20 s3_request -o /dev/null "http://$address/"
  case $side in first) buckets="files files-of-the-new-server" ;; *) buckets=backup ;; esac
  for bucket in $buckets; do s3_request -X PUT "http://$address/$bucket"; done
done
add_server old
on old
start
create_account
[ "$(create_workspace first)" = 201 ] || fail "cannot create a workspace"
write_page "Kept in the archive"
[ "$(create_item "With files")" = 201 ] || fail "cannot create a work item"
for n in 1 2 3; do [ "$(create_item "kept-$n")" = 201 ] || fail "cannot create a work item"; done
wait_for "there is no base backup" 600 has_base_backup
log_start=$(echo "SELECT pg_current_wal_lsn()" | sql)
sql <<SQL
INSERT INTO events (id, workspace_id, type, subject_type, subject_id, changes)
SELECT gen_random_uuid(), w.id, 'test.filled', 'workspace', w.id,
       jsonb_build_object('text', (SELECT string_agg(md5(random()::text || part), '') FROM generate_series(1, 25) part WHERE n > 0))
FROM workspaces w, generate_series(1, $megabytes * 1000) n;
SQL
filled=$(echo "SELECT now()" | sql)
log_size=$(echo "SELECT pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), '$log_start'))" | sql)

step "E17-REQ-10: with little traffic, the log arrives within 5 minutes, too"
small_archive() { [ "$(number pacetion_wal_archive_lag_seconds)" -lt 60 ]; }
wait_for "the log of the first data does not arrive" 600 small_archive
[ "$(create_item quiet)" = 201 ] || fail "cannot create a work item"
part=$(segment)
since=$(date +%s)
wait_for "one single change did not arrive" "$most_lost" archived "$part"
quiet=$(($(date +%s) - since))
echo "One single change was at the second provider after $quiet seconds"

step "everything at the second provider is encrypted"
plan=$(attach plan.txt "a very secret plan")
keep docker compose run --rm -T --no-deps copy-files copy-files-once || fail "cannot copy the files"
[ "$(docker exec "$first" sh -c 'grep -rlF "a very secret plan" /data | wc -l')" = 1 ] || fail "the file is not at the first provider"
docker exec "$second" sh -c 'cd /data/backup && find . -type f | while read -r f; do printf "%s %s\n" "$(head -c 6 "$f" | od -An -c | tr -dc "[:alnum:]")" "$f"; done' >"$work/heads"
# pgBackRest and rclone begin their files with their names for that. Many small files in one bundle have
# no such beginning, so there it only must not be the one of a compressed file (28 b5 2f fd).
! grep -v -e '^Salted \./database/' -e '^RCLONE \./files/' -e ' \./database/backup/.*/bundle/[0-9]*$' "$work/heads" || fail "these are not encrypted"
docker exec "$second" sh -c 'cd /data/backup/database/backup && for f in $(find . -path "*/bundle/*" -type f); do head -c 4 "$f" | od -An -tx1; done' >"$work/bundles"
[ -s "$work/bundles" ] && ! grep -q "28 b5 2f fd" "$work/bundles" || fail "a base backup is not encrypted"
[ "$(grep -c '^RCLONE' "$work/heads")" = 1 ] || fail "the file is not at the second provider"
echo "$(wc -l <"$work/heads") objects, all of them encrypted"
! grep -q "$plan" "$work/heads" || fail "the name of a file can be read"

step "E17-REQ-13: metrics on the internal port only"
numbers >"$work/numbers"
for name in 'pacetion_http_request_duration_seconds_count{' 'pacetion_jobs{state="waiting"}' 'pacetion_jobs{state="failed"} 0' 'pacetion_collab_up 1' \
  'pacetion_wal_archive_lag_seconds' 'pacetion_backup_last_success_timestamp_seconds{part="files"} 1'; do
  grep -qF "$name" "$work/numbers" || fail "there is no $name"
done
! grep -v '^#' "$work/numbers" | grep -iE 'rafi|first|han-|kept|secret|[0-9a-f]{8}-[0-9a-f]{4}-' || fail "the metrics have a name or an ID"
[ -z "$(docker compose port app 8090 2>/dev/null | grep -v ':0$')" ] || fail "port 8090 is published"
! curl -sS "http://127.0.0.1:$port/metrics" | grep -q pacetion_ || fail "the metrics are on the public port"
echo "$(grep -c '^pacetion_' "$work/numbers") time series of Pacetion"

step "E17-REQ-10, E17-REQ-13: the second provider is away while people write"
docker run --detach --name "$prometheus" --network "${COMPOSE_PROJECT_NAME}_default" --volume "$rules:/etc/prometheus:ro" -p 127.0.0.1::9090 "$prometheus_image" \
  --config.file=/etc/prometheus/prometheus.yaml >/dev/null
alarms() { curl -fsS "http://$(docker port "$prometheus" 9090)/api/v1/alerts"; }
fires() { alarms | grep -o '"alertname":"[^"]*"[^}]*}[^}]*}[^}]*' | grep "\"alertname\":\"$1\"" | grep -q '"state":"firing"'; }
target_up() { curl -fsS "http://$(docker port "$prometheus" 9090)/api/v1/targets" | grep -q '"health":"up"'; }
wait_for "Prometheus does not reach the metrics" 60 target_up
! fires PacetionArchiveBehind || fail "the alarm fires although nothing is wrong"
docker network disconnect "$E2E_STORAGE_NETWORK" "$second"
since=$(date +%s)
[ "$(create_item away-1)" = 201 ] || fail "people cannot work without the second provider"
wait_for "the alarm does not fire" "$most_lost" fires PacetionArchiveBehind
alarm=$(($(date +%s) - since))
echo "The alarm fired after $alarm seconds, at a lag of $(number pacetion_wal_archive_lag_seconds) seconds"
[ "$(create_item away-2)" = 201 ] || fail "people cannot work without the second provider"
for _ in 1 2 3; do echo "SELECT pg_switch_wal(); CREATE TABLE x (); DROP TABLE x;" | sql >/dev/null; done
[ "$(number pacetion_wal_archive_waiting_bytes)" -gt 16000000 ] || fail "the metrics do not say how much waits"
part=$(segment)
docker network connect --alias second "$E2E_STORAGE_NETWORK" "$second"
wait_for "the log does not catch up" 300 archived "$part"
wait_for "the lag does not go down" 120 small_archive
echo "It was back at the normal lag $(($(date +%s) - since - alarm)) seconds after the provider"

step "E17-REQ-12: a migration fails in the cloud"
state >"$work/before"
before=$(sql <<'SQL'
SELECT count(*) || ' ' || md5(string_agg(id::text || title, ',' ORDER BY id)) FROM work_items
SQL
)
since=$(date +%s)
if keep ./upgrade.sh "$image-broken"; then fail "the broken upgrade succeeded"; fi
grep -e '^upgrade.sh' -e '99999_next.sql' -e 'runs again' "$work/last" | cut -c1-600
grep -q "99999_next.sql failed" "$work/last" || fail "the output does not name the migration"
grep -q "^$image runs again" "$work/last" || fail "the old version does not run"
echo "The upgrade failed and was undone after $(($(date +%s) - since)) seconds"
grep -qx "PACETION_IMAGE=$image" .env || fail ".env has another version"
[ "$(docker inspect --format '{{.Config.Image}}' "$(docker compose ps -q app)")" = "$image" ] || fail "another version runs"
docker compose stop app worker collab backup copy-files
state >"$work/after"
# The app has its own tables for jobs, which change while it runs.
grep -v -e '^river_' -e '^backup_status' "$work/before" >"$work/before-kept"
grep -v -e '^river_' -e '^backup_status' "$work/after" >"$work/after-kept"
same "$work/before-kept" "$work/after-kept" "the database is different from before the upgrade"
echo "$(grep -c '|' "$work/after-kept") tables and roles are the same"
start
sign_in || fail "nobody can sign in after the failed upgrade"
[ "$(create_item after-failure)" = 201 ] || fail "the old version does not accept data"

step "an upgrade that works"
keep ./upgrade.sh "$image-next" || fail "the upgrade failed"
grep -qx "PACETION_IMAGE=$image-next" .env || fail ".env has the old version"
[ "$(echo "SELECT count(*) FROM from_the_next_version" | sql)" = 0 ] || fail "the migration did not run"
image=$image-next
sign_in

step "somebody makes a mistake"
echo "SELECT pg_sleep(1)" | sql >/dev/null
moment=$(echo "SELECT now()" | sql)
sleep 2
echo "DELETE FROM work_items WHERE title LIKE 'kept-%'" | sql
[ -z "$(titles kept)" ] || fail "nothing was deleted"

step "E17-REQ-11: PostgreSQL is killed while people write, and its volume and its files are gone"
docker compose stop copy-files
gone=$(attach late.txt "uploaded after the last copy")
part=$(segment)
write >"$work/confirmed" &
writer=$!
wait_for "the log does not arrive" "$most_lost" archived "$part"
sleep "${RECOVERY_WRITE_SECONDS:-100}"
lag=$(number pacetion_wal_archive_lag_seconds)
killed=$(date +%s)
docker compose kill --signal KILL postgres
sleep 1
touch "$work/stop"
wait "$writer" || true
remove_all
[ -z "$(docker volume ls -q --filter "label=com.docker.compose.project=$COMPOSE_PROJECT_NAME")" ] || fail "a volume is left"
echo "$(wc -l <"$work/confirmed") work items were confirmed in $((killed - $(head -1 "$work/confirmed" | cut -d' ' -f1))) seconds. The metrics said that $lag seconds would be lost"

add_server new
set_on new PACETION_S3_BUCKET=files-of-the-new-server
on new
since=$(date +%s)
keep ./restore.sh --files || fail "the restore failed"
grep -v '^{' "$work/last" | grep -v 'P00' | tail -25
grep -q "^Restored in" "$work/last" || fail "the restore failed"
grep -q "^SOME FILES ARE MISSING" "$work/last" || fail "a missing file was not noticed"
start
minutes=$(awk -v s="$(($(date +%s) - since))" 'BEGIN { printf "%.1f", s / 60 }')
seconds=$(($(date +%s) - since))

cut -d' ' -f2 "$work/confirmed" | sort >"$work/confirmed-titles"
titles during >"$work/restored-titles"
comm -23 "$work/confirmed-titles" "$work/restored-titles" >"$work/lost"
last_confirmed=$(tail -1 "$work/confirmed" | cut -d' ' -f1)
last_kept=$(while read -r at title; do ! grep -qx "$title" "$work/restored-titles" || echo "$at"; done <"$work/confirmed" | tail -1)
[ -n "$last_kept" ] || fail "nothing that was written came back"
lost_seconds=$((last_confirmed - last_kept))
# What came back has no holes: only the end is missing.
awk -v kept="$last_kept" '$1 < kept { print $2 }' "$work/confirmed" | sort >"$work/older"
[ -z "$(comm -23 "$work/older" "$work/restored-titles")" ] || fail "something from the middle is missing"
sign_in || fail "nobody can sign in"
page_kept=$(read_page)
echo "Pages: $(tail -1 "$work/pages") was the last confirmed text, and $page_kept came back"
[ "$(comm -13 "$work/confirmed-titles" "$work/restored-titles" | wc -l)" -le 1 ] || fail "there are work items that nobody has written"

step "E17-REQ-11: files"
[ "$(download "$plan")" = "a very secret plan" ] || fail "the file did not come back"
grep "$gone" "$work/last" >/dev/null 2>&1 || keep docker compose run --rm -T app missing-files || true
grep -q "$gone" "$work/last" || fail "the missing file is not listed"
grep -q "1 of 2 files are missing" "$work/last" || fail "not exactly one file is missing"
! grep -q "late.txt" "$work/last" || fail "the list shows the name of a file"

step "the new server works and has a backup again"
[ "$(create_item after-restore)" = 201 ] || fail "the restored server does not accept data"
write_text "Edited after the restore" || fail "nobody can write the restored page"
part=$(segment)
wait_for "the new server does not send its log" "$most_lost" archived "$part"
if keep ./restore.sh; then fail "restored over a database that is in use"; fi
grep -q "Nothing was changed" "$work/last" || fail "unhelpful refusal"
since=$(date +%s)
wait_for "there is no new base backup after the restore" 180 has_base_of_now
echo "It has a base backup of its own, $(($(date +%s) - since)) seconds later"

step "E17-REQ-11: the cloud goes back, and its server is lost before it has made another base backup"
files_at=http://$(docker port "$first" 7070)/files-of-the-new-server/files
deleted=$(attach deleted.txt "somebody deletes this file")
stranger=00000000-0000-4000-8000-000000000001 # a workspace that was deleted for good
s3_request -T "$work/confirmed" "$files_at/$stranger/$stranger"
keep docker compose exec -T copy-files pacetion-backup copy-files-once || fail "cannot copy the files"
s3_request -X DELETE "$files_at/$stranger/$stranger"
back=$(echo "SELECT now()" | sql)
sleep 2
[ "$(create_item wrong-1)" = 201 ] || fail "cannot create a work item"
curl -fsS -o /dev/null -X DELETE -b "$work/cookies" "$api/workspaces/first/attachments/$deleted" || fail "cannot delete a file"
content_is_gone() { ! s3_request -o /dev/null "$files_at/$(workspace_id)/$deleted"; }
workspace_id() { echo "SELECT id FROM workspaces WHERE slug = 'first'" | sql; }
wait_for "the content of a deleted file stays" 60 content_is_gone
# This base backup does not lead to what comes now.
keep docker compose exec -T backup pacetion-backup now || fail "cannot make a base backup"
keep ./restore.sh --replace --files --to-time "$back" || fail "the restore failed"
! s3_request -o /dev/null "$files_at/$stranger/$stranger" 2>/dev/null || fail "files of a workspace came back that nobody has"
keep docker compose up --detach --wait app worker collab || fail "the server does not start"
[ -z "$(titles wrong)" ] || fail "there is something from after the moment"
sign_in || fail "nobody can sign in"
[ "$(download "$deleted")" = "somebody deletes this file" ] || fail "the deleted file did not come back"
[ "$(create_item back-1)" = 201 ] || fail "cannot create a work item after going back"
part=$(segment)
wait_for "the log does not arrive after going back" "$most_lost" archived "$part"
later=$(echo "SELECT now()" | sql)
for _ in 1 2; do
  echo "CREATE TABLE x (); DROP TABLE x; SELECT pg_switch_wal();" | sql >/dev/null
done
wait_for "the log does not arrive after going back" "$most_lost" follows "$part"
echo "The newest base backup is from timeline $(base_timeline), and the cloud is on $(segment | cut -c1-8)"
! has_base_of_now || fail "this has to show what happens without a base backup"
docker compose kill --signal KILL postgres
remove_all

add_server again
set_on again PACETION_S3_BUCKET=files-of-the-new-server
on again
# A provider that has a part, but does not give it at the moment.
docker exec "$second" sh -c "mkdir /data/away && mv /data/backup/database/archive/pacetion/18-1/*/$part-* /data/away/"
code=0
keep ./restore.sh || code=$?
[ "$code" = 3 ] || fail "the exit code is $code instead of 3"
grep "^THE LOG STOPPED TOO EARLY: the state is from 20" "$work/last" || fail "the output does not say up to when"
[ -z "$(titles back)" ] || fail "nothing is missing"
docker exec "$second" sh -c "mv /data/away/* /data/backup/database/archive/pacetion/18-1/$(echo "$part" | cut -c1-16)/"
keep ./restore.sh --replace || fail "the second attempt failed"
[ "$(titles back)" = back-1 ] || fail "what was written after going back is missing"
[ -z "$(titles wrong)" ] || fail "the restore took a base backup from before going back"
echo "After going back, the newest state came back from a base backup that is older"
start
since=$(date +%s)
wait_for "there is no base backup after going back" 180 has_base_of_now
echo "The cloud made a base backup by itself, $(($(date +%s) - since)) seconds after the start"
sign_in || fail "nobody can sign in"
for _ in 1 2 3; do echo "CREATE TABLE x (); DROP TABLE x; SELECT pg_switch_wal();" | sql >/dev/null; done
part=$(segment)
[ "$(create_item last-1)" = 201 ] || fail "cannot create a work item"
wait_for "the new server does not send its log" "$most_lost" archived "$part"
docker compose stop

step "E17-REQ-11: back to the moment before the mistake, on a server that only tries it out"
backup_listing >"$work/listing"
add_server past
set_on past PACETION_ARCHIVE_MODE=off
set_on past PACETION_S3_BUCKET=files-of-the-new-server
on past
keep ./restore.sh --to-time "$moment" || grep -q "SOME FILES ARE MISSING\|^Restored in" "$work/last" || fail "the restore failed"
grep -e '^The last change' -e '^This server only' "$work/last"
[ "$(titles kept | wc -l)" = 3 ] || fail "the work items from before the mistake are missing"
[ -z "$(titles during)" ] || fail "there is something from after the moment"
grep -q "sends nothing to the backup" "$work/last" || fail "no warning that this is a trial"
if keep docker compose run --rm -T --no-deps backup now; then fail "a trial wrote a backup"; fi
if keep docker compose run --rm -T --no-deps copy-files copy-files-once; then fail "a trial copied files"; fi
if keep docker compose run --rm -T --no-deps copy-files tidy-files --all; then fail "a trial deleted files"; fi
echo "SELECT pg_switch_wal()" | sql >/dev/null
sleep 3
backup_listing >"$work/listing-after"
same "$work/listing" "$work/listing-after" "the trial changed the backup"
# A moment after the cloud had gone back. This time nobody can look for the files.
set_on past PACETION_S3_SECRET_KEY=wrong
keep ./restore.sh --replace --to-time "$later" || fail "the restore to a moment after going back failed"
[ "$(titles back)" = back-1 ] && [ -z "$(titles wrong)" ] || fail "this is another moment"
grep "^NOBODY KNOWS WHETHER FILES ARE MISSING" "$work/last" || fail "the output says something about files that nobody has looked for"
! grep "^SOME FILES ARE MISSING" "$work/last" || fail "the output says that files are missing"
set_on past "PACETION_S3_SECRET_KEY=$s3_secret"
# To a moment before the newer base backups, so that all of the data comes from the log. That is also
# before the upgrade.
keep ./restore.sh --replace --to-time "$filled" || fail "the restore from the older base backup failed"
[ "$(echo "SELECT count(*) FROM events WHERE type = 'test.filled'" | sql)" = "$((megabytes * 1000))" ] || fail "the log did not bring everything back"
[ "$(echo "SELECT count(*) FROM from_the_next_version" | sql)" = 0 ] || fail "the trial does not have the schema of this version"
after() { sed -n "s/^The $1 after \([0-9]*\) seconds.*/\1/p" "$work/last"; }
log_seconds=$(($(after "database works") - $(after "base backup is loaded")))
echo "PostgreSQL added $log_size of the log in $log_seconds seconds"
tomorrow=$(echo "SELECT now() + interval '1 day'" | sql)
if keep ./restore.sh --replace --to-time "$tomorrow"; then fail "reached a moment in the future"; fi
grep "the log does not reach the moment that you want. The last change that it has is from 20" "$work/last" || fail "unhelpful refusal"
remove_all

step "E17-REQ-11: a part of the archive is missing"
docker exec "$second" sh -c 'cd /data/backup/database/archive/pacetion/18-1 && file=$(ls -d */*-*.zst | sort | tail -2 | head -1) && rm "$file" && echo "deleted $file"'
add_server hole
set_on hole PACETION_ARCHIVE_MODE=off
set_on hole PACETION_S3_BUCKET=files-of-the-new-server
on hole
code=0
keep ./restore.sh || code=$?
[ "$code" = 3 ] || fail "the exit code is $code instead of 3"
grep "^THE LOG STOPPED TOO EARLY: the state is from 20" "$work/last" || fail "the output does not say up to when"
[ -z "$(titles last)" ] || fail "nothing is missing"

step "no secrets in the output"
for secret in e2e-secret-key e2e-internal-secret e2e-backup-key ownerpasswordof apppasswordof "$s3_secret"; do
  ! grep -qF "$secret" "$work/output" || fail "the output contains a secret"
done

step "Result"
size=$(echo "SELECT pg_size_pretty(pg_database_size('pacetion'))" | sql)
echo "Data:      $size in the database, $(docker exec "$second" du -sh /data/backup/database | cut -f1) at the second provider"
echo "Machine:   $(uname -m), $(nproc) cores. The servers for S3 are on the same machine"
echo "Lost:      $(wc -l <"$work/lost") of $(wc -l <"$work/confirmed") confirmed work items, the last $lost_seconds seconds before the end (at most $most_lost)"
echo "Recovered: after $minutes minutes, with the app running again (at most $((longest / 60)))"
[ "$lost_seconds" -le "$most_lost" ] || fail "more than $most_lost seconds are lost"
[ "$seconds" -le "$longest" ] || fail "the recovery took more than $longest seconds"
[ "$lost_seconds" -le "$((lag + 20))" ] || fail "the metrics promised that only $lag seconds would be lost"
printf '\nAll recovery checks passed.\n'
