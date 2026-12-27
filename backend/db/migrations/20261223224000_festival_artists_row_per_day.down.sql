-- REFUSES when any artist has more than one row at one festival. The old key
-- allows one, and choosing which day to delete is a decision about lineup data,
-- not something a rollback should make silently. The exception aborts the whole
-- migration, so nothing below has run and this migration is still applied, but
-- golang-migrate has already recorded the previous version as dirty. To go on:
-- keep one row of each act, run `migrate force 20261223224000`, then `down 1`.
-- Forcing any earlier version would make the next `up` run against a schema that
-- already has this migration.
DO $$
DECLARE
    several_days BIGINT;
BEGIN
    SELECT COUNT(*) INTO several_days
    FROM (
        SELECT 1
        FROM festival_artists
        GROUP BY festival_id, artist_id
        HAVING COUNT(*) > 1
    ) acts;

    IF several_days > 0 THEN
        RAISE EXCEPTION 'cannot go back to one lineup row per artist: % act(s) have rows on more than one day of a festival', several_days
            USING HINT = 'List them with: SELECT festival_id, artist_id, array_agg(id) FROM festival_artists GROUP BY 1, 2 HAVING COUNT(*) > 1. Keep one row of each, run migrate force 20261223224000, then down 1 again.';
    END IF;
END $$;

ALTER TABLE festival_artists DROP CONSTRAINT festival_artists_billing_tier_check;

-- A row someone has since re-levelled (for example to headliner) keeps the
-- newer value; only rows still not_stated get their old value back.
UPDATE festival_artists fa
SET billing_tier = b.billing_tier
FROM festival_artist_unknown_billing_tier_backup b
WHERE b.festival_artist_id = fa.id
  AND fa.billing_tier = 'not_stated';

DROP TABLE festival_artist_unknown_billing_tier_backup;

DROP INDEX festival_artists_festival_artist_no_day_key;

ALTER TABLE festival_artists
    DROP CONSTRAINT festival_artists_festival_artist_day_key;

ALTER TABLE festival_artists
    ADD CONSTRAINT festival_artists_festival_id_artist_id_key
    UNIQUE (festival_id, artist_id);
