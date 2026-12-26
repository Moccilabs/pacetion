-- +goose Up

-- planning ---------------------------------------------------------------------

-- A fixed period of work in a project, from the first day to the last one. The days are those of
-- the timezone of the workspace.
CREATE TABLE cycles (
    id           uuid PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL,
    name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    description  text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
    starts_on    date NOT NULL,
    ends_on      date NOT NULL,
    lead_id      uuid,
    -- Set when someone completes the cycle. Until then it stays active, also after its last day.
    completed_at timestamptz,
    version      int NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    -- The app also keeps the cycles of one project apart, with the project locked.
    CONSTRAINT cycles_days CHECK (ends_on >= starts_on AND ends_on - starts_on < 366),
    CONSTRAINT cycles_workspace_id_id_key UNIQUE (workspace_id, id),
    -- Lets the cycle of a work item only be one of its own project.
    CONSTRAINT cycles_project_id_id_key UNIQUE (workspace_id, project_id, id),
    CONSTRAINT cycles_project_fkey FOREIGN KEY (workspace_id, project_id)
        REFERENCES projects (workspace_id, id) ON DELETE CASCADE,
    -- Leaving the workspace clears the lead with an event before this has to.
    CONSTRAINT cycles_lead_fkey FOREIGN KEY (workspace_id, lead_id)
        REFERENCES memberships (workspace_id, user_id) ON DELETE SET NULL (lead_id)
);
CREATE INDEX cycles_starts_on_idx ON cycles (workspace_id, project_id, starts_on);
CREATE INDEX cycles_lead_idx ON cycles (workspace_id, lead_id) WHERE lead_id IS NOT NULL;

ALTER TABLE cycles ENABLE ROW LEVEL SECURITY;
ALTER TABLE cycles FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON cycles
    USING (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid)
    WITH CHECK (workspace_id = NULLIF(current_setting('app.workspace_id', true), '')::uuid);

-- workitem ---------------------------------------------------------------------

-- Deleting a cycle clears this with an event for every work item before the key has to.
ALTER TABLE work_items
    ADD COLUMN cycle_id uuid,
    ADD CONSTRAINT work_items_cycle_fkey FOREIGN KEY (workspace_id, project_id, cycle_id)
        REFERENCES cycles (workspace_id, project_id, id) ON DELETE SET NULL (cycle_id);
CREATE INDEX work_items_cycle_idx ON work_items (workspace_id, project_id, cycle_id) WHERE cycle_id IS NOT NULL;

-- platform/event ---------------------------------------------------------------

-- The cycle that a work item came into with the change. The burndown needs everything that was
-- ever in a cycle, and an index on the value in changes would not be used: behind Row-Level
-- Security only operators that are leakproof reach an index, and those of jsonb are not.
ALTER TABLE events ADD COLUMN cycle_id uuid;
CREATE INDEX events_cycle_idx ON events (workspace_id, cycle_id, subject_id) WHERE cycle_id IS NOT NULL;

-- +goose Down
DROP INDEX events_cycle_idx;
ALTER TABLE events DROP COLUMN cycle_id;
ALTER TABLE work_items DROP COLUMN cycle_id;
DROP TABLE cycles;
