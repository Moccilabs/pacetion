-- name: CreatePage :one
INSERT INTO pages (id, workspace_id, project_id, title, document_id, created_by, updated_by)
VALUES (@id, @workspace_id, @project_id, @title, @document_id, sqlc.arg(created_by)::uuid, sqlc.arg(created_by)::uuid)
RETURNING *;

-- name: GetPage :one
SELECT * FROM pages WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockPage :one
SELECT * FROM pages WHERE workspace_id = @workspace_id AND id = @id FOR NO KEY UPDATE;

-- name: ListPages :many
-- In the order in which they were made: their IDs grow with the time.
SELECT id, title, created_at FROM pages
WHERE workspace_id = @workspace_id AND project_id = @project_id AND id > sqlc.arg(after)::uuid
ORDER BY id LIMIT sqlc.arg(max_rows)::int;

-- name: SetTitle :one
UPDATE pages SET title = @title, updated_by = sqlc.arg(updated_by)::uuid, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ListSomePages :many
-- Any pages of a project, for deleting them.
SELECT id FROM pages WHERE workspace_id = @workspace_id AND project_id = @project_id LIMIT sqlc.arg(max_rows)::int;

-- name: DeletePages :exec
DELETE FROM pages WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);
