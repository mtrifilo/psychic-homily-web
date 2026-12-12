-- The page_refresh_queue triggers on artist_releases (see 20261212194400 for what
-- the facts are and what the function records). Creating a trigger takes a
-- SHARE ROW EXCLUSIVE lock on artist_releases, which blocks writes to it until this
-- file's transaction commits, and it is the only table lock this transaction
-- takes; lock_timeout bounds the wait to acquire it, not how long it is held.
--
-- All three are statement-level with transition tables, so a bulk statement
-- records its facts in one insert. One trigger per event, because a trigger
-- with transition tables fires on one event only.
SET LOCAL lock_timeout = '5s';

CREATE TRIGGER artist_releases_page_refresh_on_insert
AFTER INSERT ON artist_releases
REFERENCING NEW TABLE AS new_rows
FOR EACH STATEMENT
EXECUTE FUNCTION page_refresh_enqueue_artist_releases();

CREATE TRIGGER artist_releases_page_refresh_on_update
AFTER UPDATE ON artist_releases
REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
FOR EACH STATEMENT
EXECUTE FUNCTION page_refresh_enqueue_artist_releases();

CREATE TRIGGER artist_releases_page_refresh_on_delete
AFTER DELETE ON artist_releases
REFERENCING OLD TABLE AS old_rows
FOR EACH STATEMENT
EXECUTE FUNCTION page_refresh_enqueue_artist_releases();
