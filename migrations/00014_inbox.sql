-- +goose Up

-- notify -----------------------------------------------------------------------

-- What tells one person that somebody else did something. It says who, why and about what, but
-- never names a title or a text: those are read when it is shown, so nothing old or hidden
-- leaks (INV-1). Everything here belongs to the person, whom nobody else can see this of.
CREATE TABLE notifications (
    id            uuid PRIMARY KEY,
    workspace_id  uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id    uuid NOT NULL,
    -- No foreign keys: a notification stays when these are deleted for good, and says so.
    work_item_id  uuid NOT NULL,
    comment_id    uuid,
    actor_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    reason        text NOT NULL CHECK (reason IN ('mention', 'assignment', 'comment', 'status')),
    -- The event that it is about. Several changes of the status, one after the other, share one
    -- notification: these are the first and the last of them.
    event_id      uuid NOT NULL,
    last_event_id uuid NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    -- Its place in the inbox: when it arrived there, or comes back.
    shown_at      timestamptz NOT NULL,
    read_at       timestamptz,
    first_read_at timestamptz, -- stays when it is unread again, for the share that nobody reads (OKR-1)
    done_at       timestamptz,
    snoozed_until timestamptz,
    CONSTRAINT notifications_user_event_key UNIQUE (workspace_id, user_id, event_id),
    CONSTRAINT notifications_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX notifications_inbox_idx ON notifications (workspace_id, user_id, shown_at DESC, id DESC) WHERE done_at IS NULL;
CREATE INDEX notifications_item_idx ON notifications (workspace_id, work_item_id, user_id);
CREATE INDEX notifications_project_idx ON notifications (workspace_id, project_id);
CREATE INDEX notifications_user_idx ON notifications (user_id);
CREATE INDEX notifications_actor_idx ON notifications (actor_id);
CREATE INDEX notifications_snoozed_idx ON notifications (workspace_id, snoozed_until) WHERE snoozed_until IS NOT NULL;

ALTER TABLE notifications ENABLE ROW LEVEL SECURITY;
ALTER TABLE notifications FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON notifications
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- Who follows a work item, and who has chosen not to. People who create, get or comment on one
-- follow it without a choice of their own; that never changes a row that is here already. For
-- work items that nothing has happened to yet, the row may still be missing.
CREATE TABLE subscriptions (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    work_item_id uuid NOT NULL,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    state        text NOT NULL CHECK (state IN ('followed', 'muted')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, work_item_id, user_id),
    CONSTRAINT subscriptions_item_fkey FOREIGN KEY (workspace_id, work_item_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX subscriptions_user_idx ON subscriptions (user_id);

ALTER TABLE subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE subscriptions FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON subscriptions
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- +goose Down
DROP TABLE subscriptions, notifications;
