-- +goose Up

-- Which application versions may run against this schema (AD-12). A migration that
-- breaks older binaries raises min_app_version in the same transaction.
CREATE TABLE schema_info (
    singleton       boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    min_app_version text NOT NULL
);
INSERT INTO schema_info (min_app_version) VALUES ('0.1.0');

-- identity ---------------------------------------------------------------------

CREATE TABLE users (
    id                uuid PRIMARY KEY,
    name              text NOT NULL,
    email             text NOT NULL CHECK (email = lower(email)),
    password_hash     text NOT NULL,
    is_instance_admin boolean NOT NULL DEFAULT false,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_email_key UNIQUE (email)
);

CREATE TABLE sessions (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash bytea NOT NULL,
    user_agent text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    CONSTRAINT sessions_token_hash_key UNIQUE (token_hash)
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

-- One row per failed sign-in, plus one for every attempt still being checked.
CREATE TABLE login_attempts (
    id           uuid PRIMARY KEY,
    email        text NOT NULL,
    attempted_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX login_attempts_email_idx ON login_attempts (email, attempted_at DESC);
CREATE INDEX login_attempts_attempted_at_idx ON login_attempts (attempted_at);

-- Hash of the setup token printed by the latest `serve`. Empty once the first account exists.
CREATE TABLE instance_setup (
    singleton  boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    token_hash bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- workspace --------------------------------------------------------------------

CREATE TABLE workspaces (
    id         uuid PRIMARY KEY,
    name       text NOT NULL,
    slug       text NOT NULL,
    team_size  text CHECK (team_size IN ('1-5', '6-20', '21-50', '51-200', '201+')),
    use_cases  text[] NOT NULL DEFAULT '{}'
               CHECK (use_cases <@ ARRAY['product', 'engineering', 'design', 'marketing']),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT workspaces_slug_key UNIQUE (slug)
);

CREATE TABLE memberships (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role         text NOT NULL CHECK (role IN ('owner', 'admin', 'member', 'guest')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT memberships_workspace_user_key UNIQUE (workspace_id, user_id)
);
CREATE INDEX memberships_user_id_idx ON memberships (user_id, id);

-- platform/event ---------------------------------------------------------------

-- Facts about the installation itself, which belong to no workspace.
CREATE TABLE instance_events (
    id         uuid PRIMARY KEY,
    type       text NOT NULL,
    actor_id   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX instance_events_first_key ON instance_events (type)
    WHERE type LIKE 'instance.first\_%';

CREATE TABLE events (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    type         text NOT NULL,
    actor_id     uuid REFERENCES users (id) ON DELETE SET NULL,
    subject_type text NOT NULL,
    subject_id   uuid NOT NULL,
    changes      jsonb NOT NULL DEFAULT '{}',
    cause_id     uuid,
    depth        int NOT NULL DEFAULT 0 CHECK (depth BETWEEN 0 AND 5),
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT events_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT events_cause_fkey FOREIGN KEY (workspace_id, cause_id)
        REFERENCES events (workspace_id, id)
);
CREATE INDEX events_workspace_created_idx ON events (workspace_id, created_at DESC);

ALTER TABLE events ENABLE ROW LEVEL SECURITY;
ALTER TABLE events FORCE ROW LEVEL SECURITY;
-- NULLIF: after a transaction ends, the setting reads as '' instead of NULL.
CREATE POLICY workspace_isolation ON events
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- +goose Down
DROP TABLE events, instance_events, memberships, workspaces, instance_setup,
    login_attempts, sessions, users, schema_info;
