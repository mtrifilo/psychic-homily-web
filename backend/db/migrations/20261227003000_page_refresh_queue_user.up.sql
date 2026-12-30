-- page_refresh_queue admits facts about an account beside the release, artist
-- and label ones (see 20261212194400 for what a fact is). A 'user' fact says
-- that the account was closed or reopened, so every cached page that names the
-- person has to be rebuilt; the sender finds those pages. The trigger that
-- records it is in the next migration, so no trigger writes a value the CHECK
-- refuses.
--
-- Replacing a CHECK takes an ACCESS EXCLUSIVE lock on page_refresh_queue and
-- scans it; finished rows are pruned after a week, so the scan is short. While
-- the lock is held, writes to the catalog tables whose triggers insert here
-- wait. lock_timeout bounds the wait to acquire it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE page_refresh_queue
    DROP CONSTRAINT page_refresh_queue_entity_type_check,
    ADD CONSTRAINT page_refresh_queue_entity_type_check
        CHECK (entity_type IN ('release', 'artist', 'label', 'user'));

-- Row-level AFTER UPDATE on users. One fact per account however much the
-- person wrote, so closing an account costs one insert. As in the other
-- page_refresh functions, a failed insert is a WARNING in the server log and
-- the write that fired the trigger still commits.
CREATE FUNCTION page_refresh_enqueue_account()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    BEGIN
        INSERT INTO page_refresh_queue (entity_type, entity_id) VALUES ('user', NEW.id);
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'page_refresh_queue: % on % not recorded: % (SQLSTATE %)',
            TG_OP, TG_TABLE_NAME, SQLERRM, SQLSTATE;
    END;
    RETURN NULL;
END;
$$;
