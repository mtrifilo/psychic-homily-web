-- releases.data_source names a connection fact source: a foreign key to
-- connection_fact_sources refuses any other value. It stays nullable.
--
-- Every release with no data_source becomes unknown. That UPDATE sets
-- data_source alone, which no trigger on releases watches: the page refresh
-- update trigger fires on UPDATE OF a list of public columns that does not
-- include data_source, the former slug trigger fires on UPDATE OF slug, and
-- nothing in the database sets updated_at. So no page refresh is queued and
-- updated_at, which sitemap dates read, does not move.
--
-- Locks. Adding the foreign key takes a SHARE ROW EXCLUSIVE lock on releases
-- (reads go on, writes wait until this file commits) and on
-- connection_fact_sources. It comes first, so the UPDATE runs with no other
-- writer on releases and never waits on a row lock. lock_timeout bounds each
-- wait at 5 s; a timeout aborts the file and nothing of it remains.
SET LOCAL lock_timeout = '5s';

ALTER TABLE releases
    ADD CONSTRAINT releases_data_source_fkey
    FOREIGN KEY (data_source) REFERENCES connection_fact_sources (name);

UPDATE releases SET data_source = 'unknown' WHERE data_source IS NULL;
