SET LOCAL lock_timeout = '5s';

-- The restored CHECK refuses 'set_time', so those editions become 'unknown' and
-- read A to Z: 'source' would claim a poster order they do not have. Positions
-- are kept, but which editions they were is not: list them before running this
-- with SELECT id, slug FROM festivals WHERE lineup_order = 'set_time'. An act
-- added without a position while its edition is 'unknown' is stored at 0, so
-- check positions before setting an edition back to 'set_time'.
UPDATE festivals SET lineup_order = 'unknown' WHERE lineup_order = 'set_time';

ALTER TABLE festivals
    DROP CONSTRAINT festivals_lineup_order_check,
    ADD CONSTRAINT festivals_lineup_order_check
        CHECK (lineup_order IN ('source', 'unknown'));
