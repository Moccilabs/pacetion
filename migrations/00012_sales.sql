-- +goose Up

-- platform/webhook -------------------------------------------------------------

-- What other services have reported, by the ID that they give a report. They send one again until
-- it is accepted, and sometimes also after that.
CREATE TABLE webhook_deliveries (
    source      text NOT NULL,
    id          text NOT NULL CHECK (char_length(id) BETWEEN 1 AND 255),
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (source, id)
);

-- ee/sales ---------------------------------------------------------------------

-- Only the installation of the product owner has rows here: it sells licenses to others (E14).
-- They belong to no workspace, and only ee/sales may touch them.

-- One payment at the payment provider. Its reports arrive in any order, so there may be a refund
-- before the payment: until then, everything about the payment is empty.
CREATE TABLE sales_orders (
    id              uuid PRIMARY KEY,
    provider        text NOT NULL,
    payment_id      text NOT NULL CHECK (char_length(payment_id) BETWEEN 1 AND 255),
    created_at      timestamptz NOT NULL DEFAULT now(),
    paid_at         timestamptz,
    product         text,
    amount          bigint CHECK (amount >= 0), -- in the smallest unit of the currency
    currency        text,
    buyer_name      text,
    buyer_email     text,
    renews          text, -- the ID of the license that goes on, as the provider reports it
    refunded_amount bigint NOT NULL DEFAULT 0 CHECK (refunded_amount >= 0), -- in total
    refunded_at     timestamptz, -- for the first time
    refunded        boolean NOT NULL GENERATED ALWAYS AS (amount IS NOT NULL AND refunded_amount > 0 AND refunded_amount >= amount) STORED,
    problem         text, -- a code: why there is no key for it
    CONSTRAINT sales_orders_payment_key UNIQUE (provider, payment_id),
    CONSTRAINT sales_orders_whole_payment CHECK (paid_at IS NULL OR num_nulls(product, amount, currency, buyer_name, buyer_email, renews) = 0)
);

CREATE TABLE sales_licenses (
    id         uuid PRIMARY KEY, -- also in its keys
    holder     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- The primary key makes a second license key for one payment impossible.
CREATE TABLE sales_keys (
    order_id   uuid PRIMARY KEY REFERENCES sales_orders (id),
    license_id uuid NOT NULL REFERENCES sales_licenses (id),
    key        text NOT NULL,
    starts_at  timestamptz NOT NULL, -- later than created_at when a license is extended early
    ends_at    timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    emailed_at timestamptz,
    CONSTRAINT sales_keys_some_time CHECK (ends_at > starts_at)
);
CREATE INDEX sales_keys_license_idx ON sales_keys (license_id);

-- +goose Down
DROP TABLE sales_keys, sales_licenses, sales_orders, webhook_deliveries;
