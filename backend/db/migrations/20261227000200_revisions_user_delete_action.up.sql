-- Deleting an account empties user_id on the revisions rows that name it and
-- keeps the rows. NULL in user_id means the person's account was deleted.
-- One table per migration: the ACCESS EXCLUSIVE lock on users, taken last,
-- is never held while waiting for another table. The new constraint is NOT
-- VALID, so nothing is scanned under the lock; a later migration validates
-- it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE revisions
    ALTER COLUMN user_id DROP NOT NULL,
    DROP CONSTRAINT revisions_user_id_fkey,
    ADD CONSTRAINT revisions_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
