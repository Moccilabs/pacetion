-- name: ListMembers :many
-- strpos compares literally, so % and _ in the search mean themselves. A closed account has no address.
SELECT m.id AS membership_id, u.id AS user_id, u.name, (CASE WHEN u.closed_at IS NULL THEN u.email ELSE '' END)::text AS email, u.title, u.timezone, m.role, m.version, m.created_at AS joined_at, u.last_active_at
FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND m.id > sqlc.arg(after)::uuid
  AND (sqlc.arg(role)::text = '' OR m.role = sqlc.arg(role)::text)
  AND (strpos(lower(u.name), lower(sqlc.arg(search)::text)) > 0 OR u.closed_at IS NULL AND strpos(u.email, lower(sqlc.arg(search)::text)) > 0)
ORDER BY m.id
LIMIT sqlc.arg(max_rows)::int;

-- name: CountMembers :one
SELECT count(*) FROM memberships WHERE workspace_id = @workspace_id;

-- name: ListProjects :many
-- The scope says which projects the actor may see, or manage when that is what they asked for.
SELECT p.id, p.name, p.identifier, p.visibility, p.lead_id, COALESCE(u.name, '') AS lead_name,
    COALESCE((SELECT max(e.created_at) FROM events e WHERE e.workspace_id = p.workspace_id AND e.project_id = p.id AND e.type NOT IN ('work_item.deleted', 'page.deleted') AND e.private_to IS NULL
        AND (e.other_project_id IS NULL OR sqlc.arg(all_projects)::boolean OR e.other_project_id = ANY (sqlc.arg(projects)::uuid[]))), p.created_at)::timestamptz AS updated_at,
    i.items::int AS item_count, i.done::int AS done_count
FROM projects p LEFT JOIN users u ON u.id = p.lead_id
CROSS JOIN LATERAL (
    -- Status by status, work_items_status_idx has everything that this counts.
    SELECT COALESCE(sum(c.items), 0) AS items, COALESCE(sum(c.items) FILTER (WHERE s.category = 'done'), 0) AS done
    FROM project_statuses s CROSS JOIN LATERAL (
        SELECT count(*) AS items FROM work_items w
        WHERE w.workspace_id = s.workspace_id AND w.project_id = s.project_id AND w.status_id = s.id AND w.archived_at IS NULL) c
    WHERE s.workspace_id = p.workspace_id AND s.project_id = p.id) i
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
SELECT p.id, p.identifier, p.name FROM projects p
WHERE p.workspace_id = @workspace_id AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
  AND (p.id::text = lower(sqlc.arg(ref)::text) OR EXISTS (
    SELECT FROM project_identifiers i
    WHERE i.workspace_id = p.workspace_id AND i.project_id = p.id AND i.identifier = upper(sqlc.arg(ref)::text)));

-- name: ListProjectMembers :many
SELECT pm.id AS project_member_id, u.id AS user_id, u.name, (CASE WHEN u.closed_at IS NULL THEN u.email ELSE '' END)::text AS email, m.role, (p.lead_id IS NOT DISTINCT FROM u.id)::boolean AS leads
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
    SELECT w.id, w.number, w.title, w.status_id, w.priority, w.assignee_id, w.assignee_text, w.due_date, w.estimate, w.parent_id, w.cycle_id, w.created_by, w.version,
        w.created_at, w.updated_at, COALESCE((CASE WHEN sqlc.arg(descending)::boolean THEN -1 ELSE 1 END * CASE sqlc.arg(sort)::text
            WHEN 'due_date' THEN w.due_date - DATE '2000-01-01'
            WHEN 'priority' THEN array_position(ARRAY['low', 'medium', 'high', 'urgent'], w.priority)
            WHEN 'created' THEN extract(epoch FROM w.created_at) * 1000000
            WHEN 'updated' THEN extract(epoch FROM w.updated_at) * 1000000
            WHEN 'number' THEN w.number
            WHEN 'status' THEN s.position
            WHEN 'estimate' THEN w.estimate
            WHEN 'cycle' THEN (SELECT y.starts_on - DATE '2000-01-01' FROM cycles y WHERE y.workspace_id = w.workspace_id AND y.id = w.cycle_id)
            WHEN 'assignee' THEN CASE WHEN COALESCE(w.assignee_id::text, w.assignee_text) IS NOT NULL THEN 0 END
            ELSE 0 END)::bigint, 9223372036854775807) AS number_key, -- those without a value come last
        COALESCE(CASE WHEN sqlc.arg(sort)::text NOT IN ('manual', 'title', 'assignee') THEN '' WHEN NOT sqlc.arg(descending)::boolean THEN t.key
            -- The same text in digits that count down, with an end that comes after all of them.
            ELSE translate(encode(convert_to(t.key, 'UTF8'), 'hex'), '0123456789abcdef', 'fedcba9876543210') || 'g' END, '') COLLATE "C" AS text_key
    FROM work_items w JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    CROSS JOIN LATERAL (SELECT CASE sqlc.arg(sort)::text WHEN 'manual' THEN w.rank WHEN 'title' THEN left(lower(w.title), 100)
        WHEN 'assignee' THEN left(lower(COALESCE((SELECT u.name FROM users u WHERE u.id = w.assignee_id), w.assignee_text)), 100) END AS key) t
    WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.archived_at IS NULL
      AND (sqlc.narg(only_parent)::uuid IS NULL OR w.parent_id = sqlc.narg(only_parent)::uuid)
      AND (sqlc.narg(only_status)::uuid IS NULL OR w.status_id = sqlc.narg(only_status)::uuid)
      AND (sqlc.narg(only_priority)::text IS NULL OR w.priority = sqlc.narg(only_priority)::text)
      AND (sqlc.narg(only_assignee)::uuid IS NULL OR w.assignee_id = sqlc.narg(only_assignee)::uuid)
      AND (NOT sqlc.arg(only_unassigned)::boolean OR w.assignee_id IS NULL)
      AND (sqlc.narg(only_cycle)::uuid IS NULL OR w.cycle_id = sqlc.narg(only_cycle)::uuid)
      AND (NOT sqlc.arg(only_no_cycle)::boolean OR w.cycle_id IS NULL)
      AND (cardinality(sqlc.arg(statuses)::uuid[]) = 0 OR w.status_id = ANY (sqlc.arg(statuses)::uuid[]))
      AND (cardinality(sqlc.arg(priorities)::text[]) = 0 OR w.priority = ANY (sqlc.arg(priorities)::text[]))
      AND (cardinality(sqlc.arg(assignees)::uuid[]) = 0 AND NOT sqlc.arg(unassigned)::boolean
        OR w.assignee_id = ANY (sqlc.arg(assignees)::uuid[]) OR sqlc.arg(unassigned)::boolean AND w.assignee_id IS NULL)
      AND (cardinality(sqlc.arg(cycles)::uuid[]) = 0 AND NOT sqlc.arg(no_cycle)::boolean
        OR w.cycle_id = ANY (sqlc.arg(cycles)::uuid[]) OR sqlc.arg(no_cycle)::boolean AND w.cycle_id IS NULL)
      AND (sqlc.narg(only_ids)::uuid[] IS NULL OR w.id = ANY (sqlc.narg(only_ids)::uuid[]))
      AND (cardinality(sqlc.arg(labels)::uuid[]) = 0 OR EXISTS (
        SELECT FROM work_item_labels f WHERE f.workspace_id = w.workspace_id AND f.work_item_id = w.id AND f.label_id = ANY (sqlc.arg(labels)::uuid[])))
      AND (cardinality(sqlc.arg(due)::text[]) = 0
        OR 'overdue' = ANY (sqlc.arg(due)::text[]) AND w.due_date < sqlc.arg(today)::date AND s.category <> 'done'
        OR 'this_week' = ANY (sqlc.arg(due)::text[]) AND w.due_date >= sqlc.arg(week_start)::date AND w.due_date < sqlc.arg(week_start)::date + 7
        OR 'none' = ANY (sqlc.arg(due)::text[]) AND w.due_date IS NULL)
      AND (sqlc.arg(completed)::boolean OR s.category <> 'done')
      AND (sqlc.arg(title)::text = '' OR strpos(lower(w.title), lower(sqlc.arg(title)::text)) > 0)
)
SELECT w.id, w.number, w.title, w.status_id, w.priority, w.assignee_id, w.assignee_text, w.due_date, w.estimate, w.parent_id, w.cycle_id, w.created_by, w.version,
    w.created_at, w.updated_at, w.number_key::bigint AS number_key, w.text_key::text AS text_key,
    COALESCE(a.name, '') AS assignee_name, COALESCE(c.name, '') AS creator_name,
    ARRAY(SELECT l.label_id FROM work_item_labels l
        WHERE l.workspace_id = @workspace_id AND l.work_item_id = w.id ORDER BY l.label_id)::uuid[] AS label_ids,
    (SELECT count(*) FROM work_item_comments k WHERE k.workspace_id = @workspace_id AND k.work_item_id = w.id)::int AS comment_count,
    (SELECT count(*) FROM work_items t WHERE t.workspace_id = @workspace_id AND t.project_id = @project_id AND t.parent_id = w.id
        AND t.archived_at IS NULL)::int AS sub_task_count,
    (SELECT count(*) FROM work_items t JOIN project_statuses ts ON ts.workspace_id = t.workspace_id AND ts.id = t.status_id
        WHERE t.workspace_id = @workspace_id AND t.project_id = @project_id AND t.parent_id = w.id
        AND t.archived_at IS NULL AND ts.category = 'done')::int AS done_sub_task_count
FROM sorted w LEFT JOIN users a ON a.id = w.assignee_id LEFT JOIN users c ON c.id = w.created_by
WHERE NOT sqlc.arg(has_cursor)::boolean
   OR (w.number_key, w.text_key, w.id) > (sqlc.arg(after_number)::bigint, sqlc.arg(after_text)::text COLLATE "C", sqlc.arg(after_id)::uuid)
ORDER BY w.number_key, w.text_key, w.id
LIMIT sqlc.arg(max_rows)::int;

-- name: GroupWorkItems :many
-- How many work items there are for each value of one field, in the order in which people
-- expect the values. Nobody is the last assignee. The active cycle is the first one, then come the
-- next ones, the completed ones and no cycle. Names are looked up after counting.
WITH counted AS (
    SELECT CASE sqlc.arg(group_by)::text WHEN 'status' THEN w.status_id WHEN 'label' THEN wl.label_id WHEN 'assignee' THEN w.assignee_id WHEN 'cycle' THEN w.cycle_id END AS id,
        CASE sqlc.arg(group_by)::text WHEN 'priority' THEN w.priority END AS priority, count(*)::int AS items, COALESCE(sum(w.estimate), 0)::int AS points
    FROM work_items w
    JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    LEFT JOIN work_item_labels wl ON sqlc.arg(group_by)::text = 'label' AND wl.workspace_id = w.workspace_id AND wl.work_item_id = w.id
    WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.archived_at IS NULL
      AND (cardinality(sqlc.arg(statuses)::uuid[]) = 0 OR w.status_id = ANY (sqlc.arg(statuses)::uuid[]))
      AND (cardinality(sqlc.arg(priorities)::text[]) = 0 OR w.priority = ANY (sqlc.arg(priorities)::text[]))
      AND (cardinality(sqlc.arg(assignees)::uuid[]) = 0 AND NOT sqlc.arg(unassigned)::boolean
        OR w.assignee_id = ANY (sqlc.arg(assignees)::uuid[]) OR sqlc.arg(unassigned)::boolean AND w.assignee_id IS NULL)
      AND (cardinality(sqlc.arg(cycles)::uuid[]) = 0 AND NOT sqlc.arg(no_cycle)::boolean
        OR w.cycle_id = ANY (sqlc.arg(cycles)::uuid[]) OR sqlc.arg(no_cycle)::boolean AND w.cycle_id IS NULL)
      AND (sqlc.narg(only_ids)::uuid[] IS NULL OR w.id = ANY (sqlc.narg(only_ids)::uuid[]))
      AND (cardinality(sqlc.arg(labels)::uuid[]) = 0 OR EXISTS (
        SELECT FROM work_item_labels f WHERE f.workspace_id = w.workspace_id AND f.work_item_id = w.id AND f.label_id = ANY (sqlc.arg(labels)::uuid[])))
      AND (cardinality(sqlc.arg(due)::text[]) = 0
        OR 'overdue' = ANY (sqlc.arg(due)::text[]) AND w.due_date < sqlc.arg(today)::date AND s.category <> 'done'
        OR 'this_week' = ANY (sqlc.arg(due)::text[]) AND w.due_date >= sqlc.arg(week_start)::date AND w.due_date < sqlc.arg(week_start)::date + 7
        OR 'none' = ANY (sqlc.arg(due)::text[]) AND w.due_date IS NULL)
      AND (sqlc.arg(completed)::boolean OR s.category <> 'done')
      AND (sqlc.arg(title)::text = '' OR strpos(lower(w.title), lower(sqlc.arg(title)::text)) > 0)
      AND (sqlc.arg(group_by)::text <> 'label' OR wl.label_id IS NOT NULL)
    GROUP BY 1, 2
)
SELECT COALESCE(c.priority, c.id::text, 'none')::text AS key, COALESCE(c.priority, s.name, l.name, u.name, y.name, '')::text AS name,
    CASE sqlc.arg(group_by)::text WHEN 'status' THEN s.position WHEN 'priority' THEN array_position(ARRAY['urgent', 'high', 'medium', 'low', 'none'], c.priority)
        WHEN 'assignee' THEN (c.id IS NULL)::int
        WHEN 'cycle' THEN CASE WHEN y.id IS NULL THEN 90000000 WHEN y.completed_at IS NOT NULL THEN 60000000 - (y.starts_on - DATE '2000-01-01')
            WHEN y.starts_on <= sqlc.arg(today)::date THEN y.starts_on - DATE '2000-01-01' ELSE 30000000 + (y.starts_on - DATE '2000-01-01') END
        ELSE 0 END::int AS place,
    c.items, c.points
FROM counted c
LEFT JOIN project_statuses s ON sqlc.arg(group_by)::text = 'status' AND s.workspace_id = @workspace_id AND s.id = c.id
LEFT JOIN labels l ON sqlc.arg(group_by)::text = 'label' AND l.workspace_id = @workspace_id AND l.id = c.id
LEFT JOIN users u ON sqlc.arg(group_by)::text = 'assignee' AND u.id = c.id
LEFT JOIN cycles y ON sqlc.arg(group_by)::text = 'cycle' AND y.workspace_id = @workspace_id AND y.id = c.id
ORDER BY 3, 2, 1;

-- name: CountWorkItems :one
SELECT count(*) FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id AND archived_at IS NULL;

-- name: ListPeopleWithEmail :many
-- Everyone who sees a project, like ListProjectPeople.
SELECT u.id, u.name, (CASE WHEN u.closed_at IS NULL THEN u.email ELSE '' END)::text AS email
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
SELECT u.name, (CASE WHEN u.closed_at IS NULL THEN u.email ELSE '' END)::text AS email, m.role, u.title, u.timezone, m.created_at AS joined_at
FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id
ORDER BY m.id;

-- name: ListLabelsToExport :many
SELECT name, label_group, description, color FROM labels WHERE workspace_id = @workspace_id ORDER BY label_group, lower(name);

-- name: ListWorkItemsToExport :many
-- The next work items of a project in the order that people chose.
SELECT w.id, w.rank, w.number, p.identifier, w.title, s.name AS status, w.priority, w.due_date, w.estimate, w.archived_at,
    COALESCE(w.assignee_text, CASE WHEN sqlc.arg(with_emails)::boolean AND u.closed_at IS NULL THEN u.email ELSE u.name END, '')::text AS assignee,
    COALESCE(d.plain_text, '') AS description, COALESCE(c.name, '') AS cycle,
    ARRAY(SELECT l.name FROM work_item_labels wl JOIN labels l ON l.workspace_id = wl.workspace_id AND l.id = wl.label_id
        WHERE wl.workspace_id = w.workspace_id AND wl.work_item_id = w.id ORDER BY l.label_group DESC, lower(l.name))::text[] AS labels
FROM work_items w
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
LEFT JOIN users u ON u.id = w.assignee_id
LEFT JOIN documents d ON d.workspace_id = w.workspace_id AND d.id = w.document_id
LEFT JOIN cycles c ON c.workspace_id = w.workspace_id AND c.id = w.cycle_id
WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND (sqlc.arg(with_archived)::boolean OR w.archived_at IS NULL)
  AND (w.rank, w.id) > (sqlc.arg(after_rank)::text COLLATE "C", sqlc.arg(after_id)::uuid)
ORDER BY w.rank, w.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListCyclesToExport :many
-- Of completed cycles, the result has the lead. They end on a day where the workspace is.
SELECT c.id, c.name, c.description, c.starts_on, c.ends_on, COALESCE(l.name, '') AS lead, (c.completed_at AT TIME ZONE ws.timezone)::date AS completed_on,
    COALESCE(b.name, '') AS completer, COALESCE(c.result - 'burndown', '{}')::jsonb AS result
FROM cycles c JOIN workspaces ws ON ws.id = c.workspace_id LEFT JOIN users l ON l.id = c.lead_id LEFT JOIN users b ON b.id = c.completed_by
WHERE c.workspace_id = @workspace_id AND c.project_id = @project_id
ORDER BY c.starts_on, c.id;

-- name: ListCommentsToExport :many
-- The next comments of a project, the oldest first. Mentions have the names that people have now.
SELECT c.id, p.identifier, w.number, COALESCE(u.name, '') AS author, c.created_at, c.edited_at, c.body,
    COALESCE((SELECT jsonb_object_agg(m.user_id, person.name) FROM work_item_comment_mentions m JOIN users person ON person.id = m.user_id
        WHERE m.workspace_id = c.workspace_id AND m.comment_id = c.id), '{}')::jsonb AS mentions
FROM work_item_comments c
JOIN work_items w ON w.workspace_id = c.workspace_id AND w.id = c.work_item_id
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
LEFT JOIN users u ON u.id = c.created_by
WHERE c.workspace_id = @workspace_id AND w.project_id = @project_id AND c.id > sqlc.arg(after)::uuid
ORDER BY c.id
LIMIT sqlc.arg(max_rows)::int;

-- name: FindWorkItem :one
-- ref is an ID, or a code with any identifier that the project has or had. Archived ones are
-- found too, as long as they can be restored.
SELECT w.id, w.project_id, p.identifier, p.name AS project_name, w.number, w.title, w.status_id, w.priority, w.assignee_id, w.assignee_text, w.due_date,
    w.estimate, w.parent_id, w.cycle_id, w.created_by, w.version, w.created_at, w.document_id,
    GREATEST(w.updated_at, COALESCE(d.updated_at, w.updated_at))::timestamptz AS updated_at, w.archived_at,
    COALESCE(a.name, '') AS assignee_name, COALESCE(c.name, '') AS creator_name,
    ARRAY(SELECT l.label_id FROM work_item_labels l
        WHERE l.workspace_id = w.workspace_id AND l.work_item_id = w.id ORDER BY l.label_id)::uuid[] AS label_ids,
    (SELECT count(*) FROM work_item_comments k WHERE k.workspace_id = w.workspace_id AND k.work_item_id = w.id)::int AS comment_count,
    (SELECT count(*) FROM work_items t WHERE t.workspace_id = w.workspace_id AND t.project_id = w.project_id AND t.parent_id = w.id
        AND t.archived_at IS NULL)::int AS sub_task_count,
    (SELECT count(*) FROM work_items t JOIN project_statuses ts ON ts.workspace_id = t.workspace_id AND ts.id = t.status_id
        WHERE t.workspace_id = w.workspace_id AND t.project_id = w.project_id AND t.parent_id = w.id
        AND t.archived_at IS NULL AND ts.category = 'done')::int AS done_sub_task_count
FROM work_items w
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
LEFT JOIN documents d ON d.workspace_id = w.workspace_id AND d.id = w.document_id
LEFT JOIN users a ON a.id = w.assignee_id LEFT JOIN users c ON c.id = w.created_by
WHERE w.workspace_id = @workspace_id AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
  AND (w.archived_at IS NULL OR w.archived_at > now() - INTERVAL '90 days')
  AND (w.id = sqlc.narg(id)::uuid OR w.number = sqlc.arg(number)::int AND EXISTS (
    SELECT FROM project_identifiers i
    WHERE i.workspace_id = p.workspace_id AND i.project_id = p.id AND i.identifier = upper(sqlc.arg(identifier)::text)));

-- name: ListWorkItemRefs :many
-- What to call work items that something else names. Those that the actor may not see are missing,
-- and so are those that were archived too long ago to be restored.
SELECT w.id, p.identifier, w.number, w.title, w.archived_at, s.name AS status_name, s.color AS status_color, s.category AS status_category
FROM work_items w
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
WHERE w.workspace_id = @workspace_id AND w.id = ANY (sqlc.arg(ids)::uuid[]) AND p.archived_at IS NULL
  AND (w.archived_at IS NULL OR w.archived_at > now() - INTERVAL '90 days')
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]));

-- name: ListReferredItems :many
-- The same with who has them, for the links in a text.
SELECT w.id, p.identifier, w.number, w.title, w.archived_at, s.name AS status_name, s.color AS status_color, s.category AS status_category,
    w.assignee_id, COALESCE(u.name, '') AS assignee_name
FROM work_items w
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
LEFT JOIN users u ON u.id = w.assignee_id
WHERE w.workspace_id = @workspace_id AND w.id = ANY (sqlc.arg(ids)::uuid[]) AND p.archived_at IS NULL
  AND (w.archived_at IS NULL OR w.archived_at > now() - INTERVAL '90 days')
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]));

-- name: ListReferredPeople :many
-- What to call the people in a text, and whether they see its project now. Of those who have left, it
-- only knows the ones who were mentioned there while they could see it: anybody can write an ID.
SELECT u.id, u.name, COALESCE(m.id IS NOT NULL AND (m.role = ANY (sqlc.arg(all_roles)::text[]) OR p.visibility = 'workspace' AND m.role = ANY (sqlc.arg(open_roles)::text[])
    OR p.lead_id = u.id OR EXISTS (
      SELECT FROM project_members pm WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = u.id)), false)::boolean AS has_access
FROM projects p
JOIN users u ON u.id = ANY (sqlc.arg(ids)::uuid[])
LEFT JOIN memberships m ON m.workspace_id = p.workspace_id AND m.user_id = u.id
WHERE p.workspace_id = @workspace_id AND p.id = @project_id
  AND (m.id IS NOT NULL OR EXISTS (SELECT FROM page_mentions k WHERE k.workspace_id = p.workspace_id AND k.page_id = sqlc.arg(owner_id)::uuid AND k.user_id = u.id));

-- name: FindTextOwner :one
-- The project of a page or a work item whose text somebody reads, if they may see it. An archived
-- project can still be read.
SELECT o.project_id FROM (
    SELECT g.project_id FROM pages g WHERE sqlc.arg(owner_type)::text = 'page' AND g.workspace_id = @workspace_id AND g.id = sqlc.arg(owner_id)::uuid AND g.archived_at IS NULL
    UNION ALL
    SELECT w.project_id FROM work_items w WHERE sqlc.arg(owner_type)::text = 'work_item' AND w.workspace_id = @workspace_id AND w.id = sqlc.arg(owner_id)::uuid
      AND (w.archived_at IS NULL OR w.archived_at > now() - INTERVAL '90 days')) o
JOIN projects p ON p.workspace_id = @workspace_id AND p.id = o.project_id
WHERE (p.archived_at IS NULL OR p.archived_at > now() - INTERVAL '90 days')
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]) OR p.archived_at IS NOT NULL AND p.lead_id = sqlc.arg(user_id)::uuid);

-- name: ListDocs :many
-- The pages of all projects that somebody sees, the latest change of a title or a text first.
SELECT g.id, g.title, g.created_by, COALESCE(u.name, '') AS author_name, p.id AS project_id, p.name AS project_name, p.identifier, t.edited_at::timestamptz AS edited_at
FROM pages g
JOIN projects p ON p.workspace_id = g.workspace_id AND p.id = g.project_id
JOIN documents d ON d.workspace_id = g.workspace_id AND d.id = g.document_id
LEFT JOIN users u ON u.id = g.created_by
CROSS JOIN LATERAL (SELECT GREATEST(g.updated_at, CASE WHEN d.updated_by IS NOT NULL THEN d.updated_at END) AS edited_at) t
WHERE g.workspace_id = @workspace_id AND g.archived_at IS NULL AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
  AND (NOT sqlc.arg(has_cursor)::boolean OR (t.edited_at, g.id) < (sqlc.arg(before_time)::timestamptz, sqlc.arg(before_id)::uuid))
ORDER BY t.edited_at DESC, g.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: CountDocs :one
SELECT count(*) FROM pages g JOIN projects p ON p.workspace_id = g.workspace_id AND p.id = g.project_id
WHERE g.workspace_id = @workspace_id AND g.archived_at IS NULL AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]));

-- name: ListRecentDocs :many
-- What somebody opened last, as far as they still see it.
SELECT g.id, g.title, p.id AS project_id, p.name AS project_name, p.identifier, v.opened_at
FROM page_visits v
JOIN pages g ON g.workspace_id = v.workspace_id AND g.id = v.page_id
JOIN projects p ON p.workspace_id = g.workspace_id AND p.id = g.project_id
WHERE v.workspace_id = @workspace_id AND v.user_id = @user_id AND g.archived_at IS NULL AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
ORDER BY v.opened_at DESC, g.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ListPagesToExport :many
-- Without archived ones: the JSON files have those.
SELECT g.id, g.project_id, p.identifier, p.name AS project_name, g.parent_id, g.title, g.document_id, g.created_at, COALESCE(a.name, '') AS author_name, d.schema_version,
    GREATEST(g.updated_at, CASE WHEN d.updated_by IS NOT NULL THEN d.updated_at END)::timestamptz AS edited_at
FROM pages g
JOIN projects p ON p.workspace_id = g.workspace_id AND p.id = g.project_id
JOIN documents d ON d.workspace_id = g.workspace_id AND d.id = g.document_id
LEFT JOIN users a ON a.id = g.created_by
WHERE g.workspace_id = @workspace_id AND g.archived_at IS NULL
ORDER BY p.identifier, g.id;

-- name: GetText :one
SELECT content FROM documents WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListPersonNames :many
-- Only of people whose IDs the workspace has anyway. A text can have any other ID in it.
SELECT u.id, u.name FROM users u
WHERE u.id = ANY (sqlc.arg(ids)::uuid[])
  AND (EXISTS (SELECT FROM memberships m WHERE m.workspace_id = @workspace_id AND m.user_id = u.id)
    OR EXISTS (SELECT FROM page_mentions n WHERE n.workspace_id = @workspace_id AND n.user_id = u.id));

-- name: ListItemNames :many
SELECT w.id, p.identifier, w.number, w.title FROM work_items w JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
WHERE w.workspace_id = @workspace_id AND w.id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListFileNames :many
SELECT id, name FROM files WHERE workspace_id = @workspace_id AND state = 'ready' AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListLinkedWorkItems :many
SELECT w.id, p.identifier, w.number, w.title, s.name AS status_name, s.color AS status_color, s.category AS status_category
FROM (
    SELECT l.second_id AS id FROM work_item_links l WHERE l.workspace_id = @workspace_id AND l.first_id = @work_item_id
    UNION ALL
    SELECT l.first_id FROM work_item_links l WHERE l.workspace_id = @workspace_id AND l.second_id = @work_item_id) o
JOIN work_items w ON w.workspace_id = @workspace_id AND w.id = o.id
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
WHERE w.archived_at IS NULL AND p.archived_at IS NULL AND w.id > sqlc.arg(after)::uuid
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
ORDER BY w.id
LIMIT sqlc.arg(max_rows)::int;

-- name: FindCodes :many
-- The work items whose code begins with this identifier and these digits, or without an identifier
-- those with exactly this number. The one with exactly this number comes first. A project is found
-- by all identifiers that it has or had.
SELECT w.id, p.identifier, w.number, w.title, s.name AS status_name, s.color AS status_color, s.category AS status_category
FROM (
    -- In two parts, so that both can use the index on projects and numbers.
    SELECT n.id FROM projects a JOIN work_items n ON n.workspace_id = a.workspace_id AND n.project_id = a.id
    WHERE a.workspace_id = @workspace_id AND sqlc.arg(identifier)::text = '' AND n.number = sqlc.arg(number)::int
    UNION ALL
    SELECT c.id FROM project_identifiers i JOIN work_items c ON c.workspace_id = i.workspace_id AND c.project_id = i.project_id
    WHERE i.workspace_id = @workspace_id AND i.identifier = upper(sqlc.arg(identifier)::text) AND starts_with(c.number::text, sqlc.arg(digits)::text)) f
JOIN work_items w ON w.workspace_id = @workspace_id AND w.id = f.id
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
WHERE w.archived_at IS NULL AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
ORDER BY w.number = sqlc.arg(number)::int DESC, w.updated_at DESC, w.id
LIMIT sqlc.arg(max_rows)::int;

-- name: FindWords :many
-- The work items with all these words, the best first, and the text that has them.
SELECT w.id, p.identifier, w.number, w.title, s.name AS status_name, s.color AS status_color, s.category AS status_category,
    f.found_in::text AS found_in,
    (CASE WHEN f.found_in = 'description' THEN COALESCE(d.plain_text, '') ELSE '' END)::text AS description,
    c.id AS comment_id, COALESCE(c.body, '') AS comment
FROM search_work_items(sqlc.arg(words)::text, sqlc.arg(all_projects)::boolean, sqlc.arg(projects)::uuid[], sqlc.arg(max_rows)::int) WITH ORDINALITY AS f (work_item_id, found_in, comment_id, place)
JOIN work_items w ON w.workspace_id = @workspace_id AND w.id = f.work_item_id
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
LEFT JOIN documents d ON d.workspace_id = w.workspace_id AND d.id = w.document_id
LEFT JOIN work_item_comments c ON c.workspace_id = w.workspace_id AND c.id = f.comment_id
WHERE sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[])
ORDER BY f.place;

-- name: PlaceWorkItem :one
-- Where a work item is in a list with groups, and which ones are next to it. The filters are the
-- same as in ListWorkItems, the groups have the order of GroupWorkItems. The work item itself
-- counts as one of the list even if the filters leave it out, so that the others keep their place.
WITH listed AS (
    SELECT w.id, w.number, (
          (cardinality(sqlc.arg(statuses)::uuid[]) = 0 OR w.status_id = ANY (sqlc.arg(statuses)::uuid[]))
          AND (cardinality(sqlc.arg(priorities)::text[]) = 0 OR w.priority = ANY (sqlc.arg(priorities)::text[]))
          AND (cardinality(sqlc.arg(assignees)::uuid[]) = 0 AND NOT sqlc.arg(unassigned)::boolean
            OR COALESCE(w.assignee_id = ANY (sqlc.arg(assignees)::uuid[]), false) OR sqlc.arg(unassigned)::boolean AND w.assignee_id IS NULL)
          AND (cardinality(sqlc.arg(cycles)::uuid[]) = 0 AND NOT sqlc.arg(no_cycle)::boolean
            OR COALESCE(w.cycle_id = ANY (sqlc.arg(cycles)::uuid[]), false) OR sqlc.arg(no_cycle)::boolean AND w.cycle_id IS NULL)
          AND (sqlc.narg(only_ids)::uuid[] IS NULL OR w.id = ANY (sqlc.narg(only_ids)::uuid[]))
          AND (cardinality(sqlc.arg(labels)::uuid[]) = 0 OR EXISTS (
            SELECT FROM work_item_labels f WHERE f.workspace_id = w.workspace_id AND f.work_item_id = w.id AND f.label_id = ANY (sqlc.arg(labels)::uuid[])))
          AND (cardinality(sqlc.arg(due)::text[]) = 0
            OR 'overdue' = ANY (sqlc.arg(due)::text[]) AND COALESCE(w.due_date < sqlc.arg(today)::date, false) AND s.category <> 'done'
            OR 'this_week' = ANY (sqlc.arg(due)::text[]) AND COALESCE(w.due_date >= sqlc.arg(week_start)::date AND w.due_date < sqlc.arg(week_start)::date + 7, false)
            OR 'none' = ANY (sqlc.arg(due)::text[]) AND w.due_date IS NULL)
          AND (sqlc.arg(completed)::boolean OR s.category <> 'done')
          AND (sqlc.arg(title)::text = '' OR strpos(lower(w.title), lower(sqlc.arg(title)::text)) > 0)
        ) AS matches,
        CASE sqlc.arg(group_by)::text WHEN 'status' THEN s.position
            WHEN 'priority' THEN array_position(ARRAY['urgent', 'high', 'medium', 'low', 'none'], w.priority)
            WHEN 'assignee' THEN (w.assignee_id IS NULL)::int
            WHEN 'cycle' THEN CASE WHEN y.id IS NULL THEN 90000000 WHEN y.completed_at IS NOT NULL THEN 60000000 - (y.starts_on - DATE '2000-01-01')
                WHEN y.starts_on <= sqlc.arg(today)::date THEN y.starts_on - DATE '2000-01-01' ELSE 30000000 + (y.starts_on - DATE '2000-01-01') END
            ELSE 0 END AS group_place,
        CASE sqlc.arg(group_by)::text WHEN 'assignee' THEN COALESCE(u.name, '') WHEN 'status' THEN s.name WHEN 'cycle' THEN COALESCE(y.name, '') ELSE '' END AS group_name,
        CASE sqlc.arg(group_by)::text WHEN 'assignee' THEN COALESCE(w.assignee_id::text, 'none') WHEN 'cycle' THEN COALESCE(w.cycle_id::text, 'none') ELSE '' END AS group_key,
        COALESCE((CASE WHEN sqlc.arg(descending)::boolean THEN -1 ELSE 1 END * CASE sqlc.arg(sort)::text
            WHEN 'due_date' THEN w.due_date - DATE '2000-01-01'
            WHEN 'priority' THEN array_position(ARRAY['low', 'medium', 'high', 'urgent'], w.priority)
            WHEN 'created' THEN extract(epoch FROM w.created_at) * 1000000
            WHEN 'updated' THEN extract(epoch FROM w.updated_at) * 1000000
            WHEN 'number' THEN w.number
            WHEN 'status' THEN s.position
            WHEN 'estimate' THEN w.estimate
            WHEN 'cycle' THEN y.starts_on - DATE '2000-01-01'
            WHEN 'assignee' THEN CASE WHEN COALESCE(w.assignee_id::text, w.assignee_text) IS NOT NULL THEN 0 END
            ELSE 0 END)::bigint, 9223372036854775807) AS number_key, -- those without a value come last
        COALESCE(CASE WHEN sqlc.arg(sort)::text NOT IN ('manual', 'title', 'assignee') THEN '' WHEN NOT sqlc.arg(descending)::boolean THEN t.key
            -- The same text in digits that count down, with an end that comes after all of them.
            ELSE translate(encode(convert_to(t.key, 'UTF8'), 'hex'), '0123456789abcdef', 'fedcba9876543210') || 'g' END, '') COLLATE "C" AS text_key
    FROM work_items w
    JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    LEFT JOIN users u ON u.id = w.assignee_id
    LEFT JOIN cycles y ON y.workspace_id = w.workspace_id AND y.id = w.cycle_id
    CROSS JOIN LATERAL (SELECT CASE sqlc.arg(sort)::text WHEN 'manual' THEN w.rank WHEN 'title' THEN left(lower(w.title), 100)
        WHEN 'assignee' THEN left(lower(COALESCE(u.name, w.assignee_text)), 100) END AS key) t
    WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.archived_at IS NULL
), me AS (
    SELECT * FROM listed WHERE id = sqlc.arg(work_item_id)::uuid
)
-- Comparing every row with one is much less work than sorting them all.
SELECT m.matches::boolean AS matches,
    (SELECT count(*) FROM listed l WHERE l.matches AND (l.group_place, l.group_name, l.group_key, l.number_key, l.text_key, l.id) <= (m.group_place, m.group_name, m.group_key, m.number_key, m.text_key, m.id))::int AS place,
    COALESCE((SELECT l.number FROM listed l WHERE l.matches AND (l.group_place, l.group_name, l.group_key, l.number_key, l.text_key, l.id) < (m.group_place, m.group_name, m.group_key, m.number_key, m.text_key, m.id)
        ORDER BY l.group_place DESC, l.group_name DESC, l.group_key DESC, l.number_key DESC, l.text_key DESC, l.id DESC LIMIT 1), 0)::int AS previous,
    COALESCE((SELECT l.number FROM listed l WHERE l.matches AND (l.group_place, l.group_name, l.group_key, l.number_key, l.text_key, l.id) > (m.group_place, m.group_name, m.group_key, m.number_key, m.text_key, m.id)
        ORDER BY l.group_place, l.group_name, l.group_key, l.number_key, l.text_key, l.id LIMIT 1), 0)::int AS next,
    (SELECT count(*) FROM listed l WHERE l.matches)::int AS total
FROM me m;

-- name: ListPullRequests :many
-- Those that name one work item, the last changed first.
SELECT p.id, p.number, p.title, p.state, p.author, p.url, p.github_updated_at, r.full_name, l.completes
FROM github_pull_request_links l
JOIN github_pull_requests p ON p.workspace_id = l.workspace_id AND p.id = l.pull_request_id
JOIN github_repositories r ON r.workspace_id = p.workspace_id AND r.id = p.repository_id
WHERE l.workspace_id = @workspace_id AND l.work_item_id = @work_item_id
  AND (sqlc.narg(after)::uuid IS NULL OR (p.github_updated_at, p.id) < (
    SELECT a.github_updated_at, a.id FROM github_pull_requests a WHERE a.workspace_id = @workspace_id AND a.id = sqlc.narg(after)))
ORDER BY p.github_updated_at DESC, p.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ListActivity :many
-- Comments and events of one work item, the latest first. Entries that name another work item
-- are missing when the actor may not see that one, and so are changes of the order only. Several
-- saves of the description by one person count as the last of them, as long as there are less
-- than ten minutes between them.
WITH entries AS (
    SELECT c.id, 'comment' AS type, c.created_at, c.created_by AS actor_id, false AS imported, NULL::uuid AS cause_id, NULL::text AS integration, '{}'::jsonb AS changes, c.body, c.version, c.edited_at
    FROM work_item_comments c
    WHERE c.workspace_id = @workspace_id AND c.work_item_id = @work_item_id AND sqlc.arg(comments)::boolean
    UNION ALL
    SELECT e.id, e.type, e.created_at, e.actor_id, e.import_id IS NOT NULL, e.cause_id, e.integration, e.changes, '', 0, NULL
    FROM events e
    WHERE e.workspace_id = @workspace_id AND e.subject_id = @work_item_id AND sqlc.arg(history)::boolean AND e.type = ANY (sqlc.arg(types)::text[])
      AND (e.other_project_id IS NULL OR sqlc.arg(all_projects)::boolean OR e.other_project_id = ANY (sqlc.arg(projects)::uuid[]))
      AND (e.type <> 'work_item.updated' OR e.changes - 'rank' <> '{}'::jsonb)
      AND (NOT e.changes ? 'work_item_id' OR EXISTS (
        SELECT FROM work_items w JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
        WHERE w.workspace_id = e.workspace_id AND w.id = COALESCE(e.changes -> 'work_item_id' ->> 'new', e.changes -> 'work_item_id' ->> 'old')::uuid
          AND (w.archived_at IS NULL OR w.archived_at > now() - INTERVAL '90 days')
          AND p.archived_at IS NULL AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))))
      AND (e.type <> 'document.updated' OR NOT EXISTS (
        SELECT FROM events later
        WHERE later.workspace_id = e.workspace_id AND later.subject_id = e.subject_id AND later.type = e.type AND later.actor_id = e.actor_id
          AND later.id > e.id AND later.created_at < e.created_at + INTERVAL '10 minutes'))
)
SELECT n.id, n.type::text AS type, n.created_at, n.actor_id, COALESCE(u.name, '') AS actor_name, n.imported::boolean AS imported, n.changes, n.body::text AS body,
    n.version::int AS version, n.edited_at, COALESCE(cause.type, '')::text AS cause, COALESCE(n.integration, '')::text AS integration
FROM entries n LEFT JOIN users u ON u.id = n.actor_id LEFT JOIN events cause ON cause.workspace_id = @workspace_id AND cause.id = n.cause_id
WHERE NOT sqlc.arg(has_cursor)::boolean OR (n.created_at, n.id) < (sqlc.arg(before_time)::timestamptz, sqlc.arg(before_id)::uuid)
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ListCommentMentions :many
SELECT m.comment_id, u.id AS user_id, u.name
FROM work_item_comment_mentions m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND m.comment_id = ANY (sqlc.arg(comment_ids)::uuid[])
ORDER BY m.comment_id, u.id;

-- name: ListAttachments :many
-- Those of the work item itself. Files in comments come with the comments.
SELECT f.id, f.name, f.size, f.content_type, f.created_by, COALESCE(u.name, '') AS uploader_name, f.created_at
FROM work_item_attachments a
JOIN files f ON f.workspace_id = a.workspace_id AND f.id = a.file_id
LEFT JOIN users u ON u.id = f.created_by
WHERE a.workspace_id = @workspace_id AND a.work_item_id = @work_item_id AND a.comment_id IS NULL AND a.file_id > sqlc.arg(after)::uuid
ORDER BY a.file_id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListCommentAttachments :many
SELECT a.comment_id::uuid AS comment_id, f.id, f.name, f.size, f.content_type, f.created_by, COALESCE(u.name, '') AS uploader_name, f.created_at
FROM work_item_attachments a
JOIN files f ON f.workspace_id = a.workspace_id AND f.id = a.file_id
LEFT JOIN users u ON u.id = f.created_by
WHERE a.workspace_id = @workspace_id AND a.comment_id = ANY (sqlc.arg(comment_ids)::uuid[])
ORDER BY a.file_id;

-- name: ListPictures :many
-- The people in the workspace who have a picture. Those who may not see all members find only
-- themselves and the people of the projects that they see, with the same rules as ListProjectPeople.
SELECT u.id AS user_id, u.picture_id::uuid AS picture_id
FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.workspace_id = @workspace_id AND u.picture_id IS NOT NULL AND u.id > sqlc.arg(after)::uuid
  AND (sqlc.narg(only)::uuid IS NULL OR u.picture_id = sqlc.narg(only)::uuid)
  AND (sqlc.arg(everyone)::boolean OR u.id = sqlc.arg(self)::uuid OR EXISTS (
    SELECT FROM projects p
    WHERE p.workspace_id = m.workspace_id AND p.archived_at IS NULL AND p.id = ANY (sqlc.arg(projects)::uuid[])
      AND (m.role = ANY (sqlc.arg(all_roles)::text[]) OR p.visibility = 'workspace' AND m.role = ANY (sqlc.arg(open_roles)::text[])
        OR p.lead_id = u.id OR EXISTS (
          SELECT FROM project_members pm WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = u.id))))
ORDER BY u.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListNames :many
-- The present names of statuses, labels, people and cycles. Events from before names were stored in them
-- need these.
SELECT s.id, s.name FROM project_statuses s WHERE s.workspace_id = @workspace_id AND s.id = ANY (sqlc.arg(ids)::uuid[])
UNION ALL
SELECT l.id, l.name FROM labels l WHERE l.workspace_id = @workspace_id AND l.id = ANY (sqlc.arg(ids)::uuid[])
UNION ALL
SELECT u.id, u.name FROM users u WHERE u.id = ANY (sqlc.arg(ids)::uuid[])
UNION ALL
SELECT c.id, c.name FROM cycles c WHERE c.workspace_id = @workspace_id AND c.id = ANY (sqlc.arg(ids)::uuid[]);

-- name: CountProgress :one
-- Every work item counts once: a late one only as overdue. today is the day where the reader is.
SELECT count(*)::int AS total,
    count(*) FILTER (WHERE i.category = 'done')::int AS completed,
    count(*) FILTER (WHERE i.category <> 'done' AND i.late)::int AS overdue,
    count(*) FILTER (WHERE i.category = 'in_progress' AND NOT i.late)::int AS in_progress,
    count(*) FILTER (WHERE i.category = 'open' AND NOT i.late)::int AS not_started
FROM (
    SELECT s.category, COALESCE(w.due_date < sqlc.arg(today)::date, false) AS late
    FROM work_items w JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.archived_at IS NULL) i;

-- name: GetTimezones :one
SELECT u.timezone AS of_user, w.timezone AS of_workspace FROM users u, workspaces w WHERE u.id = @user_id AND w.id = @workspace_id;

-- name: ListTeam :many
-- The same people as in ListProjectPeople, the lead first.
SELECT u.id AS user_id, u.name, u.title, (p.lead_id IS NOT DISTINCT FROM u.id)::boolean AS leads, (count(*) OVER ())::int AS total
FROM projects p
JOIN memberships m ON m.workspace_id = p.workspace_id
JOIN users u ON u.id = m.user_id
WHERE p.workspace_id = @workspace_id AND p.id = @project_id
  AND (m.role = ANY (sqlc.arg(all_roles)::text[]) OR p.visibility = 'workspace' AND m.role = ANY (sqlc.arg(open_roles)::text[])
    OR p.lead_id = u.id OR EXISTS (
      SELECT FROM project_members pm WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = u.id))
ORDER BY leads DESC, m.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListArchivedLeads :many
-- The archived projects that someone leads.
SELECT id FROM projects WHERE workspace_id = @workspace_id AND archived_at IS NOT NULL AND lead_id = sqlc.arg(user_id)::uuid;

-- name: ListArchive :many
-- What can still be restored, the latest first. Work items of an archived project are missing:
-- the project stands for them. Whoever archived something is the actor of its last such event.
SELECT a.kind::text AS kind, a.id, a.project_id, a.identifier, a.number::int AS number, a.title, a.created_by, a.archived_at::timestamptz AS archived_at,
    e.actor_id, COALESCE(u.name, '') AS actor_name
FROM (
    SELECT 'project' AS kind, p.id, p.id AS project_id, p.identifier, 0 AS number, p.name AS title, NULL::uuid AS created_by, p.archived_at
    FROM projects p
    WHERE p.workspace_id = @workspace_id AND sqlc.arg(with_projects)::boolean AND p.archived_at > now() - INTERVAL '90 days'
      AND (sqlc.arg(all_managed)::boolean OR p.id = ANY (sqlc.arg(managed)::uuid[]))
    UNION ALL
    SELECT 'work_item', w.id, p.id, p.identifier, w.number, w.title, w.created_by, w.archived_at
    FROM work_items w JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
    WHERE w.workspace_id = @workspace_id AND sqlc.arg(with_items)::boolean AND w.archived_at > now() - INTERVAL '90 days' AND p.archived_at IS NULL
      AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
    UNION ALL
    -- Those that were archived with another page come back with it.
    SELECT 'page', g.id, p.id, p.identifier, 0, g.title, NULL, g.archived_at
    FROM pages g JOIN projects p ON p.workspace_id = g.workspace_id AND p.id = g.project_id
    WHERE g.workspace_id = @workspace_id AND sqlc.arg(with_pages)::boolean AND g.archived_with = g.id AND g.archived_at > now() - INTERVAL '90 days' AND p.archived_at IS NULL
      AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
) a
LEFT JOIN LATERAL (
    SELECT v.actor_id FROM events v
    WHERE v.workspace_id = @workspace_id AND v.subject_id = a.id AND v.type = a.kind || '.archived'
    ORDER BY v.id DESC LIMIT 1) e ON true
LEFT JOIN users u ON u.id = e.actor_id
WHERE NOT sqlc.arg(has_cursor)::boolean OR (a.archived_at, a.id) < (sqlc.arg(before_time)::timestamptz, sqlc.arg(before_id)::uuid)
ORDER BY a.archived_at DESC, a.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: CountArchive :one
SELECT (SELECT count(*) FROM projects p
        WHERE p.workspace_id = @workspace_id AND p.archived_at > now() - INTERVAL '90 days'
          AND (sqlc.arg(all_managed)::boolean OR p.id = ANY (sqlc.arg(managed)::uuid[])))::int AS projects,
    (SELECT count(*) FROM work_items w JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
        WHERE w.workspace_id = @workspace_id AND w.archived_at > now() - INTERVAL '90 days' AND p.archived_at IS NULL
          AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[])))::int AS work_items,
    (SELECT count(*) FROM pages g JOIN projects p ON p.workspace_id = g.workspace_id AND p.id = g.project_id
        WHERE g.workspace_id = @workspace_id AND g.archived_with = g.id AND g.archived_at > now() - INTERVAL '90 days' AND p.archived_at IS NULL
          AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[])))::int AS pages;

-- name: ListWorkspacesInUse :many
-- Works outside of workspaces.
SELECT id, name, slug FROM workspaces WHERE created_at < sqlc.arg(until)::timestamptz AND archived_at IS NULL ORDER BY lower(name), slug;

-- name: ListRolesNow :many
SELECT user_id, role FROM memberships WHERE workspace_id = @workspace_id;

-- name: ListRoleChangesSince :many
-- The latest first, so that whoever goes through them ends with the roles that people had then.
SELECT subject_id AS user_id, type, COALESCE(changes -> 'role' ->> 'old', '')::text AS old_role FROM events
WHERE workspace_id = @workspace_id AND created_at >= sqlc.arg(since)::timestamptz AND type IN ('member.joined', 'member.role_changed', 'member.removed')
ORDER BY id DESC;

-- name: ListActiveUsers :many
-- Whoever created or changed a work item, its description or a comment.
SELECT DISTINCT actor_id::uuid AS user_id FROM events
WHERE workspace_id = @workspace_id AND created_at >= sqlc.arg(since)::timestamptz AND created_at < sqlc.arg(until)::timestamptz
  AND subject_type = 'work_item' AND actor_id IS NOT NULL;

-- name: ListNotifications :many
-- One page of the inbox of one person, the latest first, or only some notifications of theirs,
-- which may be done or snoozed. Those of projects that they do not see are missing, and unless they
-- are for another channel, also those that somebody does not want in the inbox. Each channel has a
-- reason of its own.
SELECT n.id, why.reason::text AS reason, n.due_date AS reminds_of, n.in_app, n.shown_at, n.read_at, n.done_at, n.snoozed_until, n.project_id, n.work_item_id, n.cycle_id, n.page_id, n.actor_id, COALESCE(a.name, '') AS actor_name,
    g.title AS page_title, g.archived_at AS page_archived_at,
    p.identifier, w.number, w.title, w.priority, w.due_date, w.archived_at, c.id AS comment_id, COALESCE(c.body, '') AS comment,
    COALESCE(first.changes, '{}')::jsonb AS first_changes, COALESCE(last.changes, '{}')::jsonb AS last_changes, COALESCE(s.category = 'done', false)::boolean AS completed, COALESCE(last.integration, '')::text AS integration,
    cy.name AS cycle_name, (cy.completed_at IS NOT NULL)::boolean AS cycle_completed,
    (SELECT count(*) FROM work_items o JOIN project_statuses os ON os.workspace_id = o.workspace_id AND os.id = o.status_id
        WHERE o.workspace_id = cy.workspace_id AND o.project_id = cy.project_id AND o.cycle_id = cy.id AND o.assignee_id = n.user_id AND o.archived_at IS NULL AND os.category <> 'done')::int AS open_count,
    COALESCE((SELECT CASE e.type WHEN 'cycle.deleted' THEN e.changes -> 'name' ->> 'old' ELSE e.changes -> 'code' ->> 'old' END FROM events e
        WHERE w.id IS NULL AND cy.id IS NULL AND e.workspace_id = n.workspace_id AND e.subject_id = COALESCE(n.work_item_id, n.cycle_id)
          AND e.type IN ('work_item.deleted', 'cycle.deleted') LIMIT 1), '')::text AS old_code
FROM notifications n
CROSS JOIN LATERAL (SELECT CASE sqlc.arg(channel)::text WHEN 'email' THEN COALESCE(n.email_reason, n.reason) WHEN 'slack' THEN COALESCE(n.slack_reason, n.reason) ELSE n.reason END AS reason) why
JOIN projects p ON p.workspace_id = n.workspace_id AND p.id = n.project_id
LEFT JOIN users a ON a.id = n.actor_id
LEFT JOIN work_items w ON w.workspace_id = n.workspace_id AND w.id = n.work_item_id
LEFT JOIN cycles cy ON cy.workspace_id = n.workspace_id AND cy.id = n.cycle_id
LEFT JOIN pages g ON g.workspace_id = n.workspace_id AND g.id = n.page_id
LEFT JOIN work_item_comments c ON c.workspace_id = n.workspace_id AND c.id = n.comment_id
LEFT JOIN events first ON why.reason = 'status' AND first.workspace_id = n.workspace_id AND first.id = n.event_id
LEFT JOIN events last ON why.reason = 'status' AND last.workspace_id = n.workspace_id AND last.id = n.last_event_id
LEFT JOIN project_statuses s ON s.workspace_id = n.workspace_id AND s.id = (last.changes -> 'status_id' ->> 'new')::uuid
WHERE n.workspace_id = @workspace_id AND n.user_id = @user_id AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
  AND (n.in_app OR sqlc.arg(channel)::text <> '')
  AND (n.id = ANY (sqlc.arg(only)::uuid[]) OR cardinality(sqlc.arg(only)::uuid[]) = 0 AND n.done_at IS NULL AND (n.snoozed_until IS NULL OR n.snoozed_until <= now())
    AND (sqlc.arg(tab)::text = 'all' OR sqlc.arg(tab)::text = 'unread' AND n.read_at IS NULL
      OR sqlc.arg(tab)::text = 'mentions' AND n.reason = 'mention' OR sqlc.arg(tab)::text = 'assigned' AND n.reason = 'assignment'))
  AND (NOT sqlc.arg(has_cursor)::boolean OR (n.shown_at, n.id) < (sqlc.arg(before_time)::timestamptz, sqlc.arg(before_id)::uuid))
ORDER BY n.shown_at DESC, n.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: CountNotifications :one
-- What ListNotifications finds in each tab.
SELECT count(*)::int AS everything, count(*) FILTER (WHERE n.reason = 'mention')::int AS mentions, count(*) FILTER (WHERE n.reason = 'assignment')::int AS assigned,
    count(*) FILTER (WHERE n.read_at IS NULL)::int AS unread, COALESCE(max(n.shown_at), 'epoch')::timestamptz AS newest_at
FROM notifications n JOIN projects p ON p.workspace_id = n.workspace_id AND p.id = n.project_id
WHERE n.workspace_id = @workspace_id AND n.user_id = @user_id AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
  AND n.in_app AND n.done_at IS NULL AND (n.snoozed_until IS NULL OR n.snoozed_until <= now());

-- name: ListToSend :many
-- What an email to one person has to say now, the latest first: what waits for one, is still unread
-- and may still be seen by them. Or, with in_slack, that one notification if the same is true of a
-- direct message about it. A comment that is deleted or a page that is
-- archived says nothing any more, and nobody needs a
-- reminder of something that is finished, archived, due on another day or not theirs any more. The
-- same goes for a cycle that ends.
SELECT n.id, why.reason::text AS reason, n.shown_at
FROM notifications n
CROSS JOIN LATERAL (SELECT CASE WHEN sqlc.narg(in_slack)::uuid IS NULL THEN n.email_reason ELSE n.slack_reason END AS reason) why
JOIN projects p ON p.workspace_id = n.workspace_id AND p.id = n.project_id
LEFT JOIN work_items w ON w.workspace_id = n.workspace_id AND w.id = n.work_item_id
LEFT JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
WHERE n.workspace_id = @workspace_id AND n.user_id = @user_id AND why.reason = ANY (sqlc.arg(reasons)::text[])
  AND (sqlc.narg(in_slack)::uuid IS NULL AND n.awaits_email OR n.id = sqlc.narg(in_slack)::uuid AND n.slack_state IN ('waiting', 'sending'))
  AND n.read_at IS NULL AND n.done_at IS NULL AND (n.snoozed_until IS NULL OR n.snoozed_until <= now())
  AND p.archived_at IS NULL AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
  AND (why.reason = 'cycle' OR n.page_id IS NOT NULL OR w.id IS NOT NULL AND (w.archived_at IS NULL OR w.archived_at > now() - sqlc.arg(retention)::interval))
  AND (n.page_id IS NULL OR EXISTS (SELECT FROM pages g WHERE g.workspace_id = n.workspace_id AND g.id = n.page_id AND g.archived_at IS NULL))
  AND (why.reason NOT IN ('mention', 'comment') OR n.page_id IS NOT NULL
    OR EXISTS (SELECT FROM work_item_comments c WHERE c.workspace_id = n.workspace_id AND c.id = n.comment_id))
  AND (why.reason <> 'due_date' OR w.archived_at IS NULL AND s.category <> 'done' AND w.due_date = n.due_date AND w.assignee_id = n.user_id)
  AND (why.reason <> 'cycle' OR EXISTS (
    SELECT FROM cycles c
    JOIN work_items o ON o.workspace_id = c.workspace_id AND o.project_id = c.project_id AND o.cycle_id = c.id
    JOIN project_statuses os ON os.workspace_id = o.workspace_id AND os.id = o.status_id
    WHERE c.workspace_id = n.workspace_id AND c.id = n.cycle_id AND c.completed_at IS NULL AND c.ends_on = n.due_date
      AND o.assignee_id = n.user_id AND o.archived_at IS NULL AND os.category <> 'done'))
ORDER BY n.shown_at DESC, n.id DESC;

-- name: ListEveryone :many
-- All members with their addresses, for whoever looks them up in another service.
SELECT u.id, u.email FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.workspace_id = @workspace_id;

-- name: ListSlackPeople :many
-- The members by name, and whether Slack knows them. One whose address has changed was not looked
-- up yet.
SELECT u.id, u.name, u.email, (s.user_id IS NOT NULL)::boolean AS looked_up, (s.slack_id IS NOT NULL)::boolean AS matched
FROM memberships m
JOIN users u ON u.id = m.user_id
LEFT JOIN slack_people s ON s.workspace_id = m.workspace_id AND s.user_id = m.user_id AND s.email = lower(u.email)
WHERE m.workspace_id = @workspace_id
  AND (sqlc.narg(after)::uuid IS NULL OR (lower(u.name), u.id) > (SELECT lower(a.name), a.id FROM users a WHERE a.id = sqlc.narg(after)))
ORDER BY lower(u.name), u.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListDueItems :many
-- What is due in these days and not completed, with the timezone of whoever has it.
SELECT w.id, w.project_id, w.assignee_id::uuid AS assignee_id, w.due_date::date AS due_date, COALESCE(NULLIF(u.timezone, ''), ws.timezone)::text AS timezone
FROM work_items w
JOIN workspaces ws ON ws.id = w.workspace_id
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
JOIN users u ON u.id = w.assignee_id
WHERE w.workspace_id = @workspace_id AND w.due_date BETWEEN sqlc.arg(first_day)::date AND sqlc.arg(last_day)::date
  AND w.archived_at IS NULL AND p.archived_at IS NULL AND ws.archived_at IS NULL AND s.category <> 'done'
ORDER BY w.id;

-- name: ListEndingCycles :many
-- The cycles that end in these days and are not completed, for everyone who has something to do in
-- them, with their timezone.
SELECT DISTINCT c.id, c.project_id, w.assignee_id::uuid AS assignee_id, c.ends_on, COALESCE(NULLIF(u.timezone, ''), ws.timezone)::text AS timezone
FROM cycles c
JOIN workspaces ws ON ws.id = c.workspace_id
JOIN projects p ON p.workspace_id = c.workspace_id AND p.id = c.project_id
JOIN work_items w ON w.workspace_id = c.workspace_id AND w.project_id = c.project_id AND w.cycle_id = c.id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
JOIN users u ON u.id = w.assignee_id
WHERE c.workspace_id = @workspace_id AND c.ends_on BETWEEN sqlc.arg(first_day)::date AND sqlc.arg(last_day)::date
  AND c.completed_at IS NULL AND w.archived_at IS NULL AND p.archived_at IS NULL AND ws.archived_at IS NULL AND s.category <> 'done'
ORDER BY c.id, assignee_id;

-- name: CountLongUnread :one
-- Of the notifications of present members that are older than a week, how many were not read
-- in their first one. Read ones are deleted later, so older ones would only count when they are not.
-- Like the inbox, it leaves out archived projects and those that the member may not see, with the
-- same rules as ListProjectPeople.
SELECT count(*)::int AS total, count(*) FILTER (WHERE n.first_read_at IS NULL OR n.first_read_at > n.created_at + INTERVAL '7 days')::int AS unread
FROM notifications n
JOIN memberships m ON m.workspace_id = n.workspace_id AND m.user_id = n.user_id
JOIN projects p ON p.workspace_id = n.workspace_id AND p.id = n.project_id
WHERE n.workspace_id = @workspace_id AND n.created_at <= now() - INTERVAL '7 days' AND n.created_at > now() - INTERVAL '180 days'
  AND n.in_app AND p.archived_at IS NULL
  AND (m.role = ANY (sqlc.arg(all_roles)::text[]) OR p.visibility = 'workspace' AND m.role = ANY (sqlc.arg(open_roles)::text[])
    OR p.lead_id = m.user_id OR EXISTS (
      SELECT FROM project_members pm WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = m.user_id));

-- name: GetCalendar :one
-- The timezone of the workspace, the day that it is there, and the first day of this week.
SELECT c.timezone, c.today, (c.today - (extract(dow FROM c.today)::int + 7 - c.first_day) % 7)::date AS week_start
FROM (SELECT timezone, (now() AT TIME ZONE timezone)::date AS today, CASE week_start WHEN 'sunday' THEN 0 WHEN 'monday' THEN 1 ELSE 6 END AS first_day
    FROM workspaces WHERE id = @workspace_id) c;

-- name: ListActiveCycleIDs :many
SELECT id FROM cycles
WHERE workspace_id = @workspace_id AND project_id = @project_id AND completed_at IS NULL AND starts_on <= sqlc.arg(today)::date;

-- name: ListCycles :many
-- The active one first, then the next ones, then the completed ones, the last one first. place says
-- so with one number. Only a single one has its burndown in the result.
WITH placed AS (
    SELECT c.*, CASE WHEN c.completed_at IS NOT NULL THEN 'completed' WHEN c.starts_on <= sqlc.arg(today)::date THEN 'active' ELSE 'upcoming' END AS state,
        (CASE WHEN c.completed_at IS NOT NULL THEN 60000000 - (c.starts_on - DATE '2000-01-01')
            WHEN c.starts_on <= sqlc.arg(today)::date THEN c.starts_on - DATE '2000-01-01'
            ELSE 30000000 + (c.starts_on - DATE '2000-01-01') END)::bigint AS place
    FROM cycles c
    WHERE c.workspace_id = @workspace_id AND c.project_id = @project_id
)
SELECT c.id, c.name, c.description, c.starts_on, c.ends_on, c.lead_id, c.completed_at, c.completed_by, c.version, c.created_at, c.state::text AS state, c.place, COALESCE(u.name, '') AS lead_name,
    COALESCE(b.name, '') AS completer_name, COALESCE(CASE WHEN sqlc.narg(only_id)::uuid IS NULL THEN c.result - 'burndown' ELSE c.result END, '{}')::jsonb AS result
FROM placed c LEFT JOIN users u ON u.id = c.lead_id LEFT JOIN users b ON b.id = c.completed_by
WHERE (sqlc.arg(state)::text = '' OR c.state = sqlc.arg(state)::text)
  AND (sqlc.narg(only_id)::uuid IS NULL OR c.id = sqlc.narg(only_id)::uuid)
  AND (sqlc.arg(search)::text = '' OR strpos(lower(c.name), lower(sqlc.arg(search)::text)) > 0)
  AND (NOT sqlc.arg(has_cursor)::boolean OR (c.place, c.id) > (sqlc.arg(after_place)::bigint, sqlc.arg(after_id)::uuid))
ORDER BY c.place, c.id
LIMIT sqlc.arg(max_rows)::int;

-- name: CountCycles :one
SELECT count(*) FILTER (WHERE completed_at IS NULL AND starts_on <= sqlc.arg(today)::date)::int AS active,
    count(*) FILTER (WHERE completed_at IS NULL AND starts_on > sqlc.arg(today)::date)::int AS upcoming,
    count(*) FILTER (WHERE completed_at IS NOT NULL)::int AS completed
FROM cycles WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- name: CountCycleItems :many
-- How far cycles are, for each person with work items in them and for nobody, those with the most
-- work items first. Adding them up gives the numbers of a cycle, so all of them agree.
SELECT i.cycle_id::uuid AS cycle_id, i.assignee_id, COALESCE(u.name, '') AS assignee_name, i.total, i.completed, i.in_progress, i.without_estimate, i.points, i.points_left
FROM (
    SELECT w.cycle_id, w.assignee_id, count(*)::int AS total,
        count(*) FILTER (WHERE s.category = 'done')::int AS completed,
        count(*) FILTER (WHERE s.category = 'in_progress')::int AS in_progress,
        count(*) FILTER (WHERE w.estimate IS NULL)::int AS without_estimate,
        COALESCE(sum(w.estimate), 0)::int AS points,
        COALESCE(sum(w.estimate) FILTER (WHERE s.category <> 'done'), 0)::int AS points_left
    FROM work_items w JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.cycle_id = ANY (sqlc.arg(cycles)::uuid[]) AND w.archived_at IS NULL
    GROUP BY w.cycle_id, w.assignee_id) i
LEFT JOIN users u ON u.id = i.assignee_id
ORDER BY i.cycle_id, (i.assignee_id IS NULL), i.total DESC, u.name, i.assignee_id;

-- name: ListDayEnds :many
-- The moments at which days are over in a timezone, which is not always 24 hours after the last one.
SELECT ((d::date + 1)::timestamp AT TIME ZONE sqlc.arg(timezone)::text)::timestamptz AS ends_at
FROM generate_series(sqlc.arg(first_day)::date::timestamp, sqlc.arg(last_day)::date::timestamp, INTERVAL '1 day') AS d
ORDER BY d;

-- name: ListCycleHistory :many
-- Every recorded change that says whether, and how, a work item counted in a cycle, for all of
-- those that were ever in it. Changes of the category of a status, and its deletion, count for the
-- work items that had it, also when it is gone. An estimate of -1 is none. The IDs are in the order
-- in which things happened. OFFSET 0 makes the database look up the events of each subject. It
-- would rather read all of the workspace.
WITH item_events AS MATERIALIZED (
    SELECT e.*
    FROM (SELECT DISTINCT events.subject_id AS id FROM events WHERE events.workspace_id = @workspace_id AND events.cycle_id = sqlc.arg(cycle_id)::uuid) i
    CROSS JOIN LATERAL (SELECT * FROM events WHERE events.workspace_id = @workspace_id AND events.subject_id = i.id OFFSET 0) e
    WHERE e.type IN ('work_item.archived', 'work_item.restored')
       OR e.type IN ('work_item.created', 'work_item.updated') AND e.changes ?| ARRAY['cycle_id', 'status_id', 'estimate']
), status_events AS (
    SELECT e.*
    FROM (SELECT DISTINCT (item_events.changes -> 'status_id' ->> 'new')::uuid AS id FROM item_events) s
    CROSS JOIN LATERAL (SELECT * FROM events WHERE events.workspace_id = @workspace_id AND events.subject_id = s.id OFFSET 0) e
    WHERE e.type IN ('project_status.updated', 'project_status.deleted') AND e.changes ? 'category'
)
SELECT e.subject_id, e.type, e.created_at,
    (e.changes ? 'cycle_id')::boolean AS sets_cycle, COALESCE(e.cycle_id = sqlc.arg(cycle_id)::uuid, false)::boolean AS in_cycle,
    COALESCE((e.changes -> 'status_id' ->> 'new')::uuid, '00000000-0000-0000-0000-000000000000')::uuid AS status_id, COALESCE(e.changes -> 'status_id' ->> 'new_category', '')::text AS status_category,
    COALESCE(e.changes -> 'category' ->> 'old', '')::text AS old_category, COALESCE(e.changes -> 'category' ->> 'new', '')::text AS new_category,
    (e.changes ? 'estimate')::boolean AS sets_estimate, COALESCE((e.changes -> 'estimate' ->> 'new')::int, -1)::int AS estimate
FROM (SELECT * FROM item_events UNION ALL SELECT * FROM status_events) e
ORDER BY e.id;

-- name: ListStatusCategories :many
SELECT id, category FROM project_statuses WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- name: ListCycleEntries :many
-- How the work items of a cycle came into it the last time: after its first day, or directly from
-- an earlier cycle that had started then, or before.
SELECT n.work_item_id, p.id AS from_id, COALESCE(p.name, '') AS from_name
FROM (
    SELECT DISTINCT ON (e.subject_id) e.subject_id AS work_item_id, (e.created_at AT TIME ZONE sqlc.arg(timezone)::text)::date AS entered_on,
        (e.changes -> 'cycle_id' ->> 'old')::uuid AS from_id
    FROM events e JOIN work_items w ON w.workspace_id = e.workspace_id AND w.id = e.subject_id
    WHERE e.workspace_id = @workspace_id AND e.cycle_id = sqlc.arg(cycle_id)::uuid AND w.cycle_id = e.cycle_id AND w.archived_at IS NULL
    ORDER BY e.subject_id, e.id DESC) n
JOIN cycles c ON c.workspace_id = @workspace_id AND c.id = sqlc.arg(cycle_id)::uuid
LEFT JOIN cycles p ON p.workspace_id = c.workspace_id AND p.project_id = c.project_id AND p.id = n.from_id
    AND p.starts_on < c.starts_on AND p.starts_on <= n.entered_on
WHERE n.entered_on > c.starts_on OR p.id IS NOT NULL
ORDER BY p.starts_on, n.work_item_id;

-- name: ListViews :many
-- The views of a project that somebody may see: shared ones, and their own. The oldest first.
SELECT v.id, v.name, v.owner_id, v.settings, v.created_by, v.updated_by, v.version, v.created_at, v.updated_at,
    COALESCE(a.name, '') AS author_name, COALESCE(e.name, '') AS editor_name
FROM views v LEFT JOIN users a ON a.id = v.created_by LEFT JOIN users e ON e.id = v.updated_by
WHERE v.workspace_id = @workspace_id AND v.project_id = @project_id AND (v.owner_id IS NULL OR v.owner_id = sqlc.arg(user_id)::uuid)
  AND (sqlc.narg(only_id)::uuid IS NULL OR v.id = sqlc.narg(only_id)::uuid) AND v.id > sqlc.arg(after)::uuid
ORDER BY v.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListKnownFilterValues :many
-- Which of the IDs in the filters of a list still stand for something in the project. People count
-- when they see it, as in ListProjectPeople.
SELECT 'status'::text AS filter, s.id FROM project_statuses s
WHERE s.workspace_id = @workspace_id AND s.project_id = @project_id AND s.id = ANY (sqlc.arg(statuses)::uuid[])
UNION ALL
SELECT 'label', l.id FROM labels l WHERE l.workspace_id = @workspace_id AND l.id = ANY (sqlc.arg(labels)::uuid[])
UNION ALL
SELECT 'cycle', c.id FROM cycles c WHERE c.workspace_id = @workspace_id AND c.project_id = @project_id AND c.id = ANY (sqlc.arg(cycles)::uuid[])
UNION ALL
SELECT 'assignee', m.user_id FROM projects p JOIN memberships m ON m.workspace_id = p.workspace_id
WHERE p.workspace_id = @workspace_id AND p.id = @project_id AND m.user_id = ANY (sqlc.arg(people)::uuid[])
  AND (m.role = ANY (sqlc.arg(all_roles)::text[]) OR p.visibility = 'workspace' AND m.role = ANY (sqlc.arg(open_roles)::text[])
    OR p.lead_id = m.user_id OR EXISTS (
      SELECT FROM project_members pm WHERE pm.workspace_id = p.workspace_id AND pm.project_id = p.id AND pm.user_id = m.user_id));

-- name: PlanForValues :exec
-- For the rest of the transaction, PostgreSQL plans each query for its values. A plan for any values
-- cannot know which list someone wants, or how few projects they see, and reads whole tables. It also
-- uses one process for each query: the queries are short, and many people send them at the same time.
SELECT set_config('plan_cache_mode', 'force_custom_plan', true), set_config('max_parallel_workers_per_gather', '0', true);

-- name: GetReader :one
-- What the home page needs to know about the person who reads it.
SELECT u.timezone AS of_user, w.timezone AS of_workspace, w.week_start, m.created_at AS joined_at
FROM memberships m JOIN users u ON u.id = m.user_id JOIN workspaces w ON w.id = m.workspace_id
WHERE m.workspace_id = @workspace_id AND m.user_id = @user_id;

-- name: ListYourWork :many
-- One page of the work items of one person in all projects that they see: those they have, those
-- they created, or those they follow. A row in subscriptions says who follows one; without a
-- row it is everyone involved, as in the module notify. The groups come one after the other. In
-- each the most urgent ones are first, and of the completed ones those that changed last.
WITH mine AS (
    SELECT a.id, COALESCE(a.assigned_at, a.created_at) AS since, a.project_id, a.status_id, a.due_date, a.archived_at FROM work_items a
    WHERE sqlc.arg(list)::text = 'assigned' AND a.workspace_id = @workspace_id AND a.assignee_id = sqlc.arg(user_id)::uuid
    UNION ALL
    SELECT c.id, c.created_at, c.project_id, c.status_id, c.due_date, c.archived_at FROM work_items c
    WHERE sqlc.arg(list)::text = 'created' AND c.workspace_id = @workspace_id AND c.created_by = sqlc.arg(user_id)::uuid
    UNION ALL
    SELECT w.id, f.created_at, w.project_id, w.status_id, w.due_date, w.archived_at
    FROM subscriptions f JOIN work_items w ON w.workspace_id = f.workspace_id AND w.id = f.work_item_id
    WHERE sqlc.arg(list)::text = 'subscribed' AND f.workspace_id = @workspace_id AND f.user_id = sqlc.arg(user_id)::uuid AND f.state = 'followed'
    UNION ALL
    SELECT w.id, y.since, w.project_id, w.status_id, w.due_date, w.archived_at FROM (SELECT i.id, min(i.since) AS since FROM (
        SELECT a.id, COALESCE(a.assigned_at, a.created_at) AS since FROM work_items a WHERE a.workspace_id = @workspace_id AND a.assignee_id = sqlc.arg(user_id)::uuid
        UNION ALL
        SELECT c.id, c.created_at FROM work_items c WHERE c.workspace_id = @workspace_id AND c.created_by = sqlc.arg(user_id)::uuid
        UNION ALL
        SELECT k.work_item_id, k.created_at FROM work_item_comments k WHERE k.workspace_id = @workspace_id AND k.created_by = sqlc.arg(user_id)::uuid) i
    WHERE sqlc.arg(list)::text = 'subscribed' AND NOT EXISTS (
        SELECT FROM subscriptions f WHERE f.workspace_id = @workspace_id AND f.work_item_id = i.id AND f.user_id = sqlc.arg(user_id)::uuid)
      -- Only to be fast: few began lately, and who began before is not looked for among all.
      AND (sqlc.narg(since)::timestamptz IS NULL OR i.since >= sqlc.narg(since)::timestamptz AND NOT EXISTS (
        SELECT FROM work_items b WHERE b.workspace_id = @workspace_id AND b.id = i.id AND (b.created_by = sqlc.arg(user_id)::uuid AND b.created_at < sqlc.narg(since)::timestamptz
            OR b.assignee_id = sqlc.arg(user_id)::uuid AND COALESCE(b.assigned_at, b.created_at) < sqlc.narg(since)::timestamptz)) AND NOT EXISTS (
        SELECT FROM work_item_comments b WHERE b.workspace_id = @workspace_id AND b.work_item_id = i.id AND b.created_by = sqlc.arg(user_id)::uuid
            AND b.created_at < sqlc.narg(since)::timestamptz))
    GROUP BY i.id) y JOIN work_items w ON w.workspace_id = @workspace_id AND w.id = y.id
), found AS (
    SELECT m.id, m.since, s.category, m.due_date, CASE WHEN s.category = 'done' THEN 'completed' WHEN m.due_date IS NULL THEN 'none'
        WHEN m.due_date < sqlc.arg(today)::date THEN 'overdue' WHEN m.due_date = sqlc.arg(today)::date THEN 'today'
        WHEN m.due_date <= sqlc.arg(week_end)::date THEN 'this_week' ELSE 'later' END AS due
    FROM mine m
    JOIN projects p ON p.workspace_id = @workspace_id AND p.id = m.project_id
    JOIN project_statuses s ON s.workspace_id = @workspace_id AND s.id = m.status_id
    WHERE m.archived_at IS NULL AND p.archived_at IS NULL AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
      AND (sqlc.narg(since)::timestamptz IS NULL OR m.since >= sqlc.narg(since)::timestamptz)
      AND (sqlc.arg(category)::text = '' OR s.category = sqlc.arg(category)::text)
      AND (sqlc.arg(completed)::boolean OR s.category <> 'done')
), placed AS (
    SELECT f.id, f.due, (CASE f.due WHEN 'completed' THEN 2000000000000000000 - extract(epoch FROM w.updated_at) * 1000000
            WHEN 'none' THEN 1000000000000000000 ELSE (w.due_date - DATE '2000-01-01')::bigint * 10 END
        + CASE f.due WHEN 'completed' THEN 0 ELSE array_position(ARRAY['urgent', 'high', 'medium', 'low', 'none'], w.priority) END)::bigint AS number_key
    FROM found f JOIN work_items w ON w.workspace_id = @workspace_id AND w.id = f.id
    WHERE sqlc.arg(due)::text = '' OR f.due = sqlc.arg(due)::text
), page AS (
    SELECT n.* FROM placed n
    WHERE NOT sqlc.arg(has_cursor)::boolean OR (n.number_key, n.id) > (sqlc.arg(after_number)::bigint, sqlc.arg(after_id)::uuid)
    ORDER BY n.number_key, n.id
    LIMIT sqlc.arg(max_rows)::int
)
SELECT w.id, w.number, w.title, w.status_id, w.priority, w.assignee_id, w.assignee_text, w.due_date, w.estimate, w.parent_id, w.cycle_id, w.created_by, w.version,
    w.created_at, w.updated_at, n.number_key, n.due::text AS due, COALESCE(a.name, '') AS assignee_name, COALESCE(c.name, '') AS creator_name,
    p.id AS project_id, p.identifier, p.name AS project_name, s.name AS status_name, s.category, s.color,
    ARRAY(SELECT l.label_id FROM work_item_labels l
        WHERE l.workspace_id = @workspace_id AND l.work_item_id = w.id ORDER BY l.label_id)::uuid[] AS label_ids,
    (SELECT count(*) FROM work_item_comments k WHERE k.workspace_id = @workspace_id AND k.work_item_id = w.id)::int AS comment_count,
    (SELECT count(*) FROM work_items t WHERE t.workspace_id = @workspace_id AND t.project_id = w.project_id AND t.parent_id = w.id
        AND t.archived_at IS NULL)::int AS sub_task_count,
    (SELECT count(*) FROM work_items t JOIN project_statuses ts ON ts.workspace_id = t.workspace_id AND ts.id = t.status_id
        WHERE t.workspace_id = @workspace_id AND t.project_id = w.project_id AND t.parent_id = w.id
        AND t.archived_at IS NULL AND ts.category = 'done')::int AS done_sub_task_count
FROM page n
JOIN work_items w ON w.workspace_id = @workspace_id AND w.id = n.id
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
LEFT JOIN users a ON a.id = w.assignee_id LEFT JOIN users c ON c.id = w.created_by
ORDER BY n.number_key, n.id;

-- name: CountYourWork :many
-- How many work items ListYourWork finds, with the same filters, and their nearest due date.
-- Every number of the home page comes from here, so that each agrees with the list behind it.
-- recent are those since a later moment, or all without one. It spares the home page a second look.
WITH mine AS (
    SELECT a.id, COALESCE(a.assigned_at, a.created_at) AS since, a.project_id, a.status_id, a.due_date, a.archived_at FROM work_items a
    WHERE sqlc.arg(list)::text = 'assigned' AND a.workspace_id = @workspace_id AND a.assignee_id = sqlc.arg(user_id)::uuid
    UNION ALL
    SELECT c.id, c.created_at, c.project_id, c.status_id, c.due_date, c.archived_at FROM work_items c
    WHERE sqlc.arg(list)::text = 'created' AND c.workspace_id = @workspace_id AND c.created_by = sqlc.arg(user_id)::uuid
    UNION ALL
    SELECT w.id, f.created_at, w.project_id, w.status_id, w.due_date, w.archived_at
    FROM subscriptions f JOIN work_items w ON w.workspace_id = f.workspace_id AND w.id = f.work_item_id
    WHERE sqlc.arg(list)::text = 'subscribed' AND f.workspace_id = @workspace_id AND f.user_id = sqlc.arg(user_id)::uuid AND f.state = 'followed'
    UNION ALL
    SELECT w.id, y.since, w.project_id, w.status_id, w.due_date, w.archived_at FROM (SELECT i.id, min(i.since) AS since FROM (
        SELECT a.id, COALESCE(a.assigned_at, a.created_at) AS since FROM work_items a WHERE a.workspace_id = @workspace_id AND a.assignee_id = sqlc.arg(user_id)::uuid
        UNION ALL
        SELECT c.id, c.created_at FROM work_items c WHERE c.workspace_id = @workspace_id AND c.created_by = sqlc.arg(user_id)::uuid
        UNION ALL
        SELECT k.work_item_id, k.created_at FROM work_item_comments k WHERE k.workspace_id = @workspace_id AND k.created_by = sqlc.arg(user_id)::uuid) i
    WHERE sqlc.arg(list)::text = 'subscribed' AND NOT EXISTS (
        SELECT FROM subscriptions f WHERE f.workspace_id = @workspace_id AND f.work_item_id = i.id AND f.user_id = sqlc.arg(user_id)::uuid)
      -- Only to be fast: few began lately, and who began before is not looked for among all.
      AND (sqlc.narg(since)::timestamptz IS NULL OR i.since >= sqlc.narg(since)::timestamptz AND NOT EXISTS (
        SELECT FROM work_items b WHERE b.workspace_id = @workspace_id AND b.id = i.id AND (b.created_by = sqlc.arg(user_id)::uuid AND b.created_at < sqlc.narg(since)::timestamptz
            OR b.assignee_id = sqlc.arg(user_id)::uuid AND COALESCE(b.assigned_at, b.created_at) < sqlc.narg(since)::timestamptz)) AND NOT EXISTS (
        SELECT FROM work_item_comments b WHERE b.workspace_id = @workspace_id AND b.work_item_id = i.id AND b.created_by = sqlc.arg(user_id)::uuid
            AND b.created_at < sqlc.narg(since)::timestamptz))
    GROUP BY i.id) y JOIN work_items w ON w.workspace_id = @workspace_id AND w.id = y.id
), found AS (
    SELECT m.id, m.since, s.category, m.due_date, CASE WHEN s.category = 'done' THEN 'completed' WHEN m.due_date IS NULL THEN 'none'
        WHEN m.due_date < sqlc.arg(today)::date THEN 'overdue' WHEN m.due_date = sqlc.arg(today)::date THEN 'today'
        WHEN m.due_date <= sqlc.arg(week_end)::date THEN 'this_week' ELSE 'later' END AS due
    FROM mine m
    JOIN projects p ON p.workspace_id = @workspace_id AND p.id = m.project_id
    JOIN project_statuses s ON s.workspace_id = @workspace_id AND s.id = m.status_id
    WHERE m.archived_at IS NULL AND p.archived_at IS NULL AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
      AND (sqlc.narg(since)::timestamptz IS NULL OR m.since >= sqlc.narg(since)::timestamptz)
      AND (sqlc.arg(category)::text = '' OR s.category = sqlc.arg(category)::text)
      AND (sqlc.arg(completed)::boolean OR s.category <> 'done')
)
SELECT f.due::text AS due, f.category, count(*)::int AS items, count(*) FILTER (WHERE sqlc.narg(recent)::timestamptz IS NULL OR f.since >= sqlc.narg(recent)::timestamptz)::int AS recent, min(f.due_date)::date AS nearest_due
FROM found f
WHERE sqlc.arg(due)::text = '' OR f.due = sqlc.arg(due)::text
GROUP BY f.due, f.category
ORDER BY array_position(ARRAY['overdue', 'today', 'this_week', 'later', 'none', 'completed'], f.due), f.category;

-- name: ListWorkloadPeople :many
-- For each kind of status, the two people who created most of the work items that someone has.
SELECT r.category, r.id AS user_id, r.name FROM (
    SELECT s.category, u.id, u.name, row_number() OVER (PARTITION BY s.category ORDER BY count(*) DESC, u.id) AS place
    FROM work_items w
    JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
    JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    JOIN users u ON u.id = w.created_by
    WHERE w.workspace_id = @workspace_id AND w.assignee_id = sqlc.arg(user_id)::uuid AND w.archived_at IS NULL AND p.archived_at IS NULL
      AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
    GROUP BY s.category, u.id, u.name) r
WHERE r.place <= 2
ORDER BY r.category, r.place;

-- name: ListYourCycles :many
-- The active cycles in which someone has work items, those that end first at the top, with
-- the progress of the whole cycle.
SELECT c.id, c.name, c.ends_on, p.id AS project_id, p.identifier, p.name AS project_name, i.total, i.completed
FROM cycles c
JOIN projects p ON p.workspace_id = c.workspace_id AND p.id = c.project_id
CROSS JOIN LATERAL (
    SELECT count(*)::int AS total, count(*) FILTER (WHERE s.category = 'done')::int AS completed,
        COALESCE(bool_or(w.assignee_id = sqlc.arg(user_id)::uuid), false) AS mine
    FROM work_items w JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
    WHERE w.workspace_id = c.workspace_id AND w.project_id = c.project_id AND w.cycle_id = c.id AND w.archived_at IS NULL) i
WHERE c.workspace_id = @workspace_id AND c.completed_at IS NULL AND c.starts_on <= sqlc.arg(today)::date AND p.archived_at IS NULL
  AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[])) AND i.mine
ORDER BY c.ends_on, c.id
LIMIT 20;

-- name: FindMainProject :one
-- The project in which someone has the most work items, or the oldest one that they see.
SELECT p.id, p.identifier, p.name
FROM projects p LEFT JOIN work_items w ON w.workspace_id = p.workspace_id AND w.project_id = p.id AND w.assignee_id = sqlc.arg(user_id)::uuid AND w.archived_at IS NULL
WHERE p.workspace_id = @workspace_id AND p.archived_at IS NULL AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
GROUP BY p.id, p.identifier, p.name
ORDER BY count(w.id) DESC, p.id
LIMIT 1;

-- name: CountTeamWork :many
-- For everyone in a project, how many of the work items they got since a moment and still have
-- are completed. People without any are missing.
SELECT u.id AS user_id, u.name, count(*)::int AS assigned, count(*) FILTER (WHERE s.category = 'done')::int AS completed, (count(*) OVER ())::int AS people
FROM work_items w
JOIN project_statuses s ON s.workspace_id = w.workspace_id AND s.id = w.status_id
JOIN users u ON u.id = w.assignee_id
WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.archived_at IS NULL
  AND (sqlc.narg(since)::timestamptz IS NULL OR COALESCE(w.assigned_at, w.created_at) >= sqlc.narg(since)::timestamptz)
GROUP BY u.id, u.name
ORDER BY assigned DESC, u.name, u.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListLatestActivity :many
-- Comments and events of all work items that someone may see, the latest first, with the same rules
-- as ListActivity. What an import created is missing: one file would hide everything else.
WITH entries AS (
    (SELECT c.id, 'comment' AS type, c.created_at, c.created_by AS actor_id, NULL::text AS integration, '{}'::jsonb AS changes, c.body, c.work_item_id
    FROM work_item_comments c
    JOIN work_items w ON w.workspace_id = c.workspace_id AND w.id = c.work_item_id
    JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
    WHERE c.workspace_id = @workspace_id AND p.archived_at IS NULL AND (w.archived_at IS NULL OR w.archived_at > now() - INTERVAL '90 days')
      AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
      AND sqlc.narg(mentioned)::uuid IS NULL
      AND (NOT sqlc.arg(has_cursor)::boolean OR (c.created_at, c.id) < (sqlc.arg(before_time)::timestamptz, sqlc.arg(before_id)::uuid))
    ORDER BY c.created_at DESC, c.id DESC
    LIMIT sqlc.arg(max_rows)::int)
    UNION ALL
    (SELECT c.id, 'comment', c.created_at, c.created_by, NULL, '{}'::jsonb, c.body, c.work_item_id
    FROM work_item_comment_mentions m
    JOIN work_item_comments c ON c.workspace_id = m.workspace_id AND c.id = m.comment_id
    JOIN work_items w ON w.workspace_id = c.workspace_id AND w.id = c.work_item_id
    JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
    WHERE m.workspace_id = @workspace_id AND m.user_id = sqlc.narg(mentioned)::uuid
      AND p.archived_at IS NULL AND (w.archived_at IS NULL OR w.archived_at > now() - INTERVAL '90 days')
      AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
      AND (NOT sqlc.arg(has_cursor)::boolean OR (c.created_at, c.id) < (sqlc.arg(before_time)::timestamptz, sqlc.arg(before_id)::uuid))
    ORDER BY c.created_at DESC, c.id DESC
    LIMIT sqlc.arg(max_rows)::int)
    UNION ALL
    (SELECT e.id, e.type, e.created_at, e.actor_id, e.integration, e.changes, '', e.subject_id
    FROM events e
    JOIN work_items w ON w.workspace_id = e.workspace_id AND w.id = e.subject_id
    JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
    -- The other work item that the event is about, if there is one. OFFSET 0 keeps the ID apart: Row-Level
    -- Security lets no index be used for an expression that could give a row away.
    CROSS JOIN LATERAL (SELECT COALESCE(e.changes -> 'work_item_id' ->> 'new', e.changes -> 'work_item_id' ->> 'old')::uuid AS id OFFSET 0) x
    LEFT JOIN work_items o ON o.workspace_id = e.workspace_id AND o.id = x.id
    LEFT JOIN projects op ON op.workspace_id = o.workspace_id AND op.id = o.project_id
    WHERE sqlc.arg(history)::boolean AND e.workspace_id = @workspace_id AND e.type = ANY (sqlc.arg(types)::text[]) AND e.import_id IS NULL
      AND p.archived_at IS NULL AND (w.archived_at IS NULL OR w.archived_at > now() - INTERVAL '90 days')
      AND (sqlc.arg(all_projects)::boolean OR p.id = ANY (sqlc.arg(projects)::uuid[]))
      AND (e.other_project_id IS NULL OR sqlc.arg(all_projects)::boolean OR e.other_project_id = ANY (sqlc.arg(projects)::uuid[]))
      AND (e.type <> 'work_item.updated' OR e.changes - 'rank' <> '{}'::jsonb)
      AND (NOT e.changes ? 'work_item_id' OR (o.archived_at IS NULL OR o.archived_at > now() - INTERVAL '90 days')
        AND op.id IS NOT NULL AND op.archived_at IS NULL AND (sqlc.arg(all_projects)::boolean OR op.id = ANY (sqlc.arg(projects)::uuid[])))
      AND (e.type <> 'document.updated' OR NOT EXISTS (
        SELECT FROM events later
        WHERE later.workspace_id = e.workspace_id AND later.subject_id = e.subject_id AND later.type = e.type AND later.actor_id = e.actor_id
          AND later.id > e.id AND later.created_at < e.created_at + INTERVAL '10 minutes'))
      AND (NOT sqlc.arg(has_cursor)::boolean OR (e.created_at, e.id) < (sqlc.arg(before_time)::timestamptz, sqlc.arg(before_id)::uuid))
    ORDER BY e.created_at DESC, e.id DESC
    LIMIT sqlc.arg(max_rows)::int)
)
SELECT n.id, n.type::text AS type, n.created_at, n.actor_id, COALESCE(u.name, '') AS actor_name, COALESCE(n.integration, '')::text AS integration, n.changes, n.body::text AS body,
    w.id AS work_item_id, w.number, w.title, p.id AS project_id, p.identifier, p.name AS project_name, COALESCE(s.category = 'done', false)::boolean AS completed
FROM entries n
JOIN work_items w ON w.workspace_id = @workspace_id AND w.id = n.work_item_id
JOIN projects p ON p.workspace_id = w.workspace_id AND p.id = w.project_id
LEFT JOIN users u ON u.id = n.actor_id
LEFT JOIN project_statuses s ON n.type = 'work_item.updated' AND s.workspace_id = @workspace_id AND s.id = (n.changes -> 'status_id' ->> 'new')::uuid
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ListWorkspacesCreatedBefore :many
-- Works outside of workspaces. Deleted ones are in it until they are purged.
SELECT id, created_at FROM workspaces WHERE created_at < sqlc.arg(until)::timestamptz ORDER BY created_at;

-- name: HasActivity :one
-- What counts is the same as in ListActiveUsers.
SELECT EXISTS (SELECT FROM events
WHERE workspace_id = @workspace_id AND created_at >= sqlc.arg(since)::timestamptz AND created_at < sqlc.arg(until)::timestamptz
  AND subject_type = 'work_item' AND actor_id IS NOT NULL);
