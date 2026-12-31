-- Followed-label weekly roundup: ONE in-app row per user per week covering every
-- followed label.
--
-- label_release_alert_batch: which releases were put on which label in which
-- week. It is the label counterpart of artist_release_alert_batch, and the same
-- flush machinery reads it.
--
-- PRIMARY KEY (label_id, release_id) with no alert_week in the key: a pair
-- accrues once, ever, so removing a label from a release and adding it again
-- cannot report the release twice. alert_week is fixed at first observation: the
-- Monday of the ISO week in UTC.
--
-- A row is written when a label is put on a release that is new, whether the
-- release was created then or long before. release_labels has no timestamp, so
-- nothing here can be computed from it, and the table ships EMPTY: labels that
-- were on releases before it existed are never reported.
--
-- Rows are written whether or not anybody follows the label, so a reader's row
-- covers the whole week also when they followed the label in the middle of it.
-- Growth is bounded by what is announceable.
--
-- uq_notification_log_label_digest (below) is what prevents a second row for a
-- reader. dispatched_at decides who is considered at all: a week goes only to
-- followers of labels with an undispatched row in it. Clearing it would send an
-- old week to everyone who began to follow such a label, or turned the roundup
-- on, since that week was delivered.
--
-- Both foreign keys CASCADE: a deleted release or label leaves its weeks, and a
-- delivered roundup names what remains.
--
-- NOT PRUNED: the inbox row for a delivered week reads these rows live, so
-- deleting them would blank inbox history.

-- The foreign keys lock labels and releases while the table is created, and the
-- index and CHECK below lock notification_log. Bounded so a manual run outside
-- the boot runner cannot queue every write to those tables behind it.
SET LOCAL lock_timeout = '5s';

CREATE TABLE label_release_alert_batch (
    label_id      BIGINT      NOT NULL REFERENCES labels (id) ON DELETE CASCADE,
    release_id    BIGINT      NOT NULL REFERENCES releases (id) ON DELETE CASCADE,
    alert_week    DATE        NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    dispatched_at TIMESTAMPTZ,
    PRIMARY KEY (label_id, release_id)
);

-- The flush poller finds the weeks with undispatched work, oldest first. Partial
-- so the index holds only work in flight against a table that is never pruned.
CREATE INDEX ix_label_release_alert_batch_pending
    ON label_release_alert_batch (alert_week)
    WHERE dispatched_at IS NULL;

-- The flush loads a whole week and the inbox reads by week.
CREATE INDEX ix_label_release_alert_batch_week
    ON label_release_alert_batch (alert_week);

-- For the cascade from releases; label_id leads the primary key.
CREATE INDEX ix_label_release_alert_batch_release
    ON label_release_alert_batch (release_id);

-- notification_log: entity_type = 'label_digest' and entity_id holds the reader's
-- USER id, since a roundup has no single label or release to name.
-- subject_entity_id stays NULL and alert_bucket holds the week's Monday.

-- At most one row per (user, week, channel): the whole exactly-once guarantee of
-- a repeated or concurrent flush. Not CONCURRENTLY, which is illegal inside
-- golang-migrate's transaction, so it blocks notification_log writes while it
-- builds; the partial predicate matches no row at deploy time.
CREATE UNIQUE INDEX uq_notification_log_label_digest
    ON notification_log (user_id, entity_id, alert_bucket, channel)
    WHERE entity_type = 'label_digest';

-- NULLs are distinct inside a UNIQUE index, so a row without a bucket would
-- collide with nothing and be delivered again. NOT VALID skips the scan of
-- existing rows; every INSERT and UPDATE is still checked.
ALTER TABLE notification_log
    ADD CONSTRAINT ck_notification_log_label_digest_bucket
    CHECK (entity_type <> 'label_digest' OR alert_bucket IS NOT NULL)
    NOT VALID;
