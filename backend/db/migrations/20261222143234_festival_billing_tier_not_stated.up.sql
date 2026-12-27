-- Festival billing levels become optional, and each edition records where its
-- lineup order came from.
--
-- A lineup row's billing_tier is now one of: headliner, not_stated, dj, host.
-- `headliner` is set only when the official poster's top line, the separate
-- top line on the festival's own lineup page, or the festival or press saying
-- "headlined by" / "headlining" states it. dj and host stay when the source
-- names them. Every other level was read off poster type sizes, which states
-- nothing, so sub_headliner, mid_card, undercard and local become not_stated.
-- position is left untouched.
--
-- The replaced values are copied into festival_artist_billing_tier_backup
-- first so the down migration can put them back. The backup row goes away with
-- its lineup row (ON DELETE CASCADE), so it never outlives the row it restores.
CREATE TABLE festival_artist_billing_tier_backup (
    festival_artist_id BIGINT PRIMARY KEY REFERENCES festival_artists(id) ON DELETE CASCADE,
    billing_tier VARCHAR(50) NOT NULL
);

INSERT INTO festival_artist_billing_tier_backup (festival_artist_id, billing_tier)
SELECT id, billing_tier
FROM festival_artists
WHERE billing_tier IN ('sub_headliner', 'mid_card', 'undercard', 'local');

UPDATE festival_artists
SET billing_tier = 'not_stated'
WHERE billing_tier IN ('sub_headliner', 'mid_card', 'undercard', 'local');

ALTER TABLE festival_artists ALTER COLUMN billing_tier SET DEFAULT 'not_stated';

-- billing_tier gets no CHECK here. The old API accepted any string, so a row
-- may hold a value outside every list; a CHECK (even NOT VALID) would refuse
-- every later UPDATE of such a row, artist and venue merges included. The
-- festival service validates every write, and readers treat a value outside
-- the vocabulary as not stated.

-- lineup_order says what festival_artists.position means for this edition:
--   source  = positions follow the order on the poster or the festival's own
--             lineup page;
--   unknown = no order is known; the lineup reads A to Z.
-- Existing editions start as unknown: their positions have not been checked
-- against a source yet.
ALTER TABLE festivals
    ADD COLUMN lineup_order VARCHAR(20) NOT NULL DEFAULT 'unknown'
    CONSTRAINT festivals_lineup_order_check CHECK (lineup_order IN ('source', 'unknown'));
