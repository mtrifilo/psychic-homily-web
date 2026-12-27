-- Daily totals of the sign-up steps, by the kind of page that prompted the
-- sign-up, and the marker that lets an account's first save or follow be
-- counted once.
--
-- signup_step_counts holds totals only: no account, address or path. Both
-- CHECK lists are the whole vocabulary (services/signupsteps), so a day has at
-- most one row per step and source however many requests arrive.
--
-- users.first_mark_counted says that the account has saved or followed
-- something before, and nothing about what or when. It outlives the bookmark
-- row, so removing a save and saving again is not a second first mark.
-- The save a submitted show gets by itself does not set it.
--
-- ADDITIVE. Adding a NOT NULL column with a constant default rewrites nothing,
-- but it takes an ACCESS EXCLUSIVE lock on users, held through the backfill
-- below; lock_timeout bounds the wait for it. A timeout aborts the file and
-- nothing of it remains.
SET LOCAL lock_timeout = '5s';

CREATE TABLE signup_step_counts (
    day    DATE   NOT NULL,
    step   TEXT   NOT NULL,
    source TEXT   NOT NULL,
    count  BIGINT NOT NULL,
    PRIMARY KEY (day, step, source),
    CONSTRAINT signup_step_counts_step_check
        CHECK (step IN ('started', 'created', 'verified', 'first_mark')),
    CONSTRAINT signup_step_counts_source_check
        CHECK (source IN ('show', 'artist', 'venue', 'release', 'scene', 'home', 'other', 'unknown'))
);

COMMENT ON TABLE signup_step_counts IS
    'Daily totals of sign-up steps by the kind of page that prompted them. No account, address or path is stored.';
COMMENT ON COLUMN signup_step_counts.day IS 'The UTC calendar day the step happened on.';

ALTER TABLE users
    ADD COLUMN first_mark_counted BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN users.first_mark_counted IS
    'Whether this account has already made its first save or follow. Written once, by services/signupsteps.';

-- An account that already holds a save or follow has made its first mark, so
-- its next one is not a first. An account that made one and removed it before
-- this migration cannot be told from one that never did.
UPDATE users
SET first_mark_counted = TRUE
WHERE EXISTS (SELECT 1 FROM user_bookmarks b WHERE b.user_id = users.id);
