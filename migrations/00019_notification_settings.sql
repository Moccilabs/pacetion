-- +goose Up

-- notify -----------------------------------------------------------------------

-- What somebody has chosen about one kind of notification in one channel. A missing row stands for
-- the default, which internal/notify knows together with the kinds. The kind 'all' turns a whole
-- channel off and leaves the choices for each kind alone.
CREATE TABLE notification_settings (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind         text NOT NULL,
    channel      text NOT NULL CHECK (channel IN ('in_app', 'email')),
    enabled      boolean NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id, kind, channel),
    CONSTRAINT notification_settings_mentions_check CHECK (enabled OR channel <> 'in_app' OR kind NOT IN ('mention', 'all'))
);
CREATE INDEX notification_settings_user_idx ON notification_settings (user_id);

ALTER TABLE notification_settings ENABLE ROW LEVEL SECURITY;
ALTER TABLE notification_settings FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON notification_settings
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

ALTER TABLE notifications
    DROP CONSTRAINT notifications_reason_check,
    ADD CONSTRAINT notifications_reason_check CHECK (reason IN ('mention', 'assignment', 'comment', 'status', 'due_date')),
    -- For the reason due_date: the date that it reminds of. No event made it, so event_id then
    -- stands for the work item, the person and this date.
    ADD COLUMN due_date date,
    -- False for somebody who only wants an email about this kind. The inbox never shows it.
    ADD COLUMN in_app boolean NOT NULL DEFAULT true,
    -- The reason in an email, if that is wanted: another one than reason when its kind is off there.
    ADD COLUMN email_reason text CHECK (email_reason IN ('mention', 'assignment', 'comment', 'status', 'due_date')),
    -- Whether an email about it still has to go out, and when one did.
    ADD COLUMN awaits_email boolean NOT NULL DEFAULT false,
    ADD COLUMN emailed_at timestamptz,
    ADD CONSTRAINT notifications_awaits_email_check CHECK (NOT awaits_email OR email_reason IS NOT NULL);
CREATE INDEX notifications_email_idx ON notifications (workspace_id, user_id) WHERE awaits_email;

-- workitem ---------------------------------------------------------------------

-- For the reminders, which look for what is due soon every quarter of an hour.
CREATE INDEX work_items_due_date_idx ON work_items (workspace_id, due_date) WHERE due_date IS NOT NULL AND assignee_id IS NOT NULL AND archived_at IS NULL;

-- +goose Down
DROP INDEX work_items_due_date_idx;
DROP INDEX notifications_email_idx;
DELETE FROM notifications WHERE reason = 'due_date' OR NOT in_app;
ALTER TABLE notifications
    DROP COLUMN emailed_at, DROP COLUMN awaits_email, DROP COLUMN email_reason, DROP COLUMN in_app, DROP COLUMN due_date,
    DROP CONSTRAINT notifications_reason_check,
    ADD CONSTRAINT notifications_reason_check CHECK (reason IN ('mention', 'assignment', 'comment', 'status'));
DROP TABLE notification_settings;
