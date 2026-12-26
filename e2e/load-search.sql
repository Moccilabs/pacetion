-- Fails unless the search finds words with its indexes alone. It counts what one search reads.
BEGIN;
SELECT set_config('app.workspace_id', (SELECT id::text FROM workspaces WHERE slug = 'load'), true) \g /dev/null
SELECT count(*) FROM search_work_items('invoice laptop customers', true, '{}', 21) \g /dev/null
DO $$
DECLARE
    name text;
BEGIN
    FOREACH name IN ARRAY '{work_items_search_idx,documents_search_idx,work_item_comments_search_idx}'::text[] LOOP
        IF pg_stat_get_xact_numscans(name::regclass) = 0 THEN
            RAISE EXCEPTION 'the search did not use %', name;
        END IF;
    END LOOP;
    FOREACH name IN ARRAY '{work_items,documents,work_item_comments}'::text[] LOOP
        IF pg_stat_get_xact_numscans(name::regclass) > 0 THEN
            RAISE EXCEPTION 'the search read all of %', name;
        END IF;
    END LOOP;
    RAISE NOTICE 'The search uses its indexes.';
END
$$;
ROLLBACK;
