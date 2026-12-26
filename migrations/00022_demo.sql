-- +goose Up

-- demo -------------------------------------------------------------------------

-- The workspaces of a public demo, one per visitor. An installation without demo mode has none.
-- A row is there before its workspace, so that many visitors at once cannot pass the limits, and it
-- goes last, so that nothing of a demo stays behind when a process stops halfway.
CREATE TABLE demos (
    id           uuid PRIMARY KEY, -- also the ID of the workspace
    slug         text NOT NULL, -- of the workspace
    visitor_id   uuid NOT NULL UNIQUE,
    -- The accounts of the demo, with that of the visitor. Empty once a demo that its visitor did not
    -- wait for was deleted: the row then only counts for the address.
    people       uuid[] NOT NULL,
    -- Stands for the network address that the visitor came from. Emptied after an hour, which is as
    -- long as it counts.
    address_hash bytea,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL
);
CREATE INDEX demos_expires_idx ON demos (expires_at);
CREATE INDEX demos_address_idx ON demos (address_hash, created_at) WHERE address_hash IS NOT NULL;

-- events -----------------------------------------------------------------------

-- Deleting an account looks here for what it did. Without these, that reads the events of everybody.
CREATE INDEX events_actor_idx ON events (actor_id) WHERE actor_id IS NOT NULL;
CREATE INDEX instance_events_actor_idx ON instance_events (actor_id) WHERE actor_id IS NOT NULL;

-- workspace --------------------------------------------------------------------

-- Workspaces of a demo can be deleted at any time, by a transaction that says that it runs for the
-- demo. A workspace is one from its first moment or never, so this opens no way to delete another.
ALTER TABLE workspaces ADD COLUMN is_demo boolean NOT NULL DEFAULT false;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION refuse_early_purge() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    may_all boolean := pg_has_role(current_user, (SELECT relowner FROM pg_class WHERE oid = TG_RELID), 'MEMBER');
    in_demo boolean := coalesce(current_setting('app.demo', true), '') = 'on';
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF NOT may_all AND NOT (OLD.is_demo AND in_demo)
            AND (OLD.archived_at IS NULL OR OLD.archived_at > now() - INTERVAL '90 days') THEN
            RAISE EXCEPTION 'only a workspace that was deleted 90 days ago can be purged' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN OLD;
    END IF;
    IF NOT may_all THEN
        IF TG_OP = 'UPDATE' AND NEW.id <> OLD.id THEN
            RAISE EXCEPTION 'the ID of a workspace never changes' USING ERRCODE = 'insufficient_privilege';
        END IF;
        IF TG_OP = 'UPDATE' AND NEW.is_demo <> OLD.is_demo OR TG_OP = 'INSERT' AND NEW.is_demo AND NOT in_demo THEN
            RAISE EXCEPTION 'only a new workspace can be one of a demo' USING ERRCODE = 'insufficient_privilege';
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

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION refuse_early_purge() RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog, public, pg_temp AS $$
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
ALTER TABLE workspaces DROP COLUMN is_demo;
DROP INDEX instance_events_actor_idx, events_actor_idx;
DROP TABLE demos;
