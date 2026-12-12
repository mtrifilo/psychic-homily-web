-- Undoes 20261212194406 only. Dropping a trigger takes a stronger lock on
-- labels than creating it did, one that waits for readers as well as
-- writers; lock_timeout bounds that wait.
SET LOCAL lock_timeout = '5s';

DROP TRIGGER IF EXISTS labels_page_refresh_on_delete ON labels;
DROP TRIGGER IF EXISTS labels_page_refresh_on_update ON labels;
