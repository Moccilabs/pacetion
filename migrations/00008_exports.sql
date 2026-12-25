-- +goose Up

-- integration ------------------------------------------------------------------

-- A copy of the whole workspace that its owner asked for. The file is deleted after 7 days,
-- the entry in the history stays.
CREATE TABLE exports (
    id            uuid PRIMARY KEY,
    workspace_id  uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    state         text NOT NULL DEFAULT 'running' CHECK (state IN ('running', 'completed', 'failed')),
    requested_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz,
    -- How often somebody began to write the file. It is made anew when that was interrupted.
    attempts      int NOT NULL DEFAULT 0,
    file          text, -- its name in platform/storage, while it is there
    size          bigint NOT NULL DEFAULT 0,
    project_count int NOT NULL DEFAULT 0,
    item_count    int NOT NULL DEFAULT 0,
    failure       text, -- a code
    CONSTRAINT exports_finished CHECK ((state = 'running') = (finished_at IS NULL)),
    CONSTRAINT exports_file CHECK (file IS NULL OR state = 'completed')
);
CREATE INDEX exports_workspace_idx ON exports (workspace_id, id DESC);
CREATE UNIQUE INDEX exports_one_running_key ON exports (workspace_id) WHERE state = 'running';
CREATE INDEX exports_requested_by_idx ON exports (requested_by);

ALTER TABLE exports ENABLE ROW LEVEL SECURITY;
ALTER TABLE exports FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON exports
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- +goose Down
DROP TABLE exports;
