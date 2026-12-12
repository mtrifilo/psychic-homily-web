-- Undoes 20261212222803 only. Dropping a trigger takes a stronger lock on
-- festivals than creating it did, one that waits for readers as well as writers;
-- lock_timeout bounds that wait.
SET LOCAL lock_timeout = '5s';

DROP TRIGGER IF EXISTS festivals_track_former_slug_on_insert ON festivals;
DROP TRIGGER IF EXISTS festivals_track_former_slug_on_update ON festivals;
