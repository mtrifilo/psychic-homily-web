-- Undoes 20261221130004: drops the three roster columns with their constraints.
-- ALTER TABLE takes an ACCESS EXCLUSIVE lock on artist_labels, and dropping the
-- foreign keys takes one on users and connection_fact_sources too, until the
-- file commits: while it waits, every new read of users queues behind it.
-- lock_timeout bounds each wait at 5 s.
SET LOCAL lock_timeout = '5s';

ALTER TABLE artist_labels
    DROP CONSTRAINT IF EXISTS artist_labels_asserter_editor_only,
    DROP COLUMN IF EXISTS created_at,
    DROP COLUMN IF EXISTS asserted_by_user_id,
    DROP COLUMN IF EXISTS source;
