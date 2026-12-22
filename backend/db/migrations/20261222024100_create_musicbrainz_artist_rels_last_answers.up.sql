-- musicbrainz_artist_rels_last_answers holds, per artist, the last time the
-- MusicBrainz artist-rels pass got a definite answer for it (relations, no
-- relations, or not found) in a pass that then saved its links, and the
-- MusicBrainz id it asked about. The pass reads it only to choose its
-- order: artists with no row, or whose row names another id than the artist
-- has now, first; then the oldest answer first. Nothing else reads it.
--
-- The primary key on artist_id is the only index the order needs: the pass
-- joins every artist with an id to this table by artist_id and sorts the
-- result in memory. Deleting an artist deletes its row (ON DELETE CASCADE).
--
-- Locks. The foreign key takes a SHARE ROW EXCLUSIVE lock on artists while
-- this file runs: reads go on, writes to artists wait until it commits. The
-- table is new and empty, so the file holds the lock for milliseconds.
-- lock_timeout bounds the wait for it at 5 s; a timeout aborts the file and
-- nothing of it remains.
SET LOCAL lock_timeout = '5s';

CREATE TABLE musicbrainz_artist_rels_last_answers (
    artist_id BIGINT PRIMARY KEY
        CONSTRAINT musicbrainz_artist_rels_last_answers_artist_fkey
        REFERENCES artists (id) ON DELETE CASCADE,
    musicbrainz_artist_id VARCHAR(36) NOT NULL,
    answered_at TIMESTAMPTZ NOT NULL
);
