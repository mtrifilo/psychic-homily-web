-- Cancellations, each with the page that says so. A cancellation is stored
-- where the fact belongs:
--   an act:     festival_artists.cancelled_source_url, on its lineup row
--   a day:      a festival_cancelled_days row, whether or not any act is dated
--               to the day
--   an edition: festivals.status = 'cancelled', with cancelled_source_url
-- The source is the mark for an act and a day, so neither exists without one.
-- An edition can hold the status with no source, because rows from before this
-- column may; the API refuses a new one.
--
-- No existing row changes. The ALTERs take an ACCESS EXCLUSIVE lock and scan
-- each table once for its CHECK. lock_timeout bounds the wait to acquire it, so
-- a long-running transaction fails this migration instead of queueing the
-- tables' later reads and writes behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE festivals
    ADD COLUMN cancelled_source_url TEXT,
    ADD CONSTRAINT festivals_cancelled_source_url_check CHECK (
        cancelled_source_url IS NULL
        OR (status = 'cancelled' AND cancelled_source_url ~* '^https?://')
    );

ALTER TABLE festival_artists
    ADD COLUMN cancelled_source_url TEXT,
    ADD CONSTRAINT festival_artists_cancelled_source_url_check
        CHECK (cancelled_source_url ~* '^https?://');

CREATE TABLE festival_cancelled_days (
    festival_id BIGINT NOT NULL REFERENCES festivals(id) ON DELETE CASCADE,
    day_date DATE NOT NULL,
    source_url TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (festival_id, day_date),
    CONSTRAINT festival_cancelled_days_source_url_check CHECK (source_url ~* '^https?://')
);

-- The lineup rows that nothing cancels: not the act, its day or its edition.
-- Every read that counts or compares appearances takes its rows from here, so
-- the rule has one home. Reads that list a lineup use festival_artists.
CREATE VIEW festival_artists_not_cancelled AS
SELECT fa.id, fa.festival_id, fa.artist_id, fa.billing_tier, fa.position, fa.day_date
FROM festival_artists fa
JOIN festivals f ON f.id = fa.festival_id
WHERE fa.cancelled_source_url IS NULL
  AND f.status <> 'cancelled'
  AND NOT EXISTS (
        SELECT 1 FROM festival_cancelled_days d
        WHERE d.festival_id = fa.festival_id AND d.day_date = fa.day_date
      );
