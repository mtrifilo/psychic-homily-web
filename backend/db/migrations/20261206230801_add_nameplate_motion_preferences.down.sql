SET LOCAL lock_timeout = '5s';

ALTER TABLE user_preferences
    DROP COLUMN IF EXISTS nameplate_pause_button,
    DROP COLUMN IF EXISTS nameplate_motion;
