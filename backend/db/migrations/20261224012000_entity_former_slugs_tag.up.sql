-- entity_former_slugs admits tag rows beside the show, venue, artist, release,
-- label and festival ones (see 20261122202828 for what the table keeps). The
-- triggers that record them are in 20261224012001; this file runs before it, so no
-- trigger writes a value the CHECK refuses.
--
-- Replacing a CHECK takes an ACCESS EXCLUSIVE lock on entity_former_slugs and
-- scans it; the table holds one row per recorded former slug. While the lock is
-- held, the slug triggers, which write this table, wait, and so do existence
-- probes that miss a live slug. lock_timeout bounds the wait to acquire it, so
-- a long-running transaction fails this migration instead of queueing those
-- writes behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE entity_former_slugs
    DROP CONSTRAINT entity_former_slugs_entity_type_check,
    ADD CONSTRAINT entity_former_slugs_entity_type_check
        CHECK (entity_type IN ('show', 'venue', 'artist', 'release', 'label', 'festival', 'tag'));
