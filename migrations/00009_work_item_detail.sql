-- +goose Up

-- document ---------------------------------------------------------------------

-- The version of packages/editor-schema that the blocks were written with (AD-14), and whoever
-- saved them last.
ALTER TABLE documents
    ADD COLUMN schema_version int NOT NULL DEFAULT 1,
    ADD COLUMN updated_by uuid REFERENCES users (id) ON DELETE SET NULL;
CREATE INDEX documents_updated_by_idx ON documents (updated_by);

-- workitem ---------------------------------------------------------------------

-- A sub-task is a work item with a parent in the same project. The app keeps parents from going
-- in a circle, with the project locked.
ALTER TABLE work_items ADD CONSTRAINT work_items_project_id_id_key UNIQUE (workspace_id, project_id, id);
ALTER TABLE work_items
    ADD COLUMN parent_id uuid CONSTRAINT work_items_not_own_parent CHECK (parent_id <> id),
    ADD CONSTRAINT work_items_parent_fkey FOREIGN KEY (workspace_id, project_id, parent_id)
        REFERENCES work_items (workspace_id, project_id, id) ON DELETE SET NULL (parent_id);
CREATE INDEX work_items_parent_idx ON work_items (workspace_id, project_id, parent_id) WHERE parent_id IS NOT NULL;

-- Two work items that belong together, also of different projects. One row stands for both
-- directions, so the smaller ID always comes first.
CREATE TABLE work_item_links (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    first_id     uuid NOT NULL,
    second_id    uuid NOT NULL,
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, first_id, second_id),
    CONSTRAINT work_item_links_order CHECK (first_id < second_id),
    CONSTRAINT work_item_links_first_fkey FOREIGN KEY (workspace_id, first_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT work_item_links_second_fkey FOREIGN KEY (workspace_id, second_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX work_item_links_second_idx ON work_item_links (workspace_id, second_id);
CREATE INDEX work_item_links_created_by_idx ON work_item_links (created_by);

ALTER TABLE work_item_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_item_links FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON work_item_links
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

CREATE TABLE work_item_comments (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    work_item_id uuid NOT NULL,
    -- Plain text. <@ID of a person> stands for a mention, which also has a row of its own.
    body         text NOT NULL CHECK (body <> ''),
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    version      int NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    edited_at    timestamptz,
    CONSTRAINT work_item_comments_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT work_item_comments_item_fkey FOREIGN KEY (workspace_id, work_item_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX work_item_comments_item_idx ON work_item_comments (workspace_id, work_item_id, id);
CREATE INDEX work_item_comments_created_by_idx ON work_item_comments (created_by);

ALTER TABLE work_item_comments ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_item_comments FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON work_item_comments
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- The people that a comment mentions. They saw the project when it was written, and stay
-- mentioned when they leave the workspace.
CREATE TABLE work_item_comment_mentions (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    comment_id   uuid NOT NULL,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (workspace_id, comment_id, user_id),
    CONSTRAINT work_item_comment_mentions_comment_fkey FOREIGN KEY (workspace_id, comment_id)
        REFERENCES work_item_comments (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX work_item_comment_mentions_user_idx ON work_item_comment_mentions (user_id);

ALTER TABLE work_item_comment_mentions ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_item_comment_mentions FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON work_item_comment_mentions
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- platform/event ---------------------------------------------------------------

-- Set when an event is also about another project, such as a link between work items of two
-- projects. Only people who see both may learn of it (INV-1).
ALTER TABLE events ADD COLUMN other_project_id uuid;
-- For the history of one work item.
CREATE INDEX events_subject_idx ON events (workspace_id, subject_id, id);

-- +goose Down
DROP INDEX events_subject_idx;
ALTER TABLE events DROP COLUMN other_project_id;
DROP TABLE work_item_comment_mentions, work_item_comments, work_item_links;
ALTER TABLE work_items DROP COLUMN parent_id;
ALTER TABLE work_items DROP CONSTRAINT work_items_project_id_id_key;
ALTER TABLE documents DROP COLUMN schema_version, DROP COLUMN updated_by;
