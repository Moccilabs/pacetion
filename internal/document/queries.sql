-- The state can be large, so only the queries that need it name it.

-- name: CreateDocument :one
INSERT INTO documents (id, workspace_id, owner_type, owner_id, seed, content, plain_text, schema_version, updated_by)
VALUES (@id, @workspace_id, @owner_type, @owner_id, sqlc.arg(blocks)::jsonb, sqlc.arg(blocks)::jsonb, @plain_text, @schema_version, @updated_by)
RETURNING id, workspace_id, owner_type, owner_id, content, plain_text, version, created_at, updated_at, schema_version, updated_by;

-- name: GetDocument :one
SELECT id, workspace_id, owner_type, owner_id, content, plain_text, version, created_at, updated_at, schema_version, updated_by
FROM documents WHERE workspace_id = @workspace_id AND owner_type = @owner_type AND owner_id = @owner_id;

-- name: LockDocument :one
SELECT id, workspace_id, owner_type, owner_id, content, plain_text, version, created_at, updated_at, schema_version, updated_by
FROM documents WHERE workspace_id = @workspace_id AND owner_type = @owner_type AND owner_id = @owner_id FOR NO KEY UPDATE;

-- name: UpdateDocument :one
UPDATE documents SET seed = sqlc.arg(blocks)::jsonb, content = sqlc.arg(blocks)::jsonb, plain_text = @plain_text, schema_version = @schema_version,
    updated_by = @updated_by, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING id, workspace_id, owner_type, owner_id, content, plain_text, version, created_at, updated_at, schema_version, updated_by;

-- name: DeleteDocuments :exec
DELETE FROM documents WHERE workspace_id = @workspace_id AND owner_type = @owner_type AND owner_id = ANY (sqlc.arg(owner_ids)::uuid[]);

-- name: ListOwners :many
-- What the documents belong to.
SELECT id, owner_type, owner_id FROM documents WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: GetEdit :one
SELECT updated_at, updated_by FROM documents WHERE workspace_id = @workspace_id AND id = @id;

-- name: GetState :one
SELECT state, seed, version, schema_version FROM documents WHERE workspace_id = @workspace_id AND id = @id;

-- name: SetFirstState :execrows
-- The first one wins (AD-6). Nobody has written anything with it, so the version stays.
UPDATE documents SET state = sqlc.arg(state)::bytea WHERE workspace_id = @workspace_id AND id = @id AND state IS NULL;

-- name: SetState :one
-- Returns nothing when somebody has stored another state since that version (INV-5). Without blocks
-- the copies for reading stay as they are, and without a person nobody has changed anything.
UPDATE documents SET state = sqlc.arg(state)::bytea, content = coalesce(sqlc.narg(blocks)::jsonb, content), plain_text = coalesce(sqlc.narg(plain_text)::text, plain_text),
    schema_version = @schema_version, version = version + 1,
    updated_by = coalesce(sqlc.narg(updated_by)::uuid, updated_by),
    updated_at = CASE WHEN sqlc.narg(updated_by)::uuid IS NULL THEN updated_at ELSE now() END
WHERE workspace_id = @workspace_id AND id = @id AND version = @version AND state IS NOT NULL
RETURNING owner_type, owner_id, version;
