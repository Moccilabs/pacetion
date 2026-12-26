-- name: CreateProject :one
INSERT INTO projects (id, workspace_id, name, identifier, description, lead_id, visibility)
VALUES (@id, @workspace_id, @name, @identifier, @description, @lead_id, @visibility)
RETURNING *;

-- name: ReserveIdentifier :execrows
-- Changes no row if another project has or had the identifier. A project may go back to one of its own.
INSERT INTO project_identifiers (workspace_id, identifier, project_id)
VALUES (@workspace_id, @identifier, sqlc.arg(project_id)::uuid)
ON CONFLICT (workspace_id, identifier) DO UPDATE SET project_id = excluded.project_id
WHERE project_identifiers.project_id = excluded.project_id;

-- name: GetProjectIDByIdentifier :one
SELECT p.id FROM project_identifiers i JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id
WHERE i.workspace_id = @workspace_id AND i.identifier = @identifier;

-- name: ListIdentifiers :many
SELECT identifier FROM project_identifiers WHERE workspace_id = @workspace_id AND project_id = sqlc.arg(project_id)::uuid ORDER BY identifier;

-- name: GetProject :one
SELECT * FROM projects
WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR id = ANY (sqlc.arg(projects)::uuid[]));

-- name: LockProject :one
-- Changes to one project take turns. This also returns an archived one.
SELECT * FROM projects WHERE workspace_id = @workspace_id AND id = @id FOR NO KEY UPDATE;

-- name: LockOpenProject :one
-- The same without an archived one.
SELECT identifier FROM projects WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL FOR NO KEY UPDATE;

-- name: ListAccess :many
-- The projects that someone may see without a permission for all of them, and whether they lead them.
SELECT p.id, (p.lead_id IS NOT DISTINCT FROM sqlc.arg(user_id)::uuid)::boolean AS leads
FROM projects p
WHERE p.workspace_id = @workspace_id AND (p.archived_at IS NULL OR sqlc.arg(with_archived)::boolean)
  AND (p.lead_id = sqlc.arg(user_id)::uuid OR (sqlc.arg(open_projects)::boolean AND p.visibility = 'workspace')
    OR EXISTS (SELECT FROM project_members m WHERE m.workspace_id = p.workspace_id AND m.project_id = p.id AND m.user_id = sqlc.arg(user_id)::uuid));

-- name: UpdateProject :one
UPDATE projects SET name = @name, identifier = @identifier, description = @description, lead_id = @lead_id,
    visibility = @visibility, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ArchiveProject :one
UPDATE projects SET archived_at = now() WHERE workspace_id = @workspace_id AND id = @id RETURNING archived_at;

-- name: RestoreProject :execrows
UPDATE projects SET archived_at = NULL
WHERE workspace_id = @workspace_id AND id = @id AND archived_at > now() - sqlc.arg(retention)::interval;

-- name: ClearLead :many
UPDATE projects SET lead_id = NULL, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND lead_id = sqlc.arg(user_id)::uuid
RETURNING id;

-- name: AddProjectMember :execrows
INSERT INTO project_members (id, workspace_id, project_id, user_id)
VALUES (@id, @workspace_id, @project_id, @user_id)
ON CONFLICT (workspace_id, project_id, user_id) DO NOTHING;

-- name: RemoveProjectMember :execrows
DELETE FROM project_members WHERE workspace_id = @workspace_id AND project_id = @project_id AND user_id = @user_id;

-- name: RemoveFromAllProjects :many
DELETE FROM project_members WHERE workspace_id = @workspace_id AND user_id = @user_id RETURNING project_id;

-- name: CreateStatus :one
INSERT INTO project_statuses (id, workspace_id, project_id, name, category, color, position)
VALUES (@id, @workspace_id, @project_id, @name, @category, @color, @position)
RETURNING *;

-- name: ListStatuses :many
SELECT * FROM project_statuses WHERE workspace_id = @workspace_id AND project_id = @project_id ORDER BY position, id;

-- name: UpdateStatus :one
UPDATE project_statuses SET name = @name, category = @category, color = @color, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteStatus :exec
DELETE FROM project_statuses WHERE workspace_id = @workspace_id AND id = @id;

-- name: SetStatusOrder :exec
UPDATE project_statuses s SET position = o.position
FROM unnest(sqlc.arg(ids)::uuid[]) WITH ORDINALITY AS o (id, position)
WHERE s.workspace_id = @workspace_id AND s.project_id = @project_id AND s.id = o.id;

-- name: RaiseStatusOrderVersion :exec
UPDATE projects SET status_order_version = status_order_version + 1 WHERE workspace_id = @workspace_id AND id = @id;

-- name: CreateLabel :one
INSERT INTO labels (id, workspace_id, label_group, name, description, color)
VALUES (@id, @workspace_id, @label_group, @name, @description, @color)
RETURNING *;

-- name: LockLabel :one
SELECT * FROM labels WHERE workspace_id = @workspace_id AND id = @id FOR UPDATE;

-- name: UpdateLabel :one
UPDATE labels SET name = @name, description = @description, color = @color, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteLabel :exec
DELETE FROM labels WHERE workspace_id = @workspace_id AND id = @id;

-- name: ShareProject :one
-- The project, its statuses and who sees it stay as they are until the transaction ends.
-- Several transactions can hold this at once. An archived project returns no row.
SELECT identifier FROM projects WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL FOR SHARE;

-- name: TakeNumbers :one
-- Returns the first of several numbers. Also holds the project like LockProject. The numbers
-- are free again if the transaction fails.
UPDATE projects SET next_number = next_number + sqlc.arg(count)::int
WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL
RETURNING (next_number - sqlc.arg(count)::int)::int AS number, identifier;

-- name: ShareLabels :many
-- The labels cannot be deleted until the transaction ends.
SELECT id, label_group FROM labels WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]) ORDER BY id FOR KEY SHARE;

-- name: ListLabelNames :many
SELECT id, name FROM labels WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListLabelsByName :many
-- Every name together with the labels that have it, whatever the case.
SELECT n.name::text AS wanted, l.id, l.label_group
FROM unnest(sqlc.arg(names)::text[]) AS n (name) JOIN labels l ON lower(l.name) = lower(n.name)
WHERE l.workspace_id = @workspace_id
ORDER BY l.label_group, l.id; -- area before type

-- name: AddLabel :execrows
-- Someone else may create the same one at the same moment.
INSERT INTO labels (id, workspace_id, label_group, name, color)
VALUES (@id, @workspace_id, @label_group, @name, @color)
ON CONFLICT (workspace_id, label_group, lower(name)) DO NOTHING;

-- name: ListEveryProject :many
-- Also private and archived ones.
SELECT id, identifier FROM projects WHERE workspace_id = @workspace_id ORDER BY identifier;

-- name: ListProjectNames :many
-- Also of archived projects.
SELECT id, name FROM projects WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListArchivedProjects :many
SELECT id FROM projects WHERE workspace_id = @workspace_id AND archived_at IS NOT NULL;

-- name: GetAnyProject :one
-- Also an archived one.
SELECT id, name, identifier, archived_at FROM projects WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockExpiredProject :one
-- One that was archived long enough ago.
SELECT * FROM projects WHERE workspace_id = @workspace_id AND archived_at <= now() - sqlc.arg(retention)::interval
ORDER BY archived_at, id LIMIT 1 FOR UPDATE;

-- name: DeleteProject :exec
-- Statuses and members go with it. The identifiers stay taken.
DELETE FROM projects WHERE workspace_id = @workspace_id AND id = @id;

-- name: CountProjects :one
-- Archived ones take no place in a plan.
SELECT count(*) FROM projects WHERE workspace_id = @workspace_id AND archived_at IS NULL;
