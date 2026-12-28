package sentrywatch

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// Notice timing rules, measured from the claiming reader's clock.
const (
	// newWindow is how recently an issue must have been first seen to be
	// announced as new.
	newWindow = 24 * time.Hour
	// spikeRepeat is the least time between two spike notices of one issue.
	spikeRepeat = 24 * time.Hour
	// spikeQuietAfterNotice is how long after an issue's own new or back
	// notice no spike notice is sent for it: that notice already shows the
	// count.
	spikeQuietAfterNotice = time.Hour
)

// store is the watch's memory in sentry_issue_notices and sentry_watch_state.
// Every claim is one statement whose row count is 1 for exactly one caller,
// however many readers run it at once; only that caller sends the notice.
// The claim commits before the notice is queued, so a notice is sent at most
// once: one lost after its claim (a crash, a full send queue, Discord refusing
// it) is never retried, because a duplicate is the worse failure.
// Every time it writes is the caller's, truncated to the database's
// microsecond precision.
type store struct{ db *gorm.DB }

func dbTime(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// exec runs one statement and returns its row count.
func (s store) exec(ctx context.Context, sql string, args ...any) (int64, error) {
	res := s.db.WithContext(ctx).Exec(sql, args...)
	return res.RowsAffected, res.Error
}

// hasBaseline reports whether a successful read has been recorded before.
func (s store) hasBaseline(ctx context.Context) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM sentry_watch_state WHERE baseline_at IS NOT NULL`).Scan(&n).Error
	return n > 0, err
}

// recordBaseline records the first successful read; later calls change
// nothing.
func (s store) recordBaseline(ctx context.Context, at time.Time) error {
	_, err := s.exec(ctx, `INSERT INTO sentry_watch_state (id, baseline_at) VALUES (TRUE, ?)
		ON CONFLICT (id) DO UPDATE SET baseline_at = EXCLUDED.baseline_at
		WHERE sentry_watch_state.baseline_at IS NULL`, dbTime(at))
	return err
}

// recordIssue records an issue the first time any reader sees it, and
// returns true only for that reader. With announce set, the row records that
// reader's claim on the issue's one "new" notice.
func (s store) recordIssue(ctx context.Context, issueID int64, at time.Time, announce bool) (bool, error) {
	at = dbTime(at)
	var newNoticeAt *time.Time
	if announce {
		newNoticeAt = &at
	}
	n, err := s.exec(ctx, `INSERT INTO sentry_issue_notices (issue_id, recorded_at, new_notice_at)
		VALUES (?, ?, ?) ON CONFLICT (issue_id) DO NOTHING`, issueID, at, newNoticeAt)
	return n == 1, err
}

// claimBack claims the "back" notice of an issue's current regression: true
// only for the caller that marks the issue regressed.
// A regressed issue the watch holds back stays unmarked.
func (s store) claimBack(ctx context.Context, issueID int64, at time.Time) (bool, error) {
	at = dbTime(at)
	n, err := s.exec(ctx, `INSERT INTO sentry_issue_notices AS n (issue_id, recorded_at, regressed_seen_at, back_notice_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (issue_id) DO UPDATE
		SET regressed_seen_at = EXCLUDED.regressed_seen_at, back_notice_at = EXCLUDED.back_notice_at
		WHERE n.regressed_seen_at IS NULL`, issueID, at, at, at)
	return n == 1, err
}

// markRegressedWithoutNotice marks an issue regressed without claiming a
// notice, for the regressions a first read finds.
func (s store) markRegressedWithoutNotice(ctx context.Context, issueID int64, at time.Time) error {
	at = dbTime(at)
	_, err := s.exec(ctx, `INSERT INTO sentry_issue_notices AS n (issue_id, recorded_at, regressed_seen_at)
		VALUES (?, ?, ?)
		ON CONFLICT (issue_id) DO UPDATE SET regressed_seen_at = EXCLUDED.regressed_seen_at
		WHERE n.regressed_seen_at IS NULL`, issueID, at, at)
	return err
}

// clearRegressed unmarks every issue marked before readStart that is not in
// stillRegressed, the whole list of regressed issues, in one answer, that a
// read begun at readStart returned. A mark set after readStart is newer than
// that list and is kept.
func (s store) clearRegressed(ctx context.Context, stillRegressed []int64, readStart time.Time) (int64, error) {
	if len(stillRegressed) == 0 {
		return s.exec(ctx, `UPDATE sentry_issue_notices SET regressed_seen_at = NULL
			WHERE regressed_seen_at < ?`, dbTime(readStart))
	}
	return s.exec(ctx, `UPDATE sentry_issue_notices SET regressed_seen_at = NULL
		WHERE regressed_seen_at < ? AND issue_id NOT IN ?`, dbTime(readStart), stillRegressed)
}

// claimSpike claims a spike notice: true only when the issue had no spike
// notice in the last spikeRepeat and no new or back notice in the last
// spikeQuietAfterNotice, and only for one caller.
func (s store) claimSpike(ctx context.Context, issueID int64, at time.Time) (bool, error) {
	at = dbTime(at)
	n, err := s.exec(ctx, `INSERT INTO sentry_issue_notices AS n (issue_id, recorded_at, spike_notice_at)
		VALUES (?, ?, ?)
		ON CONFLICT (issue_id) DO UPDATE SET spike_notice_at = EXCLUDED.spike_notice_at
		WHERE (n.spike_notice_at IS NULL OR n.spike_notice_at <= ?)
		  AND (n.new_notice_at IS NULL OR n.new_notice_at <= ?)
		  AND (n.back_notice_at IS NULL OR n.back_notice_at <= ?)`,
		issueID, at, at, at.Add(-spikeRepeat), at.Add(-spikeQuietAfterNotice), at.Add(-spikeQuietAfterNotice))
	return n == 1, err
}

// claimFailure claims the one "could not be read" notice of a run of failed
// reads that began at since: true only for the run's first caller. Until then
// failing_since stays NULL, so a run too short to announce leaves no trace.
func (s store) claimFailure(ctx context.Context, since time.Time) (bool, error) {
	n, err := s.exec(ctx, `INSERT INTO sentry_watch_state (id, failing_since) VALUES (TRUE, ?)
		ON CONFLICT (id) DO UPDATE SET failing_since = EXCLUDED.failing_since
		WHERE sentry_watch_state.failing_since IS NULL`, dbTime(since))
	return n == 1, err
}

// clearFailure ends a run of failed reads, reporting whether one had been
// claimed.
func (s store) clearFailure(ctx context.Context) (bool, error) {
	n, err := s.exec(ctx, `UPDATE sentry_watch_state SET failing_since = NULL WHERE failing_since IS NOT NULL`)
	return n > 0, err
}
