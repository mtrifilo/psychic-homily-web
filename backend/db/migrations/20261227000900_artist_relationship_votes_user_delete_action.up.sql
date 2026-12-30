-- Deleting an account deletes the artist_relationship_votes rows its user_id
-- names.
-- One table per migration: the ACCESS EXCLUSIVE lock on users, taken last,
-- is never held while waiting for another table. The new constraint is NOT
-- VALID, so nothing is scanned under the lock; a later migration validates
-- it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE artist_relationship_votes
    DROP CONSTRAINT artist_relationship_votes_user_id_fkey,
    ADD CONSTRAINT artist_relationship_votes_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE NOT VALID;
