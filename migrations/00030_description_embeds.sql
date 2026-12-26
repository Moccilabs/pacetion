-- +goose Up

-- workitem ---------------------------------------------------------------------

-- The mentions of people in the description of a work item that were seen already, as page_mentions has
-- them for pages. Each mention in a text has an ID of its own.
CREATE TABLE work_item_mentions (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    work_item_id uuid NOT NULL,
    mention_id   uuid NOT NULL,
    -- Who was mentioned. It is NULL for a mention of somebody who could not see the work item.
    user_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, work_item_id, mention_id),
    CONSTRAINT work_item_mentions_item_fkey FOREIGN KEY (workspace_id, work_item_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX work_item_mentions_user_idx ON work_item_mentions (user_id);

-- The images in a description that somebody copied there from another work item or from a page. What
-- was uploaded for the description itself is an attachment of the work item.
CREATE TABLE work_item_images (
    file_id      uuid NOT NULL,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    work_item_id uuid NOT NULL,
    PRIMARY KEY (workspace_id, file_id, work_item_id),
    CONSTRAINT work_item_images_file_fkey FOREIGN KEY (workspace_id, file_id)
        REFERENCES files (workspace_id, id) ON DELETE CASCADE,
    CONSTRAINT work_item_images_item_fkey FOREIGN KEY (workspace_id, work_item_id)
        REFERENCES work_items (workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX work_item_images_item_idx ON work_item_images (workspace_id, work_item_id);

-- +goose StatementBegin
DO $$
DECLARE
    name text;
BEGIN
    FOREACH name IN ARRAY ARRAY['work_item_mentions', 'work_item_images'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', name);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', name);
        EXECUTE format('CREATE POLICY workspace_isolation ON %I
            USING (workspace_id = NULLIF(current_setting(''app.workspace_id'', true), '''')::uuid)
            WITH CHECK (workspace_id = NULLIF(current_setting(''app.workspace_id'', true), '''')::uuid)', name);
    END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE work_item_images, work_item_mentions;
