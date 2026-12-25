-- name: LockSettings :exec
-- Changes of the settings take turns, also the first one, when there is no row to lock yet.
SELECT pg_advisory_xact_lock(hashtext('pacetion.saml_settings'));

-- name: GetSettings :one
SELECT version, session_hours, saved_id, live_id, enabled FROM saml_settings;

-- name: SaveSettings :exec
INSERT INTO saml_settings (session_hours, saved_id) VALUES (@session_hours, @saved_id)
ON CONFLICT (singleton) DO UPDATE
SET session_hours = excluded.session_hours, saved_id = excluded.saved_id, version = saml_settings.version + 1;

-- name: SetEnabled :exec
UPDATE saml_settings SET enabled = @enabled, version = version + 1;

-- name: UseTestedConnection :exec
-- The connection that has just passed a test is the one that people sign in with from now on,
-- unless an admin has saved another one meanwhile.
UPDATE saml_settings SET live_id = saved_id WHERE saved_id = @id;

-- name: CreateConnection :exec
INSERT INTO saml_connections (id, metadata_url, metadata, entity_id, id_attribute)
VALUES (@id, @metadata_url, @metadata, @entity_id, @id_attribute);

-- name: GetConnection :one
SELECT * FROM saml_connections WHERE id = @id;

-- name: SetMetadata :exec
UPDATE saml_connections SET metadata = @metadata, fetched_at = now() WHERE id = @id;

-- name: SetTestResult :exec
UPDATE saml_connections
SET tested_at = now(), test_passed = @passed, test_problem = @problem, test_text = @text,
    test_subject = @subject, test_email = @email, test_name = @name
WHERE id = @id;

-- name: ListOutdatedConnections :many
SELECT id, metadata_url, entity_id FROM saml_connections
WHERE metadata_url <> '' AND fetched_at <= now() - sqlc.arg(max_age)::interval;

-- name: DeleteUnusedConnections :exec
DELETE FROM saml_connections c
WHERE NOT EXISTS (SELECT FROM saml_settings s WHERE c.id = s.saved_id OR c.id = s.live_id);

-- name: CreateRequest :exec
INSERT INTO saml_requests (id, browser_hash, connection_id, tested_by, target, expires_at)
VALUES (@id, @browser_hash, @connection_id, @tested_by, @target, now() + sqlc.arg(lifetime)::interval);

-- name: TakeRequest :one
DELETE FROM saml_requests WHERE id = @id AND browser_hash = @browser_hash AND expires_at > now()
RETURNING connection_id, tested_by, target;

-- name: DeleteExpiredRequests :execrows
DELETE FROM saml_requests WHERE expires_at <= now();

-- name: UseAssertion :execrows
-- Changes nothing when the assertion was used before.
INSERT INTO saml_used_assertions (hash, expires_at) VALUES (@hash, @expires_at) ON CONFLICT DO NOTHING;

-- name: DeleteExpiredAssertions :execrows
DELETE FROM saml_used_assertions WHERE expires_at <= now();
