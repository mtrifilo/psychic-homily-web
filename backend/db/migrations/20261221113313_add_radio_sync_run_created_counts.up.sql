-- Count, on each radio_sync_runs row, the rows the run itself inserted,
-- beside the handled counts it already records.
--
-- episodes_created is the radio_episodes rows the run inserted. plays_created
-- is the radio_plays rows its inserts actually added, after the
-- (episode_id, dedup_key) conflict skip. episodes_imported and plays_imported
-- keep counting what the run handled and attempted.
--
-- Rows that exist when this runs read 0 in both columns, and so do rows the
-- previous binary writes while a deploy overlaps; there 0 means the run was
-- not counted, not that it created nothing.
--
-- Each column is NOT NULL with a constant default, so the ALTER rewrites
-- nothing and holds its ACCESS EXCLUSIVE lock only briefly; lock_timeout
-- bounds the wait.
SET LOCAL lock_timeout = '5s';

ALTER TABLE radio_sync_runs
    ADD COLUMN episodes_created INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN plays_created INTEGER NOT NULL DEFAULT 0;
