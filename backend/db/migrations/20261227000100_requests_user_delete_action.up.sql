-- Deleting an account empties requester_id and fulfiller_id on the requests
-- rows that name it and keeps the rows. NULL in requester_id means the
-- person's account was deleted.
-- One table per migration: the ACCESS EXCLUSIVE lock on users, taken last,
-- is never held while waiting for another table. The new constraints are NOT
-- VALID, so nothing is scanned under the lock; a later migration validates
-- them.
SET LOCAL lock_timeout = '5s';

ALTER TABLE requests
    ALTER COLUMN requester_id DROP NOT NULL,
    DROP CONSTRAINT requests_requester_id_fkey,
    DROP CONSTRAINT requests_fulfiller_id_fkey,
    ADD CONSTRAINT requests_requester_id_fkey
        FOREIGN KEY (requester_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT requests_fulfiller_id_fkey
        FOREIGN KEY (fulfiller_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
