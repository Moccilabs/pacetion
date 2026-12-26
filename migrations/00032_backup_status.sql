-- +goose Up

-- platform/metrics --------------------------------------------------------------

-- When each part of the backup of the cloud was last complete: the base backup of the database, and
-- the copy of the uploaded files. Only the scripts in deploy/cloud write here, as the owner. An
-- installation that uses `pacetion backup` has no rows.
CREATE TABLE backup_status (
    part         text PRIMARY KEY CHECK (part IN ('database', 'files')),
    succeeded_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE backup_status;
