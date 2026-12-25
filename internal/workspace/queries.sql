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

-- name: LockWorkspace :exec
-- Changes to members and invites of one workspace take turns. Without this, two owners
-- could demote each other at the same moment. New rows that refer to the workspace
-- do not have to wait.
SELECT FROM workspaces WHERE id = @id FOR NO KEY UPDATE;

-- name: GetWorkspace :one
SELECT id, name, slug, created_at FROM workspaces WHERE id = @id;

-- name: GetMember :one
SELECT role, version FROM memberships WHERE workspace_id = @workspace_id AND user_id = @user_id;

-- name: CountOwners :one
SELECT count(*) FROM memberships WHERE workspace_id = @workspace_id AND role = 'owner';

-- name: SetMemberRole :exec
UPDATE memberships SET role = @role, version = version + 1 WHERE workspace_id = @workspace_id AND user_id = @user_id;

-- name: DeleteMembership :exec
DELETE FROM memberships WHERE workspace_id = @workspace_id AND user_id = @user_id;

-- name: AddMember :execrows
INSERT INTO memberships (id, workspace_id, user_id, role)
VALUES (@id, @workspace_id, @user_id, @role)
ON CONFLICT (workspace_id, user_id) DO NOTHING;

-- name: ListMemberIDs :many
SELECT user_id FROM memberships WHERE workspace_id = @workspace_id AND user_id = ANY (sqlc.arg(user_ids)::uuid[]);

-- name: CreateInvite :one
INSERT INTO invites (id, workspace_id, email, role, invited_by, expires_at)
VALUES (@id, @workspace_id, @email, @role, sqlc.arg(invited_by)::uuid, now() + sqlc.arg(lifetime)::interval)
RETURNING created_at, expires_at;

-- name: GetInvite :one
SELECT id, email, role, invited_by, created_at, expires_at, (expires_at <= now())::boolean AS expired
FROM invites WHERE workspace_id = @workspace_id AND id = @id;

-- name: TakeInvite :one
-- Deletes the invite if it can still be used, so that only one person gets it.
DELETE FROM invites WHERE workspace_id = @workspace_id AND id = @id AND expires_at > now()
RETURNING email, role;

-- name: ListInvites :many
-- strpos compares literally, so % and _ in the search mean themselves.
SELECT id, email, role, invited_by, created_at, expires_at, (expires_at <= now())::boolean AS expired
FROM invites
WHERE workspace_id = @workspace_id AND (sqlc.arg(before)::uuid = '00000000-0000-0000-0000-000000000000' OR id < sqlc.arg(before)::uuid)
  AND (sqlc.arg(role)::text = '' OR role = sqlc.arg(role)::text)
  AND strpos(email, lower(sqlc.arg(search)::text)) > 0
ORDER BY id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: CountInvites :one
SELECT count(*) FROM invites WHERE workspace_id = @workspace_id;

-- name: DeleteInvite :execrows
DELETE FROM invites WHERE workspace_id = @workspace_id AND id = @id;

-- name: DeleteInvitesByEmail :many
DELETE FROM invites WHERE workspace_id = @workspace_id AND email = ANY (sqlc.arg(emails)::text[])
RETURNING id, email, role;

-- name: ExpireInvites :many
UPDATE invites i SET expires_at = now()
FROM invites before
WHERE i.workspace_id = @workspace_id AND i.role = ANY (sqlc.arg(roles)::text[]) AND i.expires_at > now()
  AND before.id = i.id
RETURNING i.id, before.expires_at AS old_expires_at, i.expires_at;

-- name: GetJoinLink :one
SELECT id, expires_at FROM join_links WHERE workspace_id = @workspace_id AND expires_at > now();

-- name: LockJoinLink :execrows
-- Someone who joins and an admin who resets the link take turns.
SELECT id FROM join_links WHERE workspace_id = @workspace_id AND id = @id AND expires_at > now() FOR SHARE;

-- name: SetJoinLink :one
INSERT INTO join_links (workspace_id, id, expires_at)
VALUES (@workspace_id, @id, now() + sqlc.arg(lifetime)::interval)
ON CONFLICT (workspace_id) DO UPDATE SET id = excluded.id, created_at = now(), expires_at = excluded.expires_at
RETURNING expires_at;

-- name: DeleteJoinLink :one
DELETE FROM join_links WHERE workspace_id = @workspace_id RETURNING id;
