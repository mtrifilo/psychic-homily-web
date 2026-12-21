SET LOCAL lock_timeout = '5s';

ALTER TABLE source_configs
    DROP COLUMN IF EXISTS last_events;
