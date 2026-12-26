-- name: GetPerson :one
SELECT email, slack_id, conversation FROM slack_people WHERE workspace_id = @workspace_id AND connection_id = @connection_id AND user_id = @user_id;

-- name: SavePeople :exec
-- Only of those who are still in the workspace. A conversation stays as long as it is with the same
-- person.
INSERT INTO slack_people (workspace_id, connection_id, user_id, email, slack_id)
SELECT m.workspace_id, @connection_id, m.user_id, p.email, NULLIF(p.slack_id, '')
FROM (SELECT unnest(sqlc.arg(user_ids)::uuid[]) AS user_id, unnest(sqlc.arg(emails)::text[]) AS email, unnest(sqlc.arg(slack_ids)::text[]) AS slack_id) p
JOIN memberships m ON m.workspace_id = @workspace_id AND m.user_id = p.user_id
ORDER BY m.user_id
ON CONFLICT (workspace_id, user_id) DO UPDATE SET connection_id = excluded.connection_id, email = excluded.email, slack_id = excluded.slack_id,
    conversation = CASE WHEN slack_people.slack_id = excluded.slack_id THEN slack_people.conversation END;

-- name: SaveConversation :exec
UPDATE slack_people SET conversation = sqlc.narg(conversation) WHERE workspace_id = @workspace_id AND user_id = @user_id AND slack_id = sqlc.arg(slack_id)::text;

-- name: ForgetConversations :exec
-- They belong to the app at Slack, which may be another one with another token.
UPDATE slack_people SET conversation = NULL WHERE workspace_id = @workspace_id;

-- name: ForgetPeople :exec
DELETE FROM slack_people WHERE workspace_id = @workspace_id;
