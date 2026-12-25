-- name: CreateDocument :exec
INSERT INTO documents (id, workspace_id, owner_type, owner_id, seed, content, plain_text)
VALUES (@id, @workspace_id, @owner_type, @owner_id, sqlc.arg(blocks)::jsonb, sqlc.arg(blocks)::jsonb, @plain_text);
