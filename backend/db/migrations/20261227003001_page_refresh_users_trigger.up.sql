-- The page_refresh_queue trigger on users: an account that closes or reopens
-- changes the name every public page shows for the person (see 20261227003000).
-- The WHEN clause compares the two columns that decide it, so a sign-in stamp
-- or a profile edit records nothing and costs no function call.
--
-- Creating a trigger takes a SHARE ROW EXCLUSIVE lock on users, which blocks
-- writes to users until this file's transaction commits, and it is the only
-- table lock this transaction takes; lock_timeout bounds the wait to acquire
-- it, not how long it is held.
SET LOCAL lock_timeout = '5s';

CREATE TRIGGER users_page_refresh_on_account_state
AFTER UPDATE OF is_active, deleted_at ON users
FOR EACH ROW
WHEN (
    OLD.is_active IS DISTINCT FROM NEW.is_active
    OR (OLD.deleted_at IS NULL) IS DISTINCT FROM (NEW.deleted_at IS NULL)
)
EXECUTE FUNCTION page_refresh_enqueue_account();
