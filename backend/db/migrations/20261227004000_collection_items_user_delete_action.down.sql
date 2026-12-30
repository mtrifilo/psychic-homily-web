-- Restores the foreign key that deletes an item with the account that added it.
-- It is added validated, so the table is scanned under the lock.
-- The link to a deleted account cannot be restored. added_by_user_id is made
-- NOT NULL again only when no row has lost it; otherwise the column stays
-- nullable and the rows are kept.
SET LOCAL lock_timeout = '5s';

ALTER TABLE collection_items
    DROP CONSTRAINT collection_items_added_by_user_id_fkey,
    ADD CONSTRAINT collection_items_added_by_user_id_fkey
        FOREIGN KEY (added_by_user_id) REFERENCES users(id) ON DELETE CASCADE;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM collection_items WHERE added_by_user_id IS NULL) THEN
        RAISE NOTICE 'collection_items.added_by_user_id stays nullable: some rows belong to deleted accounts';
    ELSE
        ALTER TABLE collection_items ALTER COLUMN added_by_user_id SET NOT NULL;
    END IF;
END
$$;
