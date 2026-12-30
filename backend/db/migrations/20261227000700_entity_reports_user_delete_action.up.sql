-- Deleting an account deletes the entity_reports rows its reported_by names.
-- Deleting an account empties reviewed_by on the entity_reports rows that
-- name it and keeps the rows.
-- One table per migration: the ACCESS EXCLUSIVE lock on users, taken last,
-- is never held while waiting for another table. The new constraints are NOT
-- VALID, so nothing is scanned under the lock; a later migration validates
-- them.
SET LOCAL lock_timeout = '5s';

ALTER TABLE entity_reports
    DROP CONSTRAINT entity_reports_reported_by_fkey,
    DROP CONSTRAINT entity_reports_reviewed_by_fkey,
    ADD CONSTRAINT entity_reports_reported_by_fkey
        FOREIGN KEY (reported_by) REFERENCES users(id) ON DELETE CASCADE NOT VALID,
    ADD CONSTRAINT entity_reports_reviewed_by_fkey
        FOREIGN KEY (reviewed_by) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
