-- +goose Up

-- project ----------------------------------------------------------------------

-- The number that the next work item gets. It only grows, so codes are never used twice.
ALTER TABLE projects ADD COLUMN next_number int NOT NULL DEFAULT 1;

-- Lets the status of a work item only be one of its own project.
ALTER TABLE project_statuses
    ADD CONSTRAINT project_statuses_project_id_id_key UNIQUE (workspace_id, project_id, id);

-- document ---------------------------------------------------------------------

-- The formatted texts of other things, such as the description of a work item (AD-6).
CREATE TABLE documents (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    -- What the text belongs to. It is no foreign key, because it can be in several tables.
    owner_type   text NOT NULL CHECK (owner_type IN ('work_item')),
    owner_id     uuid NOT NULL,
    -- BlockNote blocks: what editing starts from. content and plain_text are copies for reading.
    seed         jsonb NOT NULL,
    content      jsonb NOT NULL,
    plain_text   text NOT NULL,
    version      int NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT documents_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT documents_owner_key UNIQUE (workspace_id, owner_type, owner_id)
);

ALTER TABLE documents ENABLE ROW LEVEL SECURITY;
ALTER TABLE documents FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON documents
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- workitem ---------------------------------------------------------------------

CREATE TABLE work_items (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL,
    -- With the identifier of the project it makes the code, such as WEB-12.
    number       int NOT NULL,
    title        text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 255),
    status_id    uuid NOT NULL,
    priority     text NOT NULL DEFAULT 'none' CHECK (priority IN ('none', 'low', 'medium', 'high', 'urgent')),
    assignee_id  uuid,
    due_date     date,
    estimate     int CHECK (estimate BETWEEN 0 AND 100),
    document_id  uuid, -- the description, if there is one
    -- The order that people choose themselves: a fractional index from platform/rank.
    rank         text COLLATE "C" NOT NULL,
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    -- Counts the changes of the fields above. Each one has an event with the same version, which
    -- tells whether two people changed the same field.
    version      int NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    -- An archived item is hidden, and comes back as it was.
    archived_at  timestamptz,
    CONSTRAINT work_items_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT work_items_number_key UNIQUE (workspace_id, project_id, number),
    CONSTRAINT work_items_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    -- Deleting a status gives its items another one first.
    CONSTRAINT work_items_status_fkey FOREIGN KEY (workspace_id, project_id, status_id)
        REFERENCES project_statuses (workspace_id, project_id, id),
    -- Leaving the workspace clears the assignee with an event before this has to.
    CONSTRAINT work_items_assignee_fkey FOREIGN KEY (workspace_id, assignee_id)
        REFERENCES memberships (workspace_id, user_id) ON DELETE SET NULL (assignee_id),
    CONSTRAINT work_items_document_fkey FOREIGN KEY (workspace_id, document_id)
        REFERENCES documents (workspace_id, id) ON DELETE SET NULL (document_id)
);
-- For the list, its groups and the counts of a project.
CREATE INDEX work_items_status_idx ON work_items (workspace_id, project_id, status_id);
CREATE INDEX work_items_rank_idx ON work_items (workspace_id, project_id, rank, id);
CREATE INDEX work_items_assignee_idx ON work_items (workspace_id, assignee_id) WHERE assignee_id IS NOT NULL;
CREATE INDEX work_items_document_idx ON work_items (workspace_id, document_id) WHERE document_id IS NOT NULL;
CREATE INDEX work_items_created_by_idx ON work_items (created_by);

ALTER TABLE work_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_items FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON work_items
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

CREATE TABLE work_item_labels (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    work_item_id uuid NOT NULL,
    label_id     uuid NOT NULL,
    PRIMARY KEY (workspace_id, work_item_id, label_id),
    CONSTRAINT work_item_labels_item_fkey FOREIGN KEY (workspace_id, work_item_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE,
    -- A deleted label disappears from all items. That is one change, with one event.
    CONSTRAINT work_item_labels_label_fkey FOREIGN KEY (workspace_id, label_id)
        REFERENCES labels (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX work_item_labels_label_idx ON work_item_labels (workspace_id, label_id);

ALTER TABLE work_item_labels ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_item_labels FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON work_item_labels
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- platform/event ---------------------------------------------------------------

-- The version that the subject got with the change, for subjects that several people may
-- change at once as long as they do not change the same field.
ALTER TABLE events ADD COLUMN subject_version int;
CREATE INDEX events_subject_version_idx ON events (workspace_id, subject_id, subject_version) WHERE subject_version IS NOT NULL;

-- +goose Down
DROP INDEX events_subject_version_idx;
ALTER TABLE events DROP COLUMN subject_version;
DROP TABLE work_item_labels, work_items, documents;
ALTER TABLE project_statuses DROP CONSTRAINT project_statuses_project_id_id_key;
ALTER TABLE projects DROP COLUMN next_number;
