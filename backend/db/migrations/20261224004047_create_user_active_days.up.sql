-- user_active_days holds one row per account per UTC calendar day on which a
-- signed-in browser or app loaded the account's profile. It names the account
-- and the day and nothing else: no time of day, page, place or device. It
-- counts active accounts.
--
-- The primary key is what makes recording a day idempotent, and its (user_id,
-- day) order serves an account's own days. Deleting an account deletes its
-- rows (ON DELETE CASCADE).
--
-- Locks. The foreign key takes a SHARE ROW EXCLUSIVE lock on users while this
-- file runs: reads go on, writes to users wait until it commits. The table is
-- new and empty, so the file holds the lock for milliseconds. lock_timeout
-- bounds the wait for it at 5 s; a timeout aborts the file and nothing of it
-- remains.
SET LOCAL lock_timeout = '5s';

CREATE TABLE user_active_days (
    user_id INTEGER NOT NULL
        CONSTRAINT user_active_days_user_fkey
        REFERENCES users (id) ON DELETE CASCADE,
    day DATE NOT NULL,
    PRIMARY KEY (user_id, day)
);
