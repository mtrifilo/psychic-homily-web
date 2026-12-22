-- connection_fact_sources holds the names of the places a connection fact can
-- come from. Every source column (artist_relationship_assertions.source,
-- release_label_assertions.source, artist_labels.source, releases.data_source)
-- has a foreign key to this table, so a name not listed here is refused. The
-- same names are Go constants in internal/models/catalog, and a test checks
-- that the two agree.
--
-- editor is a signed-in person, on the site or through the CLI; seed is one of
-- our own import commands; unknown is a fact whose source was not recorded;
-- rosters is an artist link computed from label rosters, never a roster row.
--
-- This file creates a new table and locks nothing another session uses;
-- lock_timeout bounds the waits it does have.
SET LOCAL lock_timeout = '5s';

CREATE TABLE connection_fact_sources (
    name VARCHAR(20) PRIMARY KEY
);

INSERT INTO connection_fact_sources (name) VALUES
    ('musicbrainz'),
    ('bandcamp'),
    ('editor'),
    ('shows'),
    ('radio'),
    ('releases'),
    ('seed'),
    ('unknown'),
    ('rosters');
