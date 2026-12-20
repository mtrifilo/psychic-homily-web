SET LOCAL lock_timeout = '5s';

ALTER TABLE source_configs
    DROP COLUMN IF EXISTS last_failure_reason,
    DROP COLUMN IF EXISTS recipe_checked_at,
    DROP COLUMN IF EXISTS fetch_config,
    DROP COLUMN IF EXISTS fetch_kind;
