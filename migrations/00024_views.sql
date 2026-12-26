-- +goose Up

-- planning ---------------------------------------------------------------------

-- A saved view of the work items of a project: a name for filters, columns and an order. It never
-- holds results, which depend on who looks (INV-1).
CREATE TABLE views (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL,
    name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    -- Whose personal view it is: nobody else learns that it exists. Empty for one that is shared
    -- with everyone who sees the project.
    owner_id     uuid,
    -- What internal/platform/worklist calls ViewSettings. format in it says how to read them.
    settings     jsonb NOT NULL,
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    version      int NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT views_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    -- Whoever leaves the workspace takes their personal views along. Shared ones stay.
    CONSTRAINT views_owner_fkey FOREIGN KEY (workspace_id, owner_id)
        REFERENCES memberships (workspace_id, user_id) ON DELETE CASCADE
);
CREATE INDEX views_project_idx ON views (workspace_id, project_id, id);
CREATE INDEX views_owner_idx ON views (workspace_id, owner_id) WHERE owner_id IS NOT NULL;
-- Deleting an account looks here.
CREATE INDEX views_created_by_idx ON views (created_by) WHERE created_by IS NOT NULL;
CREATE INDEX views_updated_by_idx ON views (updated_by) WHERE updated_by IS NOT NULL;

ALTER TABLE views ENABLE ROW LEVEL SECURITY;
ALTER TABLE views FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON views
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- platform/event ---------------------------------------------------------------

-- The only person who may learn of the event, such as a change of their personal view. It is no
-- foreign key: once their account is gone, nobody may.
ALTER TABLE events ADD COLUMN private_to uuid;

-- +goose Down
-- Without the column, everyone who sees the project would learn of them.
DELETE FROM events WHERE private_to IS NOT NULL;
ALTER TABLE events DROP COLUMN private_to;
DROP TABLE views;
