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
    COALESCE((SELECT max(e.created_at) FROM events e WHERE e.workspace_id = p.workspace_id AND e.project_id = p.id), p.created_at)::timestamptz AS updated_at,
    i.items::int AS item_count, i.done::int AS done_count
FROM projects p LEFT JOIN users u ON u.id = p.lead_id
CROSS JOIN LATERAL (
    SELECT count(*) AS items, count(*) FILTER (WHERE s.category = 'done') AS done
    FROM work_items w JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    WHERE w.workspace_id = p.workspace_id AND w.project_id = p.id AND w.archived_at IS NULL) i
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
SELECT p.id, p.identifier FROM projects p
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
-- The count covers what the actor sees: work items in the projects of the scope.
SELECT l.id, l.label_group, l.name, l.description, l.color, l.version, (
    SELECT count(*) FROM work_item_labels wl
    JOIN work_items w ON w.workspace_id = wl.workspace_id AND w.id = wl.work_item_id
    JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
    WHERE wl.workspace_id = l.workspace_id AND wl.label_id = l.id AND w.archived_at IS NULL AND p.archived_at IS NULL
      AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[])))::int AS item_count
FROM labels l
WHERE l.workspace_id = @workspace_id AND l.id > sqlc.arg(after)::uuid
  AND (sqlc.arg(label_group)::text = '' OR l.label_group = sqlc.arg(label_group)::text)
  AND (strpos(lower(l.name), lower(sqlc.arg(search)::text)) > 0 OR strpos(lower(l.description), lower(sqlc.arg(search)::text)) > 0)
ORDER BY l.id
LIMIT sqlc.arg(max_rows)::int;

-- name: CountLabels :one
SELECT count(*) FROM labels WHERE workspace_id = @workspace_id AND (sqlc.arg(label_group)::text = '' OR label_group = sqlc.arg(label_group)::text);

-- name: ListProjectPeople :many
-- Everyone who sees a project: because of their role, or because they are in it.
SELECT m.id AS membership_id, u.id AS user_id, u.name
FROM projects p
JOIN memberships m ON m.workspace_id = p.workspace_id
JOIN users u ON u.id = m.user_id
WHERE p.workspace_id = @workspace_id AND p.id = @project_id AND m.id > sqlc.arg(after)::uuid
  AND (m.role = ANY (sqlc.arg(all_roles)::text[]) OR p.visibility = 'workspace' AND m.role = ANY (sqlc.arg(open_roles)::text[])
    OR p.lead_id = u.id OR EXISTS (
      SELECT FROM project_members pm WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = u.id))
  AND strpos(lower(u.name), lower(sqlc.arg(search)::text)) > 0
ORDER BY m.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListWorkItems :many
-- One page of a list, a group of it, or only the rows after a cursor. Every order becomes two
-- keys, a number and a text; the ID breaks ties. The filters are the same as in GroupWorkItems.
WITH sorted AS (
    SELECT w.id, w.number, w.title, w.status_id, w.priority, w.assignee_id, w.assignee_text, w.due_date, w.estimate, w.created_by, w.version,
        w.created_at, w.updated_at, (CASE sqlc.arg(sort)::text
            WHEN 'due_date' THEN COALESCE(w.due_date - DATE '2000-01-01', 2147483647) -- those without one come last
            WHEN 'priority' THEN array_position(ARRAY['urgent', 'high', 'medium', 'low', 'none'], w.priority)
            WHEN 'created' THEN -extract(epoch FROM w.created_at) * 1000000 -- the newest first
            WHEN 'updated' THEN -extract(epoch FROM w.updated_at) * 1000000
            ELSE 0 END)::bigint AS number_key,
        (CASE WHEN sqlc.arg(sort)::text = 'manual' THEN w.rank ELSE '' END) COLLATE "C" AS text_key
    FROM work_items w JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.archived_at IS NULL
      AND (sqlc.narg(only_status)::uuid IS NULL OR w.status_id = sqlc.narg(only_status)::uuid)
      AND (sqlc.narg(only_priority)::text IS NULL OR w.priority = sqlc.narg(only_priority)::text)
      AND (sqlc.narg(only_assignee)::uuid IS NULL OR w.assignee_id = sqlc.narg(only_assignee)::uuid)
      AND (NOT sqlc.arg(only_unassigned)::boolean OR w.assignee_id IS NULL)
      AND (cardinality(sqlc.arg(statuses)::uuid[]) = 0 OR w.status_id = ANY (sqlc.arg(statuses)::uuid[]))
      AND (cardinality(sqlc.arg(priorities)::text[]) = 0 OR w.priority = ANY (sqlc.arg(priorities)::text[]))
      AND (cardinality(sqlc.arg(assignees)::uuid[]) = 0 AND NOT sqlc.arg(unassigned)::boolean
        OR w.assignee_id = ANY (sqlc.arg(assignees)::uuid[]) OR sqlc.arg(unassigned)::boolean AND w.assignee_id IS NULL)
      AND (cardinality(sqlc.arg(labels)::uuid[]) = 0 OR EXISTS (
        SELECT FROM work_item_labels f WHERE f.workspace_id = w.workspace_id AND f.work_item_id = w.id AND f.label_id = ANY (sqlc.arg(labels)::uuid[])))
      AND (sqlc.arg(completed)::boolean OR s.category <> 'done')
      AND strpos(lower(w.title), lower(sqlc.arg(title)::text)) > 0
)
SELECT w.id, w.number, w.title, w.status_id, w.priority, w.assignee_id, w.assignee_text, w.due_date, w.estimate, w.created_by, w.version,
    w.created_at, w.updated_at, w.number_key, w.text_key::text AS text_key,
    COALESCE(a.name, '') AS assignee_name, COALESCE(c.name, '') AS creator_name,
    ARRAY(SELECT l.label_id FROM work_item_labels l
        WHERE l.workspace_id = @workspace_id AND l.work_item_id = w.id ORDER BY l.label_id)::uuid[] AS label_ids
FROM sorted w LEFT JOIN users a ON a.id = w.assignee_id LEFT JOIN users c ON c.id = w.created_by
WHERE NOT sqlc.arg(has_cursor)::boolean
   OR (w.number_key, w.text_key, w.id) > (sqlc.arg(after_number)::bigint, sqlc.arg(after_text)::text COLLATE "C", sqlc.arg(after_id)::uuid)
ORDER BY w.number_key, w.text_key, w.id
LIMIT sqlc.arg(max_rows)::int;

-- name: GroupWorkItems :many
-- How many work items there are for each value of one field, in the order in which people
-- expect the values. Nobody is the last assignee.
SELECT CASE sqlc.arg(group_by)::text WHEN 'status' THEN s.id::text WHEN 'priority' THEN w.priority WHEN 'label' THEN l.id::text
        ELSE COALESCE(w.assignee_id::text, 'none') END::text AS key,
    CASE sqlc.arg(group_by)::text WHEN 'status' THEN s.name WHEN 'priority' THEN w.priority WHEN 'label' THEN l.name
        ELSE COALESCE(u.name, '') END::text AS name,
    CASE sqlc.arg(group_by)::text WHEN 'status' THEN s.position WHEN 'priority' THEN array_position(ARRAY['urgent', 'high', 'medium', 'low', 'none'], w.priority)
        WHEN 'assignee' THEN (w.assignee_id IS NULL)::int ELSE 0 END::int AS place,
    count(*)::int AS items
FROM work_items w
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
LEFT JOIN users u ON u.id = w.assignee_id
LEFT JOIN work_item_labels wl ON sqlc.arg(group_by)::text = 'label' AND wl.workspace_id = w.workspace_id AND wl.work_item_id = w.id
LEFT JOIN labels l ON l.workspace_id = wl.workspace_id AND l.id = wl.label_id
WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.archived_at IS NULL
  AND (cardinality(sqlc.arg(statuses)::uuid[]) = 0 OR w.status_id = ANY (sqlc.arg(statuses)::uuid[]))
  AND (cardinality(sqlc.arg(priorities)::text[]) = 0 OR w.priority = ANY (sqlc.arg(priorities)::text[]))
  AND (cardinality(sqlc.arg(assignees)::uuid[]) = 0 AND NOT sqlc.arg(unassigned)::boolean
    OR w.assignee_id = ANY (sqlc.arg(assignees)::uuid[]) OR sqlc.arg(unassigned)::boolean AND w.assignee_id IS NULL)
  AND (cardinality(sqlc.arg(labels)::uuid[]) = 0 OR EXISTS (
    SELECT FROM work_item_labels f WHERE f.workspace_id = w.workspace_id AND f.work_item_id = w.id AND f.label_id = ANY (sqlc.arg(labels)::uuid[])))
  AND (sqlc.arg(completed)::boolean OR s.category <> 'done')
  AND strpos(lower(w.title), lower(sqlc.arg(title)::text)) > 0
  AND (sqlc.arg(group_by)::text <> 'label' OR l.id IS NOT NULL)
GROUP BY 1, 2, 3
ORDER BY 3, 2, 1;

-- name: CountWorkItems :one
SELECT count(*) FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id AND archived_at IS NULL;

-- name: ListPeopleWithEmail :many
-- Everyone who sees a project, like ListProjectPeople.
SELECT u.id, u.name, u.email
FROM projects p
JOIN memberships m ON m.workspace_id = p.workspace_id
JOIN users u ON u.id = m.user_id
WHERE p.workspace_id = @workspace_id AND p.id = @project_id
  AND (m.role = ANY (sqlc.arg(all_roles)::text[]) OR p.visibility = 'workspace' AND m.role = ANY (sqlc.arg(open_roles)::text[])
    OR p.lead_id = u.id OR EXISTS (
      SELECT FROM project_members pm WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = u.id))
ORDER BY u.name, u.id;

-- name: ListImports :many
-- The history: imports of the projects in the scope, the last one that was started first. A
-- draft is not in it.
SELECT i.id, i.file_name, i.state, i.row_count, i.created_count, i.left_out_count, i.started_at::timestamptz AS started_at, i.finished_at,
    i.started_by, COALESCE(u.name, '') AS starter_name, p.id AS project_id, p.name AS project_name, p.identifier AS project_identifier
FROM imports i
JOIN projects p ON p.workspace_id = i.workspace_id AND p.id = i.project_id AND p.archived_at IS NULL
LEFT JOIN users u ON u.id = i.started_by
WHERE i.workspace_id = @workspace_id AND i.state <> 'draft'
  AND (sqlc.arg(all_projects)::boolean OR i.project_id = ANY (sqlc.arg(projects)::uuid[]))
  AND (sqlc.arg(before)::uuid = '00000000-0000-0000-0000-000000000000' OR (i.started_at, i.id) < (
    SELECT b.started_at, b.id FROM imports b WHERE b.workspace_id = @workspace_id AND b.id = sqlc.arg(before)::uuid))
ORDER BY i.started_at DESC, i.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ListMembersToExport :many
SELECT u.name, u.email, m.role, u.title, u.timezone, m.created_at AS joined_at
FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id
ORDER BY m.id;

-- name: ListLabelsToExport :many
SELECT name, label_group, description, color FROM labels WHERE workspace_id = @workspace_id ORDER BY label_group, lower(name);

-- name: ListWorkItemsToExport :many
-- The next work items of a project in the order that people chose.
SELECT w.id, w.rank, w.number, p.identifier, w.title, s.name AS status, w.priority, w.due_date, w.estimate, w.archived_at,
    COALESCE(w.assignee_text, CASE WHEN sqlc.arg(with_emails)::boolean THEN u.email ELSE u.name END, '')::text AS assignee,
    COALESCE(d.plain_text, '') AS description,
    ARRAY(SELECT l.name FROM work_item_labels wl JOIN labels l ON l.workspace_id = wl.workspace_id AND l.id = wl.label_id
        WHERE wl.workspace_id = w.workspace_id AND wl.work_item_id = w.id ORDER BY l.label_group DESC, lower(l.name))::text[] AS labels
FROM work_items w
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
LEFT JOIN users u ON u.id = w.assignee_id
LEFT JOIN documents d ON d.workspace_id = w.workspace_id AND d.id = w.document_id
WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND (sqlc.arg(with_archived)::boolean OR w.archived_at IS NULL)
  AND (w.rank, w.id) > (sqlc.arg(after_rank)::text COLLATE "C", sqlc.arg(after_id)::uuid)
ORDER BY w.rank, w.id
LIMIT sqlc.arg(max_rows)::int;
