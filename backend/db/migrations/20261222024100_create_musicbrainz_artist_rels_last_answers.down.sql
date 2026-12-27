-- Dropping the table also drops its foreign key, which takes an ACCESS
-- EXCLUSIVE lock on artists until the file commits: while it waits, every new
-- read of artists queues behind it. lock_timeout bounds the wait at 5 s.
SET LOCAL lock_timeout = '5s';

DROP TABLE IF EXISTS musicbrainz_artist_rels_last_answers;
