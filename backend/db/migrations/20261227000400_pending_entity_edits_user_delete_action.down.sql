-- Restores foreign keys with no ON DELETE action, which again block deleting
-- an account that has rows here. They are added validated, so the table is
-- scanned under the lock.
-- The link to a deleted account cannot be restored. submitted_by is made NOT
-- NULL again only when no row has lost it; otherwise the column stays
-- nullable and the rows are kept.
SET LOCAL lock_timeout = '5s';

ALTER TABLE pending_entity_edits
    DROP CONSTRAINT pending_entity_edits_submitted_by_fkey,
    DROP CONSTRAINT pending_entity_edits_reviewed_by_fkey,
    ADD CONSTRAINT pending_entity_edits_submitted_by_fkey
        FOREIGN KEY (submitted_by) REFERENCES users(id),
    ADD CONSTRAINT pending_entity_edits_reviewed_by_fkey
        FOREIGN KEY (reviewed_by) REFERENCES users(id);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pending_entity_edits WHERE submitted_by IS NULL) THEN
        RAISE NOTICE 'pending_entity_edits.submitted_by stays nullable: some rows belong to deleted accounts';
    ELSE
        ALTER TABLE pending_entity_edits ALTER COLUMN submitted_by SET NOT NULL;
    END IF;
END
$$;
