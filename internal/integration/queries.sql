-- name: CreateImport :one
INSERT INTO imports (id, workspace_id, project_id, file_name, delimiter, columns, row_count, mapping, created_by)
VALUES (@id, @workspace_id, @project_id, @file_name, @delimiter, @columns, @row_count, @mapping, @created_by)
RETURNING *;

-- name: AddRows :exec
INSERT INTO import_rows (workspace_id, import_id, number, cells)
SELECT sqlc.arg(workspace_id)::uuid, sqlc.arg(import_id)::uuid, unnest(sqlc.arg(numbers)::int[]), unnest(sqlc.arg(cells)::jsonb[]);

-- name: GetImport :one
SELECT * FROM imports WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockImport :one
-- Changes to one import take turns: two people who edit the mapping, two clicks on the last
-- button, and two workers.
SELECT * FROM imports WHERE workspace_id = @workspace_id AND id = @id FOR NO KEY UPDATE;

-- name: SetMapping :one
UPDATE imports SET mapping = @mapping, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ListRows :many
SELECT number, cells FROM import_rows WHERE workspace_id = @workspace_id AND import_id = @import_id ORDER BY number;

-- name: ListWaitingRows :many
SELECT number, cells FROM import_rows
WHERE workspace_id = @workspace_id AND import_id = @import_id AND state = 'waiting'
ORDER BY number
LIMIT sqlc.arg(max_rows)::int;

-- name: ListLeftOutRows :many
SELECT number, cells, problems FROM import_rows
WHERE workspace_id = @workspace_id AND import_id = @import_id AND state = 'left_out'
ORDER BY number;

-- name: StartImport :one
UPDATE imports SET state = 'running', mapping = @mapping, started_by = sqlc.arg(started_by)::uuid, started_at = now(), updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: MarkCreated :exec
UPDATE import_rows r SET state = 'created', kept_name = NULLIF(d.kept_name, '')
FROM (SELECT unnest(sqlc.arg(numbers)::int[]) AS number, unnest(sqlc.arg(kept_names)::text[]) AS kept_name) d
WHERE r.workspace_id = @workspace_id AND r.import_id = @import_id AND r.number = d.number;

-- name: MarkLeftOut :exec
UPDATE import_rows r SET state = 'left_out', problems = d.problems
FROM (SELECT unnest(sqlc.arg(numbers)::int[]) AS number, unnest(sqlc.arg(problems)::jsonb[]) AS problems) d
WHERE r.workspace_id = @workspace_id AND r.import_id = @import_id AND r.number = d.number;

-- name: LeaveOutTheRest :execrows
UPDATE import_rows SET state = 'left_out', problems = @problems
WHERE workspace_id = @workspace_id AND import_id = @import_id AND state = 'waiting';

-- name: AddProgress :one
UPDATE imports SET created_count = created_count + sqlc.arg(created)::int, left_out_count = left_out_count + sqlc.arg(left_out)::int,
    label_count = label_count + sqlc.arg(labels)::int, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: FinishImport :one
UPDATE imports i SET state = @state, failure = @failure, finished_at = now(), updated_at = now(), text_name_count = (
    SELECT count(DISTINCT lower(r.kept_name)) FROM import_rows r WHERE r.workspace_id = i.workspace_id AND r.import_id = i.id)
WHERE i.workspace_id = @workspace_id AND i.id = @id
RETURNING *;

-- name: DeleteOldDrafts :exec
DELETE FROM imports WHERE workspace_id = @workspace_id AND state = 'draft' AND updated_at < now() - sqlc.arg(retention)::interval;

-- name: DeleteOldRows :exec
DELETE FROM import_rows r USING imports i
WHERE i.workspace_id = @workspace_id AND i.finished_at < now() - sqlc.arg(retention)::interval
  AND r.workspace_id = i.workspace_id AND r.import_id = i.id;

-- name: ListStalledImports :many
SELECT id FROM imports WHERE workspace_id = @workspace_id AND state = 'running' AND updated_at < now() - sqlc.arg(silence)::interval;

-- name: TryHoldExports :one
-- Whoever writes or deletes files with exports of the workspace holds this until the
-- transaction ends, also when its process is killed.
SELECT pg_try_advisory_xact_lock(hashtextextended('pacetion exports ' || sqlc.arg(workspace_id)::uuid::text, 0));

-- name: CreateExport :one
-- Returns nothing while another one is running.
INSERT INTO exports (id, workspace_id, requested_by) VALUES (@id, @workspace_id, sqlc.arg(requested_by)::uuid)
ON CONFLICT (workspace_id) WHERE state = 'running' DO NOTHING
RETURNING *;

-- name: GetExport :one
SELECT * FROM exports WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListExports :many
SELECT * FROM exports
WHERE workspace_id = @workspace_id AND (sqlc.arg(before)::uuid = '00000000-0000-0000-0000-000000000000' OR id < sqlc.arg(before)::uuid)
ORDER BY id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: BeginExport :one
UPDATE exports SET attempts = attempts + 1 WHERE workspace_id = @workspace_id AND id = @id AND state = 'running' RETURNING attempts, requested_by;

-- name: ReturnExportAttempt :exec
-- An orderly shutdown is no failure of the export.
UPDATE exports SET attempts = greatest(attempts - 1, 0) WHERE workspace_id = @workspace_id AND id = @id AND state = 'running';

-- name: CompleteExport :one
UPDATE exports SET state = 'completed', finished_at = now(), file = sqlc.arg(file)::text, size = @size, project_count = @project_count, item_count = @item_count
WHERE workspace_id = @workspace_id AND id = @id AND state = 'running'
RETURNING *;

-- name: FailExport :one
UPDATE exports SET state = 'failed', finished_at = now(), failure = sqlc.arg(failure)::text
WHERE workspace_id = @workspace_id AND id = @id AND state = 'running'
RETURNING *;

-- name: ListExportFiles :many
SELECT id, file::text AS file, (finished_at < now() - sqlc.arg(retention)::interval)::boolean AS expired
FROM exports WHERE workspace_id = @workspace_id AND file IS NOT NULL;

-- name: ForgetExportFile :exec
UPDATE exports SET file = NULL WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListRunningExports :many
SELECT id FROM exports WHERE workspace_id = @workspace_id AND state = 'running';

-- name: DeleteImportsOf :exec
DELETE FROM imports WHERE workspace_id = @workspace_id AND project_id = @project_id;
