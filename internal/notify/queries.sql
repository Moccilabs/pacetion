-- name: LockInbox :exec
-- Until the transaction ends, nobody else puts anything into the inbox of this person. So
-- shown_at grows in the order in which people can see the rows, and "everything up to here"
-- never covers one that they have not seen.
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(workspace_id)::uuid::text || sqlc.arg(user_id)::uuid::text, 14));

-- name: CreateNotification :execrows
-- Nothing happens for an event that the person was already told about.
INSERT INTO notifications (id, workspace_id, user_id, project_id, work_item_id, comment_id, actor_id, reason, event_id, last_event_id, shown_at)
VALUES (@id, @workspace_id, @user_id, @project_id, @work_item_id, @comment_id, @actor_id, @reason, @event_id, @event_id, clock_timestamp())
ON CONFLICT ON CONSTRAINT notifications_user_event_key DO NOTHING;

-- name: LockStatusNotifications :many
-- What a person was told about the status of one work item because of one other person.
SELECT * FROM notifications
WHERE workspace_id = @workspace_id AND work_item_id = @work_item_id AND user_id = @user_id AND actor_id IS NOT DISTINCT FROM sqlc.narg(actor_id)::uuid AND reason = 'status'
ORDER BY last_event_id DESC
FOR UPDATE;

-- name: StretchNotification :exec
-- Makes one notification stand for more changes of the status, and puts it on top.
UPDATE notifications SET event_id = @event_id, last_event_id = @last_event_id, shown_at = clock_timestamp()
WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockNotification :one
SELECT * FROM notifications WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id FOR UPDATE;

-- name: UpdateNotification :exec
UPDATE notifications SET shown_at = @shown_at, read_at = @read_at, first_read_at = @first_read_at, done_at = @done_at, snoozed_until = @snoozed_until
WHERE workspace_id = @workspace_id AND id = @id;

-- name: ReadAll :execrows
-- Only what is in the inbox now and was there at that moment. What belongs to an archived project
-- is not.
UPDATE notifications SET read_at = now(), first_read_at = COALESCE(first_read_at, now())
WHERE workspace_id = @workspace_id AND user_id = @user_id AND read_at IS NULL AND done_at IS NULL
  AND (snoozed_until IS NULL OR snoozed_until <= now()) AND shown_at <= sqlc.arg(until)::timestamptz
  AND (sqlc.arg(all_projects)::boolean OR project_id = ANY (sqlc.arg(projects)::uuid[])) AND project_id <> ALL (sqlc.arg(archived)::uuid[]);

-- name: WakeSnoozed :many
-- Snoozed notifications are back once their time has come, also without this. It returns whom to tell.
WITH due AS (
    UPDATE notifications SET snoozed_until = NULL WHERE workspace_id = @workspace_id AND snoozed_until <= now() RETURNING user_id
)
SELECT DISTINCT user_id FROM due;

-- name: DeleteOldNotifications :exec
DELETE FROM notifications WHERE workspace_id = @workspace_id AND read_at IS NOT NULL AND shown_at < now() - sqlc.arg(retention)::interval;

-- name: FollowItem :exec
-- For people who did not choose it themselves: it leaves alone what is there.
INSERT INTO subscriptions (workspace_id, work_item_id, user_id, state, created_at)
SELECT @workspace_id, @work_item_id, u.id, 'followed', (sqlc.arg(since)::timestamptz[])[u.n]
FROM unnest(sqlc.arg(user_ids)::uuid[]) WITH ORDINALITY AS u (id, n) ORDER BY u.id
ON CONFLICT DO NOTHING;

-- name: ChooseSubscription :exec
-- Whoever follows again after a while begins anew.
INSERT INTO subscriptions (workspace_id, work_item_id, user_id, state) VALUES (@workspace_id, @work_item_id, @user_id, @state)
ON CONFLICT (workspace_id, work_item_id, user_id) DO UPDATE SET state = excluded.state,
    created_at = CASE WHEN subscriptions.state = 'muted' AND excluded.state = 'followed' THEN now() ELSE subscriptions.created_at END;

-- name: GetSubscription :one
SELECT state FROM subscriptions WHERE workspace_id = @workspace_id AND work_item_id = @work_item_id AND user_id = @user_id;

-- name: ListFollowers :many
SELECT user_id FROM subscriptions WHERE workspace_id = @workspace_id AND work_item_id = @work_item_id AND state = 'followed';
