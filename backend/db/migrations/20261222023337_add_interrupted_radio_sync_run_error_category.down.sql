SET LOCAL lock_timeout = '5s';

-- The restored CHECK refuses 'interrupted', so those rows go first. Their runs
-- stay 'failed'.
DELETE FROM radio_sync_run_errors WHERE category = 'interrupted';

ALTER TABLE radio_sync_run_errors
    DROP CONSTRAINT IF EXISTS radio_sync_run_errors_category_check,
    ADD CONSTRAINT radio_sync_run_errors_category_check
        CHECK (category IN (
            'provider_unreachable', 'rate_limited', 'parse_error',
            'empty_unexpected', 'validation_drop', 'truncation',
            'match_persist_error', 'timeout'
        ));
