-- DELETES every text-only lineup row: the old table has no place for an act with
-- no artist. Linked rows, and the positions around the gaps, stay as they are.
-- Migrating up again does not bring the text rows back. To keep them, save this
-- before running it:
--   SELECT * FROM festival_artists WHERE artist_id IS NULL;
SET LOCAL lock_timeout = '5s';

DELETE FROM festival_artists WHERE artist_id IS NULL;

DROP INDEX festival_artists_festival_act_no_day_key;
DROP INDEX festival_artists_festival_act_day_key;

ALTER TABLE festival_artists
    DROP CONSTRAINT festival_artists_artist_or_act_check,
    DROP COLUMN act_kind,
    DROP COLUMN act_name,
    ALTER COLUMN artist_id SET NOT NULL;
