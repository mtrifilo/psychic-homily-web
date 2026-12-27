-- Undoes 20261224012001 only. Dropping a trigger takes a stronger lock on tags
-- than creating it did, one that waits for readers as well as writers;
-- lock_timeout bounds that wait.
SET LOCAL lock_timeout = '5s';

DROP TRIGGER IF EXISTS tags_track_former_slug_on_insert ON tags;
DROP TRIGGER IF EXISTS tags_track_former_slug_on_update ON tags;
