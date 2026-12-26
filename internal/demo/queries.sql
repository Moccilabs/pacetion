-- name: LockDemos :exec
-- Demos are opened one after the other, so that many visitors at once cannot pass the limits.
SELECT pg_advisory_xact_lock(hashtext('pacetion.demo'));

-- name: AddressRetryAfter :one
-- Seconds until the oldest of the latest max_demos from an address no longer counts; 0 when there
-- are fewer.
SELECT coalesce((
    SELECT ceil(extract(epoch FROM created_at + sqlc.arg(time_window)::interval - now()))
    FROM demos WHERE address_hash = sqlc.arg(address_hash)::bytea AND created_at > now() - sqlc.arg(time_window)::interval
    ORDER BY created_at DESC
    OFFSET sqlc.arg(max_demos)::int - 1 LIMIT 1
), 0)::int AS seconds;

-- name: SpaceRetryAfter :one
-- Seconds until fewer than max_demos are active; 0 when that is so now.
SELECT coalesce((
    SELECT ceil(extract(epoch FROM expires_at - now()))
    FROM demos WHERE expires_at > now()
    ORDER BY expires_at DESC
    OFFSET sqlc.arg(max_demos)::int - 1 LIMIT 1
), 0)::int AS seconds;

-- name: ReserveDemo :exec
INSERT INTO demos (id, slug, visitor_id, people, address_hash, expires_at)
VALUES (@id, @slug, @visitor_id, @people, sqlc.arg(address_hash)::bytea, now() + sqlc.arg(lifetime)::interval);

-- name: HoldDemo :one
-- Keeps a demo from being deleted while the transaction adds to it. Returns nothing when it has ended.
SELECT id FROM demos WHERE id = @id AND expires_at > now() FOR KEY SHARE;

-- name: StartDemo :one
-- Returns nothing when the preparation took so long that the demo has expired by now.
UPDATE demos SET expires_at = now() + sqlc.arg(lifetime)::interval WHERE id = @id AND expires_at > now() RETURNING expires_at;

-- name: GetDemoOfVisitor :one
SELECT slug, expires_at FROM demos WHERE visitor_id = @visitor_id AND expires_at > now();

-- name: ForgetAddresses :exec
UPDATE demos SET address_hash = NULL WHERE address_hash IS NOT NULL AND created_at <= now() - sqlc.arg(time_window)::interval;

-- name: EndDemo :exec
-- Gives the place back at once. Only what counts is remembered for the address.
UPDATE demos SET expires_at = now(), address_hash = CASE WHEN sqlc.arg(counts)::boolean THEN address_hash END WHERE id = @id;

-- name: ListExpiredDemos :many
-- Without those of which nothing is left but the row that counts for an address.
SELECT id FROM demos WHERE expires_at <= now() AND (people <> '{}' OR address_hash IS NULL) ORDER BY expires_at;

-- name: LockDemo :one
SELECT visitor_id, people, (address_hash IS NOT NULL)::boolean AS counts FROM demos WHERE id = @id FOR UPDATE;

-- name: EmptyDemo :exec
UPDATE demos SET people = '{}' WHERE id = @id;

-- name: DeleteDemo :exec
DELETE FROM demos WHERE id = @id;
