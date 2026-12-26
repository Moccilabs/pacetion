-- Fills an empty installation for the load test: one workspace with 50 people, 20 projects and
-- 100,000 work items, their descriptions, comments and history of two years. The numbers are
-- random but the same every time. It runs as the owner of the tables.
\set ON_ERROR_STOP on
\set QUIET on
BEGIN;
SET LOCAL timezone = 'UTC';
SELECT setseed(0.42) \g /dev/null

-- One of several texts. The texts are a constant, so this stays cheap.
CREATE FUNCTION pg_temp.pick(texts text[], chance float8) RETURNS text IMMUTABLE LANGUAGE sql
    AS 'SELECT texts[1 + floor(chance * cardinality(texts))::int]';
CREATE FUNCTION pg_temp.sentences(amount int) RETURNS text VOLATILE LANGUAGE sql AS $$
    SELECT string_agg(pg_temp.pick('{"The page loads twice when someone opens it from a link.","We agreed to keep the old behavior until the next release.","Support gets about ten questions a week about this.","The design is final, the texts are not.","This needs a migration, so it should not wait for the end of the sprint.","I could reproduce it on a phone, but not on a laptop.","The numbers in the report are from last month.","Please check the contrast in the dark theme too.","It depends on the new permissions, which are almost done.","Let us start with the smallest version that helps.","The error only shows up with more than one tab open.","Someone has to tell the customers before we switch it on."}'::text[], random()), ' ')
    FROM generate_series(1, amount) $$;

CREATE TEMP TABLE people ON COMMIT DROP AS
SELECT n, gen_random_uuid() AS id,
    pg_temp.pick('{Ayu,Rafi,Priya,Maya,Jon,Alex,Rina,Dimas,Sari,Budi}'::text[], (n % 10) / 10.0) || ' ' ||
    pg_temp.pick('{Pratama,Nair,Arif,Lim,Kusuma}'::text[], (n / 10) / 5.0) AS name,
    CASE WHEN n = 0 THEN 'owner' WHEN n < 4 THEN 'admin' WHEN n < 45 THEN 'member' ELSE 'guest' END AS role
FROM generate_series(0, 49) n;
INSERT INTO users (id, name, email, password_hash, is_instance_admin, title)
SELECT id, name, 'person' || n || '@load.test', 'nobody signs in with a password', n = 0, 'Engineer' FROM people;
-- The generator knows the tokens. Signing in 50 times would run into the limit on sign-ins.
INSERT INTO sessions (id, user_id, token_hash, user_agent, expires_at)
SELECT uuidv7(), id, sha256(convert_to('load-test-' || n, 'UTF8')), 'load test', now() + INTERVAL '1 day' FROM people;
INSERT INTO instance_events (id, type, actor_id)
SELECT uuidv7(), t, (SELECT id FROM people WHERE n = 0) FROM unnest('{instance.first_account_created,instance.first_workspace_created}'::text[]) t;

SELECT gen_random_uuid() AS workspace \gset
INSERT INTO workspaces (id, name, slug, timezone, created_at) VALUES (:'workspace', 'Load test', 'load', 'Asia/Jakarta', now() - INTERVAL '2 years');
INSERT INTO memberships (id, workspace_id, user_id, role) SELECT uuidv7(), :'workspace', id, role FROM people;

-- One big project and 19 others. A fiftieth is archived on top of the 100,000.
CREATE TEMP TABLE plan ON COMMIT DROP AS
SELECT n, gen_random_uuid() AS id, 'P' || chr(65 + n) || 'X' AS identifier, CASE WHEN n = 0 THEN 20000 WHEN n = 1 THEN 4220 ELSE 4210 END AS live
FROM generate_series(0, 19) n;
INSERT INTO projects (id, workspace_id, name, identifier, description, lead_id, visibility, next_number, created_at)
SELECT p.id, :'workspace', pg_temp.pick('{Website,Mobile app,Billing,Design system,Search}'::text[], (n % 5) / 5.0) || ' ' || (n / 5 + 1), identifier, 'What the team works on.',
    (SELECT id FROM people WHERE people.n = p.n), CASE WHEN n IN (5, 6) THEN 'private' ELSE 'workspace' END, live + live / 50 + 1, now() - INTERVAL '2 years'
FROM plan p;
INSERT INTO project_identifiers (workspace_id, identifier, project_id) SELECT :'workspace', identifier, id FROM plan;
INSERT INTO project_members (id, workspace_id, project_id, user_id)
SELECT uuidv7(), :'workspace', p.id, w.id FROM plan p CROSS JOIN people w
WHERE p.n IN (5, 6) AND w.n BETWEEN 4 AND 14 -- the people of the private projects
    OR w.role = 'guest' AND p.n IN (w.n - 45, w.n - 44, w.n - 30);
CREATE TEMP TABLE statuses ON COMMIT DROP AS
SELECT gen_random_uuid() AS id, p.id AS project_id, s.*
FROM plan p CROSS JOIN (VALUES (1, 'Backlog', 'open', 'chart-4', 0.0, 0.25), (2, 'Not started', 'open', 'chart-3', 0.25, 0.4), (3, 'Working on', 'in_progress', 'chart-1', 0.4, 0.5),
    (4, 'In review', 'in_progress', 'chart-5', 0.5, 0.55), (5, 'Completed', 'done', 'chart-2', 0.55, 1.0)) AS s (position, name, category, color, low, high);
INSERT INTO project_statuses (id, workspace_id, project_id, name, category, color, position)
SELECT id, :'workspace', project_id, name, category, color, position FROM statuses;
CREATE TEMP TABLE tags ON COMMIT DROP AS
SELECT n, gen_random_uuid() AS id, CASE WHEN n <= 4 THEN 'type' ELSE 'area' END AS label_group, name
FROM unnest('{Bug,Feature,Task,Question,Frontend,Backend,Design,Docs,Security,Performance,Billing,Mobile,Search,Data,Operations,Onboarding}'::text[]) WITH ORDINALITY AS t (name, n);
INSERT INTO labels (id, workspace_id, label_group, name, color) SELECT id, :'workspace', label_group, name, 'chart-1' FROM tags;

CREATE TEMP TABLE items ON COMMIT DROP AS
SELECT gen_random_uuid() AS id, p.id AS project_id, number, number > p.live AS archived, random() AS status_chance, random() AS person_chance, random() AS author_chance,
    pg_temp.pick('{Fix,Add,Remove,Improve,Check,Document,Move,Test,Rename,Plan,Review,Simplify}'::text[], random()) || ' the ' ||
    pg_temp.pick('{slow,empty,new,old,missing,wrong,shared,hidden,long,broken}'::text[], random()) || ' ' ||
    pg_temp.pick('{list,button,report,page,form,table,menu,avatar,filter,invoice,import,export,label,comment,dialog,search}'::text[], random()) || ' ' ||
    pg_temp.pick('{on phones,in the settings,for guests,after a sign-in,for new customers,with many rows,in the dark theme,of the dashboard,before the release,in the archive}'::text[], random()) || ' ' ||
    pg_temp.pick('{"",(again),for the pilot,since the last update,when offline}'::text[], random()) AS title,
    -- Most of the work is recent.
    now() - INTERVAL '720 days' * power(random(), 1.5) - INTERVAL '1 hour' AS created_at,
    random() AS priority_chance, random() AS due_chance, random() AS text_chance, floor(8 * power(random(), 3))::int AS comments, 1 + floor(8 * power(random(), 2))::int AS changes
FROM plan p CROSS JOIN LATERAL generate_series(1, p.live + p.live / 50) number;
CREATE INDEX ON items (project_id, number);
ANALYZE items;

CREATE TEMP TABLE texts ON COMMIT DROP AS
SELECT i.id AS owner_id, gen_random_uuid() AS id, pg_temp.sentences(2 + (i.text_chance * 10)::int) AS body, i.created_at FROM items i WHERE i.text_chance < 0.7;
INSERT INTO documents (id, workspace_id, owner_type, owner_id, seed, content, plain_text, created_at, updated_at)
SELECT t.id, :'workspace', 'work_item', t.owner_id, b.blocks, b.blocks, t.body, t.created_at, t.created_at
FROM texts t CROSS JOIN LATERAL (SELECT jsonb_build_array(jsonb_build_object('id', gen_random_uuid(), 'type', 'paragraph', 'props', '{}'::jsonb,
    'content', jsonb_build_array(jsonb_build_object('type', 'text', 'text', t.body, 'styles', '{}'::jsonb)), 'children', '[]'::jsonb)) AS blocks) b;

-- Every project has an active cycle with some of what is new in it.
CREATE TEMP TABLE sprints ON COMMIT DROP AS SELECT gen_random_uuid() AS id, id AS project_id FROM plan;
INSERT INTO cycles (id, workspace_id, project_id, name, starts_on, ends_on)
SELECT id, :'workspace', project_id, 'Sprint 14', current_date - 7, current_date + 6 FROM sprints;

INSERT INTO work_items (id, workspace_id, project_id, number, title, status_id, priority, assignee_id, due_date, estimate, document_id, rank, created_by, version, created_at, updated_at, archived_at, assigned_at, cycle_id)
SELECT i.id, :'workspace', i.project_id, i.number, trim(i.title), s.id, pg_temp.pick('{none,none,none,low,low,medium,medium,medium,high,urgent}'::text[], i.priority_chance),
    CASE WHEN i.person_chance < 0.8 THEN w.id END, CASE WHEN i.due_chance < 0.5 THEN (i.created_at + INTERVAL '90 days' * 2 * i.due_chance)::date END,
    CASE WHEN i.due_chance < 0.3 THEN 1 + (i.due_chance * 40)::int END, t.id, 'e' || lpad(i.number::text, 5, '0'), a.id, 1 + i.changes, i.created_at,
    i.created_at + (now() - i.created_at) * power(i.status_chance, 2), CASE WHEN i.archived THEN now() - INTERVAL '80 days' * i.due_chance END,
    -- Everybody got theirs some time after somebody wrote it down.
    CASE WHEN i.person_chance < 0.8 THEN i.created_at + (now() - i.created_at) * power(i.due_chance, 3) END,
    CASE WHEN i.created_at > now() - INTERVAL '40 days' AND i.number % 5 = 0 AND NOT i.archived THEN c.id END
FROM items i
JOIN sprints c ON c.project_id = i.project_id
JOIN statuses s ON s.project_id = i.project_id AND i.status_chance >= s.low AND i.status_chance < s.high
JOIN people w ON w.n = floor(i.person_chance / 0.8 * 45)::int % 45
JOIN people a ON a.n = floor(i.author_chance * 45)::int
LEFT JOIN texts t ON t.owner_id = i.id;
-- Every eighth is a sub-task of one a little before it.
UPDATE work_items w SET parent_id = p.id FROM work_items p
WHERE w.number % 8 = 0 AND p.workspace_id = w.workspace_id AND p.project_id = w.project_id AND p.number = w.number - 1 - (w.number / 8) % 5;
INSERT INTO work_item_labels (workspace_id, work_item_id, label_id)
SELECT DISTINCT :'workspace'::uuid, i.id, t.id FROM items i JOIN tags t ON t.n = 1 + floor(i.author_chance * 6)::int OR t.n = 5 + floor(i.priority_chance * 20)::int;
INSERT INTO work_item_links (workspace_id, first_id, second_id, created_by)
SELECT :'workspace', least(a.id, b.id), greatest(a.id, b.id), (SELECT id FROM people WHERE n = 7)
FROM items a JOIN items b ON b.project_id = a.project_id AND b.number = a.number + 11 WHERE a.number % 10 = 0;

-- Entries in the order in which they happened: their IDs begin with the time, as in the app.
INSERT INTO work_item_comments (id, workspace_id, work_item_id, body, created_by, created_at)
SELECT uuidv7(at - now()), :'workspace', item_id, pg_temp.sentences(1 + (chance * 4)::int), (SELECT id FROM people WHERE n = floor(chance * 45)::int), at
FROM (SELECT i.id AS item_id, i.created_at + (now() - i.created_at) * power(random(), 2) AS at, random() AS chance FROM items i CROSS JOIN LATERAL generate_series(1, i.comments)) c
ORDER BY at;
INSERT INTO work_item_comment_mentions (workspace_id, comment_id, user_id)
SELECT :'workspace', c.id, p.id FROM work_item_comments c JOIN people p ON p.n = get_byte(uuid_send(c.id), 14) % 45 WHERE get_byte(uuid_send(c.id), 15) < 13;
-- Since the inbox exists, following stands in the table. Everything older has no row.
INSERT INTO subscriptions (workspace_id, work_item_id, user_id, state, created_at)
SELECT :'workspace', f.id, f.user_id, CASE WHEN random() < 0.05 THEN 'muted' ELSE 'followed' END, min(f.at) FROM (
    SELECT w.id, w.created_by AS user_id, w.created_at AS at FROM work_items w
    UNION ALL SELECT w.id, w.assignee_id, w.assigned_at FROM work_items w WHERE w.assignee_id IS NOT NULL
    UNION ALL SELECT c.work_item_id, c.created_by, c.created_at FROM work_item_comments c) f
WHERE f.at > now() - INTERVAL '180 days'
GROUP BY f.id, f.user_id;
INSERT INTO events (id, workspace_id, project_id, type, actor_id, subject_type, subject_id, subject_version, changes, created_at)
SELECT uuidv7(at - now()), :'workspace', e.project_id, e.type, (SELECT id FROM people WHERE n = floor(chance * 45)::int), 'work_item', e.subject_id, e.version, e.changes, at
FROM (
    SELECT i.project_id, 'work_item.created' AS type, i.author_chance AS chance, i.id AS subject_id, 1 AS version, i.created_at AS at,
        jsonb_build_object('title', jsonb_build_object('old', NULL, 'new', trim(i.title)), 'priority', jsonb_build_object('old', NULL, 'new', 'none')) AS changes
    FROM items i
    UNION ALL
    SELECT i.project_id, 'work_item.updated', random(), i.id, 1 + n, i.created_at + (now() - i.created_at) * power((n - random()) / i.changes, 2),
        CASE n % 3 WHEN 0 THEN jsonb_build_object('priority', jsonb_build_object('old', 'low', 'new', 'high'))
            WHEN 1 THEN jsonb_build_object('status_id', jsonb_build_object('old', old.id, 'new', new.id, 'old_name', old.name, 'new_name', new.name))
            ELSE jsonb_build_object('due_date', jsonb_build_object('old', NULL, 'new', i.created_at::date)) END
    FROM items i CROSS JOIN LATERAL generate_series(1, i.changes) n
    JOIN statuses old ON old.project_id = i.project_id AND old.position = 1 + n % 4
    JOIN statuses new ON new.project_id = i.project_id AND new.position = 2 + n % 4
    UNION ALL
    SELECT i.project_id, 'document.updated', i.person_chance, i.id, NULL, i.created_at + INTERVAL '30 minutes', '{}' FROM items i WHERE i.text_chance < 0.7
    UNION ALL
    SELECT i.project_id, 'comment.created', random(), i.id, NULL, c.created_at, jsonb_build_object('comment_id', jsonb_build_object('old', NULL, 'new', c.id))
    FROM work_item_comments c JOIN items i ON i.id = c.work_item_id
) e
ORDER BY at;
COMMIT;
VACUUM ANALYZE;
\pset tuples_only on
\pset format unaligned
SELECT format('%s work items and %s archived ones in %s projects, %s people, %s comments, %s entries in the history, %s in total',
    (SELECT count(*) FROM work_items WHERE archived_at IS NULL), (SELECT count(*) FROM work_items WHERE archived_at IS NOT NULL), (SELECT count(*) FROM projects),
    (SELECT count(*) FROM users), (SELECT count(*) FROM work_item_comments), (SELECT count(*) FROM events), pg_size_pretty(pg_database_size(current_database())));
