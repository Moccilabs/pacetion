#!/bin/sh
# Changes to another version of Pacetion. If a migration fails, the database goes back to the moment
# before the upgrade, with the log at the second provider, and the old version runs again.
set -eu
cd "$(dirname "$0")"

[ $# -eq 1 ] || { echo "Usage: ./upgrade.sh <image>, such as pacetion:0.2.0" >&2; exit 2; }
new=$1
say() { printf '%s\n' "$*"; }
fail() { printf 'upgrade.sh: %s\n' "$*" >&2; exit 1; }
sql() { docker compose exec -T postgres psql -X -q -At -v ON_ERROR_STOP=1 -h /var/run/postgresql -U pacetion_owner -d pacetion; }

# Another value in the shell would win over .env, and the end of this script could not change it.
unset PACETION_IMAGE
[ -f .env ] || fail "there is no .env here"
old=$(sed -n 's/^PACETION_IMAGE=//p' .env)
[ -n "$old" ] || fail ".env has no PACETION_IMAGE"
docker image inspect "$new" >/dev/null 2>&1 || docker pull "$new" || fail "there is no image $new. Nothing was changed"
docker image inspect "$old" >/dev/null 2>&1 || fail "the image of the version that runs now, $old, is missing. Without it there is no way back. Nothing was changed"

# restore_point prints the first moment that an unfinished upgrade has marked. Only that one is
# certainly from before all migrations.
restore_point() {
  echo "SELECT substring(obj_description('goose_db_version'::regclass, 'pg_class') FROM 'pacetion-before-upgrade-[0-9]+-[0-9]+Z')" | sql
}

docker compose up --detach --wait postgres
# Another base backup must not start in the middle.
docker compose stop backup
say "Making a base backup, so that going back is fast. Pacetion keeps working"
docker compose run --rm --no-deps -T backup now || {
  docker compose up --detach --no-deps backup
  fail "there is no fresh backup. Nothing was changed"
}

say "Stopping Pacetion and changing the database"
docker compose stop collab app worker
if PACETION_IMAGE=$new docker compose run --rm -T migrate; then
  sed -i "s|^PACETION_IMAGE=.*|PACETION_IMAGE=$new|" .env
  docker compose up --detach --wait || fail "the database is upgraded, but the new version does not work. Look at: docker compose logs app.
To go back, set PACETION_IMAGE=$old in .env and run ./restore.sh --replace --to-name with the name that is in the messages above"
  say "$new runs"
  exit 0
fi

# PostgreSQL may have stopped during the migration.
docker compose up --detach --wait postgres || fail "PostgreSQL does not start. Look at: docker compose logs postgres"
before=$(restore_point)
if [ -n "$before" ]; then
  say "The upgrade failed. Going back to $before"
  ./restore.sh --replace --to-name "$before" || fail "the database could not go back. Run ./restore.sh --replace --to-name $before again"
else
  say "The upgrade failed before it changed anything"
fi
docker compose up --detach --wait || fail "the old version does not start. Look at: docker compose logs app"
say "$old runs again, and the data is as it was before the upgrade."
exit 1
