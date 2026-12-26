-- name: AddConnection :execrows
INSERT INTO integration_connections (id, workspace_id, provider) VALUES (@id, @workspace_id, @provider)
ON CONFLICT (workspace_id, provider) DO NOTHING;

-- name: AddAddress :exec
INSERT INTO integration_addresses (connection_id, workspace_id) VALUES (@connection_id, @workspace_id);

-- name: FindWorkspace :one
SELECT workspace_id FROM integration_addresses WHERE connection_id = @connection_id;

-- name: ListConnections :many
SELECT * FROM integration_connections WHERE workspace_id = @workspace_id;

-- name: GetConnection :one
SELECT * FROM integration_connections WHERE workspace_id = @workspace_id AND provider = @provider;

-- name: LockConnection :one
-- Webhooks are stored meanwhile: they only need the row to be there.
SELECT * FROM integration_connections WHERE workspace_id = @workspace_id AND provider = @provider FOR NO KEY UPDATE;

-- name: SaveConnection :one
UPDATE integration_connections SET settings = @settings, account = @account, problem = @problem, connected_by = @connected_by, connected_at = @connected_at, version = @version
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: SaveSecret :exec
INSERT INTO integration_secrets (workspace_id, connection_id, name, value) VALUES (@workspace_id, @connection_id, @name, @value)
ON CONFLICT (workspace_id, connection_id, name) DO UPDATE SET value = excluded.value;

-- name: ListSecrets :many
SELECT name, value FROM integration_secrets WHERE workspace_id = @workspace_id AND connection_id = @connection_id;

-- name: DeleteConnection :exec
-- Its secrets, its address and the log of its webhooks go with it.
DELETE FROM integration_connections WHERE workspace_id = @workspace_id AND id = @id;
