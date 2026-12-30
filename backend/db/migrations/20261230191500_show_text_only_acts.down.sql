-- DELETES every text-only name on every show's bill, and every show's kind of
-- night: the old schema has no place for either. The shows themselves stay, so a
-- show whose bill held only text names is left with a title and an empty bill.
-- Artists on the bill, and their order, stay as they are. Migrating up again does
-- not bring the names or the kinds back. To keep them, save these before running
-- it:
--   SELECT * FROM show_text_acts ORDER BY show_id, position;
--   SELECT id, night_kind FROM shows WHERE night_kind IS NOT NULL;
SET LOCAL lock_timeout = '5s';

ALTER TABLE shows
    DROP CONSTRAINT shows_night_kind_check,
    DROP COLUMN night_kind;

DROP TABLE show_text_acts;
