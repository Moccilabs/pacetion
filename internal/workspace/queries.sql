-- name: CreateWorkspace :one
INSERT INTO workspaces (id, name, slug, team_size, use_cases)
VALUES (@id, @name, @slug, @team_size, @use_cases)
RETURNING created_at;

-- name: CreateMembership :exec
INSERT INTO memberships (id, workspace_id, user_id, role)
VALUES (@id, @workspace_id, @user_id, @role);

-- name: SlugTaken :one
SELECT EXISTS (SELECT FROM workspaces WHERE slug = @slug);

-- name: GetMemberWorkspace :one
SELECT w.id, w.name, w.slug, w.created_at, m.role
FROM workspaces w JOIN memberships m ON m.workspace_id = w.id
WHERE w.slug = @slug AND m.user_id = @user_id;

-- name: ListMemberWorkspaces :many
SELECT w.id, w.name, w.slug, w.created_at, m.role, m.id AS membership_id
FROM memberships m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.user_id = @user_id AND m.id > sqlc.arg(after)::uuid
ORDER BY m.id
LIMIT sqlc.arg(max_rows)::int;
