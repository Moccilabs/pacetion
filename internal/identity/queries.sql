-- name: LockSetup :exec
-- Two setups at once take turns, so the second one sees the first one's account.
SELECT pg_advisory_xact_lock(hashtext('pacetion.setup'));

-- name: HasUsers :one
SELECT EXISTS (SELECT FROM users);

-- name: SetSetupToken :exec
INSERT INTO instance_setup (token_hash) VALUES (@token_hash)
ON CONFLICT (singleton) DO UPDATE SET token_hash = excluded.token_hash, created_at = now();

-- name: GetSetupToken :one
SELECT token_hash FROM instance_setup;

-- name: DeleteSetupToken :exec
DELETE FROM instance_setup;

-- name: CreateUser :exec
INSERT INTO users (id, name, email, password_hash, is_instance_admin)
VALUES (@id, @name, @email, @password_hash, @is_instance_admin);

-- name: GetUser :one
SELECT id, name, email, is_instance_admin FROM users WHERE id = @id;

-- name: ListUserIDsByEmail :many
SELECT id, email FROM users WHERE email = ANY (sqlc.arg(emails)::text[]);

-- name: ListUserNames :many
SELECT id, name FROM users WHERE id = ANY (sqlc.arg(ids)::uuid[]);

-- name: GetUserByEmail :one
SELECT id, name, email, is_instance_admin, password_hash FROM users WHERE email = @email;

-- name: CreateSession :exec
INSERT INTO sessions (id, user_id, token_hash, user_agent, expires_at)
VALUES (@id, @user_id, @token_hash, @user_agent, now() + sqlc.arg(lifetime)::interval);

-- name: GetSessionUser :one
SELECT u.id, u.is_instance_admin, s.id AS session_id,
       (u.last_active_at IS NULL OR u.last_active_at <= now() - sqlc.arg(activity_interval)::interval)::boolean AS activity_due
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash AND s.expires_at > now();

-- name: RecordActivity :exec
-- Requests that arrive together write once.
UPDATE users SET last_active_at = now()
WHERE id = @id AND (last_active_at IS NULL OR last_active_at <= now() - sqlc.arg(activity_interval)::interval);

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = @id;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= now();

-- name: LockLoginAttempts :exec
-- Attempts for one email take turns, so parallel guesses cannot pass the limit.
SELECT pg_advisory_xact_lock(hashtext('pacetion.login'), hashtext(@email::text));

-- name: LoginRetryAfter :one
-- Seconds until the oldest of the latest max_attempts leaves the window; 0 when there are fewer.
SELECT coalesce((
    SELECT ceil(extract(epoch FROM a.attempted_at + sqlc.arg(time_window)::interval - now()))
    FROM login_attempts a
    WHERE a.email = @email AND a.attempted_at > now() - sqlc.arg(time_window)::interval
    ORDER BY a.attempted_at DESC
    OFFSET sqlc.arg(max_attempts)::int - 1 LIMIT 1
), 0)::int AS seconds;

-- name: AddLoginAttempt :exec
INSERT INTO login_attempts (id, email) VALUES (@id, @email);

-- name: DeleteLoginAttempt :exec
DELETE FROM login_attempts WHERE id = @id;

-- name: DeleteOldLoginAttempts :execrows
DELETE FROM login_attempts WHERE attempted_at <= now() - sqlc.arg(time_window)::interval;
