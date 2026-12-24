-- One lineup row per day an act played, and only known billing levels.
--
-- Identity: an artist holds at most one row per known day of a festival, and
-- at most one row with no day.
--
--   * UNIQUE (festival_id, artist_id, day_date) covers the known days. Postgres
--     treats NULLs as distinct, so it says nothing about rows with no day.
--   * The partial index covers those: one no-day row per artist.
--
-- UNIQUE NULLS NOT DISTINCT would do both in one key, but it would also make
-- two rows with no artist_id collide, which rules out lineup rows that name an
-- act without linking an artist. These two leave such rows unconstrained.
--
-- stage is not part of the key: two sets on one day are one row.
--
-- The old key allowed one row per artist per festival, so existing rows cannot
-- violate either new one. The new key keeps festival_id as its first column, so
-- lookups by festival stay indexed.
ALTER TABLE festival_artists
    DROP CONSTRAINT festival_artists_festival_id_artist_id_key;

ALTER TABLE festival_artists
    ADD CONSTRAINT festival_artists_festival_artist_day_key
    UNIQUE (festival_id, artist_id, day_date);

CREATE UNIQUE INDEX festival_artists_festival_artist_no_day_key
    ON festival_artists (festival_id, artist_id)
    WHERE day_date IS NULL;

-- Billing levels outside the vocabulary become not_stated, then a CHECK keeps
-- them out. Mapping comes first: with a CHECK in place, any later UPDATE of a
-- row holding another value would fail, artist and venue merges included. The
-- replaced values are kept so the down migration can put them back; a backup
-- row goes away with its lineup row.
--
-- festival_artist_billing_tier_backup is a different set of rows and belongs to
-- 20261222143234.
CREATE TABLE festival_artist_unknown_billing_tier_backup (
    festival_artist_id BIGINT PRIMARY KEY REFERENCES festival_artists(id) ON DELETE CASCADE,
    billing_tier VARCHAR(50) NOT NULL
);

INSERT INTO festival_artist_unknown_billing_tier_backup (festival_artist_id, billing_tier)
SELECT id, billing_tier
FROM festival_artists
WHERE billing_tier NOT IN ('headliner', 'not_stated', 'dj', 'host');

UPDATE festival_artists
SET billing_tier = 'not_stated'
WHERE billing_tier NOT IN ('headliner', 'not_stated', 'dj', 'host');

ALTER TABLE festival_artists
    ADD CONSTRAINT festival_artists_billing_tier_check
    CHECK (billing_tier IN ('headliner', 'not_stated', 'dj', 'host'));
