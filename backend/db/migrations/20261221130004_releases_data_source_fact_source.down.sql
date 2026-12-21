-- Undoes 20261221130004: drops the foreign key and returns unknown to NULL. No
-- writer stores unknown in releases.data_source, so every unknown is one the up
-- file wrote. The UPDATE sets data_source alone, which no trigger on releases
-- watches, so updated_at does not move. Dropping the foreign key locks releases
-- and connection_fact_sources; lock_timeout bounds each wait.
SET LOCAL lock_timeout = '5s';

ALTER TABLE releases DROP CONSTRAINT IF EXISTS releases_data_source_fkey;

UPDATE releases SET data_source = NULL WHERE data_source = 'unknown';
