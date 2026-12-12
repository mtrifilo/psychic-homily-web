-- Undoes 20261212194403 only. Dropping a trigger takes a stronger lock on
-- release_external_links than creating it did, one that waits for readers as well as
-- writers; lock_timeout bounds that wait.
SET LOCAL lock_timeout = '5s';

DROP TRIGGER IF EXISTS release_external_links_page_refresh_on_delete ON release_external_links;
DROP TRIGGER IF EXISTS release_external_links_page_refresh_on_update ON release_external_links;
DROP TRIGGER IF EXISTS release_external_links_page_refresh_on_insert ON release_external_links;
