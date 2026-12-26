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
SELECT id, name, email, is_instance_admin, title, timezone, theme, password_changed_at, picture_id, (password_hash <> '')::boolean AS has_password,
       (closed_at IS NOT NULL)::boolean AS closed
FROM users WHERE id = @id;

-- name: UpdateUser :execrows
-- Leaves out what is NULL.
UPDATE users SET name = coalesce(sqlc.narg(name), name), title = coalesce(sqlc.narg(title), title),
    timezone = coalesce(sqlc.narg(timezone), timezone), theme = coalesce(sqlc.narg(theme), theme), updated_at = now()
WHERE id = @id;

-- name: LockPicture :one
SELECT picture_id FROM users WHERE id = @id FOR NO KEY UPDATE;

-- name: SetPicture :exec
UPDATE users SET picture_id = @picture_id, updated_at = now() WHERE id = @id;

-- name: ListNeededPictures :many
SELECT picture_id::uuid FROM users WHERE picture_id = ANY (sqlc.arg(ids)::uuid[]);

-- name: SetPassword :exec
UPDATE users SET password_hash = @password_hash, password_changed_at = now(), updated_at = now() WHERE id = @id;

-- name: LockPassword :one
-- Whoever signs in with a password and whoever changes it take turns. FOR SHARE lets
-- several people sign in at once.
SELECT password_hash FROM users WHERE id = @id FOR SHARE;

-- name: LockPasswordForChange :one
SELECT password_hash FROM users WHERE id = @id FOR NO KEY UPDATE;

-- name: ListUserIDsByEmail :many
SELECT id, email FROM users WHERE email = ANY (sqlc.arg(emails)::text[]);

-- name: ListUserNames :many
SELECT id, name FROM users WHERE id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListAccounts :many
-- A closed account has no address any more.
SELECT id, name, (CASE WHEN closed_at IS NULL THEN email ELSE '' END)::text AS email FROM users WHERE id = ANY (sqlc.arg(ids)::uuid[]);

-- name: ListInstanceAdmins :many
SELECT id, email FROM users WHERE is_instance_admin ORDER BY id;

-- name: GetUserByEmail :one
SELECT id, password_hash FROM users WHERE email = @email;

-- name: CreateSession :exec
INSERT INTO sessions (id, user_id, token_hash, user_agent, provider, provider_session, expires_at)
VALUES (@id, @user_id, @token_hash, @user_agent, @provider, @provider_session, now() + sqlc.arg(lifetime)::interval);

-- name: GetSessionUser :one
SELECT u.id, u.is_instance_admin, s.id AS session_id,
       (u.last_active_at IS NULL OR u.last_active_at <= now() - sqlc.arg(activity_interval)::interval)::boolean AS activity_due,
       (s.last_used_at <= now() - sqlc.arg(activity_interval)::interval)::boolean AS session_due
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash AND s.expires_at > now();

-- name: HasSession :one
SELECT EXISTS (SELECT FROM sessions WHERE id = @id AND expires_at > now());

-- name: RecordActivity :exec
-- Requests that arrive together write once.
UPDATE users SET last_active_at = now()
WHERE id = @id AND (last_active_at IS NULL OR last_active_at <= now() - sqlc.arg(activity_interval)::interval);

-- name: RecordSessionUse :exec
UPDATE sessions SET last_used_at = now()
WHERE id = @id AND last_used_at <= now() - sqlc.arg(activity_interval)::interval;

-- name: ListSessions :many
-- The first page starts with the current session, and the later ones leave it out.
SELECT id, user_agent, created_at, last_used_at, provider FROM sessions
WHERE user_id = @user_id AND expires_at > now()
  AND (sqlc.arg(before)::uuid = '00000000-0000-0000-0000-000000000000'
       OR id < sqlc.arg(before)::uuid AND id <> sqlc.arg(current)::uuid)
ORDER BY id = sqlc.arg(current)::uuid DESC, id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: DeleteSession :many
-- Also ends the others that came from the same session at the provider: it is one browser.
DELETE FROM sessions s USING sessions chosen
WHERE chosen.id = @id AND chosen.user_id = @user_id AND s.user_id = chosen.user_id
  AND (s.id = chosen.id OR s.provider_session <> '' AND (s.provider, s.provider_session) = (chosen.provider, chosen.provider_session))
RETURNING s.provider_session;

-- name: DeleteSessionsFrom :exec
-- Somebody who signs in again with the same session at the provider has lost the cookie of the old one.
DELETE FROM sessions WHERE user_id = @user_id AND provider = @provider AND provider_session = @provider_session;

-- name: DeleteOtherSessions :many
-- The kept one can have come from the same session at the provider as another one. That goes on.
DELETE FROM sessions s WHERE s.user_id = @user_id AND s.id <> sqlc.arg(kept)::uuid
RETURNING (CASE WHEN EXISTS (
    SELECT FROM sessions k WHERE k.id = sqlc.arg(kept)::uuid AND k.provider = s.provider AND k.provider_session = s.provider_session
) THEN '' ELSE s.provider_session END)::text AS provider_session;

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

-- name: DeleteLoginAttemptsOf :exec
DELETE FROM login_attempts WHERE email = @email;

-- name: DeleteOldLoginAttempts :execrows
DELETE FROM login_attempts WHERE attempted_at <= now() - sqlc.arg(time_window)::interval;

-- name: LockPasswordResets :exec
-- Requests for one address take turns, so that they cannot pass the limit together.
SELECT pg_advisory_xact_lock(hashtext('pacetion.password_reset'), hashtext(@email::text));

-- name: CountEmailedResets :one
SELECT count(*) FROM password_resets
WHERE email = @email AND emailed AND created_at > now() - sqlc.arg(time_window)::interval;

-- name: ClosePasswordResets :exec
UPDATE password_resets SET closed_at = now() WHERE email = @email AND closed_at IS NULL;

-- name: CreatePasswordReset :exec
INSERT INTO password_resets (id, email, user_id, emailed, expires_at)
VALUES (@id, @email, sqlc.narg(user_id), @emailed, now() + sqlc.arg(lifetime)::interval);

-- name: GetOpenPasswordReset :one
SELECT u.id AS user_id, r.email, r.emailed, (u.password_hash <> '')::boolean AS has_password
FROM password_resets r JOIN users u ON u.id = r.user_id
WHERE r.id = @id AND r.closed_at IS NULL AND r.expires_at > now();

-- name: TakePasswordReset :one
-- Of several people with the same link, only the first one gets a row.
UPDATE password_resets SET closed_at = now()
WHERE id = @id AND user_id IS NOT NULL AND closed_at IS NULL AND expires_at > now()
RETURNING user_id, email;

-- name: DeleteExpiredPasswordResets :execrows
DELETE FROM password_resets WHERE expires_at <= now();

-- name: LockSignInRule :exec
-- For a change of the rule. It waits for the sign-ins that have read the old one, and the next
-- ones wait for it.
SELECT pg_advisory_xact_lock(hashtext('pacetion.sign_in_rule'));

-- name: HoldSignInRule :exec
-- Keeps the rule as it is until the transaction ends. Many can do this at once.
SELECT pg_advisory_xact_lock_shared(hashtext('pacetion.sign_in_rule'));

-- name: GetSignInRule :one
SELECT provider, since FROM sign_in_rule;

-- name: SetSignInRule :exec
-- A rule that is there already keeps its time.
INSERT INTO sign_in_rule (provider) VALUES (@provider) ON CONFLICT (singleton) DO UPDATE SET provider = excluded.provider;

-- name: DeleteSignInRule :exec
DELETE FROM sign_in_rule WHERE provider = @provider;

-- name: EndPasswordSessions :many
-- Admins of the installation may always use a password, and so may the owners.
DELETE FROM sessions s USING users u
WHERE u.id = s.user_id AND s.provider = '' AND NOT u.is_instance_admin AND s.user_id <> ALL (sqlc.arg(owners)::uuid[])
RETURNING s.user_id;

-- name: GetIdentityUser :one
SELECT user_id FROM external_identities WHERE issuer = @issuer AND subject = @subject;

-- name: SaveIdentity :exec
-- An account has one identity per issuer: the one that was connected last.
INSERT INTO external_identities (id, user_id, provider, issuer, subject)
VALUES (@id, @user_id, @provider, @issuer, @subject)
ON CONFLICT (user_id, issuer) DO UPDATE SET provider = excluded.provider, subject = excluded.subject, created_at = now();

-- name: CountIdentityUsers :one
SELECT count(DISTINCT user_id) FROM external_identities WHERE provider = @provider;

-- name: CreatePendingIdentity :exec
INSERT INTO pending_identities (token_hash, user_id, provider, issuer, subject, lifetime, target, expires_at)
VALUES (@token_hash, @user_id, @provider, @issuer, @subject, @lifetime, @target, now() + sqlc.arg(valid_for)::interval);

-- name: GetPendingIdentity :one
SELECT u.email FROM pending_identities p JOIN users u ON u.id = p.user_id
WHERE p.token_hash = @token_hash AND p.provider = @provider AND p.expires_at > now();

-- name: TakePendingIdentity :one
DELETE FROM pending_identities WHERE token_hash = @token_hash AND provider = @provider AND expires_at > now()
RETURNING user_id, issuer, subject, lifetime, target;

-- name: DeleteExpiredPendingIdentities :execrows
DELETE FROM pending_identities WHERE expires_at <= now();

-- name: CreateDemoUsers :exec
INSERT INTO users (id, name, email, title, password_hash)
SELECT unnest(sqlc.arg(ids)::uuid[]), unnest(sqlc.arg(names)::text[]), unnest(sqlc.arg(emails)::text[]), unnest(sqlc.arg(titles)::text[]), '';

-- name: DeleteDemoUsers :exec
DELETE FROM users WHERE id = ANY (sqlc.arg(ids)::uuid[]);

-- name: HasUsersOutside :one
SELECT EXISTS (SELECT FROM users WHERE right(email, char_length(sqlc.arg(ending)::text)) <> sqlc.arg(ending)::text);

-- name: LockIdentity :exec
-- Whatever happens to one identity of an OpenProvider happens one after the other, also while there is
-- no account for it yet.
SELECT pg_advisory_xact_lock(hashtext('pacetion.identity'), hashtext(sqlc.arg(issuer)::text || ' ' || sqlc.arg(subject)::text));

-- name: GetIdentityAccount :one
-- FOR SHARE lets several browsers sign in at once, but not while the account is closed or signed out.
SELECT u.id, (u.closed_at IS NOT NULL)::boolean AS closed
FROM external_identities e JOIN users u ON u.id = e.user_id
WHERE e.issuer = @issuer AND e.subject = @subject
FOR SHARE OF u;

-- name: LockAccount :exec
-- For whoever ends sessions: nobody signs in to the account in the meantime.
SELECT FROM users WHERE id = @id FOR NO KEY UPDATE;

-- name: LockIdentityAccount :one
SELECT u.id, u.email, (u.closed_at IS NOT NULL)::boolean AS closed
FROM external_identities e JOIN users u ON u.id = e.user_id
WHERE e.issuer = @issuer AND e.subject = @subject
FOR NO KEY UPDATE OF u;

-- name: SaveEndedProviderSessions :many
-- Returns those that nobody has ended before.
INSERT INTO ended_provider_sessions (provider, session)
SELECT DISTINCT sqlc.arg(provider)::text, unnest(sqlc.arg(sessions)::text[]) ON CONFLICT DO NOTHING
RETURNING session;

-- name: HasEndedProviderSession :one
SELECT EXISTS (SELECT FROM ended_provider_sessions WHERE provider = @provider AND session = @session);

-- name: DeleteOldEndedProviderSessions :execrows
DELETE FROM ended_provider_sessions WHERE ended_at <= now() - sqlc.arg(age)::interval;

-- name: HasOpenAccount :one
SELECT EXISTS (SELECT FROM users WHERE id = ANY(@ids::uuid[]) AND closed_at IS NULL);

-- name: CloseUser :exec
UPDATE users SET closed_at = coalesce(closed_at, now()), updated_at = now() WHERE id = @id;

-- name: ReopenUser :exec
UPDATE users SET closed_at = NULL, updated_at = now() WHERE id = @id;

-- name: HasUserWithEmail :one
SELECT EXISTS (SELECT FROM users WHERE email = @email);

-- name: SetEmail :exec
UPDATE users SET email = @email, updated_at = now() WHERE id = @id;

-- name: DeleteIdentity :exec
DELETE FROM external_identities WHERE issuer = @issuer AND subject = @subject;

-- name: ListIdentities :many
SELECT e.id, e.subject, u.email, (u.closed_at IS NOT NULL)::boolean AS closed
FROM external_identities e JOIN users u ON u.id = e.user_id
WHERE e.issuer = @issuer AND e.id > sqlc.arg(after)::uuid
ORDER BY e.id LIMIT sqlc.arg(max_rows)::int;

-- name: HasUsersNotFrom :one
-- Whether somebody has an account that does not come from the issuer. Those of a public demo have
-- neither a password nor an identity. A closed account has lost its identity: only the cloud closes any.
SELECT (EXISTS (SELECT FROM users u WHERE u.password_hash <> '' OR u.is_instance_admin
        OR u.closed_at IS NULL AND NOT EXISTS (SELECT FROM external_identities e WHERE e.user_id = u.id))
    OR EXISTS (SELECT FROM external_identities WHERE issuer <> sqlc.arg(issuer)::text))::boolean AS found;

-- name: HasIdentity :one
SELECT EXISTS (SELECT FROM external_identities WHERE issuer = @issuer AND subject = @subject);

-- name: CountOpenAccounts :one
SELECT count(*) FROM users WHERE id = ANY(@ids::uuid[]) AND closed_at IS NULL;
