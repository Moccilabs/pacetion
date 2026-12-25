-- +goose Up

-- identity ---------------------------------------------------------------------

-- Written at most once every 5 minutes. Empty until the first request after signing in.
ALTER TABLE users ADD COLUMN last_active_at timestamptz;

-- workspace --------------------------------------------------------------------

-- Changes with every role change, so that an admin cannot overwrite one they have not seen.
ALTER TABLE memberships ADD COLUMN version int NOT NULL DEFAULT 1;

-- Open invites only: accepting or revoking one deletes it, and events keep the history.
-- The link in an invite is computed from its ID and the secret key, so it is not stored.
CREATE TABLE invites (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    email        text NOT NULL CHECK (email = lower(email)),
    role         text NOT NULL CHECK (role IN ('owner', 'admin', 'member', 'guest')),
    invited_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    CONSTRAINT invites_workspace_email_key UNIQUE (workspace_id, email)
);
CREATE INDEX invites_workspace_id_idx ON invites (workspace_id, id DESC);
CREATE INDEX invites_invited_by_idx ON invites (invited_by);

ALTER TABLE invites ENABLE ROW LEVEL SECURITY;
ALTER TABLE invites FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON invites
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- The one link per workspace that lets anyone join as a member. A reset gives it a new ID.
CREATE TABLE join_links (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces (id) ON DELETE CASCADE,
    id           uuid NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL
);

ALTER TABLE join_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE join_links FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON join_links
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- +goose Down
DROP TABLE join_links, invites;
ALTER TABLE memberships DROP COLUMN version;
ALTER TABLE users DROP COLUMN last_active_at;
