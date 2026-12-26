-- +goose Up

-- workitem ---------------------------------------------------------------------

-- Since when the assignee has the work item. Empty for work items of nobody.
ALTER TABLE work_items ADD COLUMN assigned_at timestamptz;

-- The owner of the tables sees no rows either while Row-Level Security is forced.
ALTER TABLE work_items NO FORCE ROW LEVEL SECURITY;
ALTER TABLE events NO FORCE ROW LEVEL SECURITY;
-- The history knows who got the work item when. Where it does not, it was so from the beginning.
UPDATE work_items w SET assigned_at = COALESCE((
    SELECT max(e.created_at) FROM events e
    WHERE e.workspace_id = w.workspace_id AND e.subject_id = w.id AND e.type = 'work_item.updated'
      AND e.changes -> 'assignee_id' ->> 'new' = w.assignee_id::text), w.created_at)
WHERE w.assignee_id IS NOT NULL;

-- notify -----------------------------------------------------------------------

-- So far a row said when it was written, which was at the first notification. Now it says since
-- when somebody follows the work item: since they first had something to do with it.
ALTER TABLE work_item_comments NO FORCE ROW LEVEL SECURITY;
ALTER TABLE subscriptions NO FORCE ROW LEVEL SECURITY;
UPDATE subscriptions s SET created_at = i.since FROM (
    SELECT p.work_item_id, p.user_id, min(p.since) AS since FROM (
        SELECT w.id AS work_item_id, w.created_by AS user_id, w.created_at AS since FROM work_items w
        UNION ALL
        SELECT w.id, w.assignee_id, w.assigned_at FROM work_items w
        UNION ALL
        SELECT c.work_item_id, c.created_by, c.created_at FROM work_item_comments c
        UNION ALL
        SELECT e.subject_id, (e.changes -> 'assignee_id' ->> 'new')::uuid, e.created_at FROM events e
        WHERE e.type IN ('work_item.created', 'work_item.updated')
    ) p GROUP BY p.work_item_id, p.user_id
) i
WHERE s.work_item_id = i.work_item_id AND s.user_id = i.user_id AND s.state = 'followed' AND s.created_at > i.since;
ALTER TABLE subscriptions FORCE ROW LEVEL SECURITY;
ALTER TABLE work_item_comments FORCE ROW LEVEL SECURITY;
ALTER TABLE events FORCE ROW LEVEL SECURITY;
ALTER TABLE work_items FORCE ROW LEVEL SECURITY;

-- For the latest comments of all projects.
CREATE INDEX work_item_comments_created_at_idx ON work_item_comments (workspace_id, created_at DESC, id DESC);

-- +goose Down
DROP INDEX work_item_comments_created_at_idx;
ALTER TABLE work_items DROP COLUMN assigned_at;
