-- +goose Up

-- platform/storage -------------------------------------------------------------

-- A file that belongs to a workspace. The content is on the disk of the server or in S3, under
-- a name made of the two IDs. What people called the file is only here.
CREATE TABLE files (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    -- pending while the content arrives, stored once all of it is there, and ready when the
    -- owner has taken it. Nobody but the uploader learns of a file that is not ready.
    state        text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'stored', 'ready')),
    -- Whether it was uploaded for something that is still being written, such as a comment. Then it may
    -- stay stored for days. All others are taken at once, unless the server was killed.
    waits        boolean NOT NULL DEFAULT false,
    -- What it was uploaded for, such as a work item. The module that owns the owner decides who may
    -- read the file, and says whether it still needs it.
    owner_type   text NOT NULL,
    owner_id     uuid NOT NULL,
    location     text NOT NULL CHECK (location IN ('disk', 's3')),
    name         text NOT NULL CHECK (name <> ''),
    size         bigint NOT NULL DEFAULT 0 CHECK (size >= 0),
    -- Found out from the content. Everything but an image that browsers can show is application/octet-stream.
    content_type text NOT NULL DEFAULT 'application/octet-stream',
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT files_workspace_id_id_key UNIQUE (workspace_id, id)
);
CREATE INDEX files_unfinished_idx ON files (workspace_id, created_at) WHERE state <> 'ready';
CREATE INDEX files_created_by_idx ON files (created_by);

ALTER TABLE files ENABLE ROW LEVEL SECURITY;
ALTER TABLE files FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON files
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- The same for the pictures of people, who belong to no workspace.
CREATE TABLE user_files (
    id           uuid PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    state        text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'stored', 'ready')),
    location     text NOT NULL CHECK (location IN ('disk', 's3')),
    name         text NOT NULL CHECK (name <> ''),
    size         bigint NOT NULL DEFAULT 0 CHECK (size >= 0),
    content_type text NOT NULL DEFAULT 'application/octet-stream',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_files_user_idx ON user_files (user_id);

-- identity ---------------------------------------------------------------------

ALTER TABLE users ADD COLUMN picture_id uuid CONSTRAINT users_picture_fkey REFERENCES user_files (id) ON DELETE SET NULL;
CREATE INDEX users_picture_idx ON users (picture_id) WHERE picture_id IS NOT NULL;

-- workspace --------------------------------------------------------------------

ALTER TABLE workspaces
    ADD COLUMN logo_id uuid,
    ADD CONSTRAINT workspaces_logo_fkey FOREIGN KEY (id, logo_id) REFERENCES files (workspace_id, id) ON DELETE SET NULL (logo_id);
CREATE INDEX workspaces_logo_idx ON workspaces (id, logo_id) WHERE logo_id IS NOT NULL;

-- workitem ---------------------------------------------------------------------

-- A file on a work item, or in one of its comments. Whoever deletes the work item or the
-- comment deletes this row too. The daily job then finds that nobody needs the file any more.
CREATE TABLE work_item_attachments (
    file_id      uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    work_item_id uuid NOT NULL,
    comment_id   uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT work_item_attachments_file_fkey FOREIGN KEY (workspace_id, file_id)
        REFERENCES files (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT work_item_attachments_item_fkey FOREIGN KEY (workspace_id, work_item_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT work_item_attachments_comment_fkey FOREIGN KEY (workspace_id, comment_id)
        REFERENCES work_item_comments (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX work_item_attachments_file_idx ON work_item_attachments (workspace_id, file_id);
CREATE INDEX work_item_attachments_item_idx ON work_item_attachments (workspace_id, work_item_id, file_id);
CREATE INDEX work_item_attachments_comment_idx ON work_item_attachments (workspace_id, comment_id, file_id) WHERE comment_id IS NOT NULL;

ALTER TABLE work_item_attachments ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_item_attachments FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON work_item_attachments
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- +goose Down
DROP TABLE work_item_attachments;
ALTER TABLE workspaces DROP COLUMN logo_id;
ALTER TABLE users DROP COLUMN picture_id;
DROP TABLE user_files, files;
