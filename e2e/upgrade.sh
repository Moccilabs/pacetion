#!/bin/sh
# Follows the upgrade steps in README.md on a server that got Pacetion with git: from an old
# version to one with a migration that fails, to this version, to a next one, and back. Every
# command of these README sections runs here exactly as it is written there.
set -eu
cd "$(dirname "$0")/.."
root=$PWD
. e2e/lib.sh

# The old version, a commit. When there are releases, this becomes the last tag.
old=ce1736ce93e00eeaa51278dbcaeea5dcb9349419
# The last version in which only one person at a time could write the description of a work item.
alone=e697a4010e3f18a027090858bc3f3d30837faab6

# This script deletes the volumes of its project, so it ignores COMPOSE_PROJECT_NAME.
export COMPOSE_PROJECT_NAME="${E2E_PROJECT:-pacetion-e2e-upgrade}"
export COMPOSE_PROGRESS=quiet
image=${E2E_IMAGE:-pacetion:e2e-upgrade}
port=${E2E_PORT:-18581}
# Everything else comes from .env on the "server", as for an admin.
unset COMPOSE_ENV_FILES COMPOSE_PROFILES COMPOSE_FILE
for name in $(env | sed -n 's/^\(PACETION_[A-Z_]*\)=.*/\1/p'); do unset "$name"; done
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null

work=$(mktemp -d)
origin=$work/origin server=$work/server
backups=$server/backups
api=http://127.0.0.1:$port/api/v1
password="correct horse battery"
mkdir "$origin"
touch "$work/ran" "$work/output" "$work/writes"

cleanup() {
  status=$?
  trap - EXIT INT TERM
  touch "$work/stop"
  if [ "$status" -ne 0 ]; then
    cat "$work/output"
    [ ! -e "$server/.env" ] || docker compose logs --no-color --tail 50 || true
  fi
  [ ! -e "$server/.env" ] || remove_all || true
  docker image rm "$image-previous" >/dev/null 2>&1 || true
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

awk '/^##/ { on = /^### (Upgrade|Go back to the old version)$/ } /^ *```/ { code = !code && /sh$/; next } on && code { sub(/^ +/, ""); print }' \
  README.md | sort -u >"$work/readme"
[ -s "$work/readme" ] || fail "no commands in README.md"

# readme runs a command from README.md, with the names of this test for the image and the
# backup. It keeps the output in $work/last.
readme() {
  grep -qxF -- "$1" "$work/readme" || fail "README.md does not say: $1"
  echo "$1" >>"$work/ran"
  command=$(echo "$1" | sed "s/pacetion:local/$image/; s/pacetion:previous/$image-previous/; s/pacetion-before-upgrade-[0-9]*-[0-9]*Z\.tar\.gz/${backup:-}/")
  echo "\$ $command"
  code=0
  sh -c "$command" >"$work/last" 2>&1 </dev/null || code=$?
  cat "$work/last" >>"$work/output"
  return "$code"
}

# publish commits a version of Pacetion to the repository that the server pulls from.
publish() {
  git -C "$origin" add --all --force
  git -C "$origin" -c user.name=e2e -c user.email=e2e@example.com commit -q -m "$1"
}
this_version() {
  find "$origin" -mindepth 1 -maxdepth 1 ! -name .git -exec rm -r {} +
  git ls-files --cached --others --exclude-standard | while read -r file; do
    [ ! -e "$file" ] || echo "$file"
  done | tar -c -T - | tar -x -C "$origin"
}
migration() { printf -- '%s\n' "$2" >"$origin/migrations/$1.sql"; }

on_server() { cd "$server"; }
status() { curl -sS -o /dev/null -w '%{http_code}' -b "$work/cookies" "$api/$1" 2>/dev/null || true; }
app_container() { docker compose ps --all --quiet app; }
newest_backup() { ls "$backups" | grep '^pacetion-before-upgrade-' | tail -1; }

# serves waits for the app. After its connections ended, or after a restart by Docker, this can
# take a moment.
serves() {
  for _ in $(seq 100); do
    [ "$(status me)" != 200 ] || return 0
    sleep 0.3
  done
  fail "$1"
}

step "install the old version $(echo "$old" | cut -c1-7)"
for commit in "$old" "$alone"; do git cat-file -e "$commit^{commit}" || fail "this clone does not have the commit $commit"; done
git init -q -b main "$origin"
git archive "$old" | tar -x -C "$origin"
publish "old version"
git clone -q "$origin" "$server"
on_server
cp .env.example .env
for name in PACETION_SECRET_KEY PACETION_INTERNAL_SECRET PACETION_DB_OWNER_PASSWORD PACETION_DB_APP_PASSWORD; do
  sed -i "s/^$name=.*/$name=$(openssl rand -hex 32)/" .env
done
sed -i "s|^PACETION_BASE_URL=.*|PACETION_BASE_URL=http://127.0.0.1:$port|; s|^PACETION_PORT=.*|PACETION_PORT=127.0.0.1:$port|" .env
echo "PACETION_IMAGE=$image" >>.env
remove_all || true
docker compose build
docker compose up -d --wait
create_account
[ "$(create_workspace first)" = 201 ] || fail "cannot create a workspace"
add_events
old_container=$(app_container)

step "E05-REQ-08: a later migration of an upgrade fails while people work"
cd "$root"
this_version
migration 90001_index "-- +goose NO TRANSACTION
-- +goose Up
CREATE INDEX CONCURRENTLY events_type_idx ON events (type);"
migration 90002_broken "-- +goose Up
UPDATE users SET name = 'changed';
DROP TABLE memberships;
SELECT 1 / 0;"
publish "broken version"
on_server
readme 'docker tag pacetion:local pacetion:previous'
readme 'git pull' || fail "git pull"
readme 'docker compose build' || fail "build"
[ "$(status me)" = 200 ] || fail "the app stopped during the build"
: >"$work/writes" # it may be read before the writer has started
(
  n=0
  while [ ! -e "$work/stop" ]; do
    n=$((n + 1))
    echo "during-$n $(create_workspace "during-$n" 2>/dev/null || true)"
  done
) >"$work/writes" &
writer=$!
while [ "$(grep -c ' 201$' "$work/writes")" -lt 5 ]; do sleep 0.1; done
if readme 'docker compose run --rm migrate'; then fail "the broken migration succeeded"; fi
backup=$(newest_backup)
[ -n "$backup" ] || fail "no backup"
[ "$(grep -c "applied migration" "$work/last")" -ge 2 ] || fail "at least two migrations should succeed before the broken one"
grep '^pacetion: ' "$work/last" >"$work/error" || fail "no error message"
cat "$work/error"
for text in "90002_broken.sql" "$backup" "as it was before the upgrade"; do
  grep -qF -- "$text" "$work/error" || fail "the error does not mention: $text"
done
serves "the old version does not work after the failed upgrade"
after_failure=$(grep -c ' 201$' "$work/writes")
while [ "$(grep -c ' 201$' "$work/writes")" -lt "$((after_failure + 5))" ]; do sleep 0.1; done
touch "$work/stop"
wait "$writer"
[ "$(app_container)" = "$old_container" ] || fail "the old container is gone"
grep -qv ' 201$' "$work/writes" || fail "the app was not cut off during the upgrade"
grep ' 201$' "$work/writes" | cut -d' ' -f1 | sort >"$work/confirmed"
echo "SELECT slug FROM workspaces WHERE slug LIKE 'during-%'" | sql | sort >"$work/stored"
[ -z "$(comm -23 "$work/confirmed" "$work/stored")" ] || fail "confirmed workspaces are missing: $(comm -23 "$work/confirmed" "$work/stored")"
echo "$(wc -l <"$work/confirmed") workspaces were confirmed, and all of them are there"
[ "$(echo "SELECT max(version_id) FROM goose_db_version" | sql)" = 1 ] || fail "the schema is not the old one"
[ "$(stat -c '%a %u' "$backups/$backup")" = "600 $(id -u)" ] || fail "owner or mode of $backup"

step "E05-REQ-08: the same with docker compose up alone"
docker compose stop app
state >"$work/before"
if docker compose up -d >"$work/last" 2>&1; then fail "docker compose up reports success"; fi
cat "$work/last" | tee -a "$work/output"
docker compose logs --no-color migrate | grep -q "90002_broken.sql" || fail "the log does not name the migration"
[ -z "$(docker compose ps --quiet --status running app)" ] || fail "the new version runs"
state >"$work/after"
same "$work/before" "$work/after" "the failed upgrade changed something"
echo "$(grep -c '|' "$work/after") tables and roles are the same"
readme 'docker tag pacetion:previous pacetion:local'
readme 'docker compose up -d --wait' || fail "the old version does not start"
serves "the old version does not work"
[ "$(create_workspace after-failure)" = 201 ] || fail "the old version does not accept data"

step "upgrade to the version $(echo "$alone" | cut -c1-7), where people write descriptions"
cd "$root"
find "$origin" -mindepth 1 -maxdepth 1 ! -name .git -exec rm -r {} +
git archive "$alone" | tar -x -C "$origin"
publish "descriptions of one person"
on_server
readme 'git pull' || fail "git pull"
readme 'docker compose build' || fail "build"
readme 'docker compose run --rm migrate' || fail "the upgrade failed"
readme 'docker compose up -d --wait' || fail "the version does not start"
serves "the version does not know the old session"
write_description "Written before the upgrade" || fail "nobody can write a description"
curl -fsS -b "$work/cookies" "$description" >"$work/description"
backup=$(newest_backup)
old_container=$(app_container)

step "E05-REQ-07, E05-REQ-11: upgrade from the old version to this one"
cd "$root"
this_version
publish "this version"
on_server
readme 'docker tag pacetion:local pacetion:previous'
readme 'git pull' || fail "git pull"
readme 'docker compose build' || fail "build"
workspaces=$(echo "SELECT count(*) FROM workspaces" | sql)
# The old version needs this secret. This one makes a secret by itself when .env has none.
secret=$(sed -n 's/^PACETION_INTERNAL_SECRET=//p' .env)
sed -i 's/^PACETION_INTERNAL_SECRET=.*/PACETION_INTERNAL_SECRET=/' .env
readme 'docker compose run --rm migrate' || fail "the upgrade failed"
[ "$(newest_backup)" != "$backup" ] || fail "no new backup"
backup=$(newest_backup)
[ "$(grep -n -e "$backup" -e "applied migration" "$work/last" | head -1 | grep -c "$backup")" = 1 ] || fail "the backup is not logged before the first migration"
readme 'docker compose up -d --wait' || fail "the new version does not start"
[ "$(app_container)" != "$old_container" ] || fail "the old container still runs"
serves "the new version does not know the old session"
[ "$(status workspaces/first)" = 200 ] || fail "the workspace is missing"
[ "$(echo "SELECT count(*) FROM workspaces" | sql)" = "$workspaces" ] || fail "workspaces are missing"

step "E10-REQ-15: the collab service has started without another step"
[ "$(docker compose ps --format '{{.Health}}' collab)" = healthy ] || fail "the collab service does not work"
made=$(docker compose exec -T app cat /run/pacetion/internal-secret)
[ "${#made}" -ge 32 ] && [ "$made" != "$secret" ] || fail "no new secret"
[ "$(docker compose exec -T app stat -c '%a %u' /run/pacetion/internal-secret)" = "600 10001" ] || fail "owner or mode of the secret"
write_page "Written after the upgrade" || fail "nobody can write a page"
[ "$(read_page)" = "Written after the upgrade" ] || fail "the page has another text"

step "E10-REQ-11: a description from before the upgrade says the same, also after it was opened"
curl -fsS -b "$work/cookies" "$description" | same - "$work/description" "the description has changed"
opened() { echo "SELECT count(*) FROM documents WHERE owner_type = 'work_item' AND state IS NOT NULL" | sql; }
[ "$(opened)" = 0 ] || fail "somebody has opened the description"
# Saving what is there opens it, and has nothing to change.
write_text "Written before the upgrade" "$description" || fail "nobody can write the description"
[ "$(opened)" = 1 ] || fail "the description was not opened"
curl -fsS -b "$work/cookies" "$description" | same - "$work/description" "opening the description has changed it"
write_text "Written again" "$description" || fail "nobody can change the description"
[ "$(read_text "$description")" = "Written again" ] || fail "the description has another text"

step "a start without pending migrations makes no backup and disconnects nobody"
ls "$backups" >"$work/files"
connections() { echo "SELECT pid FROM pg_stat_activity WHERE usename = 'pacetion_app' ORDER BY backend_start LIMIT 1" | sql; }
connected=$(connections)
readme 'docker compose run --rm migrate' || fail "migrate"
[ "$(docker compose exec -T app cat /run/pacetion/internal-secret)" = "$made" ] || fail "made another secret"
[ "$(connections)" = "$connected" ] || fail "the app was disconnected"
ls "$backups" | diff "$work/files" - || fail "made a backup"

step "upgrade to a next version, which old versions cannot work with"
cd "$root"
sed -i 's/VERSION=0\.1\.0/VERSION=0.2.0/' "$origin/Dockerfile"
grep -q 'VERSION=0\.2\.0' "$origin/Dockerfile" || fail "cannot set the version"
migration 90001_next "-- +goose Up
ALTER TABLE users DROP COLUMN last_active_at;
UPDATE schema_info SET min_app_version = '0.2.0';"
publish "next version"
on_server
in_data 'mkdir -p files && echo before >files/before && chown -R 10001 files'
docker compose stop app
state >"$work/before"
readme 'docker tag pacetion:local pacetion:previous'
readme 'git pull' || fail "git pull"
readme 'docker compose build' || fail "build"
readme 'docker compose run --rm migrate' || fail "the upgrade failed"
backup=$(newest_backup)
in_data 'echo after >files/after && chown 10001 files/after'
echo "INSERT INTO workspaces (id, name, slug) VALUES (gen_random_uuid(), 'x', 'since-the-upgrade')" | sql

step "E05-REQ-12: go back to the old version"
readme 'docker compose stop app'
readme 'docker tag pacetion:previous pacetion:local'
# E05-REQ-10: without restoring the backup, the old version refuses to run.
for command in serve worker; do
  if docker compose run --rm -T --no-deps app "$command" >"$work/last" 2>&1; then fail "$command accepts a newer schema"; fi
  grep '^pacetion: ' "$work/last" | tee -a "$work/output"
  grep -q "this is Pacetion 0.1.0 but the database needs 0.2.0" "$work/last" || fail "$command does not name both versions"
done
if docker compose run --rm backup restore "$backup" >"$work/last" 2>&1; then fail "restored without -replace"; fi
grep -q "already contains data" "$work/last" || fail "unhelpful refusal"
readme 'docker compose run --rm backup restore -replace pacetion-before-upgrade-20261225-030000Z.tar.gz' || fail "cannot go back"
grep Restored "$work/last"
[ "$(in_data 'cat files/before files/after' | tr '\n' ' ')" = "before after " ] || fail "local files are missing"
in_data 'rm files/after'
state >"$work/after"
same "$work/before" "$work/after" "the installation is different from before the upgrade"
readme 'docker compose up -d --wait' || fail "the old version does not start"
serves "the old version does not work"
[ "$(read_page)" = "Written after the upgrade" ] || fail "the page is missing"
[ "$(read_text "$description")" = "Written again" ] || fail "the description is missing"
[ "$(create_workspace after-going-back)" = 201 ] || fail "the old version does not accept data"

step "README.md and secrets"
sort -u "$work/ran" | diff "$work/readme" - || fail "README.md has commands that this script does not run"
docker compose logs --no-color >>"$work/output"
for name in PACETION_SECRET_KEY PACETION_INTERNAL_SECRET PACETION_DB_OWNER_PASSWORD PACETION_DB_APP_PASSWORD; do
  value=$(sed -n "s/^$name=//p" .env)
  ! grep -qF "${value:-$made}" "$work/output" || fail "the output contains $name"
done
printf '\nAll upgrade checks passed.\n'
