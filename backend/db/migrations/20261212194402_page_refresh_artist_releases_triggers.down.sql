-- Undoes 20261212194402 only. Dropping a trigger takes a stronger lock on
-- artist_releases than creating it did, one that waits for readers as well as
-- writers; lock_timeout bounds that wait.
SET LOCAL lock_timeout = '5s';

DROP TRIGGER IF EXISTS artist_releases_page_refresh_on_delete ON artist_releases;
DROP TRIGGER IF EXISTS artist_releases_page_refresh_on_update ON artist_releases;
DROP TRIGGER IF EXISTS artist_releases_page_refresh_on_insert ON artist_releases;
