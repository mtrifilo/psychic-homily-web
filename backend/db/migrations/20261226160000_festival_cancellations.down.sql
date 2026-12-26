-- DELETES every cancellation of an act or a day, and the source of every
-- cancelled edition: the old tables have no place for them. Lineup rows and
-- festivals.status stay, so acts marked cancelled read as having played. To
-- keep the marks, save these before running it:
--   SELECT id, cancelled_source_url FROM festival_artists WHERE cancelled_source_url IS NOT NULL;
--   SELECT * FROM festival_cancelled_days;
--   SELECT id, cancelled_source_url FROM festivals WHERE cancelled_source_url IS NOT NULL;
SET LOCAL lock_timeout = '5s';

DROP VIEW festival_artists_not_cancelled;

DROP TABLE festival_cancelled_days;

ALTER TABLE festival_artists
    DROP CONSTRAINT festival_artists_cancelled_source_url_check,
    DROP COLUMN cancelled_source_url;

ALTER TABLE festivals
    DROP CONSTRAINT festivals_cancelled_source_url_check,
    DROP COLUMN cancelled_source_url;
