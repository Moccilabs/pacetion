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
