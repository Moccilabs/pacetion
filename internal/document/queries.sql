-- name: CreateDocument :one
INSERT INTO documents (id, workspace_id, owner_type, owner_id, seed, content, plain_text, schema_version, updated_by)
VALUES (@id, @workspace_id, @owner_type, @owner_id, sqlc.arg(blocks)::jsonb, sqlc.arg(blocks)::jsonb, @plain_text, @schema_version, @updated_by)
RETURNING *;

-- name: GetDocument :one
SELECT * FROM documents WHERE workspace_id = @workspace_id AND owner_type = @owner_type AND owner_id = @owner_id;

-- name: LockDocument :one
SELECT * FROM documents WHERE workspace_id = @workspace_id AND owner_type = @owner_type AND owner_id = @owner_id FOR NO KEY UPDATE;

-- name: UpdateDocument :one
UPDATE documents SET seed = sqlc.arg(blocks)::jsonb, content = sqlc.arg(blocks)::jsonb, plain_text = @plain_text, schema_version = @schema_version,
    updated_by = @updated_by, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteDocuments :exec
DELETE FROM documents WHERE workspace_id = @workspace_id AND owner_type = @owner_type AND owner_id = ANY (sqlc.arg(owner_ids)::uuid[]);
