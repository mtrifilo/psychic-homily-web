-- A roster row (artist_labels) records its source, the person behind it when
-- the source is editor, and when it was written. A roster row has one source.
--
-- source is NOT NULL with DEFAULT 'unknown'. Every existing row reads unknown,
-- and so does a row written without a source, which is true of it. Every writer
-- in the code names a source; the default keeps a writer that names none, such
-- as the previous release's code while a deploy overlaps or after a code-only
-- rollback, working.
--
-- asserted_by_user_id is set only on an editor row (the CHECK); purging that
-- account clears it and keeps the row.
--
-- created_at is NULL on every existing row, meaning the row was recorded
-- before sources were kept, and now() on a new row.
--
-- Locks. ALTER TABLE takes an ACCESS EXCLUSIVE lock on artist_labels (about
-- 1,500 rows) until this file commits. None of these columns rewrites the
-- table: a column added with a constant default, or with none, is a catalog
-- change. The foreign keys take a SHARE ROW EXCLUSIVE lock on users and on
-- connection_fact_sources. lock_timeout bounds each wait at 5 s; a timeout
-- aborts the file and nothing of it remains.
SET LOCAL lock_timeout = '5s';

ALTER TABLE artist_labels
    ADD COLUMN source VARCHAR(20) NOT NULL DEFAULT 'unknown'
        CONSTRAINT artist_labels_source_fkey
        REFERENCES connection_fact_sources (name),
    ADD COLUMN asserted_by_user_id BIGINT
        CONSTRAINT artist_labels_asserted_by_user_id_fkey
        REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN created_at TIMESTAMPTZ,
    ADD CONSTRAINT artist_labels_asserter_editor_only
        CHECK (asserted_by_user_id IS NULL OR source = 'editor');

ALTER TABLE artist_labels
    ALTER COLUMN created_at SET DEFAULT now();
