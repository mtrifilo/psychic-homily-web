SET LOCAL lock_timeout = '5s';

ALTER TABLE radio_sync_runs
    DROP COLUMN IF EXISTS plays_created,
    DROP COLUMN IF EXISTS episodes_created;
