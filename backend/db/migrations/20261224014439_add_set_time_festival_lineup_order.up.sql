-- festivals.lineup_order gains 'set_time': festival_artists.position then
-- follows the festival's published set times, earliest to latest within each
-- day. No existing row changes.
--
-- Replacing a CHECK takes an ACCESS EXCLUSIVE lock on festivals and scans it.
-- lock_timeout bounds the wait to acquire it, so a long-running transaction
-- fails this migration instead of queueing the table's later reads and writes
-- behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE festivals
    DROP CONSTRAINT festivals_lineup_order_check,
    ADD CONSTRAINT festivals_lineup_order_check
        CHECK (lineup_order IN ('source', 'set_time', 'unknown'));
