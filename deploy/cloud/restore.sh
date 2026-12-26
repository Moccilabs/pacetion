#!/bin/sh
# Brings the database back from the backup at the second provider, on this server. Run it on a new
# server with the .env of the old one. docs/cloud.md has the whole way.
set -eu
cd "$(dirname "$0")"

usage() {
  cat >&2 <<'USAGE'
Usage: ./restore.sh [options]

  --to-time <time>   the state at this moment, such as "2026-12-26 10:15:00+00". Without it, the
                     newest state that the backup has
  --to-name <name>   the state from before an upgrade, such as pacetion-before-upgrade-20261226-030000Z
  --replace          give up the database that is on this server now
  --files            also copy the uploaded files from the second provider to PACETION_S3_BUCKET
USAGE
  exit 2
}
say() { printf '%s\n' "$*"; }
fail() { printf 'restore.sh: %s\n' "$*" >&2; exit 1; }

to="latest" moment="" replace="" files=""
while [ $# -gt 0 ]; do
  case "$1" in
    --to-time | --to-name)
      [ $# -ge 2 ] && [ -z "$moment" ] || usage
      to=${1#--to-} moment=$2
      shift
      ;;
    --replace) replace=yes ;;
    --files) files=yes ;;
    *) usage ;;
  esac
  shift
done

started=$(date +%s)
tool() { docker compose run --rm --no-deps -T "$@"; }
postgres_log() { docker compose logs --no-color --no-log-prefix postgres 2>&1; }
sql() { docker compose exec -T postgres psql -X -q -At -v ON_ERROR_STOP=1 -h /var/run/postgresql -U pacetion_owner -d pacetion; }
last_change() { postgres_log | sed -n 's/.*last completed transaction was at log time //p' | tail -1; }
elapsed() { echo "$(($(date +%s) - started)) seconds"; }

trial=
if docker compose config | grep -q 'archive_mode=off'; then trial=yes; fi

used=$(tool --entrypoint sh backup -c '[ -z "$(ls -A "$PGBACKREST_PG1_PATH" 2>/dev/null)" ] || echo used')
if [ -n "$used" ] && [ -z "$replace" ]; then
  fail "this server has a database already. Nothing was changed. Add --replace to give it up"
fi
docker compose stop

say "Loading the base backup"
if [ -n "$moment" ]; then
  tool backup restore-database "$to" "$moment"
else
  tool backup restore-database
fi || fail "the base backup could not be loaded. Run the same command again with --replace, or look at docs/cloud.md"
say "The base backup is loaded after $(elapsed). PostgreSQL now adds the log"

restarts() { docker inspect --format '{{.RestartCount}}' "$(docker compose ps --all --quiet postgres)"; }
minutes() { echo "$((($(date +%s) - started) / 60))"; }

# A new container, so that its log has nothing from before.
# It sends nothing to the archive yet: from then on, every restore would end where this one has ended,
# also when that was too early.
PACETION_ARCHIVE_COMMAND=false docker compose up --detach --no-deps --force-recreate postgres >/dev/null
shown=$(minutes)
while [ "$(echo 'SELECT pg_is_in_recovery()' | sql 2>/dev/null || true)" != f ]; do
  if postgres_log | grep -q "recovery ended before configured recovery target was reached"; then
    docker compose stop postgres
    fail "the log does not reach the moment that you want. The last change that it has is from $(last_change).
A part of the archive is missing, or the moment is later than that. Run the same command again with
--replace and an earlier moment, or without a moment for the newest state that there is"
  fi
  if postgres_log | grep -e "FATAL:" -e "PANIC:" | grep -v -e "the database system is" -e "role .* does not exist"; then
    docker compose stop postgres
    fail "PostgreSQL does not start with the restored files. Its message is above"
  fi
  if [ "$(restarts)" -ge 3 ]; then
    docker compose stop postgres
    fail "PostgreSQL stops again and again. Look at: docker compose logs postgres"
  fi
  if [ "$(minutes)" != "$shown" ]; then
    shown=$(minutes)
    say "PostgreSQL still adds the log, after $shown minutes. The last part was $(postgres_log | sed -n 's/.*restored log file "\([^"]*\)" from archive.*/\1/p' | tail -1)"
  fi
  sleep 1
done

# The passwords in .env are the ones that count, also when they are new.
sql <<'SQL'
\getenv password POSTGRES_PASSWORD
ALTER ROLE pacetion_owner PASSWORD :'password';
SQL
say "The database works after $(elapsed)"
change=$(last_change)
say "The last change that came back is from ${change:-the time of the base backup}"

# PostgreSQL stops at the first hole of the log and does not complain. If the archive has something
# from after that, people have lost more than they had to.
incomplete=
if [ -z "$moment" ]; then
  end=$(postgres_log | sed -n 's/.*redo done at \([0-9A-F]*\/[0-9A-F]*\) .*/\1/p' | tail -1)
  reaches=$(tool --entrypoint cat backup /var/lib/postgresql/archive-reaches-to)
  if [ -n "$end" ] && [ -n "$reaches" ]; then
    incomplete=$(echo "SELECT 'yes' WHERE right(pg_walfile_name('$end'), 16) < right('$reaches', 16)" | sql)
  fi
fi

if [ -n "$files" ]; then
  say "Copying the files"
  tool copy-files restore-files
fi

if [ -n "$incomplete" ]; then
  say ""
  say "THE LOG STOPPED TOO EARLY: the state is from ${change:-the time of the base backup}, but the archive also has later parts.
Perhaps the second provider did not answer for a moment, so run the same command again, with --replace.
Only if it stops at the same change again, a part is really missing, and the later ones cannot be used without it.
Then this is the newest state that there is."
  [ -n "$trial" ] || say "To work with it, start Pacetion: docker compose up -d --wait"
  exit 3
fi
[ -n "$trial" ] || docker compose up --detach --no-deps --wait postgres

# Also lets the app in, which an upgrade had locked out, and sets its password.
# A state from before an upgrade gets the schema of this version. The real cloud marks the moment in
# the log first. A trial has no log to mark, and nobody needs the way back.
if [ -n "$trial" ]; then
  docker compose run --rm -T migrate migrate -trial-copy
else
  docker compose run --rm -T migrate
fi
missing=0
tool app missing-files || missing=$?

say ""
say "Restored in $(elapsed)."
case $missing in
  0) ;;
  3)
    say "SOME FILES ARE MISSING, see the list above. Everything else works without them."
    [ -n "$files" ] || say "With --files, those that the second provider has come back."
    ;;
  *) say "NOBODY KNOWS WHETHER FILES ARE MISSING: the check failed, and says why above. Solve that, and run: docker compose run --rm app missing-files" ;;
esac
if [ -n "$trial" ]; then
  say "This server only tries out the restore: it sends nothing to the backup. Do not start Pacetion on it."
else
  say "Start Pacetion with: docker compose up -d --wait"
fi
