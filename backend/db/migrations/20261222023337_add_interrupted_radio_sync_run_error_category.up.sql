-- radio_sync_run_errors gains the category 'interrupted': the error row the
-- server writes when it closes, at start-up, a run that its previous process
-- left at 'running'. The run itself is closed as 'failed'; the run statuses
-- do not change.
--
-- Replacing a CHECK takes an ACCESS EXCLUSIVE lock on the table and scans it.
-- While the lock is held, radio runs that record an error wait. lock_timeout
-- bounds the wait to acquire it, so a long-running transaction fails this
-- migration instead of queueing those writes behind it.
SET LOCAL lock_timeout = '5s';

ALTER TABLE radio_sync_run_errors
    DROP CONSTRAINT radio_sync_run_errors_category_check,
    ADD CONSTRAINT radio_sync_run_errors_category_check
        CHECK (category IN (
            'provider_unreachable', 'rate_limited', 'parse_error',
            'empty_unexpected', 'validation_drop', 'truncation',
            'match_persist_error', 'timeout', 'interrupted'
        ));
