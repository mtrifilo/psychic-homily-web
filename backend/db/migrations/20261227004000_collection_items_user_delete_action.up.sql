-- Deleting an account empties added_by_user_id on the items the person added to
-- other people's collections and keeps the items. NULL means the person's
-- account was deleted. The person's own collections still go, with every item in
-- them, through collection_id.
-- The new constraint is NOT VALID, so nothing is scanned under the ACCESS
-- EXCLUSIVE lock; a later migration validates it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE collection_items
    ALTER COLUMN added_by_user_id DROP NOT NULL,
    DROP CONSTRAINT collection_items_added_by_user_id_fkey,
    ADD CONSTRAINT collection_items_added_by_user_id_fkey
        FOREIGN KEY (added_by_user_id) REFERENCES users(id) ON DELETE SET NULL NOT VALID;
