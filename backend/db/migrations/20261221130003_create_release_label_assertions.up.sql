-- release_label_assertions holds one row per album label (release_labels row)
-- and source: a source that asserts the album label. Two sources asserting the
-- same album label are two rows here. Deleting an album label deletes its rows
-- (ON DELETE CASCADE).
--
-- asserted_by_user_id is the person behind an editor row and is set on no
-- other row (the CHECK). Purging that account clears it and keeps the row.
--
-- created_at is when the source first asserted the album label. NULL means the
-- row was recorded before sources were kept: release_labels has no timestamp,
-- so every back-filled row here is NULL.
--
-- The back-fill gives every existing album label one unknown row with no
-- asserter; nothing about an existing album label proves where it came from.
--
-- Locks. Creating the table with its foreign key to release_labels takes a
-- SHARE ROW EXCLUSIVE lock on release_labels: reads go on, writes wait until
-- this file commits, so none can land between the back-fill's read and the
-- commit. The users foreign key is added last, so its SHARE ROW EXCLUSIVE lock
-- on users is held only for its own check and the commit. lock_timeout bounds
-- each wait at 5 s; a timeout aborts the file and nothing of it remains.
SET LOCAL lock_timeout = '5s';

CREATE TABLE release_label_assertions (
    release_id INTEGER NOT NULL,
    label_id INTEGER NOT NULL,
    source VARCHAR(20) NOT NULL
        CONSTRAINT release_label_assertions_source_fkey
        REFERENCES connection_fact_sources (name),
    asserted_by_user_id BIGINT,
    created_at TIMESTAMPTZ DEFAULT now(),
    PRIMARY KEY (release_id, label_id, source),
    CONSTRAINT release_label_assertions_album_label_fkey
        FOREIGN KEY (release_id, label_id)
        REFERENCES release_labels (release_id, label_id)
        ON DELETE CASCADE,
    CONSTRAINT release_label_assertions_asserter_editor_only
        CHECK (asserted_by_user_id IS NULL OR source = 'editor')
);

INSERT INTO release_label_assertions (release_id, label_id, source, created_at)
SELECT rl.release_id, rl.label_id, 'unknown', NULL
FROM release_labels rl;

ALTER TABLE release_label_assertions
    ADD CONSTRAINT release_label_assertions_asserted_by_user_id_fkey
    FOREIGN KEY (asserted_by_user_id) REFERENCES users (id) ON DELETE SET NULL;

-- Purging an account looks up its rows here to clear them; only editor rows
-- carry an asserter, so the index holds only those.
CREATE INDEX idx_release_label_assertions_asserted_by
    ON release_label_assertions (asserted_by_user_id)
    WHERE asserted_by_user_id IS NOT NULL;
