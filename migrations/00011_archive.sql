-- +goose Up

-- workitem ---------------------------------------------------------------------

-- For the archive page, and for the daily job that deletes what was archived long enough ago.
CREATE INDEX work_items_archived_idx ON work_items (workspace_id, archived_at, id) WHERE archived_at IS NOT NULL;

-- The list of projects and the overview count all work items. With these two columns in the index
-- they do not have to read the rows. `make load` measures it.
DROP INDEX work_items_status_idx;
CREATE INDEX work_items_status_idx ON work_items (workspace_id, project_id, status_id) INCLUDE (archived_at, due_date);

-- platform/event ---------------------------------------------------------------

-- The app cannot change or delete events. What is deleted for good takes its history along, and
-- these two functions are the only way to do that. They work in the workspace of the
-- transaction, whatever the caller asks for, because they run with the rights of the owner.

-- Deletes all events about work items that are deleted for good. It refuses anything that is
-- still there: the history of that is append only (AD-2).
-- +goose StatementBegin
CREATE FUNCTION forget_events(subjects uuid[]) RETURNS void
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

-- Deletes some of the events of a project and says how many. The records of work items that
-- were deleted stay. It refuses a project that is not archived, or that can still be restored.
-- +goose StatementBegin
CREATE FUNCTION forget_project_events(project uuid, max_rows int) RETURNS int
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    workspace uuid := NULLIF(current_setting('app.workspace_id', true), '')::uuid;
    doomed    uuid[];
BEGIN
    IF NOT EXISTS (SELECT FROM public.projects
        WHERE workspace_id = workspace AND id = project AND archived_at <= now() - INTERVAL '90 days') THEN
        RAISE EXCEPTION 'only the history of a project that was archived 90 days ago can be deleted';
    END IF;
    doomed := ARRAY(SELECT id FROM public.events
        WHERE workspace_id = workspace AND project_id = project AND type <> 'work_item.deleted' LIMIT max_rows);
    UPDATE public.events SET cause_id = NULL WHERE workspace_id = workspace AND cause_id = ANY (doomed);
    DELETE FROM public.events WHERE workspace_id = workspace AND id = ANY (doomed);
    RETURN cardinality(doomed);
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION forget_project_events(uuid, int);
DROP FUNCTION forget_events(uuid[]);
DROP INDEX work_items_status_idx;
CREATE INDEX work_items_status_idx ON work_items (workspace_id, project_id, status_id);
DROP INDEX work_items_archived_idx;
