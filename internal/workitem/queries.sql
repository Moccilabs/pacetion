-- name: CreateItem :one
INSERT INTO work_items (id, workspace_id, project_id, number, title, status_id, priority, assignee_id, assignee_text, due_date, estimate, document_id, rank, created_by, parent_id, cycle_id, assigned_at)
VALUES (@id, @workspace_id, @project_id, @number, @title, @status_id, @priority, sqlc.narg(assignee_id)::uuid, @assignee_text, @due_date, @estimate, @document_id, @rank, @created_by, @parent_id, @cycle_id,
    CASE WHEN sqlc.narg(assignee_id)::uuid IS NOT NULL THEN now() END)
RETURNING *;

-- name: LastRank :one
-- Archived items count too, because they come back to their place.
SELECT COALESCE(max(rank), '')::text FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id AND id <> sqlc.arg(except)::uuid;

-- name: RankAfter :one
-- The rank of the next work item in the project, in any status and also an archived one. Empty at the end.
SELECT COALESCE((
    SELECT rank FROM work_items
    WHERE workspace_id = @workspace_id AND project_id = @project_id AND (rank, id) > (sqlc.arg(rank)::text, sqlc.arg(id)::uuid) AND id <> sqlc.arg(moved)::uuid
    ORDER BY rank, id LIMIT 1), '')::text;

-- name: RankBefore :one
-- The same for the one before.
SELECT COALESCE((
    SELECT rank FROM work_items
    WHERE workspace_id = @workspace_id AND project_id = @project_id AND (rank, id) < (sqlc.arg(rank)::text, sqlc.arg(id)::uuid) AND id <> sqlc.arg(moved)::uuid
    ORDER BY rank DESC, id DESC LIMIT 1), '')::text;

-- name: ListOrder :many
SELECT id FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id ORDER BY rank, id;

-- name: SetRanks :exec
-- Nobody changed anything, so the versions stay.
UPDATE work_items w SET rank = n.rank
FROM (SELECT unnest(sqlc.arg(ids)::uuid[]) AS id, unnest(sqlc.arg(ranks)::text[]) AS rank) n
WHERE w.workspace_id = @workspace_id AND w.id = n.id;

-- name: GetItemIDByNumber :one
SELECT id FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id AND number = @number;

-- name: ListItemsByNumber :many
SELECT id, number FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id AND number = ANY (sqlc.arg(numbers)::int[]);

-- name: ListItems :many
SELECT * FROM work_items WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: LockItems :many
-- Always in the same order, so that two changes of several items never wait for each other.
SELECT * FROM work_items WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]) ORDER BY id FOR NO KEY UPDATE;

-- name: UpdateItem :one
UPDATE work_items SET title = @title, status_id = @status_id, priority = @priority, assignee_id = sqlc.narg(assignee_id)::uuid,
    assigned_at = CASE WHEN sqlc.narg(assignee_id)::uuid IS NULL THEN NULL WHEN assignee_id = sqlc.narg(assignee_id)::uuid THEN assigned_at ELSE now() END,
    assignee_text = @assignee_text, due_date = @due_date, estimate = @estimate, rank = @rank, parent_id = @parent_id,
    cycle_id = @cycle_id, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: AttachDocument :exec
-- No change of the work item: saving the text has an event of its own.
UPDATE work_items SET document_id = @document_id WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListAncestors :many
-- The work item itself, its parent, the parent of that and so on. UNION also ends a circle.
WITH RECURSIVE above AS (
    SELECT w.id, w.parent_id FROM work_items w WHERE w.workspace_id = @workspace_id AND w.id = @id
    UNION
    SELECT p.id, p.parent_id FROM above a JOIN work_items p ON p.workspace_id = @workspace_id AND p.id = a.parent_id
)
SELECT id FROM above;

-- name: ArchiveItems :many
UPDATE work_items SET archived_at = now()
WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]) AND archived_at IS NULL
RETURNING id, project_id, archived_at;

-- name: RestoreItem :exec
UPDATE work_items SET archived_at = NULL WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListItemLabels :many
SELECT work_item_id, label_id FROM work_item_labels
WHERE workspace_id = @workspace_id AND work_item_id = ANY (sqlc.arg(ids)::uuid[])
ORDER BY work_item_id, label_id;

-- name: RemoveLabelsExcept :exec
DELETE FROM work_item_labels
WHERE workspace_id = @workspace_id AND work_item_id = @work_item_id AND label_id <> ALL (sqlc.arg(label_ids)::uuid[]);

-- name: AddLabels :exec
INSERT INTO work_item_labels (workspace_id, work_item_id, label_id)
SELECT sqlc.arg(workspace_id)::uuid, sqlc.arg(work_item_id)::uuid, unnest(sqlc.arg(label_ids)::uuid[])
ON CONFLICT DO NOTHING;

-- name: CountInStatus :one
SELECT count(*) FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id AND status_id = @status_id;

-- name: ReplaceStatus :many
UPDATE work_items SET status_id = @to_status, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND project_id = @project_id AND status_id = @from_status
RETURNING id, version;

-- name: ClearCycle :many
UPDATE work_items SET cycle_id = NULL, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND project_id = @project_id AND cycle_id = sqlc.arg(cycle_id)::uuid
RETURNING id, version;

-- name: MoveUnfinished :many
-- What is not completed goes from one cycle into another one, or out of any. The rows are locked in
-- the order of their IDs, as by other changes of many work items.
WITH unfinished AS (
    SELECT i.id FROM work_items i
    WHERE i.workspace_id = @workspace_id AND i.project_id = @project_id AND i.cycle_id = sqlc.arg(from_cycle)::uuid AND i.status_id <> ALL (sqlc.arg(done)::uuid[])
    ORDER BY i.id FOR UPDATE
)
UPDATE work_items w SET cycle_id = sqlc.narg(to_cycle)::uuid, version = w.version + 1, updated_at = now()
FROM unfinished u
WHERE w.workspace_id = @workspace_id AND w.id = u.id
RETURNING w.id, w.version, (w.archived_at IS NOT NULL)::boolean AS archived;

-- name: ListAssignees :many
SELECT DISTINCT assignee_id::uuid FROM work_items
WHERE workspace_id = @workspace_id AND project_id = @project_id AND assignee_id IS NOT NULL;

-- name: ClearAssignee :many
UPDATE work_items SET assignee_id = NULL, assigned_at = NULL, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND assignee_id = sqlc.arg(user_id)::uuid AND project_id <> ALL (sqlc.arg(except_projects)::uuid[])
RETURNING id, project_id, version;

-- name: CreateLink :execrows
INSERT INTO work_item_links (workspace_id, first_id, second_id, created_by)
VALUES (@workspace_id, @first_id, @second_id, @created_by)
ON CONFLICT DO NOTHING;

-- name: DeleteLink :execrows
DELETE FROM work_item_links WHERE workspace_id = @workspace_id AND first_id = @first_id AND second_id = @second_id;

-- name: CreateComment :one
INSERT INTO work_item_comments (id, workspace_id, work_item_id, body, created_by)
VALUES (@id, @workspace_id, @work_item_id, @body, @created_by)
RETURNING *;

-- name: GetComment :one
SELECT * FROM work_item_comments WHERE workspace_id = @workspace_id AND id = @id;

-- name: UpdateComment :one
UPDATE work_item_comments SET body = @body, version = version + 1, edited_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteComment :exec
DELETE FROM work_item_comments WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListMentions :many
SELECT user_id FROM work_item_comment_mentions WHERE workspace_id = @workspace_id AND comment_id = @comment_id ORDER BY user_id;

-- name: SetMentions :exec
WITH gone AS (
    DELETE FROM work_item_comment_mentions
    WHERE workspace_id = @workspace_id AND comment_id = @comment_id AND user_id <> ALL (sqlc.arg(user_ids)::uuid[])
)
INSERT INTO work_item_comment_mentions (workspace_id, comment_id, user_id)
SELECT @workspace_id::uuid, @comment_id::uuid, unnest(sqlc.arg(user_ids)::uuid[])
ON CONFLICT DO NOTHING;

-- name: Attach :exec
INSERT INTO work_item_attachments (file_id, workspace_id, work_item_id, comment_id)
SELECT unnest(sqlc.arg(file_ids)::uuid[]), @workspace_id, @work_item_id, @comment_id;

-- name: GetAttachment :one
SELECT * FROM work_item_attachments WHERE workspace_id = @workspace_id AND file_id = @file_id;

-- name: ListCommentFiles :many
SELECT file_id FROM work_item_attachments WHERE workspace_id = @workspace_id AND comment_id = @comment_id ORDER BY file_id;

-- name: Detach :exec
DELETE FROM work_item_attachments WHERE workspace_id = @workspace_id AND file_id = @file_id;

-- name: ListNeededFiles :many
SELECT a.file_id FROM work_item_attachments a WHERE a.workspace_id = @workspace_id AND a.file_id = ANY (sqlc.arg(ids)::uuid[])
UNION
SELECT i.file_id FROM work_item_images i WHERE i.workspace_id = @workspace_id AND i.file_id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListFilePlaces :many
-- The work items that have some files, as an attachment or as an image that was copied into the
-- description. Without those that nobody can restore any more.
SELECT f.file_id::uuid AS file_id, w.project_id, w.archived_at FROM (
    SELECT a.workspace_id, a.file_id, a.work_item_id FROM work_item_attachments a WHERE a.workspace_id = @workspace_id AND a.file_id = ANY (sqlc.arg(file_ids)::uuid[])
    UNION ALL
    SELECT i.workspace_id, i.file_id, i.work_item_id FROM work_item_images i WHERE i.workspace_id = @workspace_id AND i.file_id = ANY (sqlc.arg(file_ids)::uuid[])
) f JOIN work_items w ON w.workspace_id = f.workspace_id AND w.id = f.work_item_id
WHERE w.archived_at IS NULL OR w.archived_at > now() - sqlc.arg(retention)::interval;

-- name: AddImages :exec
-- What is an attachment of the work item needs nothing more.
INSERT INTO work_item_images (workspace_id, work_item_id, file_id)
SELECT @workspace_id::uuid, @work_item_id::uuid, f.id FROM unnest(sqlc.arg(file_ids)::uuid[]) AS f (id)
WHERE NOT EXISTS (SELECT FROM work_item_attachments a WHERE a.workspace_id = @workspace_id AND a.work_item_id = @work_item_id AND a.file_id = f.id)
ON CONFLICT DO NOTHING;

-- name: ListKnownMentions :many
SELECT mention_id FROM work_item_mentions WHERE workspace_id = @workspace_id AND work_item_id = @work_item_id;

-- name: AddItemMentions :exec
INSERT INTO work_item_mentions (workspace_id, work_item_id, mention_id, user_id)
SELECT @workspace_id, @work_item_id, m.id, m.user_id FROM (SELECT unnest(sqlc.arg(ids)::uuid[]) AS id, unnest(sqlc.arg(user_ids)::uuid[]) AS user_id) m
ON CONFLICT DO NOTHING;

-- name: AddItemStrangers :exec
-- The same for mentions of people who may not see the work item.
INSERT INTO work_item_mentions (workspace_id, work_item_id, mention_id) SELECT @workspace_id, @work_item_id, unnest(sqlc.arg(ids)::uuid[]) ON CONFLICT DO NOTHING;

-- name: FindExpired :one
-- A project with a work item that was archived long enough ago.
SELECT project_id FROM work_items WHERE workspace_id = @workspace_id AND archived_at <= now() - sqlc.arg(retention)::interval ORDER BY archived_at LIMIT 1;

-- name: LockExpired :many
SELECT id, number FROM work_items
WHERE workspace_id = @workspace_id AND project_id = @project_id AND archived_at <= now() - sqlc.arg(retention)::interval
ORDER BY id LIMIT sqlc.arg(max_rows)::int FOR UPDATE;

-- name: LockSome :many
SELECT id FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id ORDER BY id LIMIT sqlc.arg(max_rows)::int FOR UPDATE;

-- name: ClearParents :many
-- Takes the sub-tasks that stay away from work items that are deleted for good.
UPDATE work_items w SET parent_id = NULL, version = w.version + 1, updated_at = now()
FROM work_items p
WHERE w.workspace_id = @workspace_id AND w.project_id = @project_id AND w.parent_id = ANY (sqlc.arg(ids)::uuid[]) AND w.id <> ALL (sqlc.arg(ids)::uuid[])
  AND p.workspace_id = w.workspace_id AND p.id = w.parent_id
RETURNING w.id, w.version, p.id AS parent_id, p.number AS parent_number;

-- name: DeleteItems :exec
DELETE FROM work_items WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListInvolved :many
-- Who created a work item, has it, or has commented on it, and since when. Nobody once it is
-- deleted. The former assignees are those that the caller asks for, with the day in the history,
-- or the beginning where that knows nothing.
SELECT p.user_id::uuid AS user_id, min(p.since)::timestamptz AS since FROM (
    SELECT w.created_by AS user_id, w.created_at AS since FROM work_items w WHERE w.workspace_id = @workspace_id AND w.id = @id
    UNION ALL
    SELECT a.assignee_id, COALESCE(a.assigned_at, a.created_at) FROM work_items a WHERE a.workspace_id = @workspace_id AND a.id = @id
    UNION ALL
    SELECT c.created_by, c.created_at FROM work_item_comments c WHERE c.workspace_id = @workspace_id AND c.work_item_id = @id
    UNION ALL
    SELECT f.id, COALESCE((
        SELECT min(e.created_at) FROM events e
        WHERE e.workspace_id = b.workspace_id AND e.subject_id = b.id AND e.changes -> 'assignee_id' ->> 'new' = f.id::text), b.created_at)
    FROM work_items b CROSS JOIN unnest(sqlc.arg(former)::uuid[]) AS f (id) WHERE b.workspace_id = @workspace_id AND b.id = @id
) p WHERE p.user_id IS NOT NULL GROUP BY p.user_id;
