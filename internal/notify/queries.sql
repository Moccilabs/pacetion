-- name: LockInbox :exec
-- Until the transaction ends, nobody else puts anything into the inbox of this person. So
-- shown_at grows in the order in which people can see the rows, and "everything up to here"
-- never covers one that they have not seen.
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(workspace_id)::uuid::text || sqlc.arg(user_id)::uuid::text, 14));

-- name: CreateNotification :execrows
-- Nothing happens for an event that the person was already told about.
INSERT INTO notifications (id, workspace_id, user_id, project_id, work_item_id, cycle_id, page_id, comment_id, actor_id, reason, event_id, last_event_id, due_date, in_app, email_reason, awaits_email, slack_reason, slack_state, shown_at)
VALUES (@id, @workspace_id, @user_id, @project_id, @work_item_id, @cycle_id, @page_id, @comment_id, @actor_id, @reason, @event_id, @event_id, sqlc.narg(due_date)::date, @in_app, sqlc.narg(email_reason)::text, sqlc.narg(email_reason)::text IS NOT NULL,
    sqlc.narg(slack_reason)::text, CASE WHEN sqlc.narg(slack_reason)::text IS NOT NULL THEN 'waiting' END, clock_timestamp())
ON CONFLICT ON CONSTRAINT notifications_user_event_key DO NOTHING;

-- name: LockStatusNotifications :many
-- What a person was told about the status of one work item because of one other person.
SELECT * FROM notifications
WHERE workspace_id = @workspace_id AND work_item_id = sqlc.arg(work_item_id)::uuid AND user_id = @user_id AND actor_id IS NOT DISTINCT FROM sqlc.narg(actor_id)::uuid AND reason = 'status'
ORDER BY last_event_id DESC
FOR UPDATE;

-- name: StretchNotification :exec
-- Makes one notification stand for more changes of the status, and puts it on top. An email or a
-- direct message about it says something new again.
UPDATE notifications SET event_id = @event_id, last_event_id = @last_event_id, shown_at = clock_timestamp(),
    email_reason = COALESCE(sqlc.narg(email_reason)::text, email_reason), awaits_email = awaits_email OR sqlc.narg(email_reason)::text IS NOT NULL,
    slack_reason = COALESCE(sqlc.narg(slack_reason)::text, slack_reason),
    slack_state = CASE WHEN sqlc.narg(slack_reason)::text IS NULL THEN slack_state ELSE 'waiting' END,
    slack_job = CASE WHEN sqlc.narg(slack_reason)::text IS NULL THEN slack_job END
WHERE workspace_id = @workspace_id AND id = @id;

-- name: LockNotification :one
SELECT * FROM notifications WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = @id AND in_app FOR UPDATE;

-- name: UpdateNotification :exec
UPDATE notifications SET shown_at = @shown_at, read_at = @read_at, first_read_at = @first_read_at, done_at = @done_at, snoozed_until = @snoozed_until
WHERE workspace_id = @workspace_id AND id = @id;

-- name: ReadAll :execrows
-- Only what is in the inbox now and was there at that moment. What belongs to an archived project
-- is not.
UPDATE notifications SET read_at = now(), first_read_at = COALESCE(first_read_at, now())
WHERE workspace_id = @workspace_id AND user_id = @user_id AND in_app AND read_at IS NULL AND done_at IS NULL
  AND (snoozed_until IS NULL OR snoozed_until <= now()) AND shown_at <= sqlc.arg(until)::timestamptz
  AND (sqlc.arg(all_projects)::boolean OR project_id = ANY (sqlc.arg(projects)::uuid[])) AND project_id <> ALL (sqlc.arg(archived)::uuid[]);

-- name: WakeSnoozed :many
-- Snoozed notifications are back once their time has come, also without this. It returns whom to tell.
WITH due AS (
    UPDATE notifications SET snoozed_until = NULL WHERE workspace_id = @workspace_id AND snoozed_until <= now() RETURNING user_id
)
SELECT DISTINCT user_id FROM due;

-- name: DeleteOldNotifications :exec
-- Nobody can read those that are not in the inbox.
DELETE FROM notifications WHERE workspace_id = @workspace_id AND (read_at IS NOT NULL OR NOT in_app) AND shown_at < now() - sqlc.arg(retention)::interval;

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

-- name: ListSettings :many
SELECT user_id, kind, channel, enabled FROM notification_settings WHERE workspace_id = @workspace_id AND user_id = ANY (sqlc.arg(user_ids)::uuid[]);

-- name: SaveSetting :exec
INSERT INTO notification_settings (workspace_id, user_id, kind, channel, enabled) VALUES (@workspace_id, @user_id, @kind, @channel, @enabled)
ON CONFLICT (workspace_id, user_id, kind, channel) DO UPDATE SET enabled = excluded.enabled, updated_at = now();

-- name: GiveUpEmails :exec
-- An email that could not be sent for so long says nothing new any more.
UPDATE notifications SET awaits_email = false
WHERE workspace_id = @workspace_id AND user_id = @user_id AND awaits_email AND shown_at < now() - sqlc.arg(age)::interval;

-- name: KeepEmails :exec
-- Of what waits for an email, only these still do. The rest was read, or may not be seen any more.
UPDATE notifications SET awaits_email = false
WHERE workspace_id = @workspace_id AND user_id = @user_id AND awaits_email AND id <> ALL (sqlc.arg(ids)::uuid[]);

-- name: GetClock :one
SELECT clock_timestamp()::timestamptz AS now;

-- name: FinishEmails :exec
-- Not for one that has become news again while the email went out.
UPDATE notifications SET awaits_email = false, emailed_at = now()
WHERE workspace_id = @workspace_id AND user_id = @user_id AND id = ANY (sqlc.arg(ids)::uuid[]) AND shown_at <= sqlc.arg(until)::timestamptz;

-- name: AwaitsEmail :one
SELECT EXISTS (SELECT FROM notifications WHERE workspace_id = @workspace_id AND user_id = @user_id AND awaits_email);

-- name: ListKnownReminders :many
-- What was already said about when these work items are due.
SELECT event_id FROM notifications WHERE workspace_id = @workspace_id AND reason = 'due_date' AND work_item_id = ANY (sqlc.arg(work_items)::uuid[]);

-- name: ListKnownCycleReminders :many
-- What was already said about when these cycles end.
SELECT event_id FROM notifications WHERE workspace_id = @workspace_id AND cycle_id = ANY (sqlc.arg(cycles)::uuid[]);

-- name: LockForSlack :one
SELECT user_id, slack_reason::text AS slack_reason, slack_state::text AS slack_state, slack_job, (shown_at < now() - sqlc.arg(patience)::interval)::boolean AS is_late
FROM notifications WHERE workspace_id = @workspace_id AND id = @id AND slack_state IS NOT NULL
FOR UPDATE;

-- name: SetSlackState :exec
UPDATE notifications SET slack_state = sqlc.arg(state)::text, slack_job = sqlc.narg(job) WHERE workspace_id = @workspace_id AND id = @id;

-- name: FinishSlack :exec
-- Not for one that has become news again while the message went out: another job sends that.
UPDATE notifications SET slack_state = sqlc.arg(state)::text, slack_job = NULL
WHERE workspace_id = @workspace_id AND id = @id AND slack_state = 'sending' AND slack_job = sqlc.arg(job)::bigint;

-- name: DropSlack :exec
-- Also one that is going out: if that fails, it does not wait again, and if it arrives, nobody needs
-- to know.
UPDATE notifications SET slack_state = 'dropped', slack_job = NULL WHERE workspace_id = @workspace_id AND slack_state IN ('waiting', 'sending');
