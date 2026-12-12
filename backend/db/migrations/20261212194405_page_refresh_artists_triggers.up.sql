-- The page_refresh_queue triggers on artists (see 20261212194400 for what
-- the facts are). Creating a trigger takes a SHARE ROW EXCLUSIVE lock on
-- artists, which blocks writes to it until this file's transaction commits, and
-- it is the only table lock this transaction takes; lock_timeout bounds the
-- wait to acquire it, not how long it is held.
--
-- A release page shows an artist's name and slug only, so only a change to one
-- of them, or a delete, records a fact. An insert records nothing: a new
-- artist is on no release page until a junction row links it, and that
-- junction's own trigger records the fact. The update trigger is row-level so
-- its WHEN clause can compare old and new values before the function runs;
-- an update of any other column records nothing and costs no function call.
-- The delete trigger is statement-level with a transition table, so a bulk
-- delete records its facts in one insert.
SET LOCAL lock_timeout = '5s';

CREATE TRIGGER artists_page_refresh_on_update
AFTER UPDATE OF name, slug ON artists
FOR EACH ROW
WHEN (OLD.name IS DISTINCT FROM NEW.name OR OLD.slug IS DISTINCT FROM NEW.slug)
EXECUTE FUNCTION page_refresh_enqueue_updated('artist');

CREATE TRIGGER artists_page_refresh_on_delete
AFTER DELETE ON artists
REFERENCING OLD TABLE AS old_rows
FOR EACH STATEMENT
EXECUTE FUNCTION page_refresh_enqueue_deleted('artist');
