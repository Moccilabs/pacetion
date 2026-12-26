-- +goose Up

-- Wider versions of indexes that exist already. A list, a count or a page then finds everything it
-- needs in the index, instead of reading each work item from the table. They cost about 100 bytes
-- more for each row.

-- workitem ---------------------------------------------------------------------

-- What somebody has, in all projects or in one.
DROP INDEX work_items_assignee_idx;
CREATE INDEX work_items_assignee_idx ON work_items (workspace_id, assignee_id, project_id)
    INCLUDE (id, status_id, due_date, priority, assigned_at, created_at, archived_at) WHERE assignee_id IS NOT NULL;

-- What somebody created. Deleting an account looks here in all workspaces, so created_by is first.
DROP INDEX work_items_created_by_idx;
CREATE INDEX work_items_created_by_idx ON work_items (created_by, workspace_id)
    INCLUDE (id, status_id, due_date, priority, created_at, archived_at);

-- For the counts of a project, the groups of its list, and the first rows of a status by due date.
-- With priority and estimate in it, a change of only these also has to write to the indexes.
DROP INDEX work_items_status_idx;
CREATE INDEX work_items_status_idx ON work_items (workspace_id, project_id, status_id, due_date, id)
    INCLUDE (archived_at, priority, estimate, assignee_id);

DROP INDEX work_item_comments_created_by_idx;
CREATE INDEX work_item_comments_created_by_idx ON work_item_comments (created_by, workspace_id) INCLUDE (work_item_id, created_at);

-- notify -----------------------------------------------------------------------

DROP INDEX subscriptions_user_idx;
CREATE INDEX subscriptions_user_idx ON subscriptions (user_id, workspace_id) INCLUDE (work_item_id, state, created_at);

-- readmodel --------------------------------------------------------------------

-- The work items that somebody follows, since when, and what the counts of them need. Without a
-- moment, or only those that they follow since then. A row in subscriptions says who follows one;
-- without a row it is everyone involved, as in the module notify. It is a function because planning
-- all of this costs more than most answers, and the other lists of "Your work" can do without. It has
-- the rights of whoever calls it, so the policies count. The costs say that looking up a row is
-- cheap: nearly all of them are in memory.
-- +goose StatementBegin
CREATE FUNCTION followed_work(follower uuid, followed_since timestamptz)
RETURNS TABLE (id uuid, since timestamptz, status_id uuid, due_date date, priority text)
LANGUAGE plpgsql STABLE SET plan_cache_mode = force_custom_plan SET max_parallel_workers_per_gather = 0 SET jit = off SET random_page_cost = 1.1 AS $$
#variable_conflict use_column
DECLARE
    workspace uuid := NULLIF(current_setting('app.workspace_id', true), '')::uuid;
BEGIN
    RETURN QUERY
    SELECT w.id, y.since, w.status_id, w.due_date, w.priority FROM (
        SELECT f.work_item_id AS id, f.created_at AS since FROM subscriptions f
        WHERE f.workspace_id = workspace AND f.user_id = follower AND f.state = 'followed' AND (followed_since IS NULL OR f.created_at >= followed_since)
        UNION ALL
        SELECT i.id, min(i.since) FROM (
            SELECT a.id, COALESCE(a.assigned_at, a.created_at) AS since FROM work_items a WHERE a.workspace_id = workspace AND a.assignee_id = follower
            UNION ALL
            SELECT c.id, c.created_at FROM work_items c WHERE c.workspace_id = workspace AND c.created_by = follower
            UNION ALL
            SELECT k.work_item_id, k.created_at FROM work_item_comments k WHERE k.workspace_id = workspace AND k.created_by = follower) i
        WHERE NOT EXISTS (
            SELECT FROM subscriptions f WHERE f.workspace_id = workspace AND f.work_item_id = i.id AND f.user_id = follower)
        GROUP BY i.id HAVING followed_since IS NULL OR min(i.since) >= followed_since) y
    JOIN work_items w ON w.workspace_id = workspace AND w.id = y.id
    WHERE w.archived_at IS NULL;
END
$$;
-- +goose StatementEnd

-- With its settings there is only one way to run each query, so making the plans again for every search
-- was for nothing.
ALTER FUNCTION search_work_items(text, boolean, uuid[], int) SET plan_cache_mode = force_generic_plan;

-- +goose Down
ALTER FUNCTION search_work_items(text, boolean, uuid[], int) SET plan_cache_mode = force_custom_plan;
DROP FUNCTION followed_work(uuid, timestamptz);
DROP INDEX subscriptions_user_idx;
CREATE INDEX subscriptions_user_idx ON subscriptions (user_id);
DROP INDEX work_item_comments_created_by_idx;
CREATE INDEX work_item_comments_created_by_idx ON work_item_comments (created_by);
DROP INDEX work_items_status_idx;
CREATE INDEX work_items_status_idx ON work_items (workspace_id, project_id, status_id) INCLUDE (archived_at, due_date);
DROP INDEX work_items_created_by_idx;
CREATE INDEX work_items_created_by_idx ON work_items (created_by);
DROP INDEX work_items_assignee_idx;
CREATE INDEX work_items_assignee_idx ON work_items (workspace_id, assignee_id) WHERE assignee_id IS NOT NULL;
