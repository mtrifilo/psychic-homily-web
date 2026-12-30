-- Restores foreign keys with no ON DELETE action, which again block deleting
-- an account that has rows here. They are added validated, so the table is
-- scanned under the lock.
-- The link to a deleted account cannot be restored. user_id is made NOT NULL
-- again only when no row has lost it; otherwise the column stays nullable
-- and the rows are kept.
SET LOCAL lock_timeout = '5s';

ALTER TABLE comments
    DROP CONSTRAINT comments_user_id_fkey,
    DROP CONSTRAINT comments_hidden_by_user_id_fkey,
    ADD CONSTRAINT comments_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id),
    ADD CONSTRAINT comments_hidden_by_user_id_fkey
        FOREIGN KEY (hidden_by_user_id) REFERENCES users(id);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM comments WHERE user_id IS NULL) THEN
        RAISE NOTICE 'comments.user_id stays nullable: some rows belong to deleted accounts';
    ELSE
        ALTER TABLE comments ALTER COLUMN user_id SET NOT NULL;
    END IF;
END
$$;
