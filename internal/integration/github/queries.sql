-- name: SaveRepositories :execrows
INSERT INTO github_repositories (id, workspace_id, github_id, full_name, default_branch)
SELECT unnest(sqlc.arg(ids)::uuid[]), sqlc.arg(workspace_id)::uuid, unnest(sqlc.arg(github_ids)::bigint[]), unnest(sqlc.arg(full_names)::text[]), unnest(sqlc.arg(default_branches)::text[])
ON CONFLICT (workspace_id, github_id) DO UPDATE SET full_name = excluded.full_name, default_branch = excluded.default_branch, shared = true
WHERE (github_repositories.full_name, github_repositories.default_branch, github_repositories.shared) IS DISTINCT FROM (excluded.full_name, excluded.default_branch, true);

-- name: UnshareOthers :execrows
UPDATE github_repositories SET shared = false
WHERE workspace_id = @workspace_id AND shared AND github_id <> ALL (sqlc.arg(github_ids)::bigint[]);

-- name: ListRepositories :many
-- One that is no longer shared only matters while it has a project.
SELECT r.id, r.full_name, r.default_branch, r.project_id, r.shared, r.version,
    (SELECT count(DISTINCT l.work_item_id) FROM github_pull_requests p
        JOIN github_pull_request_links l ON l.workspace_id = p.workspace_id AND l.pull_request_id = p.id
        WHERE p.workspace_id = r.workspace_id AND p.repository_id = r.id)::int AS linked_count
FROM github_repositories r
WHERE r.workspace_id = @workspace_id AND (r.shared OR r.project_id IS NOT NULL)
    AND (sqlc.narg(only)::uuid IS NULL OR r.id = sqlc.narg(only))
    AND (sqlc.narg(after)::uuid IS NULL OR (lower(r.full_name), r.id) >
        (SELECT lower(a.full_name), a.id FROM github_repositories a WHERE a.workspace_id = @workspace_id AND a.id = sqlc.narg(after)))
ORDER BY lower(r.full_name), r.id
LIMIT sqlc.arg(max_rows)::int;

-- name: FindRepository :one
SELECT * FROM github_repositories WHERE workspace_id = @workspace_id AND github_id = @github_id;

-- name: LockRepository :one
-- Webhooks about one repository take turns, also with whoever gives it another project.
SELECT * FROM github_repositories WHERE workspace_id = @workspace_id AND id = @id FOR NO KEY UPDATE;

-- name: SetRepositoryProject :exec
UPDATE github_repositories SET project_id = @project_id, version = version + 1 WHERE workspace_id = @workspace_id AND id = @id;

-- name: SetRepositoryNames :exec
UPDATE github_repositories SET full_name = @full_name, default_branch = @default_branch WHERE workspace_id = @workspace_id AND id = @id;

-- name: DeleteUnusedRepositories :exec
DELETE FROM github_repositories r
WHERE r.workspace_id = @workspace_id
    AND NOT EXISTS (SELECT FROM github_pull_requests p WHERE p.workspace_id = r.workspace_id AND p.repository_id = r.id);

-- name: ReleaseRepositories :exec
UPDATE github_repositories SET shared = false, project_id = NULL, version = version + 1 WHERE workspace_id = @workspace_id;

-- name: ListStatusChanges :many
SELECT r.project_id::uuid AS project_id, c.opened_id, c.merged_id, c.closed_id, coalesce(c.version, 0)::int AS version
FROM (SELECT DISTINCT project_id FROM github_repositories WHERE github_repositories.workspace_id = @workspace_id AND project_id IS NOT NULL) r
LEFT JOIN github_status_changes c ON c.workspace_id = @workspace_id AND c.project_id = r.project_id
ORDER BY r.project_id;

-- name: GetStatusChanges :one
SELECT * FROM github_status_changes WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- name: SaveStatusChanges :one
-- Whoever calls it has locked the connection and compared the version. Version 0 stands for no row.
INSERT INTO github_status_changes (workspace_id, project_id, opened_id, merged_id, closed_id)
VALUES (@workspace_id, @project_id, @opened_id, @merged_id, @closed_id)
ON CONFLICT (workspace_id, project_id) DO UPDATE
    SET opened_id = excluded.opened_id, merged_id = excluded.merged_id, closed_id = excluded.closed_id, version = github_status_changes.version + 1
RETURNING *;

-- name: DeleteStatusChanges :exec
DELETE FROM github_status_changes WHERE workspace_id = @workspace_id;

-- name: FindPullRequest :one
SELECT * FROM github_pull_requests WHERE workspace_id = @workspace_id AND repository_id = @repository_id AND number = @number;

-- name: SavePullRequest :one
INSERT INTO github_pull_requests (id, workspace_id, repository_id, number, title, state, author, url, github_updated_at)
VALUES (@id, @workspace_id, @repository_id, @number, @title, @state, @author, @url, @github_updated_at)
ON CONFLICT (workspace_id, repository_id, number) DO UPDATE
    SET title = excluded.title, state = excluded.state, author = excluded.author, url = excluded.url, github_updated_at = excluded.github_updated_at
RETURNING *;

-- name: ListLinks :many
SELECT * FROM github_pull_request_links WHERE workspace_id = @workspace_id AND pull_request_id = @pull_request_id ORDER BY work_item_id;

-- name: SaveLink :exec
INSERT INTO github_pull_request_links (workspace_id, pull_request_id, work_item_id, completes)
VALUES (@workspace_id, @pull_request_id, @work_item_id, @completes)
ON CONFLICT (workspace_id, pull_request_id, work_item_id) DO UPDATE SET completes = excluded.completes;

-- name: DeleteLink :exec
DELETE FROM github_pull_request_links WHERE workspace_id = @workspace_id AND pull_request_id = @pull_request_id AND work_item_id = @work_item_id;

-- name: ListAppliedStates :many
SELECT work_item_id, state FROM github_applied_states WHERE workspace_id = @workspace_id AND pull_request_id = @pull_request_id;

-- name: SaveAppliedState :exec
INSERT INTO github_applied_states (workspace_id, pull_request_id, work_item_id, state)
VALUES (@workspace_id, @pull_request_id, @work_item_id, @state)
ON CONFLICT (workspace_id, pull_request_id, work_item_id) DO UPDATE SET state = excluded.state;

-- name: AddDelivery :execrows
-- Nothing is stored when the connection was deleted meanwhile.
INSERT INTO github_deliveries (id, workspace_id, connection_id, event, repository, number, report)
SELECT sqlc.arg(id)::uuid, c.workspace_id, c.id, sqlc.arg(event)::text, sqlc.narg(repository)::text, sqlc.narg(number)::int, sqlc.arg(report)::jsonb
FROM integration_connections c WHERE c.workspace_id = @workspace_id AND c.id = sqlc.arg(connection_id);

-- name: LockDelivery :one
SELECT * FROM github_deliveries WHERE workspace_id = @workspace_id AND id = @id FOR NO KEY UPDATE;

-- name: FinishDelivery :exec
UPDATE github_deliveries SET state = @state, outcome = sqlc.narg(outcome), codes = @codes WHERE workspace_id = @workspace_id AND id = @id;

-- name: ListDeliveries :many
SELECT id, event, repository, number, state, outcome, codes, received_at FROM github_deliveries
WHERE workspace_id = @workspace_id AND connection_id = @connection_id AND (sqlc.narg(before)::uuid IS NULL OR id < sqlc.narg(before))
ORDER BY id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: DeleteOldDeliveries :exec
DELETE FROM github_deliveries WHERE workspace_id = @workspace_id AND received_at < now() - sqlc.arg(retention)::interval;

-- name: WaitAgain :exec
UPDATE github_deliveries SET state = 'waiting' WHERE workspace_id = @workspace_id AND id = @id;
