-- Reverses the failing-alert columns.
--
-- ROLL THE APPLICATION BACK FIRST. GormRunStore.Complete writes failing_since,
-- so against a binary that still does, every cycle completion fails on "column
-- does not exist": last_completed_at stops advancing, last_started_at is never
-- released, and each loop waits out its full lease before it can claim again.

SET LOCAL lock_timeout = '5s';

ALTER TABLE background_service_runs
    DROP COLUMN IF EXISTS failing_since,
    DROP COLUMN IF EXISTS last_failure_alert_at;

COMMENT ON TABLE background_service_runs IS
    'Durable per-loop run state for shared.RunScheduledLoop. Scheduling reads last_completed_at. Overdue alerting (PSY-1612) reads last_completed_at / created_at / last_registered_at; last_success_at and consecutive_failures are alert CONTEXT only - nothing predicates on them yet (PSY-1620).';
