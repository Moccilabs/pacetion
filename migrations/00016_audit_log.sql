-- +goose Up

-- ee/audit ---------------------------------------------------------------------

-- Who changed access, settings and security. The app can only add rows (migrate.go): they go away
-- together with their workspace, and in no other way. Names are copies from the moment of the
-- change, and there are no foreign keys to people and projects, so that nothing that happens to
-- them later changes an entry.
CREATE TABLE audit_entries (
    id            uuid PRIMARY KEY,
    workspace_id  uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    event         text NOT NULL,
    actor_id      uuid, -- empty when the system acted
    actor_name    text NOT NULL DEFAULT '',
    subject_type  text NOT NULL,
    subject_id    uuid, -- empty when it is the installation
    subject_name  text NOT NULL DEFAULT '',
    subject_email text NOT NULL DEFAULT '', -- only of a person
    project_id    uuid,
    project_name  text NOT NULL DEFAULT '',
    changes       jsonb NOT NULL DEFAULT '{}' -- like events.changes, without the values of secrets
);
CREATE INDEX audit_entries_created_idx ON audit_entries (workspace_id, created_at DESC, id DESC);
CREATE INDEX audit_entries_actor_idx ON audit_entries (workspace_id, actor_id, created_at DESC, id DESC);

ALTER TABLE audit_entries ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_entries FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON audit_entries
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- Since when this installation records: the first license with the audit log. No row means that
-- there never was one. The app can add the row, but never change or remove it.
CREATE TABLE audit_recording (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    since     timestamptz NOT NULL DEFAULT now()
);

-- How often a type of event, such as a failed sign-in, happened to an account within the hour that
-- began at since. Only the first of them get an entry each, and the rest a single one when the hour
-- is over.
CREATE TABLE audit_failures (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    event   text NOT NULL,
    since   timestamptz NOT NULL,
    count   int NOT NULL,
    PRIMARY KEY (user_id, event)
);

-- workspace --------------------------------------------------------------------

-- Deleting a workspace takes its audit log along. So the app can only do that at the end of the
-- 90 days in which the workspace can come back, and it cannot say that they began earlier. Nor can it
-- give the ID, and with it the log, to another workspace. The owner of the tables still can at any
-- time.
-- +goose StatementBegin
CREATE FUNCTION refuse_early_purge() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    may_all boolean := pg_has_role(current_user, (SELECT relowner FROM pg_class WHERE oid = TG_RELID), 'MEMBER');
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF NOT may_all AND (OLD.archived_at IS NULL OR OLD.archived_at > now() - INTERVAL '90 days') THEN
            RAISE EXCEPTION 'only a workspace that was deleted 90 days ago can be purged' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN OLD;
    END IF;
    IF NOT may_all THEN
        IF TG_OP = 'UPDATE' AND NEW.id <> OLD.id THEN
            RAISE EXCEPTION 'the ID of a workspace never changes' USING ERRCODE = 'insufficient_privilege';
        END IF;
        -- now() is the start of the transaction, however long that is ago. OLD is empty for a new row.
        IF NEW.archived_at IS DISTINCT FROM OLD.archived_at
            AND NEW.archived_at NOT BETWEEN now() AND greatest(now(), clock_timestamp()) THEN
            RAISE EXCEPTION 'a workspace can only be deleted now' USING ERRCODE = 'insufficient_privilege';
        END IF;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER workspaces_refuse_early_purge BEFORE INSERT OR UPDATE OR DELETE ON workspaces FOR EACH ROW EXECUTE FUNCTION refuse_early_purge();

-- +goose Down
DROP TRIGGER workspaces_refuse_early_purge ON workspaces;
DROP FUNCTION refuse_early_purge();
DROP TABLE audit_failures, audit_recording, audit_entries;
