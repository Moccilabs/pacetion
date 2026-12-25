-- name: LockLicense :exec
-- Two admins who save a key at once take turns, also while there is none yet.
SELECT pg_advisory_xact_lock(hashtext('pacetion.license'));

-- name: GetLicense :one
-- Always one row. The columns of the license are empty when there is none, and there is no latest
-- time before the first license.
SELECT coalesce(l.key, '') AS key, coalesce(l.version, 0)::int AS version, l.reminded_at,
       now()::timestamptz AS database_time, c.latest_at
FROM (SELECT) AS always LEFT JOIN instance_license l ON true LEFT JOIN instance_clock c ON true;

-- name: SaveLicense :exec
INSERT INTO instance_license (key, installed_by) VALUES (@key, sqlc.arg(installed_by)::uuid)
ON CONFLICT (singleton) DO UPDATE SET key = excluded.key, version = instance_license.version + 1,
    installed_by = excluded.installed_by, installed_at = now(), reminded_at = NULL;

-- name: StartClock :exec
-- Does nothing when it runs already.
INSERT INTO instance_clock (latest_at) VALUES (now()) ON CONFLICT (singleton) DO NOTHING;

-- name: SetReminded :exec
UPDATE instance_license SET reminded_at = now();

-- name: RaiseClock :execrows
-- Follows the clock of the database, but never past the given time, and at most once an hour.
UPDATE instance_clock SET latest_at = least(now(), sqlc.arg(reachable)::timestamptz)
WHERE least(now(), sqlc.arg(reachable)::timestamptz) >= latest_at + interval '1 hour';
