-- +goose Up

-- identity ---------------------------------------------------------------------

ALTER TABLE users
    ADD COLUMN title               text NOT NULL DEFAULT '',
    -- An IANA name, or empty while the user has not chosen one.
    ADD COLUMN timezone            text NOT NULL DEFAULT '',
    ADD COLUMN theme               text NOT NULL DEFAULT 'system' CHECK (theme IN ('light', 'dark', 'system')),
    ADD COLUMN password_changed_at timestamptz;
-- Until now nobody could change a password.
UPDATE users SET password_changed_at = created_at;
ALTER TABLE users
    ALTER COLUMN password_changed_at SET DEFAULT now(),
    ALTER COLUMN password_changed_at SET NOT NULL;

-- Written at most once every 5 minutes.
ALTER TABLE sessions ADD COLUMN last_used_at timestamptz;
UPDATE sessions SET last_used_at = created_at;
ALTER TABLE sessions
    ALTER COLUMN last_used_at SET DEFAULT now(),
    ALTER COLUMN last_used_at SET NOT NULL;

-- One row per request for a reset link. The link is computed from the ID and the secret
-- key, so it is not stored. At most one row per address is open, which means that it is
-- neither closed nor expired.
CREATE TABLE password_resets (
    id         uuid PRIMARY KEY,
    email      text NOT NULL,
    -- Empty when nobody has the address: asking for a link does the same work either way.
    user_id    uuid REFERENCES users (id) ON DELETE CASCADE,
    -- Whether the link was asked for by email. Only those count towards the limit.
    emailed    boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    -- When the link was used, or replaced by a newer one.
    closed_at  timestamptz
);
CREATE INDEX password_resets_email_idx ON password_resets (email, created_at);
CREATE INDEX password_resets_user_id_idx ON password_resets (user_id);
CREATE INDEX password_resets_expires_at_idx ON password_resets (expires_at);

-- workspace --------------------------------------------------------------------

ALTER TABLE workspaces
    ADD COLUMN description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 160),
    ADD COLUMN timezone    text NOT NULL DEFAULT 'UTC',
    ADD COLUMN week_start  text NOT NULL DEFAULT 'monday' CHECK (week_start IN ('monday', 'sunday', 'saturday')),
    -- Changes with every change of the settings, so that nobody overwrites one they have not seen.
    ADD COLUMN version     int NOT NULL DEFAULT 1,
    -- An archived workspace is invisible to everyone, but keeps its slug until it is purged.
    ADD COLUMN archived_at timestamptz;
CREATE INDEX workspaces_archived_at_idx ON workspaces (archived_at) WHERE archived_at IS NOT NULL;

-- platform/event ---------------------------------------------------------------

-- Deleting a workspace deletes its events, and PostgreSQL looks for the ones that each of
-- them caused. Without an index, that reads all events again for every single one.
CREATE INDEX events_cause_idx ON events (workspace_id, cause_id) WHERE cause_id IS NOT NULL;

-- +goose Down
DROP INDEX events_cause_idx;
ALTER TABLE workspaces
    DROP COLUMN description, DROP COLUMN timezone, DROP COLUMN week_start, DROP COLUMN version, DROP COLUMN archived_at;
DROP TABLE password_resets;
ALTER TABLE sessions DROP COLUMN last_used_at;
ALTER TABLE users DROP COLUMN title, DROP COLUMN timezone, DROP COLUMN theme, DROP COLUMN password_changed_at;
