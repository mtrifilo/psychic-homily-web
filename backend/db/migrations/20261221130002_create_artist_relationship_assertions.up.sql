-- artist_relationship_assertions holds one row per artist link and source: a
-- source that asserts the link. The link row in artist_relationships stays one
-- row per pair and type; two sources asserting the same link are two rows
-- here. Deleting a link deletes its rows (ON DELETE CASCADE).
--
-- asserted_by_user_id is the person behind an editor row and is set on no
-- other row (the CHECK). Purging that account clears it and keeps the row.
--
-- created_at is when the source first asserted the link. NULL means the row
-- was recorded before sources were kept; this file writes no NULL, because
-- every existing link carries its own created_at and the back-fill copies it.
-- There is no updated_at: a writer that finds its row present leaves it alone.
--
-- The back-fill stamps what a link's type proves. A computed link
-- (auto_derived) of a type a job computes gets that job's source; a computed
-- link of any other type, and every hand-made link, gets unknown with no
-- asserter. The mapping below repeats, as of this migration, the one in
-- internal/models/catalog/artist_relationship.go.
--
-- Locks. Creating the table with its foreign key to artist_relationships takes
-- a SHARE ROW EXCLUSIVE lock on artist_relationships: reads go on, writes to
-- links wait until this file commits. The back-fill then reads every link
-- under that lock, so no link can be written between the read and the commit.
-- The users foreign key is added last, so the SHARE ROW EXCLUSIVE lock it takes
-- on users is held only for its own check and the commit. lock_timeout bounds
-- each wait at 5 s; a timeout aborts the file and nothing of it remains.
SET LOCAL lock_timeout = '5s';

CREATE TABLE artist_relationship_assertions (
    source_artist_id BIGINT NOT NULL,
    target_artist_id BIGINT NOT NULL,
    relationship_type VARCHAR(20) NOT NULL,
    source VARCHAR(20) NOT NULL
        CONSTRAINT artist_relationship_assertions_source_fkey
        REFERENCES connection_fact_sources (name),
    asserted_by_user_id BIGINT,
    created_at TIMESTAMPTZ DEFAULT now(),
    PRIMARY KEY (source_artist_id, target_artist_id, relationship_type, source),
    CONSTRAINT artist_relationship_assertions_link_fkey
        FOREIGN KEY (source_artist_id, target_artist_id, relationship_type)
        REFERENCES artist_relationships (source_artist_id, target_artist_id, relationship_type)
        ON DELETE CASCADE,
    CONSTRAINT artist_relationship_assertions_asserter_editor_only
        CHECK (asserted_by_user_id IS NULL OR source = 'editor')
);

INSERT INTO artist_relationship_assertions
    (source_artist_id, target_artist_id, relationship_type, source, created_at)
SELECT
    r.source_artist_id,
    r.target_artist_id,
    r.relationship_type,
    CASE
        WHEN NOT r.auto_derived THEN 'unknown'
        WHEN r.relationship_type = 'shared_bills' THEN 'shows'
        WHEN r.relationship_type = 'radio_cooccurrence' THEN 'radio'
        WHEN r.relationship_type IN ('member_of', 'side_project') THEN 'musicbrainz'
        WHEN r.relationship_type = 'shared_label' THEN 'rosters'
        ELSE 'unknown'
    END,
    r.created_at
FROM artist_relationships r;

ALTER TABLE artist_relationship_assertions
    ADD CONSTRAINT artist_relationship_assertions_asserted_by_user_id_fkey
    FOREIGN KEY (asserted_by_user_id) REFERENCES users (id) ON DELETE SET NULL;

-- Purging an account looks up its rows here to clear them; only editor rows
-- carry an asserter, so the index holds only those.
CREATE INDEX idx_artist_relationship_assertions_asserted_by
    ON artist_relationship_assertions (asserted_by_user_id)
    WHERE asserted_by_user_id IS NOT NULL;
