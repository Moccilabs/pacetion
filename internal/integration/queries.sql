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
