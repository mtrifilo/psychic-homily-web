-- entity_former_slugs admits release, label and festival rows beside show,
-- venue and artist ones (see 20261122202828 for what the table keeps). The
-- triggers that record them, one table per migration so that no transaction
-- holds more than one of those tables' locks, are in 20261212222801
-- (releases), 20261212222802 (labels) and 20261212222803 (festivals); this
-- file runs before them, so no trigger writes a value the CHECK refuses.
--
-- Replacing a CHECK takes an ACCESS EXCLUSIVE lock on entity_former_slugs
-- and scans it; the table holds one row per recorded former slug. While the
-- lock is held, the slug triggers on shows, venues and artists, which write
-- this table, wait, and so do existence probes that miss a live slug.
-- lock_timeout bounds the wait to acquire it, so a long-running transaction
-- fails this migration instead of queueing those writes behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE entity_former_slugs
    DROP CONSTRAINT entity_former_slugs_entity_type_check,
    ADD CONSTRAINT entity_former_slugs_entity_type_check
        CHECK (entity_type IN ('show', 'venue', 'artist', 'release', 'label', 'festival'));
