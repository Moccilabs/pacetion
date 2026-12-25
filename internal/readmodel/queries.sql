-- name: ListMembers :many
-- strpos compares literally, so % and _ in the search mean themselves.
SELECT m.id AS membership_id, u.id AS user_id, u.name, u.email, u.title, u.timezone, m.role, m.version, m.created_at AS joined_at, u.last_active_at
FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND m.id > sqlc.arg(after)::uuid
  AND (sqlc.arg(role)::text = '' OR m.role = sqlc.arg(role)::text)
  AND (strpos(lower(u.name), lower(sqlc.arg(search)::text)) > 0 OR strpos(u.email, lower(sqlc.arg(search)::text)) > 0)
ORDER BY m.id
LIMIT sqlc.arg(max_rows)::int;

-- name: CountMembers :one
SELECT count(*) FROM memberships WHERE workspace_id = @workspace_id;

-- name: ListProjects :many
-- The scope says which projects the actor may see, or manage when that is what they asked for.
SELECT p.id, p.name, p.identifier, p.visibility, p.lead_id, COALESCE(u.name, '') AS lead_name,
    COALESCE((SELECT max(e.created_at) FROM events e WHERE e.workspace_id = p.workspace_id AND e.project_id = p.id), p.created_at)::timestamptz AS updated_at
FROM projects p LEFT JOIN users u ON u.id = p.lead_id
WHERE p.workspace_id = @workspace_id AND p.archived_at IS NULL AND p.id > sqlc.arg(after)::uuid
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
  AND (sqlc.narg(lead_id)::uuid IS NULL OR p.lead_id = sqlc.narg(lead_id)::uuid)
  AND (strpos(lower(p.name), lower(sqlc.arg(search)::text)) > 0 OR strpos(p.identifier, upper(sqlc.arg(search)::text)) > 0)
ORDER BY p.id
LIMIT sqlc.arg(max_rows)::int;

-- name: CountProjects :one
SELECT count(*) FROM projects
WHERE workspace_id = @workspace_id AND archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR id = ANY (sqlc.arg(projects)::uuid[]));

-- name: ListProjectLeads :many
SELECT DISTINCT u.id, u.name
FROM projects p JOIN users u ON u.id = p.lead_id
WHERE p.workspace_id = @workspace_id AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
ORDER BY u.name, u.id;

-- name: FindProject :one
-- ref is an ID, or any identifier that the project has or had.
SELECT p.id FROM projects p
WHERE p.workspace_id = @workspace_id AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
  AND (p.id::text = lower(sqlc.arg(ref)::text) OR EXISTS (
    SELECT FROM project_identifiers i
    WHERE i.workspace_id = p.workspace_id AND i.project_id = p.id AND i.identifier = upper(sqlc.arg(ref)::text)));

-- name: ListProjectMembers :many
SELECT pm.id AS project_member_id, u.id AS user_id, u.name, u.email, m.role, (p.lead_id IS NOT DISTINCT FROM u.id)::boolean AS leads
FROM project_members pm
JOIN projects p ON p.workspace_id = pm.workspace_id AND p.id = pm.project_id
JOIN memberships m ON m.workspace_id = pm.workspace_id AND m.user_id = pm.user_id
JOIN users u ON u.id = pm.user_id
WHERE pm.workspace_id = @workspace_id AND pm.project_id = @project_id AND pm.id > sqlc.arg(after)::uuid
  AND (sqlc.arg(role)::text = '' OR m.role = sqlc.arg(role)::text)
ORDER BY pm.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListLabels :many
SELECT id, label_group, name, description, color, version FROM labels
WHERE workspace_id = @workspace_id AND id > sqlc.arg(after)::uuid
  AND (sqlc.arg(label_group)::text = '' OR label_group = sqlc.arg(label_group)::text)
  AND (strpos(lower(name), lower(sqlc.arg(search)::text)) > 0 OR strpos(lower(description), lower(sqlc.arg(search)::text)) > 0)
ORDER BY id
LIMIT sqlc.arg(max_rows)::int;

-- name: CountLabels :one
SELECT count(*) FROM labels WHERE workspace_id = @workspace_id AND (sqlc.arg(label_group)::text = '' OR label_group = sqlc.arg(label_group)::text);
