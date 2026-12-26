-- +goose Up

-- integration/connection -------------------------------------------------------

ALTER TABLE integration_connections
    DROP CONSTRAINT integration_connections_provider_check,
    ADD CONSTRAINT integration_connections_provider_check CHECK (provider IN ('github', 'slack'));

-- integration/slack ------------------------------------------------------------

-- Who the members of the workspace are in Slack. Somebody without a row was not looked up yet.
CREATE TABLE slack_people (
    workspace_id  uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    connection_id uuid NOT NULL,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- The address that was looked up. The row counts for nothing once the account has another one.
    email         text NOT NULL,
    slack_id      text, -- empty when Slack knows nobody with this address
    -- The conversation of the app with this person, once there is one.
    conversation  text,
    PRIMARY KEY (workspace_id, user_id),
    CONSTRAINT slack_people_conversation_check CHECK (conversation IS NULL OR slack_id IS NOT NULL),
    CONSTRAINT slack_people_connection_fkey FOREIGN KEY (workspace_id, connection_id)
        REFERENCES integration_connections (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT slack_people_member_fkey FOREIGN KEY (workspace_id, user_id)
        REFERENCES memberships (workspace_id, user_id) ON DELETE CASCADE
);
CREATE INDEX slack_people_user_idx ON slack_people (user_id);
CREATE INDEX slack_people_connection_idx ON slack_people (workspace_id, connection_id);

ALTER TABLE slack_people ENABLE ROW LEVEL SECURITY;
ALTER TABLE slack_people FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON slack_people
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- notify -----------------------------------------------------------------------

ALTER TABLE notification_settings
    DROP CONSTRAINT notification_settings_channel_check,
    ADD CONSTRAINT notification_settings_channel_check CHECK (channel IN ('in_app', 'email', 'slack'));

ALTER TABLE notifications
    -- The reason in a direct message, if that is wanted, like email_reason.
    ADD COLUMN slack_reason text CHECK (slack_reason IN ('mention', 'assignment', 'comment', 'status', 'due_date', 'cycle')),
    -- waiting: a job will send it. sending: it may have arrived, so nobody sends it again.
    -- dropped: it never arrives there, or nobody knows whether it did.
    ADD COLUMN slack_state text CHECK (slack_state IN ('waiting', 'sending', 'sent', 'dropped')),
    -- The job that is sending it.
    ADD COLUMN slack_job bigint,
    ADD CONSTRAINT notifications_slack_check CHECK ((slack_state IS NULL) = (slack_reason IS NULL) AND (slack_state IS NOT DISTINCT FROM 'sending') = (slack_job IS NOT NULL));
CREATE INDEX notifications_slack_idx ON notifications (workspace_id) WHERE slack_state IN ('waiting', 'sending');

-- +goose Down
DROP INDEX notifications_slack_idx;
ALTER TABLE notifications NO FORCE ROW LEVEL SECURITY; -- so that the owner of the table finds them
DELETE FROM notifications WHERE NOT in_app AND email_reason IS NULL;
ALTER TABLE notifications FORCE ROW LEVEL SECURITY;
ALTER TABLE notifications DROP COLUMN slack_job, DROP COLUMN slack_state, DROP COLUMN slack_reason;
ALTER TABLE notification_settings NO FORCE ROW LEVEL SECURITY;
DELETE FROM notification_settings WHERE channel = 'slack';
ALTER TABLE notification_settings FORCE ROW LEVEL SECURITY;
ALTER TABLE notification_settings
    DROP CONSTRAINT notification_settings_channel_check,
    ADD CONSTRAINT notification_settings_channel_check CHECK (channel IN ('in_app', 'email'));
DROP TABLE slack_people;
ALTER TABLE integration_connections NO FORCE ROW LEVEL SECURITY;
DELETE FROM integration_connections WHERE provider = 'slack';
ALTER TABLE integration_connections FORCE ROW LEVEL SECURITY;
ALTER TABLE integration_connections
    DROP CONSTRAINT integration_connections_provider_check,
    ADD CONSTRAINT integration_connections_provider_check CHECK (provider IN ('github'));
