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
-- This file has the edition and the day, the next one the act, and the one
-- after that the view over all three. They are apart because a lineup read
-- locks festivals and festival_artists one after the other: a transaction that
-- holds one of them while it waits for the other can deadlock with it.
--
-- No existing row changes. The ALTER takes an ACCESS EXCLUSIVE lock and scans
-- the table once for its CHECK. lock_timeout bounds the wait to acquire it, so
-- a long-running transaction fails this migration instead of queueing the
-- table's later reads and writes behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE festivals
    ADD COLUMN cancelled_source_url TEXT,
    ADD CONSTRAINT festivals_cancelled_source_url_check CHECK (
        cancelled_source_url IS NULL
        OR (status = 'cancelled' AND cancelled_source_url ~* '^https?://')
    );

CREATE TABLE festival_cancelled_days (
    festival_id BIGINT NOT NULL REFERENCES festivals(id) ON DELETE CASCADE,
    day_date DATE NOT NULL,
    source_url TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (festival_id, day_date),
    CONSTRAINT festival_cancelled_days_source_url_check CHECK (source_url ~* '^https?://')
);
