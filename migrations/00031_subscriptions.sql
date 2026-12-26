-- +goose Up

-- platform/quota ---------------------------------------------------------------

-- How much a workspace has of something that a plan can limit. Whoever adds something locks the row
-- of its kind first, so that two people never take the last place together.
CREATE TABLE workspace_usage (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('seats', 'projects', 'storage')),
    -- The bytes of all files, for storage. The others are counted when somebody asks, and stay 0.
    amount       bigint NOT NULL DEFAULT 0 CHECK (amount >= 0),
    PRIMARY KEY (workspace_id, kind)
);

ALTER TABLE files NO FORCE ROW LEVEL SECURITY; -- so that the owner of the table finds them
INSERT INTO workspace_usage (workspace_id, kind, amount) SELECT workspace_id, 'storage', sum(size) FROM files GROUP BY workspace_id;
ALTER TABLE files FORCE ROW LEVEL SECURITY;

ALTER TABLE workspace_usage ENABLE ROW LEVEL SECURITY;
ALTER TABLE workspace_usage FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON workspace_usage
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- ee/cloud ---------------------------------------------------------------------

-- Only the cloud has rows here, and only ee/cloud may touch them (E17).

-- Which workspace a customer of the payment provider is. A report names only the customer.
CREATE TABLE cloud_customers (
    workspace_id uuid PRIMARY KEY REFERENCES workspaces (id) ON DELETE CASCADE,
    provider     text NOT NULL,
    customer_id  text NOT NULL CHECK (char_length(customer_id) BETWEEN 1 AND 255),
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT cloud_customers_customer_key UNIQUE (provider, customer_id)
);

-- What the product owner should look at: the provider reported something about a customer who is no
-- workspace, or Pacetion does not know what they pay for. One row for each customer.
CREATE TABLE cloud_report_problems (
    provider    text NOT NULL,
    customer_id text NOT NULL CHECK (char_length(customer_id) BETWEEN 1 AND 255),
    problem     text NOT NULL CHECK (problem IN ('customer_unknown', 'product_unknown', 'several_subscriptions')),
    detail      text NOT NULL DEFAULT '', -- the IDs of products or subscriptions
    first_at    timestamptz NOT NULL DEFAULT now(),
    last_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, customer_id)
);

-- The subscription of a workspace as the provider last described it. Without a row, or without a
-- subscription in it, the workspace has the free plan.
CREATE TABLE cloud_subscriptions (
    workspace_id    uuid PRIMARY KEY REFERENCES workspaces (id) ON DELETE CASCADE,
    status          text NOT NULL DEFAULT 'none' CHECK (status IN ('none', 'trialing', 'active', 'past_due', 'ended')),
    subscription_id text,
    product         text,  -- the ID that the plan has at the provider
    -- The plan as it was in the file when it was last there. It goes on with that when somebody
    -- removes it from the file.
    plan            jsonb,
    renews_at       timestamptz,
    cancels_at      timestamptz, -- when it ends because somebody has cancelled it
    trial_ends_at   timestamptz,
    failed_at       timestamptz, -- when the payment failed that is still open
    -- When Pacetion told that the plan is over because of that payment. Whether it is depends only on failed_at.
    lapsed_at       timestamptz,
    ended_at        timestamptz,
    told_at         timestamptz, -- when the owners got an email about that payment
    billing_email   text NOT NULL DEFAULT '',
    -- What people recognize their card by. Everything else about it is only at the provider.
    card_brand      text NOT NULL DEFAULT '',
    card_last4      text NOT NULL DEFAULT '' CHECK (card_last4 ~ '^([0-9]{4})?$'),
    card_expires    text NOT NULL DEFAULT '' CHECK (card_expires ~ '^([0-9]{2}/[0-9]{2})?$'),
    -- The plan that somebody went to the provider to pay for, until a report says that it is paid.
    waiting_plan    text,
    waiting_since   timestamptz,
    -- Every paid feature that the workspace has ever had: what it recorded can still be read.
    features        text[] NOT NULL DEFAULT '{}',
    CONSTRAINT cloud_subscriptions_plan_check CHECK (status IN ('none', 'ended') OR num_nulls(subscription_id, product, plan) = 0),
    CONSTRAINT cloud_subscriptions_failed_check CHECK ((status = 'past_due') = (failed_at IS NOT NULL)),
    CONSTRAINT cloud_subscriptions_waiting_check CHECK ((waiting_plan IS NULL) = (waiting_since IS NULL))
);

ALTER TABLE cloud_subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE cloud_subscriptions FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON cloud_subscriptions
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- +goose Down
DROP TABLE cloud_subscriptions, cloud_report_problems, cloud_customers, workspace_usage;
