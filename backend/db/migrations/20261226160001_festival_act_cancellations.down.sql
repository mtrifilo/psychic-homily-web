-- DELETES every cancellation of an act: the old table has no place for it. The
-- lineup rows stay, so acts marked cancelled read as having played. To keep the
-- marks, save this before running it:
--   SELECT id, cancelled_source_url FROM festival_artists WHERE cancelled_source_url IS NOT NULL;
SET LOCAL lock_timeout = '5s';

ALTER TABLE festival_artists
    DROP CONSTRAINT festival_artists_cancelled_source_url_check,
    DROP COLUMN cancelled_source_url;
