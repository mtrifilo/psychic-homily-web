-- The source of an act's cancellation, on its lineup row. In a file of its own
-- so that no transaction holds this table while it waits for festivals.
--
-- No existing row changes. lock_timeout bounds the wait for the ACCESS
-- EXCLUSIVE lock, as in the migration before this one.
SET LOCAL lock_timeout = '5s';

ALTER TABLE festival_artists
    ADD COLUMN cancelled_source_url TEXT,
    ADD CONSTRAINT festival_artists_cancelled_source_url_check
        CHECK (cancelled_source_url ~* '^https?://');
