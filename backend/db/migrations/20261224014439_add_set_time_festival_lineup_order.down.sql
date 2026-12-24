SET LOCAL lock_timeout = '5s';

-- The restored CHECK refuses 'set_time', so those editions become 'unknown' and
-- read A to Z: 'source' would claim a poster order they do not have. Which
-- editions they were is not kept. Their positions are, so setting lineup_order
-- again after a later up migration restores the schedule order.
UPDATE festivals SET lineup_order = 'unknown' WHERE lineup_order = 'set_time';

ALTER TABLE festivals
    DROP CONSTRAINT festivals_lineup_order_check,
    ADD CONSTRAINT festivals_lineup_order_check
        CHECK (lineup_order IN ('source', 'unknown'));
