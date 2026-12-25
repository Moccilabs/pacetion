-- +goose Up

-- identity ---------------------------------------------------------------------

-- Who proved the identity when the session started: the name of an identity.Provider, or empty
-- for a password. expires_at never moves, so a session ends by then also when it is in use.
ALTER TABLE sessions ADD COLUMN provider text NOT NULL DEFAULT '';

COMMENT ON COLUMN users.password_hash IS 'Empty for somebody who has only signed in with an identity provider.';

-- The accounts that people have elsewhere. The issuer and the subject find the account here, never
-- the email address, which can move from one person to another.
CREATE TABLE external_identities (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider   text NOT NULL,
    issuer     text NOT NULL CHECK (char_length(issuer) BETWEEN 1 AND 1024), -- in whose list of IDs the subject is
    subject    text NOT NULL CHECK (char_length(subject) BETWEEN 1 AND 256),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT external_identities_subject_key UNIQUE (issuer, subject),
    CONSTRAINT external_identities_user_key UNIQUE (user_id, issuer)
);

-- Identities that wait until the owner of the account has entered the password once.
CREATE TABLE pending_identities (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider   text NOT NULL,
    issuer     text NOT NULL,
    subject    text NOT NULL,
    lifetime   interval NOT NULL, -- of the session that follows
    target     text NOT NULL,     -- the page to open after that
    expires_at timestamptz NOT NULL
);
CREATE INDEX pending_identities_user_id_idx ON pending_identities (user_id);
CREATE INDEX pending_identities_expires_at_idx ON pending_identities (expires_at);

-- The provider that everyone has to use instead of a password, except admins of the installation and
-- owners of a workspace that is older than the rule. No row means that passwords work for all.
CREATE TABLE sign_in_rule (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    provider  text NOT NULL,
    since     timestamptz NOT NULL DEFAULT now()
);

-- platform/event ---------------------------------------------------------------

-- What changed, in the form of events.changes. A secret is only named, without values.
ALTER TABLE instance_events ADD COLUMN changes jsonb NOT NULL DEFAULT '{}';

-- ee/saml ----------------------------------------------------------------------

-- What an identity provider says about itself, with the result of the last test sign-in. There are
-- at most two: the one that people sign in with, and one that has not passed a test yet.
CREATE TABLE saml_connections (
    id           uuid PRIMARY KEY,
    metadata_url text NOT NULL DEFAULT '', -- empty when an admin pasted the metadata
    metadata     text NOT NULL,
    entity_id    text NOT NULL,
    id_attribute text NOT NULL DEFAULT '', -- names the attribute with the ID of a person; empty for the NameID
    created_at   timestamptz NOT NULL DEFAULT now(),
    fetched_at   timestamptz NOT NULL DEFAULT now(),
    tested_at    timestamptz,
    test_passed  boolean NOT NULL DEFAULT false,
    test_problem text NOT NULL DEFAULT '', -- a code
    test_text    text NOT NULL DEFAULT '', -- the same for people
    test_subject text NOT NULL DEFAULT '',
    test_email   text NOT NULL DEFAULT '',
    test_name    text NOT NULL DEFAULT ''
);

CREATE TABLE saml_settings (
    singleton     boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    version       int NOT NULL DEFAULT 1,
    session_hours int NOT NULL CHECK (session_hours IN (1, 4, 8, 12)),
    saved_id      uuid NOT NULL REFERENCES saml_connections (id),
    live_id       uuid REFERENCES saml_connections (id), -- the last one that passed a test
    enabled       boolean NOT NULL DEFAULT false,
    CONSTRAINT saml_settings_enabled_after_test CHECK (NOT enabled OR live_id IS NOT NULL)
);
CREATE INDEX saml_settings_saved_id_idx ON saml_settings (saved_id);
CREATE INDEX saml_settings_live_id_idx ON saml_settings (live_id);

-- Sign-ins that were started here and wait for the answer. Each takes one answer, from the browser
-- that started it.
CREATE TABLE saml_requests (
    id            text PRIMARY KEY,
    browser_hash  bytea NOT NULL,
    connection_id uuid NOT NULL REFERENCES saml_connections (id) ON DELETE CASCADE,
    tested_by     uuid REFERENCES users (id) ON DELETE CASCADE, -- only for a test sign-in
    target        text NOT NULL,
    expires_at    timestamptz NOT NULL
);
CREATE INDEX saml_requests_connection_id_idx ON saml_requests (connection_id);
CREATE INDEX saml_requests_tested_by_idx ON saml_requests (tested_by);
CREATE INDEX saml_requests_expires_at_idx ON saml_requests (expires_at);

-- Assertions that were used, until they expire: none works twice.
CREATE TABLE saml_used_assertions (
    hash       bytea PRIMARY KEY, -- of the issuer and the ID
    expires_at timestamptz NOT NULL
);
CREATE INDEX saml_used_assertions_expires_at_idx ON saml_used_assertions (expires_at);

-- +goose Down
DROP TABLE saml_used_assertions, saml_requests, saml_settings, saml_connections;
ALTER TABLE instance_events DROP COLUMN changes;
DROP TABLE sign_in_rule, pending_identities, external_identities;
COMMENT ON COLUMN users.password_hash IS NULL;
ALTER TABLE sessions DROP COLUMN provider;
