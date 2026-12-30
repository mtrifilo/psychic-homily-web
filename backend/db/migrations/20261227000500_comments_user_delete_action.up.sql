-- Deleting an account empties user_id and hidden_by_user_id on the comments
-- rows that name it and keeps the rows. NULL in user_id means the person's
-- account was deleted.
-- One table per migration: the ACCESS EXCLUSIVE lock on users, taken last,
-- is never held while waiting for another table. The new constraints are NOT
-- VALID, so nothing is scanned under the lock; a later migration validates
-- them.
SET LOCAL lock_timeout = '5s';

ALTER TABLE comments
    ALTER COLUMN user_id DROP NOT NULL,
    DROP CONSTRAINT comments_user_id_fkey,
    DROP CONSTRAINT comments_hidden_by_user_id_fkey,
    ADD CONSTRAINT comments_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT comments_hidden_by_user_id_fkey
        FOREIGN KEY (hidden_by_user_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
