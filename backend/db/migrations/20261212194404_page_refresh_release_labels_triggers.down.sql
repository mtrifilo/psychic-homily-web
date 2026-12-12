-- Undoes 20261212194404 only. Dropping a trigger takes a stronger lock on
-- release_labels than creating it did, one that waits for readers as well as
-- writers; lock_timeout bounds that wait.
SET LOCAL lock_timeout = '5s';

DROP TRIGGER IF EXISTS release_labels_page_refresh_on_delete ON release_labels;
DROP TRIGGER IF EXISTS release_labels_page_refresh_on_update ON release_labels;
DROP TRIGGER IF EXISTS release_labels_page_refresh_on_insert ON release_labels;
