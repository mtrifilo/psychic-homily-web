-- Two independent account preferences for the signed-in home nameplate:
--
--   * nameplate_motion        the nameplate animates by itself
--   * nameplate_pause_button  the pause button shows beside the nameplate
--
-- Account-level rather than browser storage, so a choice made on one device
-- holds on every device the person signs in on.
--
-- Both default TRUE, and NOT NULL so an existing row reads the shipped default
-- rather than a third, unknown state. Adding a column with a constant default
-- is a metadata-only change on Postgres 11 and later: no table rewrite.
--
-- ALTER TABLE takes an ACCESS EXCLUSIVE lock; lock_timeout bounds the wait for
-- it, so a long-running transaction fails this migration instead of queueing
-- every read and write of user_preferences behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE user_preferences
    ADD COLUMN nameplate_motion BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN nameplate_pause_button BOOLEAN NOT NULL DEFAULT TRUE;
