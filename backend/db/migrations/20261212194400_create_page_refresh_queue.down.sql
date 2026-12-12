-- Undoes 20261212194400 only: the trigger functions and the table. The
-- triggers that run the functions are dropped by the later migrations' downs,
-- which run first. Dropping the table takes an ACCESS EXCLUSIVE lock on it
-- alone; lock_timeout bounds the wait for it.
SET LOCAL lock_timeout = '5s';

DROP FUNCTION IF EXISTS page_refresh_enqueue_release_labels();
DROP FUNCTION IF EXISTS page_refresh_enqueue_release_external_links();
DROP FUNCTION IF EXISTS page_refresh_enqueue_artist_releases();
DROP FUNCTION IF EXISTS page_refresh_enqueue_deleted();
DROP FUNCTION IF EXISTS page_refresh_enqueue_updated();
DROP FUNCTION IF EXISTS page_refresh_enqueue_inserted();

DROP TABLE IF EXISTS page_refresh_queue;
