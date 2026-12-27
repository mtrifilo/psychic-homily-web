-- Reverses the sign-up step totals. The totals are lost, and so is the record
-- of which accounts had made their first mark: applying the migration again
-- rebuilds that from the bookmarks that exist then.
--
-- A binary that still counts keeps working: a failed count is logged and
-- nothing else.
SET LOCAL lock_timeout = '5s';

ALTER TABLE users DROP COLUMN IF EXISTS first_mark_counted;

DROP TABLE IF EXISTS signup_step_counts;
