-- Undoes 20261224012000 only. The triggers that write tag rows are dropped by
-- the later migration's down, which runs first; the rows they and the tag
-- merges recorded are deleted here so the narrowed CHECK can be added. Those
-- redirects are lost: running the up again does not bring them back.
--
-- A server that records tag merges fails every tag merge once this has run, so
-- the server goes back first. Both statements lock entity_former_slugs alone,
-- the ALTER with an ACCESS EXCLUSIVE lock; lock_timeout bounds the wait for
-- each.
SET LOCAL lock_timeout = '5s';

DELETE FROM entity_former_slugs WHERE entity_type = 'tag';

ALTER TABLE entity_former_slugs
    DROP CONSTRAINT IF EXISTS entity_former_slugs_entity_type_check,
    ADD CONSTRAINT entity_former_slugs_entity_type_check
        CHECK (entity_type IN ('show', 'venue', 'artist', 'release', 'label', 'festival'));
