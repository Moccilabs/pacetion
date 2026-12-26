-- +goose Up

-- planning ---------------------------------------------------------------------

ALTER TABLE cycles
    ADD COLUMN completed_by uuid REFERENCES users (id) ON DELETE SET NULL,
    -- The numbers, people and chart of the cycle at the moment it was completed. Nothing changes
    -- them afterwards. internal/readmodel writes and reads this, and version in it says how.
    ADD COLUMN result jsonb,
    ADD CONSTRAINT cycles_result_check CHECK ((completed_at IS NULL) = (result IS NULL));
CREATE INDEX cycles_completed_by_idx ON cycles (completed_by) WHERE completed_by IS NOT NULL;

-- For the reminders, which look for what ends soon every quarter of an hour.
CREATE INDEX cycles_ends_on_idx ON cycles (workspace_id, ends_on) WHERE completed_at IS NULL;

-- notify -----------------------------------------------------------------------

-- A reminder that a cycle ends is about the cycle, and about no single work item. Its due_date is
-- the last day of the cycle.
ALTER TABLE notifications
    ALTER COLUMN work_item_id DROP NOT NULL,
    ADD COLUMN cycle_id uuid, -- no foreign key, for the same reason as the others
    DROP CONSTRAINT notifications_reason_check,
    ADD CONSTRAINT notifications_reason_check CHECK (reason IN ('mention', 'assignment', 'comment', 'status', 'due_date', 'cycle')),
    DROP CONSTRAINT notifications_email_reason_check,
    ADD CONSTRAINT notifications_email_reason_check CHECK (email_reason IN ('mention', 'assignment', 'comment', 'status', 'due_date', 'cycle')),
    ADD CONSTRAINT notifications_subject_check CHECK ((work_item_id IS NULL) = (reason = 'cycle') AND (cycle_id IS NULL) = (reason <> 'cycle'));
CREATE INDEX notifications_cycle_idx ON notifications (workspace_id, cycle_id) WHERE cycle_id IS NOT NULL;

-- +goose Down
DROP INDEX notifications_cycle_idx;
DELETE FROM notifications WHERE reason = 'cycle';
ALTER TABLE notifications
    DROP CONSTRAINT notifications_subject_check,
    DROP COLUMN cycle_id,
    ALTER COLUMN work_item_id SET NOT NULL,
    DROP CONSTRAINT notifications_reason_check,
    ADD CONSTRAINT notifications_reason_check CHECK (reason IN ('mention', 'assignment', 'comment', 'status', 'due_date')),
    DROP CONSTRAINT notifications_email_reason_check,
    ADD CONSTRAINT notifications_email_reason_check CHECK (email_reason IN ('mention', 'assignment', 'comment', 'status', 'due_date'));
DROP INDEX cycles_ends_on_idx;
ALTER TABLE cycles DROP COLUMN result, DROP COLUMN completed_by;
