-- +goose Up

-- An index for words can then have the workspace too. Otherwise a common word costs a small
-- workspace as much as all the others that have it. The extension comes with PostgreSQL and is
-- trusted: a role that is no superuser may add it if it has CREATE on the database. CREATE on the
-- schema, which is enough for tables, does not do.
CREATE EXTENSION IF NOT EXISTS btree_gin WITH SCHEMA public;

-- The words of a text, in lower case. Teams write in many languages, so the words are not changed
-- in any other way. Without the punctuation, "login/logout" is two words and not a path. A
-- tsvector can have 1 MB, which 200,000 characters never exceed; the rest of a text is not found.
-- Nobody asks where in the text a word is, and without that the search has less to read.
-- +goose StatementBegin
CREATE FUNCTION searchable(content text) RETURNS tsvector
LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN strip(to_tsvector('pg_catalog.simple'::regconfig, translate(left(content, 200000), '!"#$%&''()*+,-./:;<=>?@[\]^_`{|}~', repeat(' ', 32))));
-- +goose StatementEnd

-- PostgreSQL keeps these columns up to date in the transaction that changes the text. Only
-- search_work_items reads them. The DO block hides them from sqlc, so that SELECT * and
-- RETURNING * in the modules leave them out. fastupdate would let every search read a list of
-- changes that nobody has sorted into the index yet.
-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE work_items ADD COLUMN search tsvector NOT NULL GENERATED ALWAYS AS (searchable(title)) STORED;
    ALTER TABLE documents ADD COLUMN search tsvector NOT NULL GENERATED ALWAYS AS (searchable(plain_text)) STORED;
    -- Without the IDs of the people that a comment mentions.
    ALTER TABLE work_item_comments ADD COLUMN search tsvector NOT NULL
        GENERATED ALWAYS AS (searchable(regexp_replace(body, '<@[0-9a-fA-F-]{36}>', ' ', 'g'))) STORED;
    CREATE INDEX work_items_search_idx ON work_items USING gin (workspace_id, search) WITH (fastupdate = off);
    CREATE INDEX documents_search_idx ON documents USING gin (workspace_id, search) WITH (fastupdate = off);
    CREATE INDEX work_item_comments_search_idx ON work_item_comments USING gin (workspace_id, search) WITH (fastupdate = off);
END
$$;
-- +goose StatementEnd

-- Finds the work items that have all the words, in the title, the description or the comments.
-- The end of a word may be missing. A word counts most in the title (1), then in the description
-- (0.4), then in a comment (0.2), and among equals the last change decides. found_in says where:
-- the title has all words, or the description has some, or else a comment.
--
-- The policies of the tables would keep PostgreSQL from using the indexes above, because
-- the search operator is not marked as leakproof. That is why this function runs with the rights of
-- the owner, and why it checks by itself what the caller may see: it takes the workspace from
-- the transaction, and the projects from the caller. Without them it finds nothing (AD-2).
--
-- It does not look at everything. It stops at 200 hits in each place for all words together, and
-- at 1000 for each word alone. If every word has that many, the result is only a sample: work items
-- can be missing, and better ones than those that it returns. A person who types something that
-- common goes on typing. The settings make sure that this really begins with the index: with a
-- LIMIT, the planner likes to go through all rows instead.
-- +goose StatementBegin
CREATE FUNCTION search_work_items(words text, all_projects boolean, projects uuid[], max_rows int)
RETURNS TABLE (work_item_id uuid, found_in text, comment_id uuid)
LANGUAGE plpgsql STABLE SECURITY DEFINER ROWS 20 SET search_path = pg_catalog, public, pg_temp
SET plan_cache_mode = force_custom_plan SET jit = off SET max_parallel_workers_per_gather = 0
SET enable_seqscan = off SET enable_indexscan = off SET enable_hashjoin = off SET enable_mergejoin = off AS $$
#variable_conflict use_column
DECLARE
    workspace  uuid := NULLIF(current_setting('app.workspace_id', true), '')::uuid;
    visible    uuid[];
    terms      tsquery[]; -- one for each word, the longest first
    every_term tsquery;
    any_term   tsquery;
    look_up    tsquery;   -- the longest few, which leave hardly anything for the others to rule out
    term       tsquery;
    hits       uuid[];
    more       uuid[];
    candidates uuid[];
    sample     uuid[];    -- what has a word with few hits, or else a part of what has the first word
    is_common  boolean;   -- whether a word has more hits than the limit
    in_titles  int;       -- how many titles have all words
    in_texts   int := 0;  -- how many descriptions
BEGIN
    visible := ARRAY(SELECT p.id FROM public.projects p
        WHERE p.workspace_id = workspace AND p.archived_at IS NULL AND (all_projects OR p.id = ANY (projects)));
    SELECT array_agg(t.term ORDER BY t.length DESC, t.term), string_agg(t.term::text, ' & ')::tsquery, string_agg(t.term::text, ' | ')::tsquery
    INTO terms, every_term, any_term
    FROM (SELECT (quote_literal(word) || ':*')::tsquery AS term, length(word) AS length FROM unnest(tsvector_to_array(public.searchable(words))) word) t;
    IF terms IS NULL OR cardinality(visible) = 0 THEN
        RETURN;
    END IF;
    SELECT string_agg(t::text, ' & ')::tsquery INTO look_up FROM unnest(terms[1:4]) t;

    -- First what has all words in one place, the best place first: the next place cannot have
    -- better ones, so it only counts as long as there is too little. The function ts_match_vq is the
    -- operator @@ without the index.
    candidates := ARRAY(SELECT w.id FROM public.work_items w
        WHERE w.workspace_id = workspace AND w.search @@ look_up AND ts_match_vq(w.search, every_term)
          AND w.project_id = ANY (visible) AND w.archived_at IS NULL LIMIT 200);
    in_titles := cardinality(candidates);
    IF in_titles < max_rows THEN
        more := ARRAY(SELECT w.id
            FROM public.documents d JOIN public.work_items w ON w.workspace_id = d.workspace_id AND w.id = d.owner_id
            WHERE d.workspace_id = workspace AND d.search @@ look_up AND ts_match_vq(d.search, every_term)
              AND d.owner_type = 'work_item' AND w.project_id = ANY (visible) AND w.archived_at IS NULL AND w.id <> ALL (candidates) LIMIT 1000);
        in_texts := cardinality(more);
        candidates := candidates || more[1:200];
    END IF;
    IF cardinality(candidates) < max_rows THEN
        candidates := candidates || ARRAY(SELECT DISTINCT f.id FROM (SELECT w.id
            FROM public.work_item_comments c JOIN public.work_items w ON w.workspace_id = c.workspace_id AND w.id = c.work_item_id
            WHERE c.workspace_id = workspace AND c.search @@ look_up AND ts_match_vq(c.search, every_term)
              AND w.project_id = ANY (visible) AND w.archived_at IS NULL AND w.id <> ALL (candidates) LIMIT 200) f);
    END IF;

    -- The words can also be in several places. With one of them in the title, that is better than a
    -- description with all words, so only titles make this unnecessary. The work item is among those
    -- that have the first word, or any other: one with few hits is enough to find them all.
    -- Of common words, only the first is looked up in every place: the search is a sample then.
    IF in_texts = 1000 THEN
        -- All words are common. Next to a full page of descriptions, only titles can be better.
        sample := ARRAY(SELECT w.id FROM public.work_items w
            WHERE w.workspace_id = workspace AND w.search @@ any_term AND w.project_id = ANY (visible) AND w.archived_at IS NULL LIMIT 1000);
    ELSIF in_titles < max_rows AND cardinality(terms) > 1 THEN
        FOREACH term IN ARRAY terms LOOP
            hits := ARRAY(SELECT w.id FROM public.work_items w
                WHERE w.workspace_id = workspace AND w.search @@ term AND w.project_id = ANY (visible) AND w.archived_at IS NULL LIMIT 1000);
            is_common := cardinality(hits) = 1000;
            IF NOT is_common OR sample IS NULL THEN
                more := ARRAY(SELECT w.id FROM public.documents d JOIN public.work_items w ON w.workspace_id = d.workspace_id AND w.id = d.owner_id
                    WHERE d.workspace_id = workspace AND d.search @@ term
                      AND d.owner_type = 'work_item' AND w.project_id = ANY (visible) AND w.archived_at IS NULL LIMIT 1000);
                is_common := is_common OR cardinality(more) = 1000;
                hits := hits || more;
            END IF;
            IF NOT is_common OR sample IS NULL THEN
                more := ARRAY(SELECT w.id FROM public.work_item_comments c JOIN public.work_items w ON w.workspace_id = c.workspace_id AND w.id = c.work_item_id
                    WHERE c.workspace_id = workspace AND c.search @@ term AND w.project_id = ANY (visible) AND w.archived_at IS NULL LIMIT 1000);
                is_common := is_common OR cardinality(more) = 1000;
                hits := hits || more;
            END IF;
            IF NOT is_common OR sample IS NULL THEN
                sample := hits;
            END IF;
            EXIT WHEN NOT is_common;
        END LOOP;
        -- Here, too, only titles can be better than a full page of descriptions.
        IF in_titles + in_texts >= max_rows THEN
            sample := ARRAY(SELECT w.id FROM public.work_items w WHERE w.id = ANY (sample) AND ts_match_vq(w.search, any_term));
        END IF;
    END IF;

    RETURN QUERY
    WITH best AS MATERIALIZED (
        SELECT w.id, m.score, w.updated_at, w.search @@ every_term AS in_title, m.in_description
        FROM public.work_items w
        LEFT JOIN public.documents d ON d.workspace_id = w.workspace_id AND d.id = w.document_id
        CROSS JOIN LATERAL (
            SELECT avg(p.weight) AS score, bool_or(p.weight = 0.4) AS in_description
            FROM unnest(terms) t CROSS JOIN LATERAL (
                SELECT CASE WHEN w.search @@ t THEN 1 WHEN d.search @@ t THEN 0.4 ELSE 0.2 END AS weight) p) m
        WHERE w.workspace_id = workspace AND w.id = ANY (candidates || sample)
          -- The first word that is missing ends the work on a candidate.
          AND NOT EXISTS (SELECT FROM unnest(terms) t
            WHERE NOT (w.search @@ t OR COALESCE(d.search @@ t, false) OR EXISTS (
                SELECT FROM public.work_item_comments c WHERE c.workspace_id = workspace AND c.work_item_id = w.id AND c.search @@ t)))
        ORDER BY m.score DESC, w.updated_at DESC, w.id LIMIT max_rows
    )
    SELECT b.id, CASE WHEN b.in_title THEN 'title' WHEN b.in_description THEN 'description' ELSE 'comment' END, k.id
    FROM best b LEFT JOIN LATERAL (
        -- The comment with most of the words.
        SELECT c.id FROM public.work_item_comments c
        WHERE NOT b.in_title AND NOT b.in_description AND c.workspace_id = workspace AND c.work_item_id = b.id
        ORDER BY (SELECT count(*) FROM unnest(terms) t WHERE c.search @@ t) DESC, c.id DESC LIMIT 1) k ON true
    ORDER BY b.score DESC, b.updated_at DESC, b.id;
END
$$;
-- +goose StatementEnd

-- Only the limited role may call it, which `migrate` sees to.
REVOKE EXECUTE ON FUNCTION search_work_items(text, boolean, uuid[], int) FROM PUBLIC;

-- +goose Down
DROP FUNCTION search_work_items(text, boolean, uuid[], int);
DROP INDEX work_item_comments_search_idx, documents_search_idx, work_items_search_idx;
ALTER TABLE work_item_comments DROP COLUMN search;
ALTER TABLE documents DROP COLUMN search;
ALTER TABLE work_items DROP COLUMN search;
DROP FUNCTION searchable(text);
DROP EXTENSION btree_gin;
