-- Restores foreign keys with no ON DELETE action, which again block deleting
-- an account that has rows here. They are added validated, so the table is
-- scanned under the lock.
-- The link to a deleted account cannot be restored. requester_id is made NOT
-- NULL again only when no row has lost it; otherwise the column stays
-- nullable and the rows are kept.
SET LOCAL lock_timeout = '5s';

ALTER TABLE requests
    DROP CONSTRAINT requests_requester_id_fkey,
    DROP CONSTRAINT requests_fulfiller_id_fkey,
    ADD CONSTRAINT requests_requester_id_fkey
        FOREIGN KEY (requester_id) REFERENCES users(id),
    ADD CONSTRAINT requests_fulfiller_id_fkey
        FOREIGN KEY (fulfiller_id) REFERENCES users(id);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM requests WHERE requester_id IS NULL) THEN
        RAISE NOTICE 'requests.requester_id stays nullable: some rows belong to deleted accounts';
    ELSE
        ALTER TABLE requests ALTER COLUMN requester_id SET NOT NULL;
    END IF;
END
$$;
