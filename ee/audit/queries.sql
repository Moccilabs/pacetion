-- name: GetSince :one
SELECT since FROM audit_recording;

-- name: StartRecording :exec
-- Does nothing when it has started already: that never goes back.
INSERT INTO audit_recording DEFAULT VALUES ON CONFLICT (singleton) DO NOTHING;

-- name: AddEntry :exec
INSERT INTO audit_entries (id, workspace_id, created_at, event, actor_id, actor_name, subject_type, subject_id, subject_name, subject_email,
    project_id, project_name, changes)
VALUES (@id, @workspace_id, coalesce(sqlc.narg(created_at)::timestamptz, now()), @event, @actor_id, @actor_name, @subject_type, @subject_id, @subject_name, @subject_email,
    @project_id, @project_name, @changes);

-- name: ListEntries :many
-- The newest first, and only those before the given one.
SELECT id, created_at, event, actor_id, actor_name, subject_type, subject_id, subject_name, subject_email, project_id, project_name, changes
FROM audit_entries
WHERE workspace_id = @workspace_id AND created_at >= @since
  AND (created_at, id) < (sqlc.arg(before)::timestamptz, sqlc.arg(before_id)::uuid)
  AND (sqlc.arg(everyone)::boolean OR actor_id = ANY (sqlc.arg(people)::uuid[]) OR (sqlc.arg(system)::boolean AND actor_id IS NULL))
  AND (sqlc.arg(all_events)::boolean OR event = ANY (sqlc.arg(events)::text[]))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: GetTime :one
SELECT created_at FROM audit_entries WHERE workspace_id = @workspace_id AND id = @id;

-- name: HasEntries :one
SELECT EXISTS (SELECT FROM audit_entries WHERE workspace_id = @workspace_id);

-- name: ListPeople :many
-- Everyone who has an entry, with the latest name, also people who have left. The search finds
-- every name that they had. No ID stands for the system. strpos compares literally, so % and _ in
-- the search mean themselves.
WITH names AS (
    SELECT actor_id, CASE WHEN actor_id IS NULL THEN 'Pacetion' ELSE actor_name END AS name, max(created_at) AS latest_at
    FROM audit_entries
    WHERE workspace_id = @workspace_id
      AND (cardinality(sqlc.arg(ids)::uuid[]) = 0 AND NOT sqlc.arg(system)::boolean
           OR actor_id = ANY (sqlc.arg(ids)::uuid[]) OR (sqlc.arg(system)::boolean AND actor_id IS NULL))
    GROUP BY 1, 2
), people AS (
    SELECT actor_id, (array_agg(name ORDER BY latest_at DESC, name))[1]::text AS name,
           bool_or(strpos(lower(name), lower(sqlc.arg(search)::text)) > 0) AS found
    FROM names GROUP BY actor_id
)
SELECT actor_id, name FROM people WHERE found
ORDER BY actor_id IS NULL, lower(name), actor_id
LIMIT sqlc.arg(max_rows)::int;

-- name: LockFailures :one
-- Failures of one account take turns.
INSERT INTO audit_failures (user_id, event, since, count) VALUES (@user_id, @event, @since, 0)
ON CONFLICT (user_id, event) DO UPDATE SET count = audit_failures.count
RETURNING since, count;

-- name: SetFailures :exec
UPDATE audit_failures SET since = @since, count = @count WHERE user_id = @user_id AND event = @event;

-- name: TakeFailures :many
-- Those whose hour is over.
DELETE FROM audit_failures WHERE since <= now() - sqlc.arg(time_window)::interval RETURNING user_id, event, since, count;
