#!/bin/sh
# What the containers `backup` and `copy-files` run. compose.yaml passes all settings.
set -eu

usage() {
  cat >&2 <<'USAGE'
Usage: pacetion-backup <command>

  every-day          make a base backup every day, and tell Pacetion when one is complete
  now                make one base backup
  list               show the base backups, and from when to when the log reaches
  copy-files         copy uploaded files to the second provider all the time
  copy-files-once    the same, one time
  tidy-files [--all]
                     move what people have deleted to the files that are kept for some days.
                     With --all also when that is more than half of them
  restore-database [latest | time <time> | name <name>]
                     fill an empty database folder, or bring an existing one back. PostgreSQL
                     must not run. It continues with the log when it starts
  restore-files      copy the files of all workspaces that the database has from the second provider
                     to the bucket of PACETION_S3_BUCKET. PostgreSQL must run
USAGE
  exit 2
}

say() { echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) $*"; }
fail() { echo "pacetion-backup: $*" >&2; exit 1; }

keep=${PACETION_BACKUP_KEEP_DAYS:-14}
day=86400
data=${PGBACKREST_PG1_PATH:-}

sql() { psql -X -q -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"; }

# note tells Pacetion when a part of the backup was complete, for the metrics. It fails when there is
# no place for that: a new database does not have the table yet.
note() {
  [ "$(printf '%s\n' "SELECT format('INSERT INTO backup_status (part, succeeded_at) VALUES (%L, to_timestamp(%s)) ON CONFLICT (part) DO UPDATE SET succeeded_at = excluded.succeeded_at RETURNING 1', '$1', '$2') WHERE to_regclass('public.backup_status') IS NOT NULL \\gexec" | sql)" = 1 ]
}

# A restored copy that somebody tries out must not touch the backup of the real cloud.
only_the_real_cloud() {
  [ "${PACETION_ARCHIVE_MODE:-on}" != off ] || fail "PACETION_ARCHIVE_MODE is off: this server only tries out a restore, and changes nothing in the backup"
}

# base makes a full backup every 7 days, and one with only the changes on the other days.
base() {
  only_the_real_cloud
  pgbackrest --log-level-console=warn stanza-create
  newest_full=$(pgbackrest info --output=json | jq '[.[0].backup[]? | select(.type == "full" and .error != true) | .timestamp.stop] | max // 0')
  type=diff
  [ "$(($(date +%s) - newest_full))" -lt "$((7 * day - day / 2))" ] || type=full
  say "making a base backup ($type)"
  pgbackrest --log-level-console=warn --type="$type" backup
  note database "$(newest_base)" || say "the metrics do not show it yet"
  say "the base backup is complete"
}

newest_base() { pgbackrest info --output=json | jq '[.[0].backup[]? | select(.error != true) | .timestamp.stop] | max // 0'; }

# went_back tells whether the newest base backup is from another timeline than the database. Every
# restore begins a new one. An older base backup leads there, too, but only with all of the log since then.
went_back() {
  now_on=$(echo "SELECT substr(pg_walfile_name(pg_current_wal_lsn()), 1, 8)" | sql) || return 1
  [ "$(pgbackrest info --output=json | jq -r '[.[0].backup[]? | select(.error != true)] | last | .archive.start[0:8]')" != "$now_on" ]
}

every_day() {
  only_the_real_cloud
  while true; do
    pause=300
    # Until this has worked once, PostgreSQL keeps its log on the disk.
    if pgbackrest --log-level-console=warn stanza-create && newest=$(newest_base); then
      if [ "$(($(date +%s) - newest))" -ge "$day" ] || went_back; then
        # In a process of its own, so that `set -e` works in it.
        "$0" now || say "THE BASE BACKUP FAILED, trying again in 5 minutes"
        newest=$(newest_base) || newest=0
      fi
      # Again every time: the database may be new, or an earlier state that somebody restored.
      [ "$newest" = 0 ] || note database "$newest" || pause=15
    else
      say "THE BUCKET FOR BACKUPS CANNOT BE USED, trying again in 5 minutes"
    fi
    sleep "$pause" &
    wait $!
  done
}

# Files -------------------------------------------------------------------------

# The names on the other side are encrypted, like the contents. `now` has what the first bucket has,
# and `deleted/<day>` what was deleted there on that day.
connect() {
  for side in FIRST SECOND; do
    export "RCLONE_CONFIG_${side}_TYPE=s3" "RCLONE_CONFIG_${side}_PROVIDER=Other" "RCLONE_CONFIG_${side}_NO_CHECK_BUCKET=true"
  done
  RCLONE_CONFIG_COPY_PASSWORD=$(printf %s "$PACETION_BACKUP_KEY" | rclone obscure -)
  export RCLONE_CONFIG=/dev/null RCLONE_CONFIG_COPY_PASSWORD RCLONE_CONFIG_COPY_TYPE=crypt "RCLONE_CONFIG_COPY_REMOTE=second:$PACETION_BACKUP_S3_BUCKET/files"
  # A file never changes, so its size is enough to recognize it.
  export RCLONE_SIZE_ONLY=true RCLONE_FAST_LIST=true RCLONE_RETRIES=2 RCLONE_LOG_LEVEL=NOTICE
  files="first:$PACETION_S3_BUCKET/files"
}

# count prints how many files there are, and 0 when there is no such folder.
count() {
  found=$(rclone size --json "$1" 2>/dev/null | jq .count)
  echo "${found:-0}"
}

copy_once() {
  only_the_real_cloud
  connect
  # A bucket without any file has no folder either, and that is no mistake.
  rclone lsf --max-depth 1 "first:$PACETION_S3_BUCKET" >/dev/null || fail "the bucket for files cannot be read"
  [ "$(rclone lsf --max-depth 1 "first:$PACETION_S3_BUCKET" | grep -c '^files/$')" = 0 ] || rclone copy "$files" copy:now
  note files "$(date +%s)" || say "the metrics do not show it yet"
}

# tidy moves what people have deleted out of `now`, and forgets it when no base backup is that old any
# more. If suddenly half of the files are gone, somebody has to look first: the bucket may be a new,
# empty one.
tidy() {
  only_the_real_cloud
  connect
  rclone lsf --max-depth 1 "first:$PACETION_S3_BUCKET" >/dev/null || fail "the bucket for files cannot be read"
  here=$(count "$files")
  copied=$(count copy:now)
  gone=$((copied - here))
  if [ "$gone" -gt 0 ]; then
    if [ "${1:-}" = --all ]; then
      say "forgetting $gone of $copied files"
    elif [ "$here" = 0 ] || { [ "$gone" -gt 100 ] && [ "$gone" -gt "$((copied / 2))" ]; }; then
      fail "$gone of $copied files are not in the first bucket any more. Nothing is deleted from the backup. Look at docs/cloud.md"
    fi
    today=copy:deleted/$(date -u +%Y-%m-%d)
    if [ "$here" = 0 ]; then rclone move copy:now "$today"; else rclone sync "$files" copy:now --backup-dir "$today"; fi
  fi
  # pgBackRest keeps a full backup until the next one is old enough, which is a week later.
  oldest=$(date -u -d "@$(($(date +%s) - (keep + 8) * day))" +%Y-%m-%d)
  { rclone lsf --dirs-only copy:deleted 2>/dev/null || true; } | tr -d / | while read -r name; do
    [ "$(printf '%s\n%s\n' "$name" "$oldest" | sort | head -1)" != "$name" ] || [ "$name" = "$oldest" ] || rclone purge "copy:deleted/$name"
  done
}

copy_files() {
  only_the_real_cloud
  tidied=
  while true; do
    if "$0" copy-files-once; then
      if [ "$tidied" != "$(date -u +%Y-%m-%d)" ]; then
        "$0" tidy-files && tidied=$(date -u +%Y-%m-%d) || say "OLD FILES WERE NOT DELETED FROM THE BACKUP"
      fi
    else
      say "FILES COULD NOT BE COPIED, trying again in ${PACETION_COPY_EVERY_SECONDS:-300} seconds"
    fi
    sleep "${PACETION_COPY_EVERY_SECONDS:-300}" &
    wait $!
  done
}

# copy_wanted copies the folders in /tmp/wanted from a place at the second provider to the first.
copy_wanted() {
  code=0
  rclone lsf --dirs-only "$1" >/tmp/folders || code=$?
  [ "$code" != 3 ] || return 0 # there is no such folder, because nobody has uploaded anything
  [ "$code" = 0 ] || fail "the files at the second provider cannot be read"
  tr -d / </tmp/folders | grep -vxF -f /tmp/wanted | sed 's|.*|/&/**|' >/tmp/unwanted || true
  rclone copy --exclude-from /tmp/unwanted "$1" "$files"
}

# restore_files also brings back what people have deleted in the last days, because the database may
# be from before that. In the folder of a workspace that the database has, and in the one with the
# pictures of people, Pacetion deletes by itself what the database does not know. It never touches the
# folder of another workspace, so those of workspaces that were deleted for good must not come back.
restore_files() {
  connect
  { echo people && echo "SELECT id FROM workspaces" | sql; } >/tmp/wanted || fail "the database does not answer, and only it knows which workspaces there are. Start it with: docker compose up -d postgres"
  copy_wanted copy:now
  { rclone lsf --dirs-only copy:deleted 2>/dev/null || true; } | while read -r name; do
    copy_wanted "copy:deleted/${name%/}"
  done
  say "the bucket has $(count "$files") files"
}

# Database ----------------------------------------------------------------------

# epoch_of understands the moments that PostgreSQL prints, such as 2026-12-26 10:15:00.5+07.
epoch_of() {
  jq -enr --arg at "$1" '$at
    | capture("^(?<day>[0-9]{4}-[0-9]{2}-[0-9]{2})[ T](?<time>[0-9]{2}:[0-9]{2}:[0-9]{2})([.][0-9]+)?(Z|(?<sign>[+-])(?<hours>[0-9]{2}):?(?<minutes>[0-9]{2})?)?$")
    | ("\(.day)T\(.time)Z" | fromdateiso8601)
      - (if .sign == "-" then -1 else 1 end) * ((.hours // "0" | tonumber) * 3600 + (.minutes // "0" | tonumber) * 60)'
}

# find_timeline sets $timeline to the newest one in the archive, which is where PostgreSQL goes, and
# writes to /tmp/history where that one has left the ones before it. Somebody who goes back begins a new
# timeline at that moment.
find_timeline() {
  folder=archive/$PGBACKREST_STANZA/$(pgbackrest info --output=json | jq -r '.[0].archive[-1].id // empty')
  pgbackrest repo-ls "$folder" --filter='^[0-9A-F]{8}[.]history$' >/tmp/histories
  timeline=$(sort /tmp/histories | tail -1 | cut -c1-8)
  : >/tmp/history
  [ -z "$timeline" ] || pgbackrest repo-get "$folder/$timeline.history" >/tmp/history
  timeline=${timeline:-00000001}
}

# base_before prints the last base backup from before a moment that leads to $timeline. Those that were
# made after somebody went back to an earlier moment do not.
base_before() {
  pgbackrest info --output=json | jq -r --argjson before "$1" --arg newest "$timeline" --rawfile history /tmp/history '
    def number: ascii_downcase | explode | reduce .[] as $c (0; . * 16 + (if $c > 96 then $c - 87 else $c - 48 end));
    def position: split("/") | (.[0] | number) * 4294967296 + (.[1] | number);
    ([$history | split("\n")[] | capture("^(?<key>[0-9]+)\\s+(?<at>[0-9A-F]+/[0-9A-F]+)") | {key, value: (.at | position)}] | from_entries) as $left
    | [.[0].backup[]? | select(.error != true and .timestamp.stop <= $before)
        | (.archive.start[0:8] | number) as $on
        | select($on == ($newest | number) or (.lsn.stop | position) < ($left[$on | tostring] // 0))]
    | last | .label // empty'
}

restore_database() {
  # Whoever calls this has stopped PostgreSQL. When it was killed, this file is left.
  rm -f "$data/postmaster.pid"
  install -d -m 0700 "$data"
  find_timeline
  case "${1:-latest}" in
    latest)
      at=9999999999
      set -- --type=default
      ;;
    time)
      at=$(epoch_of "$2") || fail "write the moment like this, with the time zone: 2026-12-26 10:15:00+00"
      at=$((at - 1)) # a base backup from the same second may be too late
      set -- --type=time "--target=$2"
      ;;
    name)
      at=$(date -u -D '%Y%m%d-%H%M%SZ' -d "${2#pacetion-before-upgrade-}" +%s 2>/dev/null) || fail "the name must look like pacetion-before-upgrade-20261226-030000Z"
      set -- --type=name "--target=$2"
      ;;
    *) usage ;;
  esac
  # pgBackRest would take the newest one, also when it does not lead there.
  label=$(base_before "$at")
  [ -n "$label" ] || fail "there is no base backup from before that moment"
  [ "$1" = --type=default ] || set -- "$@" --target-action=promote
  set -- "$@" "--set=$label"
  # Files that are the same already stay, which makes going back after a failed upgrade fast.
  [ -z "$(ls -A "$data")" ] || set -- "$@" --delta
  # What this timeline has archived last, for finding out whether the log has a hole.
  pgbackrest info --output=json | jq -r --arg on "$timeline" '.[0].archive[-1].max // empty | select(startswith($on))' >/var/lib/postgresql/archive-reaches-to
  pgbackrest --log-level-console=info "$@" restore
}

command=${1:-}
[ $# -eq 0 ] || shift
case "$command" in
  every-day) every_day ;;
  now) base ;;
  list) pgbackrest info ;;
  copy-files) copy_files ;;
  copy-files-once) copy_once ;;
  tidy-files) tidy "$@" ;;
  restore-database) restore_database "$@" ;;
  restore-files) restore_files ;;
  *) usage ;;
esac
