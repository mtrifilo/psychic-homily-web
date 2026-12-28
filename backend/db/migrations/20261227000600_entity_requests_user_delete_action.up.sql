-- Deleting an account empties requester_id and decided_by on the
-- entity_requests rows that name it and keeps the rows. NULL in requester_id
-- means the person's account was deleted.
-- One table per migration: the ACCESS EXCLUSIVE lock on users, taken last,
-- is never held while waiting for another table. The new constraints are NOT
-- VALID, so nothing is scanned under the lock; a later migration validates
-- them.
SET LOCAL lock_timeout = '5s';

ALTER TABLE entity_requests
    ALTER COLUMN requester_id DROP NOT NULL,
    DROP CONSTRAINT entity_requests_requester_id_fkey,
    DROP CONSTRAINT entity_requests_decided_by_fkey,
    ADD CONSTRAINT entity_requests_requester_id_fkey
        FOREIGN KEY (requester_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT entity_requests_decided_by_fkey
        FOREIGN KEY (decided_by) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
