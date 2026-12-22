-- State for the failing-job alert: a loop that keeps completing cycles that
-- fail. The overdue alert cannot see such a loop, because a failed cycle still
-- writes last_completed_at, which is what the overdue threshold measures.
--
-- ADDITIVE: two nullable columns, no FKs, no backfill. Existing rows start NULL
-- on both. A streak already running when this applies keeps failing_since NULL
-- until its next failed cycle stamps it, so until then only the count rule can
-- report it.

ALTER TABLE background_service_runs
    ADD COLUMN failing_since         TIMESTAMPTZ,
    ADD COLUMN last_failure_alert_at TIMESTAMPTZ;

-- failing_since is written by GormRunStore.Complete on the database clock: set
-- by the first failed cycle of a streak, kept by later failures, cleared by a
-- success. An interrupted cycle does not touch it.
COMMENT ON COLUMN background_service_runs.failing_since IS
    'When the current run of consecutive failed cycles began. NULL = the last completed cycle succeeded, or the streak began before this column existed.';

-- last_failure_alert_at is set only by the failing-alert claim and cleared only
-- when an undelivered claim is released. Complete never touches it, so a loop
-- that ends one failing streak and starts another inside the re-alert window
-- does not alert again until the window has passed.
COMMENT ON COLUMN background_service_runs.last_failure_alert_at IS
    'When this loop was last reported as failing. Throttles the failing alert to once per re-alert window per loop, across streaks. Not cleared by a completed cycle.';

COMMENT ON TABLE background_service_runs IS
    'Durable per-loop run state for shared.RunScheduledLoop. Scheduling reads last_completed_at. Overdue alerting reads last_completed_at / created_at / last_registered_at. Failing alerting reads consecutive_failures / failing_since / last_registered_at, and skips a loop the overdue alert would report.';
