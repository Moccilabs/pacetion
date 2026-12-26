-- +goose Up

-- content ----------------------------------------------------------------------

ALTER TABLE pages
    -- The page that this one is below, or NULL at the top of the project.
    ADD COLUMN parent_id uuid,
    -- The order among the pages below the same one: a fractional index from platform/rank.
    ADD COLUMN rank text COLLATE "C",
    -- When the page got its place. Whoever moves pages says how new the tree is that they see.
    ADD COLUMN moved_at timestamptz,
    ADD COLUMN archived_at timestamptz,
    ADD COLUMN archived_by uuid REFERENCES users (id) ON DELETE SET NULL,
    -- The page that somebody archived, which took this one along. Exactly these come back together.
    ADD COLUMN archived_with uuid,
    ADD CONSTRAINT pages_project_id_key UNIQUE (workspace_id, project_id, id),
    ADD CONSTRAINT pages_parent_fkey FOREIGN KEY (workspace_id, project_id, parent_id)
        REFERENCES pages (workspace_id, project_id, id) ON DELETE SET NULL (parent_id),
    ADD CONSTRAINT pages_parent_check CHECK (parent_id <> id),
    ADD CONSTRAINT pages_archived_check CHECK ((archived_at IS NULL) = (archived_with IS NULL));

-- The pages that are there already keep the order in which they were made. These are ranks as
-- platform/rank writes them: the number of the page in base 62, after a letter that says how many
-- digits it has.
ALTER TABLE pages NO FORCE ROW LEVEL SECURITY; -- so that the owner of the table finds them
-- +goose StatementBegin
DO $$
DECLARE
    digits CONSTANT text := '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz';
    page   record;
    number bigint;
    room   bigint;
    value  text;
BEGIN
    FOR page IN SELECT id, row_number() OVER (PARTITION BY workspace_id, project_id ORDER BY id) - 1 AS place FROM pages LOOP
        number := page.place;
        room := 62;
        WHILE number >= room LOOP
            number := number - room;
            room := room * 62;
        END LOOP;
        value := '';
        WHILE room > 1 LOOP
            value := substr(digits, (number % 62)::int + 1, 1) || value;
            number := number / 62;
            room := room / 62;
        END LOOP;
        UPDATE pages SET rank = chr(96 + length(value)) || value WHERE id = page.id;
    END LOOP;
END
$$;
-- +goose StatementEnd
ALTER TABLE pages FORCE ROW LEVEL SECURITY;
ALTER TABLE pages ALTER COLUMN rank SET NOT NULL;

CREATE INDEX pages_tree_idx ON pages (workspace_id, project_id, parent_id, rank, id);
CREATE INDEX pages_archived_idx ON pages (workspace_id, archived_at, id) WHERE archived_at IS NOT NULL;
CREATE INDEX pages_archived_with_idx ON pages (workspace_id, archived_with) WHERE archived_with IS NOT NULL;
CREATE INDEX pages_archived_by_idx ON pages (archived_by);

-- Pages that somebody keeps at hand. Nobody else learns of that.
CREATE TABLE page_favorites (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    page_id      uuid NOT NULL,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id, page_id),
    CONSTRAINT page_favorites_page_fkey FOREIGN KEY (workspace_id, page_id)
        REFERENCES pages (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX page_favorites_page_idx ON page_favorites (workspace_id, page_id);
CREATE INDEX page_favorites_user_idx ON page_favorites (user_id);

-- When somebody opened a page last, to the minute. It is as personal as a favorite.
CREATE TABLE page_visits (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    page_id      uuid NOT NULL,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    opened_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id, page_id),
    CONSTRAINT page_visits_page_fkey FOREIGN KEY (workspace_id, page_id)
        REFERENCES pages (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX page_visits_recent_idx ON page_visits (workspace_id, user_id, opened_at DESC);
CREATE INDEX page_visits_page_idx ON page_visits (workspace_id, page_id);
CREATE INDEX page_visits_user_idx ON page_visits (user_id);

-- The mentions of people in the text of a page that were seen already. Whoever is in this list was
-- told about it, if they could see the page then. Each mention in a text has an ID of its own.
CREATE TABLE page_mentions (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    page_id      uuid NOT NULL,
    mention_id   uuid NOT NULL,
    -- Who was mentioned. It is NULL for a mention of somebody who could not see the page.
    user_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, page_id, mention_id),
    CONSTRAINT page_mentions_page_fkey FOREIGN KEY (workspace_id, page_id)
        REFERENCES pages (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX page_mentions_user_idx ON page_mentions (user_id);

-- The images in the text of a page. One that is taken out of the text stays, because an undo brings
-- it back. The daily job deletes the content of those whose page is deleted for good.
CREATE TABLE page_files (
    file_id      uuid NOT NULL,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    page_id      uuid NOT NULL,
    -- A page has the images that somebody copies there from another one, too.
    PRIMARY KEY (workspace_id, file_id, page_id),
    CONSTRAINT page_files_file_fkey FOREIGN KEY (workspace_id, file_id)
        REFERENCES files (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT page_files_page_fkey FOREIGN KEY (workspace_id, page_id)
        REFERENCES pages (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX page_files_page_idx ON page_files (workspace_id, page_id);

-- +goose StatementBegin
DO $$
DECLARE
    name text;
BEGIN
    FOREACH name IN ARRAY ARRAY['page_favorites', 'page_visits', 'page_mentions', 'page_files'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', name);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', name);
        EXECUTE format('CREATE POLICY workspace_isolation ON %I
            USING (workspace_id = NULLIF(current_setting(''app.workspace_id'', true), '''')::uuid)
            WITH CHECK (workspace_id = NULLIF(current_setting(''app.workspace_id'', true), '''')::uuid)', name);
    END LOOP;
END
$$;
-- +goose StatementEnd

-- notify -----------------------------------------------------------------------

ALTER TABLE notifications
    ADD COLUMN page_id uuid, -- no foreign key, for the same reason as the others
    DROP CONSTRAINT notifications_subject_check,
    ADD CONSTRAINT notifications_subject_check CHECK (num_nonnulls(work_item_id, cycle_id, page_id) = 1
        AND (cycle_id IS NULL) = (reason <> 'cycle') AND (page_id IS NULL OR reason = 'mention'));
CREATE INDEX notifications_page_idx ON notifications (workspace_id, page_id) WHERE page_id IS NOT NULL;

-- platform/event ---------------------------------------------------------------

-- The same as before, and also for pages.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION forget_events(subjects uuid[]) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    workspace uuid := NULLIF(current_setting('app.workspace_id', true), '')::uuid;
BEGIN
    IF EXISTS (SELECT FROM public.work_items WHERE workspace_id = workspace AND id = ANY (subjects))
        OR EXISTS (SELECT FROM public.pages WHERE workspace_id = workspace AND id = ANY (subjects))
        OR EXISTS (SELECT FROM public.projects WHERE workspace_id = workspace AND id = ANY (subjects)) THEN
        RAISE EXCEPTION 'the history of what still exists cannot be deleted';
    END IF;
    UPDATE public.events SET cause_id = NULL
    WHERE workspace_id = workspace AND cause_id IN (
        SELECT id FROM public.events WHERE workspace_id = workspace AND subject_type IN ('work_item', 'page') AND subject_id = ANY (subjects));
    DELETE FROM public.events WHERE workspace_id = workspace AND subject_type IN ('work_item', 'page') AND subject_id = ANY (subjects);
END
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION forget_events(subjects uuid[]) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    workspace uuid := NULLIF(current_setting('app.workspace_id', true), '')::uuid;
BEGIN
    IF EXISTS (SELECT FROM public.work_items WHERE workspace_id = workspace AND id = ANY (subjects))
        OR EXISTS (SELECT FROM public.projects WHERE workspace_id = workspace AND id = ANY (subjects)) THEN
        RAISE EXCEPTION 'the history of what still exists cannot be deleted';
    END IF;
    UPDATE public.events SET cause_id = NULL
    WHERE workspace_id = workspace AND cause_id IN (
        SELECT id FROM public.events WHERE workspace_id = workspace AND subject_type = 'work_item' AND subject_id = ANY (subjects));
    DELETE FROM public.events WHERE workspace_id = workspace AND subject_type = 'work_item' AND subject_id = ANY (subjects);
END
$$;
-- +goose StatementEnd
ALTER TABLE notifications NO FORCE ROW LEVEL SECURITY; -- so that the owner of the table finds them
DELETE FROM notifications WHERE page_id IS NOT NULL;
ALTER TABLE notifications FORCE ROW LEVEL SECURITY;
DROP INDEX notifications_page_idx;
ALTER TABLE notifications
    DROP CONSTRAINT notifications_subject_check,
    DROP COLUMN page_id,
    ADD CONSTRAINT notifications_subject_check CHECK ((work_item_id IS NULL) = (reason = 'cycle') AND (cycle_id IS NULL) = (reason <> 'cycle'));
DROP TABLE page_files, page_mentions, page_visits, page_favorites;
-- The version before has no archive, so what was archived is back.
ALTER TABLE pages
    DROP CONSTRAINT pages_archived_check, DROP CONSTRAINT pages_parent_check, DROP CONSTRAINT pages_parent_fkey, DROP CONSTRAINT pages_project_id_key,
    DROP COLUMN archived_with, DROP COLUMN archived_by, DROP COLUMN archived_at, DROP COLUMN moved_at, DROP COLUMN rank, DROP COLUMN parent_id;
