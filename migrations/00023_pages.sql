-- +goose Up

-- document ---------------------------------------------------------------------

ALTER TABLE documents
    -- What people edit together, as Yjs stores it. Only the collab service makes and changes it
    -- (AD-6), once, from seed. It is NULL until somebody opens the text for the first time, and for
    -- texts that people save as a whole.
    ADD COLUMN state bytea,
    DROP CONSTRAINT documents_owner_type_check,
    ADD CONSTRAINT documents_owner_type_check CHECK (owner_type IN ('work_item', 'page'));

-- content ----------------------------------------------------------------------

CREATE TABLE pages (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL,
    -- Empty until somebody writes one. The app then calls the page "Untitled".
    title        text NOT NULL DEFAULT '' CHECK (char_length(title) <= 255),
    document_id  uuid NOT NULL,
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    -- Whoever changed the title last, and when. The document says the same about the text.
    updated_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    version      int NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT pages_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT pages_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT pages_document_fkey FOREIGN KEY (workspace_id, document_id)
        REFERENCES documents (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX pages_project_idx ON pages (workspace_id, project_id, id);
CREATE INDEX pages_document_idx ON pages (workspace_id, document_id);
CREATE INDEX pages_created_by_idx ON pages (created_by);
CREATE INDEX pages_updated_by_idx ON pages (updated_by);

ALTER TABLE pages ENABLE ROW LEVEL SECURITY;
ALTER TABLE pages FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON pages
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- +goose Down
DROP TABLE pages;
ALTER TABLE documents NO FORCE ROW LEVEL SECURITY; -- so that the owner of the table finds them
DELETE FROM documents WHERE owner_type = 'page';
ALTER TABLE documents FORCE ROW LEVEL SECURITY;
ALTER TABLE documents
    DROP CONSTRAINT documents_owner_type_check,
    ADD CONSTRAINT documents_owner_type_check CHECK (owner_type IN ('work_item')),
    DROP COLUMN state;
