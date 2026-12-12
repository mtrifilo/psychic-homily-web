-- The page_refresh_queue triggers on releases (see 20261212194400 for what
-- the facts are). Creating a trigger takes a SHARE ROW EXCLUSIVE lock on
-- releases, which blocks writes to releases until this file's transaction
-- commits, and it is the only table lock this transaction takes;
-- lock_timeout bounds the wait to acquire it, not how long it is held.
--
-- Inserts and deletes are statement-level with a transition table, so a bulk
-- statement records its facts in one insert. Updates are row-level so the
-- WHEN clause can compare each row's old and new values before the function
-- runs: an update that changes none of the listed columns, such as a sweep
-- stamping updated_at or an enrichment memo, records nothing and costs no
-- function call. The listed columns are the ones the release detail response
-- reads from releases; created_at and updated_at are not among them.
SET LOCAL lock_timeout = '5s';

CREATE TRIGGER releases_page_refresh_on_insert
AFTER INSERT ON releases
REFERENCING NEW TABLE AS new_rows
FOR EACH STATEMENT
EXECUTE FUNCTION page_refresh_enqueue_inserted('release');

CREATE TRIGGER releases_page_refresh_on_update
AFTER UPDATE OF title, slug, release_type, release_year, release_date,
    cover_art_url, cover_art_source, cover_art_source_url, description
ON releases
FOR EACH ROW
WHEN (
    OLD.title IS DISTINCT FROM NEW.title
    OR OLD.slug IS DISTINCT FROM NEW.slug
    OR OLD.release_type IS DISTINCT FROM NEW.release_type
    OR OLD.release_year IS DISTINCT FROM NEW.release_year
    OR OLD.release_date IS DISTINCT FROM NEW.release_date
    OR OLD.cover_art_url IS DISTINCT FROM NEW.cover_art_url
    OR OLD.cover_art_source IS DISTINCT FROM NEW.cover_art_source
    OR OLD.cover_art_source_url IS DISTINCT FROM NEW.cover_art_source_url
    OR OLD.description IS DISTINCT FROM NEW.description
)
EXECUTE FUNCTION page_refresh_enqueue_updated('release');

CREATE TRIGGER releases_page_refresh_on_delete
AFTER DELETE ON releases
REFERENCING OLD TABLE AS old_rows
FOR EACH STATEMENT
EXECUTE FUNCTION page_refresh_enqueue_deleted('release');
