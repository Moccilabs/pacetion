-- name: GetCustomer :one
SELECT customer_id FROM cloud_customers WHERE workspace_id = @workspace_id AND provider = @provider;

-- name: AddCustomer :exec
INSERT INTO cloud_customers (workspace_id, provider, customer_id) VALUES (@workspace_id, @provider, @customer_id)
ON CONFLICT (workspace_id) DO UPDATE SET provider = excluded.provider, customer_id = excluded.customer_id;

-- name: FindWorkspace :one
-- Works outside of workspaces.
SELECT workspace_id FROM cloud_customers WHERE provider = @provider AND customer_id = @customer_id;

-- name: ListCustomers :many
-- Works outside of workspaces. The ID of the one before is where a page begins.
SELECT c.workspace_id, c.customer_id, (w.archived_at IS NOT NULL)::boolean AS archived FROM cloud_customers c JOIN workspaces w ON w.id = c.workspace_id
WHERE c.provider = @provider AND c.workspace_id > @after ORDER BY c.workspace_id LIMIT @max_rows;

-- name: SaveProblem :exec
INSERT INTO cloud_report_problems (provider, customer_id, problem, detail) VALUES (@provider, @customer_id, @problem, @detail)
ON CONFLICT (provider, customer_id) DO UPDATE SET problem = excluded.problem, detail = excluded.detail, last_at = now();

-- name: DeleteProblem :exec
DELETE FROM cloud_report_problems WHERE provider = @provider AND customer_id = @customer_id;

-- name: ListProblems :many
SELECT provider, customer_id, problem, detail, first_at, last_at FROM cloud_report_problems ORDER BY last_at DESC LIMIT 1000;

-- name: GetSubscription :one
SELECT * FROM cloud_subscriptions WHERE workspace_id = @workspace_id;

-- name: LockSubscription :one
-- Makes the row if there is none.
INSERT INTO cloud_subscriptions (workspace_id) VALUES (@workspace_id) ON CONFLICT (workspace_id) DO UPDATE SET workspace_id = excluded.workspace_id
RETURNING *;

-- name: SaveSubscription :exec
UPDATE cloud_subscriptions SET status = @status, subscription_id = @subscription_id, product = @product, plan = @plan, renews_at = @renews_at, cancels_at = @cancels_at,
    trial_ends_at = @trial_ends_at, failed_at = @failed_at, lapsed_at = @lapsed_at, ended_at = @ended_at, told_at = @told_at, billing_email = @billing_email, card_brand = @card_brand,
    card_last4 = @card_last4, card_expires = @card_expires, waiting_plan = @waiting_plan, waiting_since = @waiting_since, features = @features
WHERE workspace_id = @workspace_id;

-- name: EndGrace :one
-- Finds nothing when the payment is no longer open, when another one is, or when this has happened before.
UPDATE cloud_subscriptions SET lapsed_at = now()
WHERE workspace_id = @workspace_id AND status = 'past_due' AND failed_at = sqlc.arg(failed_at)::timestamptz AND lapsed_at IS NULL
RETURNING *;

-- name: SetWaiting :exec
INSERT INTO cloud_subscriptions (workspace_id, waiting_plan, waiting_since) VALUES (@workspace_id, sqlc.arg(plan)::text, now())
ON CONFLICT (workspace_id) DO UPDATE SET waiting_plan = excluded.waiting_plan, waiting_since = excluded.waiting_since;

-- name: StopWaiting :exec
UPDATE cloud_subscriptions SET waiting_plan = NULL, waiting_since = NULL WHERE workspace_id = @workspace_id;

-- name: CountWorkspaces :one
-- Works outside of workspaces.
SELECT count(*) FROM workspaces WHERE archived_at IS NULL;

-- name: ListPayingWorkspaces :many
-- Works outside of workspaces, and for the customers of every provider. Whoever has never been a customer has never paid.
SELECT c.workspace_id FROM cloud_customers c JOIN workspaces w ON w.id = c.workspace_id WHERE w.archived_at IS NULL ORDER BY c.workspace_id;
