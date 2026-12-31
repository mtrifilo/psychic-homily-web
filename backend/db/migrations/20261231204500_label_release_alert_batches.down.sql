-- Dropping label_release_alert_batch destroys the release lists behind every
-- delivered label roundup: the inbox rows survive but name no records, and
-- re-applying the up migration brings back an EMPTY table.
--
-- Dropping the unique index re-opens duplicate roundups. Stop the poller
-- (DISABLE_LABEL_RELEASE_ALERTS=1) before rolling back if the process keeps
-- running.
--
-- Rows of entity_type 'label_digest' are LEFT IN PLACE: they are real
-- notifications users received, and they keep their bucket, so the up migration
-- can be applied again.

SET LOCAL lock_timeout = '5s';

ALTER TABLE notification_log
    DROP CONSTRAINT IF EXISTS ck_notification_log_label_digest_bucket;

DROP INDEX IF EXISTS uq_notification_log_label_digest;

DROP TABLE IF EXISTS label_release_alert_batch;
