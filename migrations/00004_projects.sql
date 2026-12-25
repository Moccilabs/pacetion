-- +goose Up

-- project ----------------------------------------------------------------------

CREATE TABLE projects (
    id                   uuid PRIMARY KEY,
    workspace_id         uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name                 text NOT NULL,
    -- The current one. project_identifiers decides who may have it.
    identifier           text NOT NULL,
    description          text NOT NULL DEFAULT '',
    lead_id              uuid,
    visibility           text NOT NULL CHECK (visibility IN ('workspace', 'private')),
    -- Changes with every change of the settings, so that nobody overwrites one they have not seen.
    version              int NOT NULL DEFAULT 1,
    -- The same for the order of the statuses.
    status_order_version int NOT NULL DEFAULT 1,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    -- An archived project is hidden with everything in it.
    archived_at          timestamptz,
    CONSTRAINT projects_workspace_id_id_key UNIQUE (workspace_id, id),
    -- Leaving the workspace clears the lead with an event before this has to.
    CONSTRAINT projects_lead_fkey FOREIGN KEY (workspace_id, lead_id)
        REFERENCES memberships (workspace_id, user_id) ON DELETE SET NULL (lead_id)
);
CREATE INDEX projects_lead_idx ON projects (workspace_id, lead_id);

ALTER TABLE projects ENABLE ROW LEVEL SECURITY;
ALTER TABLE projects FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON projects
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- Every identifier a project has or had, so that old links keep working and codes of work
-- items stay unique. It outlives the project: then project_id is empty.
CREATE TABLE project_identifiers (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    identifier   text NOT NULL CHECK (identifier ~ '^[A-Z][A-Z0-9]{1,5}$'),
    project_id   uuid,
    PRIMARY KEY (workspace_id, identifier),
    CONSTRAINT project_identifiers_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE SET NULL (project_id)
);
CREATE INDEX project_identifiers_project_idx ON project_identifiers (workspace_id, project_id);

ALTER TABLE project_identifiers ENABLE ROW LEVEL SECURITY;
ALTER TABLE project_identifiers FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON project_identifiers
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- Guests, who see only the projects they are in, and the people of private projects. The
-- lead of a private project always has a row.
CREATE TABLE project_members (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL,
    user_id      uuid NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT project_members_project_user_key UNIQUE (workspace_id, project_id, user_id),
    CONSTRAINT project_members_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT project_members_member_fkey FOREIGN KEY (workspace_id, user_id)
        REFERENCES memberships (workspace_id, user_id) ON DELETE CASCADE
);
CREATE INDEX project_members_user_idx ON project_members (workspace_id, user_id);

ALTER TABLE project_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE project_members FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON project_members
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

CREATE TABLE project_statuses (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL,
    name         text NOT NULL,
    category     text NOT NULL CHECK (category IN ('open', 'in_progress', 'done')),
    color        text NOT NULL, -- the name of a design token
    position     int NOT NULL,
    version      int NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT project_statuses_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT project_statuses_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX project_statuses_name_key ON project_statuses (workspace_id, project_id, lower(name));

ALTER TABLE project_statuses ENABLE ROW LEVEL SECURITY;
ALTER TABLE project_statuses FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON project_statuses
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- For the work items of all projects. An item has at most one label of the group type.
CREATE TABLE labels (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    label_group  text NOT NULL CHECK (label_group IN ('type', 'area')),
    name         text NOT NULL,
    description  text NOT NULL DEFAULT '',
    color        text NOT NULL, -- the name of a design token
    version      int NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT labels_workspace_id_id_key UNIQUE (workspace_id, id)
);
CREATE UNIQUE INDEX labels_name_key ON labels (workspace_id, label_group, lower(name));

ALTER TABLE labels ENABLE ROW LEVEL SECURITY;
ALTER TABLE labels FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON labels
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- platform/event ---------------------------------------------------------------

-- Set for everything inside a project, so that only people who see the project learn of it.
-- Like subject_id, it is no foreign key: events outlive what they are about.
ALTER TABLE events ADD COLUMN project_id uuid;
CREATE INDEX events_project_idx ON events (workspace_id, project_id, created_at DESC) WHERE project_id IS NOT NULL;

-- +goose Down
DROP INDEX events_project_idx;
ALTER TABLE events DROP COLUMN project_id;
DROP TABLE labels, project_statuses, project_members, project_identifiers, projects;
