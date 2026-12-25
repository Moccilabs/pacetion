-- +goose Up

-- entitlement ------------------------------------------------------------------

-- The license key that an admin has saved, exactly one or none. It belongs to the installation
-- and not to a workspace. What it says is read from the key, whose signature is checked each time.
CREATE TABLE instance_license (
    singleton    boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    key          text NOT NULL,
    version      int NOT NULL DEFAULT 1,
    installed_by uuid REFERENCES users (id) ON DELETE SET NULL,
    installed_at timestamptz NOT NULL DEFAULT now(),
    -- When the emails about the end of this key were queued.
    reminded_at  timestamptz
);

-- The latest time that the installation has seen, so that a clock that is set back does not
-- bring an ended license back. The first license starts it: until then there is no row, so a new
-- installation is empty and can be restored into.
CREATE TABLE instance_clock (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    latest_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE instance_clock, instance_license;
