-- Loses the days on which labels were checked, which nothing else records, and
-- which records were told as signings: delivered roundups show those as releases.
SET LOCAL lock_timeout = '5s';

ALTER TABLE label_release_alert_batch
    DROP COLUMN IF EXISTS signing,
    DROP COLUMN IF EXISTS credits_incomplete;

ALTER TABLE labels
    DROP COLUMN IF EXISTS back_catalogue_checked_on;
