-- A festival lineup row can name an act as text, with no artist behind it.
--
-- A row is one or the other: a linked row has artist_id and neither text column;
-- a text row has act_name and no artist_id. act_kind is what the source calls
-- the act ("comedy"), in the source's words, or NULL when it states none. Every
-- existing row is a linked row and does not change.
--
-- The statement takes an ACCESS EXCLUSIVE lock and scans the table once for the
-- CHECK. lock_timeout bounds the wait to acquire it, so a long-running
-- transaction fails this migration instead of queueing the table's later reads
-- and writes behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE festival_artists
    ALTER COLUMN artist_id DROP NOT NULL,
    ADD COLUMN act_name VARCHAR(255),
    ADD COLUMN act_kind VARCHAR(255),
    ADD CONSTRAINT festival_artists_artist_or_act_check CHECK (
        (artist_id IS NOT NULL AND act_name IS NULL AND act_kind IS NULL)
        OR (artist_id IS NULL AND act_name IS NOT NULL AND btrim(act_name) <> '')
    );

-- The keys on (festival_id, artist_id, ...) never match a row with no artist, so
-- text rows need their own: one row per name, whatever its case, per known day,
-- and one with no day.
CREATE UNIQUE INDEX festival_artists_festival_act_day_key
    ON festival_artists (festival_id, LOWER(act_name), day_date)
    WHERE artist_id IS NULL AND day_date IS NOT NULL;

CREATE UNIQUE INDEX festival_artists_festival_act_no_day_key
    ON festival_artists (festival_id, LOWER(act_name))
    WHERE artist_id IS NULL AND day_date IS NULL;
