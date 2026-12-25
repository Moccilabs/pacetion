-- name: CreateItem :one
INSERT INTO work_items (id, workspace_id, project_id, number, title, status_id, priority, assignee_id, assignee_text, due_date, estimate, document_id, rank, created_by)
VALUES (@id, @workspace_id, @project_id, @number, @title, @status_id, @priority, @assignee_id, @assignee_text, @due_date, @estimate, @document_id, @rank, @created_by)
RETURNING *;

-- name: LastRank :one
-- Archived items count too, because they come back to their place.
SELECT COALESCE(max(rank), '')::text FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- name: GetItemIDByNumber :one
SELECT id FROM work_items WHERE workspace_id = @workspace_id AND project_id = @project_id AND number = @number;

-- name: ListItems :many
SELECT * FROM work_items WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: LockItems :many
-- Always in the same order, so that two changes of several items never wait for each other.
SELECT * FROM work_items WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]) ORDER BY id FOR NO KEY UPDATE;

-- name: UpdateItem :one
UPDATE work_items SET title = @title, status_id = @status_id, priority = @priority, assignee_id = @assignee_id,
    assignee_text = @assignee_text, due_date = @due_date, estimate = @estimate, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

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

-- name: ListAssignees :many
SELECT DISTINCT assignee_id::uuid FROM work_items
WHERE workspace_id = @workspace_id AND project_id = @project_id AND assignee_id IS NOT NULL;

-- name: ClearAssignee :many
UPDATE work_items SET assignee_id = NULL, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND assignee_id = sqlc.arg(user_id)::uuid AND project_id <> ALL (sqlc.arg(except_projects)::uuid[])
RETURNING id, project_id, version;
