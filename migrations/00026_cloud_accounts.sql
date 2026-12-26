-- +goose Up

-- identity ---------------------------------------------------------------------

-- Only the cloud closes accounts: when somebody was deleted or banned at the service that proves who
-- people are. Nobody can sign in to a closed account, but its work, its name and its memberships stay.
ALTER TABLE users ADD COLUMN closed_at timestamptz;

-- The session at the provider that this one came from, or empty if that has none that can be ended.
ALTER TABLE sessions ADD COLUMN provider_session text NOT NULL DEFAULT '';

-- Sessions at a provider that people have ended here. The provider hears of it a moment later, and
-- until then what it has signed would open a new session. Rows go after a month.
CREATE TABLE ended_provider_sessions (
    provider text NOT NULL,
    session  text NOT NULL CHECK (char_length(session) BETWEEN 1 AND 256),
    ended_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, session)
);
CREATE INDEX ended_provider_sessions_ended_at_idx ON ended_provider_sessions (ended_at);

-- +goose Down
DROP TABLE ended_provider_sessions;
ALTER TABLE sessions DROP COLUMN provider_session;
ALTER TABLE users DROP COLUMN closed_at;
