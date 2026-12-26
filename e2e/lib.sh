# Functions that the scripts for backups and upgrades share. They need $work, a folder for
# temporary files, and $api and $password of the installation.

step() { printf '\n== %s\n' "$*"; }
fail() { printf 'FAILED: %s\n' "$*" >&2; exit 1; }
same() { diff "$1" "$2" >&2 || fail "$3"; }

remove_all() { docker compose --profile backup down --volumes --remove-orphans --timeout 5 >/dev/null 2>&1; }

sql() { docker compose exec -T postgres psql -U pacetion_owner -d pacetion -v ON_ERROR_STOP=1 -At; }
in_data() { docker compose run --rm -T --no-deps --entrypoint sh backup -c "cd /var/lib/pacetion && $1"; }

# state prints the rows and a checksum of every table, and every local file with its owner.
state() {
  sql <<'SQL'
SELECT format('SELECT %L, count(*), md5(coalesce(string_agg(md5(t::text), '''' ORDER BY md5(t::text)), '''')) FROM public.%I t', relname, relname)
FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind IN ('r', 'p') ORDER BY relname \gexec
SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' ORDER BY 1;
SELECT oid::regprocedure, proowner::regrole, prosecdef, proconfig, proacl FROM pg_proc WHERE pronamespace = 'public'::regnamespace ORDER BY oid::regprocedure::text;
SELECT rolname, rolsuper, rolbypassrls, rolcanlogin FROM pg_roles WHERE rolname LIKE 'pacetion%' ORDER BY 1;
SQL
  in_data 'find . -mindepth 1 -exec stat -c "%F %u %n" {} \; | sort; find . -type f -exec sha256sum {} \; | sort'
}

# create_account signs up the first user with the token from the log of the app.
create_account() {
  token=$(docker compose logs --no-color --no-log-prefix app | sed -n 's/.*"setup_token":"\([^"]*\)".*/\1/p' | tail -1)
  curl -fsS -o /dev/null -c "$work/cookies" -H 'Content-Type: application/json' \
    -d "{\"token\":\"$token\",\"name\":\"Rafi\",\"email\":\"rafi@company.com\",\"password\":\"$password\"}" "$api/setup"
}

sign_in() {
  curl -fsS -o /dev/null -c "$work/cookies" -H 'Content-Type: application/json' \
    -d "{\"email\":\"rafi@company.com\",\"password\":\"$password\"}" "$api/auth/login"
}

# create_workspace prints the HTTP status, 000 when nobody answers.
create_workspace() {
  curl -sS -o /dev/null -w '%{http_code}\n' -b "$work/cookies" -H 'Content-Type: application/json' \
    -d "{\"name\":\"$1\",\"slug\":\"$1\"}" "$api/workspaces"
}

add_events() {
  sql <<'SQL'
INSERT INTO events (id, workspace_id, type, subject_type, subject_id, changes)
SELECT gen_random_uuid(), w.id, 'test.filled', 'workspace', w.id, jsonb_build_object('text', repeat(md5(n::text), 10))
FROM workspaces w, generate_series(1, 100000) n;
SQL
}

# write_page adds a page to the workspace "first" and writes a text into it. It keeps the address of
# the text in $text.
write_page() {
  post projects '{"name":"Handbook","identifier":"HAN"}' >/dev/null
  page=$(post projects/HAN/pages '{"title":"Rules"}' | id_in)
  text=$api/workspaces/first/documents/page/$page
  write_text "$1"
}
# write_description does the same for a work item. It keeps the address in $description.
write_description() {
  post projects '{"name":"Website","identifier":"WEB"}' >/dev/null
  item=$(post projects/WEB/work-items '{"title":"Header","priority":"none"}' | id_in)
  description=$api/workspaces/first/documents/work_item/$item
  write_text "$1" "$description"
}
post() { curl -fsS -b "$work/cookies" -H 'Content-Type: application/json' -d "$2" "$api/workspaces/first/$1"; }
id_in() { grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4; }
# The app refuses a text of an older editor.
schema=$(sed -n 's/.*"x-schema-version": *\([0-9]*\).*/\1/p' packages/editor-schema/schema.json)
# write_text replaces the text of the page, or the one at another address. That only works when the app
# and the collab service reach each other and know the same secret.
write_text() {
  to=${2:-$text}
  version=$(curl -fsS -b "$work/cookies" "$to" | sed 's/.*"version":\([0-9]*\).*/\1/')
  look='"textColor":"default","backgroundColor":"default"'
  block="{\"id\":\"rule\",\"type\":\"paragraph\",\"props\":{$look,\"textAlignment\":\"left\"},\"content\":[{\"type\":\"text\",\"text\":\"$1\",\"styles\":{}}],\"children\":[]}"
  curl -fsS -o /dev/null -X PUT -b "$work/cookies" -H 'Content-Type: application/json' \
    -d "{\"version\":$version,\"schema_version\":$schema,\"content\":[$block]}" "$to"
}
read_page() { read_text "$text"; }
read_text() { curl -fsS -b "$work/cookies" "$1" | grep -o '"text":"[^"]*"' | cut -d'"' -f4; }
# list_pages prints the tree of the project, with what the user keeps at hand.
list_pages() { curl -fsS -b "$work/cookies" "$api/workspaces/first/projects/HAN/pages"; }
