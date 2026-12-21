-- Store, on each source_configs row, the events the source's feed held when
-- its last refresh was stamped, so a scripted run can say which events are
-- new, changed or gone instead of only that a hash differs.
--
-- last_events is a JSON array of {key, date, hash, title} objects, one per
-- upcoming event, replaced whole on every refresh stamp; no history is kept.
-- NULL means no list is stored, which is every row when this runs and any
-- row whose last stamp carried no list. The server bounds the array's length
-- and each field; no CHECK constraint repeats those bounds.
--
-- The column is nullable with no default, so the ALTER rewrites nothing and
-- holds its ACCESS EXCLUSIVE lock only briefly; lock_timeout bounds the wait.
SET LOCAL lock_timeout = '5s';

ALTER TABLE source_configs
    ADD COLUMN last_events JSONB;
