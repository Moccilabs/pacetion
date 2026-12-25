-- +goose Up

-- workitem ---------------------------------------------------------------------

-- The name of someone without an account, which an import found in the file. Choosing an
-- assignee replaces it.
ALTER TABLE work_items ADD COLUMN assignee_text text CHECK (char_length(assignee_text) BETWEEN 1 AND 255);
ALTER TABLE work_items ADD CONSTRAINT work_items_one_assignee CHECK (assignee_id IS NULL OR assignee_text IS NULL);

-- integration ------------------------------------------------------------------

-- One uploaded file. It starts as a draft, which creates nothing. After that it is an entry
-- in the history.
CREATE TABLE imports (
    id            uuid PRIMARY KEY,
    workspace_id  uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    project_id    uuid NOT NULL,
    file_name     text NOT NULL,
    delimiter     text NOT NULL CHECK (char_length(delimiter) = 1),
    columns       text[] NOT NULL,
    row_count     int NOT NULL,
    state         text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'running', 'completed', 'failed')),
    -- What people decided about the columns and their values.
    mapping       jsonb NOT NULL,
    -- Counts the changes of the mapping, so that nobody overwrites one they have not seen.
    version       int NOT NULL DEFAULT 1,
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    -- Whoever confirms it. The work items are created with their permissions.
    started_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    started_at    timestamptz,
    finished_at   timestamptz,
    created_count int NOT NULL DEFAULT 0,
    left_out_count int NOT NULL DEFAULT 0,
    label_count   int NOT NULL DEFAULT 0, -- new ones
    text_name_count int NOT NULL DEFAULT 0, -- people without an account
    failure       text, -- a code
    CONSTRAINT imports_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT imports_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    -- Every row of the file is accounted for.
    CONSTRAINT imports_every_row CHECK (state NOT IN ('completed', 'failed') OR created_count + left_out_count = row_count)
);
CREATE INDEX imports_project_idx ON imports (workspace_id, project_id);
CREATE INDEX imports_created_by_idx ON imports (created_by);
CREATE INDEX imports_started_by_idx ON imports (started_by);

ALTER TABLE imports ENABLE ROW LEVEL SECURITY;
ALTER TABLE imports FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON imports
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- The rows of the file. They are deleted a week after the import, or after an abandoned draft.
CREATE TABLE import_rows (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    import_id    uuid NOT NULL,
    -- The number that a spreadsheet shows next to it. The names of the columns are in row 1.
    number       int NOT NULL,
    cells        jsonb NOT NULL, -- a list of texts
    -- A row changes its state in the transaction that creates its work item, so that an
    -- import that was interrupted never creates one twice.
    state        text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'created', 'left_out')),
    problems     jsonb, -- why it was left out
    kept_name    text, -- the assignee without an account
    PRIMARY KEY (workspace_id, import_id, number),
    CONSTRAINT import_rows_import_fkey FOREIGN KEY (workspace_id, import_id)
        REFERENCES imports (workspace_id, id) ON DELETE CASCADE
);

ALTER TABLE import_rows ENABLE ROW LEVEL SECURITY;
ALTER TABLE import_rows FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON import_rows
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- platform/event ---------------------------------------------------------------

-- Set for everything that an import creates, so that thousands of rows do not become
-- thousands of notifications.
ALTER TABLE events ADD COLUMN import_id uuid;

-- +goose Down
ALTER TABLE events DROP COLUMN import_id;
DROP TABLE import_rows, imports;
ALTER TABLE work_items DROP CONSTRAINT work_items_one_assignee;
ALTER TABLE work_items DROP COLUMN assignee_text;
