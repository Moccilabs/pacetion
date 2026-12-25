-- name: SavePayment :one
-- Returns nothing when the payment is known already.
INSERT INTO sales_orders (id, provider, payment_id, paid_at, product, amount, currency, buyer_name, buyer_email, renews)
VALUES (@id, @provider, @payment_id, sqlc.arg(paid_at)::timestamptz, sqlc.arg(product)::text, sqlc.arg(amount)::bigint,
        sqlc.arg(currency)::text, sqlc.arg(buyer_name)::text, sqlc.arg(buyer_email)::text, sqlc.arg(renews)::text)
ON CONFLICT (provider, payment_id) DO UPDATE
SET paid_at = excluded.paid_at, product = excluded.product, amount = excluded.amount, currency = excluded.currency,
    buyer_name = excluded.buyer_name, buyer_email = excluded.buyer_email, renews = excluded.renews
WHERE sales_orders.paid_at IS NULL
RETURNING id;

-- name: SaveRefund :execrows
-- The amount is the sum of all refunds so far. Reports may arrive in the wrong order, so it never falls:
-- an outdated one changes no row.
INSERT INTO sales_orders (id, provider, payment_id, refunded_amount, refunded_at)
VALUES (@id, @provider, @payment_id, @refunded_amount, now())
ON CONFLICT (provider, payment_id) DO UPDATE
SET refunded_amount = excluded.refunded_amount, refunded_at = coalesce(sales_orders.refunded_at, excluded.refunded_at)
WHERE sales_orders.refunded_amount < excluded.refunded_amount;

-- name: LockPaidOrder :one
SELECT id, product::text AS product, amount::bigint AS amount, currency::text AS currency, buyer_name::text AS buyer_name,
       buyer_email::text AS buyer_email, renews::text AS renews, refunded, problem, now()::timestamptz AS database_time
FROM sales_orders WHERE id = @id AND paid_at IS NOT NULL
FOR UPDATE;

-- name: LockPayment :one
SELECT id, refunded FROM sales_orders WHERE provider = @provider AND payment_id = @payment_id AND paid_at IS NOT NULL
FOR UPDATE;

-- name: ClearProblem :exec
UPDATE sales_orders SET problem = NULL WHERE id = @id;

-- name: HasKey :one
SELECT EXISTS (SELECT FROM sales_keys WHERE order_id = @order_id);

-- name: SetProblem :exec
UPDATE sales_orders SET problem = sqlc.arg(problem)::text WHERE id = @id;

-- name: CreateLicense :exec
INSERT INTO sales_licenses (id, holder) VALUES (@id, @holder);

-- name: LockLicense :one
-- Two payments for one license take turns, so that both years count.
SELECT holder FROM sales_licenses WHERE id = @id FOR UPDATE;

-- name: LatestEnd :one
-- Returns nothing when every payment for the license was refunded.
SELECT k.ends_at FROM sales_keys k JOIN sales_orders o ON o.id = k.order_id
WHERE k.license_id = @license_id AND NOT o.refunded
ORDER BY k.ends_at DESC LIMIT 1;

-- name: SaveKey :exec
INSERT INTO sales_keys (order_id, license_id, key, starts_at, ends_at) VALUES (@order_id, @license_id, @key, @starts_at, @ends_at);

-- name: GetKey :one
SELECT k.license_id, k.key, k.ends_at, k.emailed_at, l.holder, o.buyer_email::text AS buyer_email, o.refunded, o.renews <> '' AS renewal
FROM sales_keys k JOIN sales_licenses l ON l.id = k.license_id JOIN sales_orders o ON o.id = k.order_id
WHERE k.order_id = @order_id;

-- name: NewestOrder :one
-- Of a license, the payment whose key is valid for the longest time. Refunded ones come last.
SELECT k.order_id, o.refunded FROM sales_keys k JOIN sales_orders o ON o.id = k.order_id
WHERE k.license_id = @license_id
ORDER BY o.refunded, k.ends_at DESC LIMIT 1;

-- name: SetEmailed :exec
UPDATE sales_keys SET emailed_at = now() WHERE order_id = @order_id AND emailed_at IS NULL;

-- name: ListLicenses :many
-- A license lasts as long as its longest key that was not refunded.
SELECT l.id, l.holder, k.buyer_email::text AS buyer_email, k.ends_at,
       (CASE WHEN k.refunded THEN 'refunded' WHEN k.ends_at < now() THEN 'ended' ELSE 'active' END)::text AS state
FROM sales_licenses l CROSS JOIN LATERAL (
    SELECT k.ends_at, o.buyer_email, o.refunded FROM sales_keys k JOIN sales_orders o ON o.id = k.order_id
    WHERE k.license_id = l.id ORDER BY o.refunded, k.ends_at DESC LIMIT 1
) k
ORDER BY k.ends_at, l.id;

-- name: ListPaymentsToCheck :many
-- What the owner should look at. A payment that was refunded completely is settled, unless a later
-- one follows its year: then the license goes on for longer than was paid.
SELECT o.provider, o.payment_id, coalesce(o.paid_at, o.created_at)::timestamptz AS at, (o.paid_at IS NOT NULL)::bool AS paid,
       coalesce(o.buyer_email, '') AS buyer_email, coalesce(o.product, '') AS product, coalesce(o.amount, 0)::bigint AS amount,
       coalesce(o.currency, '') AS currency, coalesce(o.renews, '') AS renews, o.refunded_amount, coalesce(o.problem, '') AS problem,
       k.license_id, (k.emailed_at IS NOT NULL)::bool AS emailed, o.refunded, coalesce(rest.ends_at, 'epoch')::timestamptz AS goes_on_until
FROM sales_orders o LEFT JOIN sales_keys k ON k.order_id = o.id
CROSS JOIN LATERAL (
    -- What is still paid of the license, and whether that includes a year bought before this one was over.
    SELECT max(r.ends_at) AS ends_at, bool_or(r.starts_at >= k.ends_at AND r.created_at < k.ends_at) AS follows
    FROM sales_keys r JOIN sales_orders p ON p.id = r.order_id
    WHERE r.license_id = k.license_id AND NOT p.refunded
) rest
WHERE o.refunded AND rest.follows AND rest.ends_at >= now() OR NOT o.refunded AND (o.problem IS NOT NULL OR o.refunded_amount > 0
    -- Normally, the key goes out within seconds.
    OR o.paid_at IS NOT NULL AND k.emailed_at IS NULL AND coalesce(k.created_at, o.created_at) < now() - interval '10 minutes')
ORDER BY o.created_at, o.id;
