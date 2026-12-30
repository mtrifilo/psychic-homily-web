-- Restores foreign keys with no ON DELETE action, which again block deleting
-- an account that has rows here. They are added validated, so the table is
-- scanned under the lock. Rows deleted with an account are not restored. An
-- emptied reviewed_by stays empty.
SET LOCAL lock_timeout = '5s';

ALTER TABLE entity_reports
    DROP CONSTRAINT entity_reports_reported_by_fkey,
    DROP CONSTRAINT entity_reports_reviewed_by_fkey,
    ADD CONSTRAINT entity_reports_reported_by_fkey
        FOREIGN KEY (reported_by) REFERENCES users(id),
    ADD CONSTRAINT entity_reports_reviewed_by_fkey
        FOREIGN KEY (reviewed_by) REFERENCES users(id);
