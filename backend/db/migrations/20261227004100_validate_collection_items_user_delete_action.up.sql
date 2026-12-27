-- Checks the existing collection_items against their foreign key to users.
-- VALIDATE blocks neither reads nor writes on either table.
SET LOCAL lock_timeout = '5s';

ALTER TABLE collection_items VALIDATE CONSTRAINT collection_items_added_by_user_id_fkey;
