-- name: CreatePage :one
INSERT INTO pages (id, workspace_id, project_id, title, document_id, created_by, updated_by, parent_id, rank)
VALUES (@id, @workspace_id, @project_id, @title, @document_id, sqlc.arg(created_by)::uuid, sqlc.arg(created_by)::uuid, sqlc.narg(parent_id)::uuid, @rank)
RETURNING *;

-- name: GetPage :one
SELECT * FROM pages WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL;

-- name: GetEvenArchived :one
SELECT * FROM pages WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockPage :one
SELECT * FROM pages WHERE workspace_id = @workspace_id AND id = @id AND archived_at IS NULL FOR NO KEY UPDATE;

-- name: ListPages :many
-- In the order in which they were made: their IDs grow with the time.
SELECT p.id, p.title, p.created_at, p.parent_id, p.rank, (f.user_id IS NOT NULL)::boolean AS is_favorite
FROM pages p LEFT JOIN page_favorites f ON f.workspace_id = p.workspace_id AND f.page_id = p.id AND f.user_id = @user_id
WHERE p.workspace_id = @workspace_id AND p.project_id = @project_id AND p.archived_at IS NULL AND p.id > sqlc.arg(after)::uuid
ORDER BY p.id LIMIT sqlc.arg(max_rows)::int;

-- name: GetTree :one
-- When a page of the project got its place last, and how many can be restored, each with what is below it.
SELECT coalesce(max(moved_at), 'epoch')::timestamptz AS moved_at,
    count(*) FILTER (WHERE archived_with = id AND archived_at > now() - sqlc.arg(retention)::interval) AS archived
FROM pages WHERE workspace_id = @workspace_id AND project_id = @project_id;

-- name: SetTitle :one
UPDATE pages SET title = @title, updated_by = sqlc.arg(updated_by)::uuid, version = version + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ListAncestors :many
-- The page itself and the ones that it is below, up to the top.
WITH RECURSIVE above AS (
    SELECT p.id, p.parent_id, 1 AS level FROM pages p WHERE p.workspace_id = @workspace_id AND p.id = @id
    UNION ALL
    SELECT p.id, p.parent_id, a.level + 1 FROM above a JOIN pages p ON p.workspace_id = @workspace_id AND p.id = a.parent_id
    WHERE a.level < 100
)
SELECT id FROM above ORDER BY level;

-- name: GetHeight :one
-- How many levels a page has with what is below it.
WITH RECURSIVE below AS (
    SELECT p.id, 1 AS level FROM pages p WHERE p.workspace_id = @workspace_id AND p.id = @id
    UNION ALL
    SELECT p.id, b.level + 1 FROM below b JOIN pages p ON p.workspace_id = @workspace_id AND p.parent_id = b.id
    WHERE b.level < 100 AND p.archived_with IS NOT DISTINCT FROM sqlc.narg(archived_with)::uuid
)
SELECT max(level)::int FROM below;

-- name: RankAfter :one
-- The rank of what comes next below the same page, or nothing at the end. Archived pages keep their place.
SELECT coalesce(min(rank), '')::text FROM pages
WHERE workspace_id = @workspace_id AND project_id = @project_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid AND rank > sqlc.arg(rank)::text AND id <> @moved;

-- name: LastRank :one
SELECT coalesce(max(rank), '')::text FROM pages
WHERE workspace_id = @workspace_id AND project_id = @project_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid AND id <> @moved;

-- name: ListOrder :many
SELECT id FROM pages WHERE workspace_id = @workspace_id AND project_id = @project_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid ORDER BY rank, id;

-- name: SetRanks :exec
UPDATE pages p SET rank = o.rank
FROM (SELECT unnest(sqlc.arg(ids)::uuid[]) AS id, unnest(sqlc.arg(ranks)::text[]) AS rank) o
WHERE p.workspace_id = @workspace_id AND p.id = o.id AND p.rank <> o.rank;

-- name: PlacePage :one
-- The project is locked, so this time grows from one move to the next.
UPDATE pages SET parent_id = sqlc.narg(parent_id)::uuid, rank = @rank, moved_at = clock_timestamp() WHERE workspace_id = @workspace_id AND id = @id
RETURNING *;

-- name: ArchivePages :many
-- The page and everything below it that is not archived yet.
WITH RECURSIVE below AS (
    SELECT p.id FROM pages p WHERE p.workspace_id = @workspace_id AND p.id = @id AND p.archived_at IS NULL
    UNION ALL
    SELECT p.id FROM below b JOIN pages p ON p.workspace_id = @workspace_id AND p.parent_id = b.id WHERE p.archived_at IS NULL
)
UPDATE pages SET archived_at = now(), archived_by = sqlc.arg(archived_by)::uuid, archived_with = sqlc.arg(id)::uuid, moved_at = clock_timestamp()
FROM below WHERE pages.workspace_id = @workspace_id AND pages.id = below.id
RETURNING pages.id;

-- name: RestorePages :many
UPDATE pages SET archived_at = NULL, archived_by = NULL, archived_with = NULL, moved_at = clock_timestamp()
WHERE workspace_id = @workspace_id AND archived_with = sqlc.arg(id)::uuid
RETURNING id;

-- name: AddFavorite :execrows
INSERT INTO page_favorites (workspace_id, page_id, user_id) VALUES (@workspace_id, @page_id, @user_id) ON CONFLICT DO NOTHING;

-- name: RemoveFavorite :execrows
DELETE FROM page_favorites WHERE workspace_id = @workspace_id AND page_id = @page_id AND user_id = @user_id;

-- name: IsFavorite :one
SELECT EXISTS (SELECT FROM page_favorites WHERE workspace_id = @workspace_id AND page_id = @page_id AND user_id = @user_id);

-- name: Visit :execrows
-- At most once a minute for as long as it is the page that was opened last.
INSERT INTO page_visits (workspace_id, page_id, user_id) VALUES (@workspace_id, @page_id, @user_id)
ON CONFLICT (workspace_id, user_id, page_id) DO UPDATE SET opened_at = now()
WHERE page_visits.opened_at < now() - INTERVAL '1 minute' OR EXISTS (
    SELECT FROM page_visits later WHERE later.workspace_id = @workspace_id AND later.user_id = @user_id AND later.opened_at > page_visits.opened_at
);

-- name: ListKnownMentions :many
SELECT mention_id FROM page_mentions WHERE workspace_id = @workspace_id AND page_id = @page_id;

-- name: AddMentions :exec
INSERT INTO page_mentions (workspace_id, page_id, mention_id, user_id)
SELECT @workspace_id, @page_id, m.id, m.user_id FROM (SELECT unnest(sqlc.arg(ids)::uuid[]) AS id, unnest(sqlc.arg(user_ids)::uuid[]) AS user_id) m
ON CONFLICT DO NOTHING;

-- name: AddStrangers :exec
-- The same for mentions of people who may not see the page.
INSERT INTO page_mentions (workspace_id, page_id, mention_id) SELECT @workspace_id, @page_id, unnest(sqlc.arg(ids)::uuid[]) ON CONFLICT DO NOTHING;

-- name: AddFiles :exec
INSERT INTO page_files (workspace_id, page_id, file_id) SELECT @workspace_id, @page_id, unnest(sqlc.arg(file_ids)::uuid[]) ON CONFLICT DO NOTHING;

-- name: ListFilePages :many
-- The pages that have some files, without archived ones.
SELECT f.file_id, f.page_id, p.project_id FROM page_files f JOIN pages p ON p.workspace_id = f.workspace_id AND p.id = f.page_id
WHERE f.workspace_id = @workspace_id AND f.file_id = ANY (sqlc.arg(file_ids)::uuid[]) AND p.archived_at IS NULL;

-- name: ListNeededFiles :many
SELECT DISTINCT file_id FROM page_files WHERE workspace_id = @workspace_id AND file_id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListSomePages :many
-- Any pages of a project, for deleting them.
SELECT id FROM pages WHERE workspace_id = @workspace_id AND project_id = @project_id LIMIT sqlc.arg(max_rows)::int;

-- name: LockExpired :many
-- Pages that were archived long enough ago, in any project.
SELECT id, project_id FROM pages WHERE workspace_id = @workspace_id AND archived_at <= now() - sqlc.arg(retention)::interval
ORDER BY archived_at, id LIMIT sqlc.arg(max_rows)::int FOR UPDATE SKIP LOCKED;

-- name: DeletePages :exec
DELETE FROM pages WHERE workspace_id = @workspace_id AND id = ANY (sqlc.arg(ids)::uuid[]);
