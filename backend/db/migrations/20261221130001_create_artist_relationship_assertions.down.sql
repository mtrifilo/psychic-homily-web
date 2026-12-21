-- Undoes 20261221130001. Dropping the table also drops its foreign keys, which
-- locks artist_relationships, users and connection_fact_sources; lock_timeout
-- bounds each wait.
SET LOCAL lock_timeout = '5s';

DROP TABLE IF EXISTS artist_relationship_assertions;
