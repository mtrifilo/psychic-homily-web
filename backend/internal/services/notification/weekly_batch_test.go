package notification

import (
	"context"
	"errors"
	"time"
)

// waitingLabelMembers counts the accrued pairs no flush has retired.
func (s *NotificationFilterSuite) waitingLabelMembers() (n int64) {
	s.Require().NoError(s.db.Table(labelReleaseBatch.table).Where("dispatched_at IS NULL").Count(&n).Error)
	return n
}

// A week is abandoned for how long it has been FAILING, not for its age, and one
// roundup's failures say nothing about the other's.
func (s *NotificationFilterSuite) TestWeeklyBatch_AbandonsAWeekThatKeepsFailing() {
	label := s.label("sacred")
	reader := s.labelReader(label)
	s.labelNews("New", 2, label)
	s.Require().NoError(s.db.Exec("UPDATE label_release_alert_batch SET alert_week = alert_week - 70").Error)
	var week string
	s.Require().NoError(s.db.Raw("SELECT to_char(alert_week, 'YYYY-MM-DD') FROM label_release_alert_batch").Scan(&week).Error)
	broken := func(context.Context, string) ([]weeklyBatchMember, error) { return nil, errors.New("broken") }
	fail := func(batch weeklyBatch, maxAge time.Duration) {
		s.Zero(s.svc.flushWeeklyBatch(context.Background(), batch, 10, 0, maxAge, broken))
	}
	key := weeklyBatchWeek{labelReleaseBatch.table, week}

	fail(labelReleaseBatch, time.Hour)
	s.EqualValues(1, s.waitingLabelMembers(), "a first failure is retried, however old the week is")

	twoHoursAgo := time.Now().Add(-2 * time.Hour)
	s.svc.weeklyBatchFailures.first = map[weeklyBatchWeek]time.Time{{artistReleaseBatch.table, week}: twoHoursAgo}
	fail(labelReleaseBatch, time.Hour)
	s.EqualValues(1, s.waitingLabelMembers(), "the other roundup's failures do not count")

	s.svc.weeklyBatchFailures.first[key] = twoHoursAgo
	fail(labelReleaseBatch, 0)
	s.EqualValues(1, s.waitingLabelMembers(), "without a bound a week is never abandoned")
	fail(labelReleaseBatch, time.Hour)
	s.Zero(s.waitingLabelMembers())
	s.NotContains(s.svc.weeklyBatchFailures.first, key)
	s.Contains(s.svc.weeklyBatchFailures.first, weeklyBatchWeek{artistReleaseBatch.table, week})
	s.Zero(s.flushLabelDigestsNow())
	s.Empty(s.labelDigestEntries(reader))
}

// A stop in the middle of a week is a deploy: the week waits, and it does not
// count as a failure.
func (s *NotificationFilterSuite) TestWeeklyBatch_ACanceledTickLeavesTheWeek() {
	label := s.label("sacred")
	readers := []uint{s.labelReader(label), s.labelReader(label)}
	s.labelNews("New", 2, label)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reached := 0
	s.Zero(s.svc.flushWeeklyBatch(ctx, labelReleaseBatch, 10, 0, time.Hour,
		func(ctx context.Context, week string) ([]weeklyBatchMember, error) {
			return nil, deliverToEach(ctx, labelReleaseBatch, week, readers,
				func(userID uint) uint { return userID },
				func(uint) error { reached++; cancel(); return nil })
		}))
	s.Equal(1, reached, "nobody after the stop is reached")
	s.EqualValues(1, s.waitingLabelMembers())
	s.Empty(s.svc.weeklyBatchFailures.first)
	s.Zero(s.svc.FlushLabelDigests(ctx, 10, 0, time.Hour))

	s.Equal(1, s.flushLabelDigestsNow())
	for _, userID := range readers {
		s.Len(s.labelDigestEntries(userID), 1)
	}
}
