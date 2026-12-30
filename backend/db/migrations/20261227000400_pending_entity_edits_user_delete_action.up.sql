-- Deleting an account empties submitted_by and reviewed_by on the
-- pending_entity_edits rows that name it and keeps the rows. NULL in
-- submitted_by means the person's account was deleted.
-- One table per migration: the ACCESS EXCLUSIVE lock on users, taken last,
-- is never held while waiting for another table. The new constraints are NOT
-- VALID, so nothing is scanned under the lock; a later migration validates
-- them.
SET LOCAL lock_timeout = '5s';

ALTER TABLE pending_entity_edits
    ALTER COLUMN submitted_by DROP NOT NULL,
    DROP CONSTRAINT pending_entity_edits_submitted_by_fkey,
    DROP CONSTRAINT pending_entity_edits_reviewed_by_fkey,
    ADD CONSTRAINT pending_entity_edits_submitted_by_fkey
        FOREIGN KEY (submitted_by) REFERENCES users(id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT pending_entity_edits_reviewed_by_fkey
        FOREIGN KEY (reviewed_by) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
