-- Undoes 20261212194405 only. Dropping a trigger takes a stronger lock on
-- artists than creating it did, one that waits for readers as well as
-- writers; lock_timeout bounds that wait.
SET LOCAL lock_timeout = '5s';

DROP TRIGGER IF EXISTS artists_page_refresh_on_delete ON artists;
DROP TRIGGER IF EXISTS artists_page_refresh_on_update ON artists;
