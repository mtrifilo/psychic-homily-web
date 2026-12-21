-- Undoes 20261221130003: drops the three roster columns with their constraints.
-- ALTER TABLE takes an ACCESS EXCLUSIVE lock on artist_labels, and dropping the
-- foreign keys locks users and connection_fact_sources; lock_timeout bounds
-- each wait.
SET LOCAL lock_timeout = '5s';

ALTER TABLE artist_labels
    DROP CONSTRAINT IF EXISTS artist_labels_asserter_editor_only,
    DROP COLUMN IF EXISTS created_at,
    DROP COLUMN IF EXISTS asserted_by_user_id,
    DROP COLUMN IF EXISTS source;
