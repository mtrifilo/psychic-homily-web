-- Restores foreign keys with no ON DELETE action, which again block deleting
-- an account that has rows here. They are added validated, so the table is
-- scanned under the lock. Rows deleted with an account are not restored.
SET LOCAL lock_timeout = '5s';

ALTER TABLE comment_subscriptions
    DROP CONSTRAINT comment_subscriptions_user_id_fkey,
    ADD CONSTRAINT comment_subscriptions_user_id_fkey
        FOREIGN KEY (user_id) REFERENCES users(id);
