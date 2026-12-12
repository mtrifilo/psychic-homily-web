-- page_refresh_queue holds facts of the form "this catalog entity changed",
-- written by triggers on the tables a cached public page reads on the server,
-- for a server loop to turn into page refreshes. A fact names an entity, never
-- a page: the frontend owns the mapping from an entity to its pages.
--
-- Triggers, not calls at the write sites, because the writers include HTTP
-- routes, scheduled loops, raw-SQL merges and deletes, cascades, the owner-run
-- tools under cmd/ and cmd/discovery-import, which is a separate short-lived
-- process. Only the database sees every one of them.
--
-- Append-only, with no unique index on (entity_type, entity_id). An insert
-- that conflicts on a unique index with a row from a transaction that has not
-- committed waits for that transaction, so a coalescing index would make
-- every write that touches an entity wait on any long transaction that
-- touched it first. Facts for one entity repeat; the reader deduplicates
-- them when it claims them.
--
-- entity_type and entity_id are polymorphic with no foreign key: a fact about
-- a deleted entity is still a fact the reader has to act on, and former_slug
-- carries the slug that entity's pages were served at. Merges and deletes
-- leave these rows alone (see entityChangeFactTables in the catalog service).
--
-- The status vocabulary and the job columns are image_enrich_queue's, so
-- shared.JobQueue can claim, finalize, reclaim and prune these rows.
--
-- The trigger functions are created here; the triggers that run them are in
-- the following migrations, one table per migration, so that no transaction
-- holds the lock of more than one existing table. This file creates a new
-- table and functions, which lock nothing another session uses; lock_timeout
-- bounds the waits it does have.
SET LOCAL lock_timeout = '5s';

CREATE TABLE page_refresh_queue (
    id BIGSERIAL PRIMARY KEY,
    entity_type VARCHAR(20) NOT NULL
        CONSTRAINT page_refresh_queue_entity_type_check
        CHECK (entity_type IN ('release', 'artist', 'label')),
    entity_id BIGINT NOT NULL,
    former_slug VARCHAR(255),
    status VARCHAR(20) NOT NULL DEFAULT 'pending'
        CONSTRAINT page_refresh_queue_status_check
        CHECK (status IN ('pending', 'processing', 'done', 'failed')),
    attempts INT NOT NULL DEFAULT 0,
    max_attempts INT NOT NULL DEFAULT 3,
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The claim: WHERE status = 'pending' AND attempts < max_attempts ORDER BY
-- created_at LIMIT n FOR UPDATE SKIP LOCKED. Partial over pending rows so it
-- stays small as terminal rows accumulate.
CREATE INDEX idx_page_refresh_queue_pending
    ON page_refresh_queue (created_at)
    WHERE status = 'pending';

-- The retention prune: terminal rows older than the audit window.
CREATE INDEX idx_page_refresh_queue_terminal
    ON page_refresh_queue (updated_at)
    WHERE status IN ('done', 'failed');

-- Every function below records its facts inside its own exception block, so a
-- failed insert into this table rolls back only that insert and the write
-- that fired the trigger still commits. The block catches every error class
-- except query_canceled and assert_failure, which plpgsql's OTHERS does not
-- match: a cancelled or timed-out statement still ends the write. A swallowed
-- failure is reported as a WARNING in the server log.
--
-- TG_ARGV[0], where a function takes it, is the fact's entity_type.

-- Statement-level AFTER INSERT on an entity table, with the inserted rows as
-- new_rows: one fact per inserted row.
CREATE FUNCTION page_refresh_enqueue_inserted()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    BEGIN
        INSERT INTO page_refresh_queue (entity_type, entity_id)
        SELECT TG_ARGV[0], r.id FROM new_rows r;
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'page_refresh_queue: % on % not recorded: % (SQLSTATE %)',
            TG_OP, TG_TABLE_NAME, SQLERRM, SQLSTATE;
    END;
    RETURN NULL;
END;
$$;

-- Row-level AFTER UPDATE on an entity table. The trigger's WHEN clause decides
-- whether a public value changed; this records the fact, with the old slug
-- when the slug is what changed. Each row it runs for opens its own
-- subtransaction (the exception block), so a statement that changes the public
-- columns of more than 64 rows in one transaction overflows that backend's
-- subtransaction cache for the rest of the transaction.
CREATE FUNCTION page_refresh_enqueue_updated()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    BEGIN
        INSERT INTO page_refresh_queue (entity_type, entity_id, former_slug)
        VALUES (
            TG_ARGV[0],
            NEW.id,
            CASE WHEN OLD.slug IS DISTINCT FROM NEW.slug THEN NULLIF(OLD.slug, '') END
        );
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'page_refresh_queue: % on % not recorded: % (SQLSTATE %)',
            TG_OP, TG_TABLE_NAME, SQLERRM, SQLSTATE;
    END;
    RETURN NULL;
END;
$$;

-- Statement-level AFTER DELETE on an entity table, with the deleted rows as
-- old_rows: one fact per deleted row, carrying the slug it was served at.
CREATE FUNCTION page_refresh_enqueue_deleted()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    BEGIN
        INSERT INTO page_refresh_queue (entity_type, entity_id, former_slug)
        SELECT TG_ARGV[0], r.id, NULLIF(r.slug, '') FROM old_rows r;
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'page_refresh_queue: % on % not recorded: % (SQLSTATE %)',
            TG_OP, TG_TABLE_NAME, SQLERRM, SQLSTATE;
    END;
    RETURN NULL;
END;
$$;

-- The three junction functions are statement-level for INSERT, UPDATE and
-- DELETE, with transition tables named new_rows and old_rows. An UPDATE
-- records only rows whose public columns changed: the rows of old_rows not
-- found unchanged in new_rows, and the reverse, so a re-point names the
-- entities on both sides and a re-save with the same values records nothing.
-- Each function lists the columns the release page reads from its table.

-- artist_releases: the credit (artist_id, release_id, role) and its order.
-- Facts: the release and the artist.
CREATE FUNCTION page_refresh_enqueue_artist_releases()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    BEGIN
        IF TG_OP = 'INSERT' THEN
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT fact.entity_type, fact.entity_id
            FROM new_rows r
            CROSS JOIN LATERAL (VALUES ('release', r.release_id), ('artist', r.artist_id))
                AS fact (entity_type, entity_id);
        ELSIF TG_OP = 'DELETE' THEN
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT fact.entity_type, fact.entity_id
            FROM old_rows r
            CROSS JOIN LATERAL (VALUES ('release', r.release_id), ('artist', r.artist_id))
                AS fact (entity_type, entity_id);
        ELSE
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT fact.entity_type, fact.entity_id
            FROM (
                (SELECT artist_id, release_id, role, position FROM old_rows
                 EXCEPT
                 SELECT artist_id, release_id, role, position FROM new_rows)
                UNION ALL
                (SELECT artist_id, release_id, role, position FROM new_rows
                 EXCEPT
                 SELECT artist_id, release_id, role, position FROM old_rows)
            ) r
            CROSS JOIN LATERAL (VALUES ('release', r.release_id), ('artist', r.artist_id))
                AS fact (entity_type, entity_id);
        END IF;
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'page_refresh_queue: % on % not recorded: % (SQLSTATE %)',
            TG_OP, TG_TABLE_NAME, SQLERRM, SQLSTATE;
    END;
    RETURN NULL;
END;
$$;

-- release_external_links: the link's id, platform and url. Facts: the
-- release.
CREATE FUNCTION page_refresh_enqueue_release_external_links()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    BEGIN
        IF TG_OP = 'INSERT' THEN
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT 'release', r.release_id FROM new_rows r;
        ELSIF TG_OP = 'DELETE' THEN
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT 'release', r.release_id FROM old_rows r;
        ELSE
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT 'release', r.release_id
            FROM (
                (SELECT id, release_id, platform, url FROM old_rows
                 EXCEPT
                 SELECT id, release_id, platform, url FROM new_rows)
                UNION ALL
                (SELECT id, release_id, platform, url FROM new_rows
                 EXCEPT
                 SELECT id, release_id, platform, url FROM old_rows)
            ) r;
        END IF;
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'page_refresh_queue: % on % not recorded: % (SQLSTATE %)',
            TG_OP, TG_TABLE_NAME, SQLERRM, SQLSTATE;
    END;
    RETURN NULL;
END;
$$;

-- release_labels: the label link and its catalog number. Facts: the release
-- and the label.
CREATE FUNCTION page_refresh_enqueue_release_labels()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    BEGIN
        IF TG_OP = 'INSERT' THEN
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT fact.entity_type, fact.entity_id
            FROM new_rows r
            CROSS JOIN LATERAL (VALUES ('release', r.release_id), ('label', r.label_id))
                AS fact (entity_type, entity_id);
        ELSIF TG_OP = 'DELETE' THEN
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT fact.entity_type, fact.entity_id
            FROM old_rows r
            CROSS JOIN LATERAL (VALUES ('release', r.release_id), ('label', r.label_id))
                AS fact (entity_type, entity_id);
        ELSE
            INSERT INTO page_refresh_queue (entity_type, entity_id)
            SELECT DISTINCT fact.entity_type, fact.entity_id
            FROM (
                (SELECT release_id, label_id, catalog_number FROM old_rows
                 EXCEPT
                 SELECT release_id, label_id, catalog_number FROM new_rows)
                UNION ALL
                (SELECT release_id, label_id, catalog_number FROM new_rows
                 EXCEPT
                 SELECT release_id, label_id, catalog_number FROM old_rows)
            ) r
            CROSS JOIN LATERAL (VALUES ('release', r.release_id), ('label', r.label_id))
                AS fact (entity_type, entity_id);
        END IF;
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'page_refresh_queue: % on % not recorded: % (SQLSTATE %)',
            TG_OP, TG_TABLE_NAME, SQLERRM, SQLSTATE;
    END;
    RETURN NULL;
END;
$$;
