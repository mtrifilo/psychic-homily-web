-- Undoes 20261212222800 only. The triggers that write release, label and
-- festival rows are dropped by the later migrations' downs, which run first;
-- the rows they recorded are deleted here so the narrowed CHECK can be added.
-- Both statements lock entity_former_slugs alone, the ALTER with an ACCESS
-- EXCLUSIVE lock; lock_timeout bounds the wait for each.
SET LOCAL lock_timeout = '5s';

DELETE FROM entity_former_slugs WHERE entity_type IN ('release', 'label', 'festival');

ALTER TABLE entity_former_slugs
    DROP CONSTRAINT IF EXISTS entity_former_slugs_entity_type_check,
    ADD CONSTRAINT entity_former_slugs_entity_type_check
        CHECK (entity_type IN ('show', 'venue', 'artist'));
