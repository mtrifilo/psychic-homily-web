-- DELETES every text-only name on every show's bill, every show's kind of night
-- and every party night mark: the old schema has no place for them. The shows
-- themselves stay, so a show whose bill held only text names is left with a title
-- and an empty bill, and a party night is listed as a concert. Artists on the
-- bill, and their order, stay as they are. Migrating up again does not bring the
-- names, the kinds or the marks back. To keep them, save these before running it:
--   SELECT * FROM show_text_acts ORDER BY show_id, position;
--   SELECT id, night_kind, is_party_night FROM shows
--    WHERE night_kind IS NOT NULL OR is_party_night;
SET LOCAL lock_timeout = '5s';

ALTER TABLE shows
    DROP CONSTRAINT shows_night_kind_check,
    DROP COLUMN night_kind,
    DROP COLUMN is_party_night;

DROP TABLE show_text_acts;
