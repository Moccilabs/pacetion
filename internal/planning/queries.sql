-- name: CreateCycle :one
INSERT INTO cycles (id, workspace_id, project_id, name, description, starts_on, ends_on, lead_id)
VALUES (@id, @workspace_id, @project_id, @name, @description, @starts_on, @ends_on, @lead_id)
RETURNING *;

-- name: GetCycle :one
SELECT * FROM cycles WHERE workspace_id = @workspace_id AND project_id = @project_id AND id = @id;

-- name: LockCycle :one
SELECT * FROM cycles WHERE workspace_id = @workspace_id AND project_id = @project_id AND id = @id FOR UPDATE;

-- name: CompleteCycle :one
UPDATE cycles SET completed_at = now(), completed_by = sqlc.arg(completed_by)::uuid, result = sqlc.arg(result)::jsonb, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: FindOverlap :one
-- The first cycle of the project that has a day in common with a period, apart from one cycle.
SELECT * FROM cycles
WHERE workspace_id = @workspace_id AND project_id = @project_id AND id <> sqlc.arg(except)::uuid
  AND starts_on <= sqlc.arg(last_day)::date AND ends_on >= sqlc.arg(first_day)::date
ORDER BY starts_on LIMIT 1;

-- name: UpdateCycle :one
UPDATE cycles SET name = @name, description = @description, starts_on = @starts_on, ends_on = @ends_on, lead_id = @lead_id,
    version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: DeleteCycle :exec
DELETE FROM cycles WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListCycleNames :many
SELECT id, name FROM cycles WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListOpenCycles :many
SELECT id, name FROM cycles WHERE workspace_id = @workspace_id AND project_id = @project_id AND completed_at IS NULL ORDER BY starts_on, id;

-- name: ListLeads :many
SELECT DISTINCT lead_id::uuid FROM cycles WHERE workspace_id = @workspace_id AND project_id = @project_id AND lead_id IS NOT NULL;

-- name: ClearLead :many
-- Completed cycles stay as they are. Their lead is in the result.
UPDATE cycles SET lead_id = NULL, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND completed_at IS NULL AND lead_id = sqlc.arg(user_id)::uuid AND project_id <> ALL (sqlc.arg(except_projects)::uuid[])
RETURNING id, project_id;
