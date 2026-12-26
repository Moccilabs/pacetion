-- name: CreateWorkspace :one
INSERT INTO workspaces (id, name, slug, team_size, use_cases, timezone, is_demo)
VALUES (@id, @name, @slug, @team_size, @use_cases, @timezone, @is_demo)
RETURNING *;

-- name: EnterDemo :exec
-- The trigger on workspaces lets only a transaction that says so create or delete one of a demo.
SELECT set_config('app.demo', 'on', true);

-- name: PurgeDemo :execrows
DELETE FROM workspaces WHERE id = @id AND is_demo;

-- name: CreateMembership :exec
INSERT INTO memberships (id, workspace_id, user_id, role)
VALUES (@id, @workspace_id, @user_id, @role);

-- name: SlugTaken :one
-- An archived workspace keeps its slug, so that it can come back.
SELECT EXISTS (SELECT FROM workspaces WHERE slug = @slug);

-- name: GetMemberWorkspace :one
SELECT sqlc.embed(w), m.role
FROM workspaces w JOIN memberships m ON m.workspace_id = w.id
WHERE w.slug = @slug AND m.user_id = @user_id AND w.archived_at IS NULL;

-- name: GetRole :one
SELECT m.role FROM memberships m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.workspace_id = @workspace_id AND m.user_id = @user_id AND w.archived_at IS NULL;

-- name: ListMemberWorkspaces :many
SELECT sqlc.embed(w), m.role, m.id AS membership_id
FROM memberships m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.user_id = @user_id AND m.id > sqlc.arg(after)::uuid AND w.archived_at IS NULL
ORDER BY m.id
LIMIT sqlc.arg(max_rows)::int;

-- name: LockWorkspace :one
-- Changes to the settings, members and invites of one workspace take turns. Without this,
-- two owners could demote each other at the same moment. New rows that refer to the
-- workspace do not have to wait. An archived workspace returns no row.
SELECT id FROM workspaces WHERE id = @id AND archived_at IS NULL FOR NO KEY UPDATE;

-- name: GetWorkspace :one
SELECT * FROM workspaces WHERE id = @id AND archived_at IS NULL;

-- name: UpdateWorkspace :one
UPDATE workspaces SET name = @name, slug = @slug, description = @description, timezone = @timezone,
    week_start = @week_start, version = version + 1, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SetLogo :one
UPDATE workspaces SET logo_id = @logo_id, version = version + 1, updated_at = now() WHERE id = @id RETURNING *;

-- name: GetLogo :one
SELECT logo_id FROM workspaces WHERE id = @id;

-- name: ArchiveWorkspace :one
UPDATE workspaces SET archived_at = now(), updated_at = now() WHERE id = @id RETURNING archived_at;

-- name: GetArchivedWorkspace :one
SELECT id, name, archived_at, (archived_at <= now() - sqlc.arg(retention)::interval)::boolean AS expired
FROM workspaces WHERE slug = @slug;

-- name: RestoreWorkspace :execrows
UPDATE workspaces SET archived_at = NULL, updated_at = now()
WHERE id = @id AND archived_at > now() - sqlc.arg(retention)::interval;

-- name: ListWorkspacesToPurge :many
SELECT id FROM workspaces WHERE archived_at <= now() - sqlc.arg(retention)::interval;

-- name: PurgeWorkspace :execrows
-- Foreign keys delete everything that belongs to the workspace. Checks the time again:
-- the workspace may have been restored since the job was queued.
DELETE FROM workspaces WHERE id = @id AND archived_at <= now() - sqlc.arg(retention)::interval;

-- name: GetMember :one
SELECT role, version FROM memberships WHERE workspace_id = @workspace_id AND user_id = @user_id;

-- name: ListOwners :many
SELECT user_id FROM memberships WHERE workspace_id = @workspace_id AND role = 'owner';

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
RETURNING i.id, i.email, before.expires_at AS old_expires_at, i.expires_at;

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

-- name: GetToday :one
-- The day that it is in the timezone of the workspace.
SELECT (now() AT TIME ZONE timezone)::date AS today FROM workspaces WHERE id = @id;

-- name: ShareWorkspace :one
-- Roles cannot change until the transaction ends, because that needs LockWorkspace.
-- Several transactions can hold this at once. An archived workspace returns no row.
SELECT id FROM workspaces WHERE id = @id AND archived_at IS NULL FOR SHARE;

-- name: ListRoles :many
SELECT user_id, role FROM memberships WHERE workspace_id = @workspace_id AND user_id = ANY (sqlc.arg(user_ids)::uuid[]);

-- name: ListWorkspaceIDs :many
-- Of all workspaces, for daily work that every one of them needs.
SELECT id FROM workspaces;

-- name: ListLastingWorkspaceIDs :many
-- Also of archived ones that can come back, but not of those that are purged.
SELECT id FROM workspaces WHERE archived_at IS NULL OR archived_at > now() - sqlc.arg(retention)::interval;

-- name: ListLastingWorkspaceIDsOfUser :many
SELECT m.workspace_id FROM memberships m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.user_id = @user_id AND (w.archived_at IS NULL OR w.archived_at > now() - sqlc.arg(retention)::interval);

-- name: ListOwnerIDs :many
-- Of all workspaces that are not archived and were created before that time.
SELECT DISTINCT m.user_id FROM memberships m JOIN workspaces w ON w.id = m.workspace_id
WHERE m.role = 'owner' AND w.archived_at IS NULL AND w.created_at < @created_before;

-- name: FindInvite :one
-- The invite of an address that can still be used.
SELECT i.id FROM invites i JOIN workspaces w ON w.id = i.workspace_id
WHERE i.workspace_id = @workspace_id AND i.email = @email AND i.expires_at > now() AND w.archived_at IS NULL;

-- name: ListSeatIDs :many
-- Guests take no seat in a plan.
SELECT user_id FROM memberships WHERE workspace_id = @workspace_id AND role <> 'guest';

-- name: CountSeatInvites :one
SELECT count(*) FROM invites WHERE workspace_id = @workspace_id AND role <> 'guest' AND expires_at > now();
