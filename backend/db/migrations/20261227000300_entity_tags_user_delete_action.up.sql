-- Deleting an account empties added_by_user_id on the entity_tags rows that
-- name it and keeps the rows. NULL in added_by_user_id means the person's
-- account was deleted.
-- One table per migration: the ACCESS EXCLUSIVE lock on users, taken last,
-- is never held while waiting for another table. The new constraint is NOT
-- VALID, so nothing is scanned under the lock; a later migration validates
-- it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE entity_tags
    ALTER COLUMN added_by_user_id DROP NOT NULL,
    DROP CONSTRAINT entity_tags_added_by_user_id_fkey,
    ADD CONSTRAINT entity_tags_added_by_user_id_fkey
        FOREIGN KEY (added_by_user_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
