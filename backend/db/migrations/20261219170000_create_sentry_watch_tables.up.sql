-- The Sentry problem watch reads Sentry's API on a schedule and posts a
-- Discord notice when a problem is new, when a resolved one is back, and when
-- a known one spikes. These two tables are what it remembers, so a restart, a
-- redeploy or two reads that overlap never send one occurrence twice.
--
-- They hold Sentry's numeric issue IDs and times only: no issue title,
-- message or any other text from Sentry.
--
-- New tables lock nothing another session uses; lock_timeout bounds the waits
-- they do have.
SET LOCAL lock_timeout = '5s';

-- One row per Sentry issue the watch has seen. A notice is claimed by the one
-- statement that sets its column: an INSERT ... ON CONFLICT whose row count is
-- 1 for exactly one reader, and only that reader sends the notice.
CREATE TABLE sentry_issue_notices (
    -- Sentry's issue id.
    issue_id BIGINT PRIMARY KEY,
    -- When a reader first wrote the row. No rule reads it; it is there for
    -- someone reading the table.
    recorded_at TIMESTAMPTZ NOT NULL,
    -- When the "new" notice was claimed. NULL for an issue recorded without
    -- one (first seen before the watch could announce it).
    new_notice_at TIMESTAMPTZ,
    -- Set when the watch first sees the issue in its current regressed state,
    -- with or without a notice; cleared once a read of the regressed issues
    -- that came whole in one answer no longer lists it. NULL means a
    -- regression seen next is new.
    regressed_seen_at TIMESTAMPTZ,
    -- When the last "back" notice was claimed.
    back_notice_at TIMESTAMPTZ,
    -- When the last "spiking" notice was claimed.
    spike_notice_at TIMESTAMPTZ
);

-- The watch's own state: at most one row, written by upserts on id.
CREATE TABLE sentry_watch_state (
    id BOOLEAN PRIMARY KEY DEFAULT TRUE
        CONSTRAINT sentry_watch_state_single_row CHECK (id),
    -- When the first successful read was recorded. Until then every regressed
    -- issue is recorded without a notice, since none can have regressed
    -- "since the last read".
    baseline_at TIMESTAMPTZ,
    -- When the current run of failed reads began; NULL while reads succeed.
    -- Setting it claims the one "could not be read" notice of that run.
    failing_since TIMESTAMPTZ
);
