-- +goose Up

-- platform/event ---------------------------------------------------------------

-- The service that made a change, such as github. There is no person behind it.
ALTER TABLE events ADD COLUMN integration text;

-- platform/webhook -------------------------------------------------------------

-- For the job that forgets the reports of long ago.
CREATE INDEX webhook_deliveries_received_idx ON webhook_deliveries (received_at);

-- integration/connection -------------------------------------------------------

-- What a workspace has connected. Opening the form makes one, because its ID is part of the
-- address for webhooks, which the other service has to know first.
CREATE TABLE integration_connections (
    id           uuid PRIMARY KEY, -- random: nobody can guess the address
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    provider     text NOT NULL CHECK (provider IN ('github')),
    -- What the module of the provider has to remember. Never a secret.
    settings     jsonb NOT NULL DEFAULT '{}',
    -- What the other service calls the account, such as the name of an organization.
    account      text,
    -- A code: why it no longer works and has to be connected again.
    problem      text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    connected_by uuid REFERENCES users (id) ON DELETE SET NULL,
    connected_at timestamptz, -- empty until the other service has agreed
    version      int NOT NULL DEFAULT 1,
    CONSTRAINT integration_connections_provider_key UNIQUE (workspace_id, provider),
    CONSTRAINT integration_connections_workspace_id_id_key UNIQUE (workspace_id, id)
);
CREATE INDEX integration_connections_connected_by_idx ON integration_connections (connected_by) WHERE connected_by IS NOT NULL;

ALTER TABLE integration_connections ENABLE ROW LEVEL SECURITY;
ALTER TABLE integration_connections FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON integration_connections
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- Its secrets, encrypted by internal/platform/secret with a key that is not in the database.
CREATE TABLE integration_secrets (
    workspace_id  uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    connection_id uuid NOT NULL,
    name          text NOT NULL,
    value         bytea NOT NULL,
    PRIMARY KEY (workspace_id, connection_id, name),
    CONSTRAINT integration_secrets_connection_fkey FOREIGN KEY (workspace_id, connection_id)
        REFERENCES integration_connections (workspace_id, id) ON DELETE CASCADE
);

ALTER TABLE integration_secrets ENABLE ROW LEVEL SECURITY;
ALTER TABLE integration_secrets FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON integration_secrets
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- Leads from the address for webhooks to the workspace, before anything is known about the sender.
-- It says nothing else: the signature decides whether the webhook counts.
CREATE TABLE integration_addresses (
    connection_id uuid PRIMARY KEY REFERENCES integration_connections (id) ON DELETE CASCADE,
    workspace_id  uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE
);
CREATE INDEX integration_addresses_workspace_idx ON integration_addresses (workspace_id);

-- integration/github -----------------------------------------------------------

-- The repositories that the app was installed for. They outlive the connection when they have pull
-- requests, which stay on their work items.
CREATE TABLE github_repositories (
    id             uuid PRIMARY KEY,
    workspace_id   uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    github_id      bigint NOT NULL,
    full_name      text NOT NULL,
    default_branch text NOT NULL,
    -- Its pull requests can name the work items of this project, and of no other one.
    project_id     uuid,
    shared         boolean NOT NULL DEFAULT true,
    version        int NOT NULL DEFAULT 1,
    CONSTRAINT github_repositories_github_id_key UNIQUE (workspace_id, github_id),
    CONSTRAINT github_repositories_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT github_repositories_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE SET NULL (project_id)
);
CREATE INDEX github_repositories_project_idx ON github_repositories (workspace_id, project_id);

ALTER TABLE github_repositories ENABLE ROW LEVEL SECURITY;
ALTER TABLE github_repositories FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON github_repositories
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- What a pull request does to the work items that it completes. A project without a row, and a
-- status that is empty, stand for the default: nothing when a pull request is opened or closed, and
-- the first status of the category done when it is merged.
CREATE TABLE github_status_changes (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL,
    opened_id    uuid,
    merged_id    uuid,
    closed_id    uuid,
    version      int NOT NULL DEFAULT 1,
    PRIMARY KEY (workspace_id, project_id),
    CONSTRAINT github_status_changes_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT github_status_changes_opened_fkey FOREIGN KEY (workspace_id, opened_id)
        REFERENCES project_statuses (workspace_id, id) ON DELETE SET NULL (opened_id),
    CONSTRAINT github_status_changes_merged_fkey FOREIGN KEY (workspace_id, merged_id)
        REFERENCES project_statuses (workspace_id, id) ON DELETE SET NULL (merged_id),
    CONSTRAINT github_status_changes_closed_fkey FOREIGN KEY (workspace_id, closed_id)
        REFERENCES project_statuses (workspace_id, id) ON DELETE SET NULL (closed_id)
);

ALTER TABLE github_status_changes ENABLE ROW LEVEL SECURITY;
ALTER TABLE github_status_changes FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON github_status_changes
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- The newest that is known about a pull request of a repository with a project.
CREATE TABLE github_pull_requests (
    id                uuid PRIMARY KEY,
    workspace_id      uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    repository_id     uuid NOT NULL,
    number            int NOT NULL,
    title             text NOT NULL,
    state             text NOT NULL CHECK (state IN ('open', 'merged', 'closed')),
    author            text NOT NULL, -- a login at GitHub, and nobody here
    url               text NOT NULL,
    -- The time at GitHub of what is stored here: webhooks can arrive in the wrong order.
    github_updated_at timestamptz NOT NULL,
    CONSTRAINT github_pull_requests_number_key UNIQUE (workspace_id, repository_id, number),
    CONSTRAINT github_pull_requests_workspace_id_id_key UNIQUE (workspace_id, id),
    CONSTRAINT github_pull_requests_repository_fkey FOREIGN KEY (workspace_id, repository_id)
        REFERENCES github_repositories (workspace_id, id) ON DELETE CASCADE
);

ALTER TABLE github_pull_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE github_pull_requests FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON github_pull_requests
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

CREATE TABLE github_pull_request_links (
    workspace_id    uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    pull_request_id uuid NOT NULL,
    work_item_id    uuid NOT NULL,
    -- Whether it names the work item after Fixes, Closes or Resolves.
    completes       boolean NOT NULL,
    PRIMARY KEY (workspace_id, pull_request_id, work_item_id),
    CONSTRAINT github_pull_request_links_pull_request_fkey FOREIGN KEY (workspace_id, pull_request_id)
        REFERENCES github_pull_requests (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT github_pull_request_links_item_fkey FOREIGN KEY (workspace_id, work_item_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX github_pull_request_links_item_idx ON github_pull_request_links (workspace_id, work_item_id);

ALTER TABLE github_pull_request_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE github_pull_request_links FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON github_pull_request_links
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- The last state of a pull request that has moved a work item. Each one does so once: whoever moves
-- the work item back afterwards has the last word. It outlives the link, which goes when the pull
-- request no longer names the work item and comes back when it does.
CREATE TABLE github_applied_states (
    workspace_id    uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    pull_request_id uuid NOT NULL,
    work_item_id    uuid NOT NULL,
    state           text NOT NULL CHECK (state IN ('open', 'merged', 'closed')),
    PRIMARY KEY (workspace_id, pull_request_id, work_item_id),
    CONSTRAINT github_applied_states_pull_request_fkey FOREIGN KEY (workspace_id, pull_request_id)
        REFERENCES github_pull_requests (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT github_applied_states_item_fkey FOREIGN KEY (workspace_id, work_item_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX github_applied_states_item_idx ON github_applied_states (workspace_id, work_item_id);

ALTER TABLE github_applied_states ENABLE ROW LEVEL SECURITY;
ALTER TABLE github_applied_states FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON github_applied_states
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- The webhooks of the last 30 days: what arrived, and what became of it.
CREATE TABLE github_deliveries (
    id            uuid PRIMARY KEY,
    workspace_id  uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    connection_id uuid NOT NULL,
    event         text NOT NULL, -- such as pull_request.closed
    repository    text,          -- its name at that time
    number        int,           -- of the pull request
    -- The few parts of the webhook that the job needs.
    report        jsonb NOT NULL,
    state         text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'done', 'failed')),
    outcome       text, -- a code, once it is done
    codes         text[] NOT NULL DEFAULT '{}', -- the work items that the outcome is about
    received_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT github_deliveries_connection_fkey FOREIGN KEY (workspace_id, connection_id)
        REFERENCES integration_connections (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX github_deliveries_connection_idx ON github_deliveries (workspace_id, connection_id, id);
CREATE INDEX github_deliveries_received_idx ON github_deliveries (workspace_id, received_at);

ALTER TABLE github_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE github_deliveries FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON github_deliveries
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- +goose Down
DROP TABLE github_deliveries, github_applied_states, github_pull_request_links, github_pull_requests, github_status_changes, github_repositories;
DROP TABLE integration_addresses, integration_secrets, integration_connections;
DROP INDEX webhook_deliveries_received_idx;
ALTER TABLE events DROP COLUMN integration;
