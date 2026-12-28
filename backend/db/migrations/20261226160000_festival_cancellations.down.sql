-- DELETES every cancellation of a day, and the source of every cancelled
-- edition: the old tables have no place for them. festivals.status stays. To
-- keep the marks, save these before running it:
--   SELECT * FROM festival_cancelled_days;
--   SELECT id, cancelled_source_url FROM festivals WHERE cancelled_source_url IS NOT NULL;
--
-- festivals comes first: dropping the table that references it locks both, and
-- a write locks a festival before its days.
SET LOCAL lock_timeout = '5s';

ALTER TABLE festivals
    DROP CONSTRAINT festivals_cancelled_source_url_check,
    DROP COLUMN cancelled_source_url;

DROP TABLE festival_cancelled_days;
