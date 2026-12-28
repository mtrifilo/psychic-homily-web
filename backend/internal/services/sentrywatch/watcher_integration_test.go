package sentrywatch

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/notification"
	"psychic-homily-backend/internal/testlog"
	"psychic-homily-backend/internal/testutil"
)

// WatcherSuite drives real cycles of the watch against a fully migrated
// database and a local stand-in for Sentry's API.
type WatcherSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB

	si     *standIn
	sent   *recordingSender
	clock  *fakeClock
	logger *slog.Logger
}

func TestWatcherIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	suite.Run(t, new(WatcherSuite))
}

func (s *WatcherSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
}

func (s *WatcherSuite) TearDownSuite() { s.testDB.Cleanup() }

// suiteNow has nanoseconds, so a time that crossed the database unrounded
// would show.
var suiteNow = time.Date(2026, 12, 19, 16, 21, 0, 123456789, time.UTC)

func (s *WatcherSuite) SetupTest() {
	for _, stmt := range []string{"DELETE FROM sentry_issue_notices", "DELETE FROM sentry_watch_state"} {
		s.Require().NoError(s.db.Exec(stmt).Error, stmt)
	}
	s.si = newStandIn(s.T())
	s.sent = &recordingSender{}
	s.clock = newFakeClock(suiteNow)
	s.logger, _ = testlog.NewJSONCapture(slog.LevelDebug)
}

func (s *WatcherSuite) watcher() *Watcher {
	return newWatcher(s.db, s.sent, s.si.server.URL, testToken, s.clock, s.logger)
}

// cycle runs one cycle of w, or of a new watcher when w is nil.
func (s *WatcherSuite) cycle(w *Watcher) (cycleStats, error) {
	if w == nil {
		w = s.watcher()
	}
	return w.run(context.Background())
}

func (s *WatcherSuite) mustCycle(w *Watcher) cycleStats {
	stats, err := s.cycle(w)
	s.Require().NoError(err)
	return stats
}

// baseline records a successful first read with nothing in Sentry.
func (s *WatcherSuite) baseline() {
	stats := s.mustCycle(nil)
	s.Require().True(stats.firstRead)
	p, u := s.sent.take()
	s.Require().Empty(p)
	s.Require().Empty(u)
}

func goIssue(id, shortID string, firstSeenAgo time.Duration) standInIssue {
	return standInIssue{ID: id, ShortID: shortID, Project: "go-http", Level: "error",
		FirstSeen: suiteNow.Add(-firstSeenAgo), Permalink: "https://psychic-homily.sentry.io/issues/" + id + "/"}
}

func problemOf(kind notification.SentryProblemKind, i standInIssue, n int) notification.SentryProblem {
	return notification.SentryProblem{Kind: kind, ProjectSlug: i.Project, ShortID: i.ShortID, Level: i.Level,
		EventsLastHour: n, Permalink: i.Permalink}
}

// ──────────────────────────────────────────────
// New
// ──────────────────────────────────────────────

func (s *WatcherSuite) TestNewProblemIsAnnouncedOnce() {
	fresh := goIssue("4100000001", "GO-HTTP-1", 10*time.Minute)
	s.si.set(func(si *standIn) { si.fresh = []standInIssue{fresh}; si.counts = map[string]int{"GO-HTTP-1": 12} })

	stats := s.mustCycle(nil)
	p, _ := s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemNew, fresh, 12)}, p)
	s.Equal(1, stats.newNotices)

	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Empty(p, "a second cycle, by a new watcher as after a restart, sends nothing")
}

// With an empty table, an issue first seen more than 24 hours ago gets no
// "new" notice and every regression the first read finds is recorded without
// a "back" notice; an issue first seen within 24 hours is still announced.
// The fresh query asks Sentry for the last 24 hours only, so the old issue in
// the fresh list stands for a wider answer than asked: the watch's own window
// still holds. Spikes follow their own rules from the first read on.
func (s *WatcherSuite) TestFirstRunDoesNotFlood() {
	old := goIssue("4100000002", "GO-HTTP-2", 72*time.Hour)
	recent := goIssue("4100000003", "GO-HTTP-3", time.Hour)
	regressed := goIssue("4100000004", "GO-HTTP-4", 30*24*time.Hour)
	regressed.Substatus = "regressed"
	oldSpiking := goIssue("4100000005", "GO-HTTP-5", 30*24*time.Hour)
	s.si.set(func(si *standIn) {
		si.fresh = []standInIssue{old, recent}
		si.regressed = []standInIssue{regressed}
		si.active = []standInIssue{oldSpiking}
		si.counts = map[string]int{"GO-HTTP-3": 2, "GO-HTTP-5": 40}
	})

	stats := s.mustCycle(nil)
	p, _ := s.sent.take()
	s.Equal([]notification.SentryProblem{
		problemOf(notification.SentryProblemNew, recent, 2),
		problemOf(notification.SentryProblemSpiking, oldSpiking, 40),
	}, p)
	s.True(stats.firstRead)
	s.Equal(2, stats.recordedWithoutNotice)

	var rows int64
	s.Require().NoError(s.db.Raw(`SELECT count(*) FROM sentry_issue_notices WHERE issue_id IN (4100000002, 4100000004)`).Scan(&rows).Error)
	s.EqualValues(2, rows, "the old issue and the regression are recorded")

	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Empty(p, "the regression the first read recorded is not announced later")
}

// ──────────────────────────────────────────────
// Back
// ──────────────────────────────────────────────

func (s *WatcherSuite) TestRegressionIsAnnouncedOncePerOccurrence() {
	s.baseline()
	back := goIssue("4100000005", "GO-HTTP-5", 30*24*time.Hour)
	back.Substatus = "regressed"
	s.si.set(func(si *standIn) { si.regressed = []standInIssue{back}; si.counts = map[string]int{"GO-HTTP-5": 1} })

	s.mustCycle(nil)
	p, _ := s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemBack, back, 1)}, p)

	s.clock.Advance(interval)
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Empty(p, "still regressed: nothing new")

	s.si.set(func(si *standIn) { si.regressed = nil })
	s.clock.Advance(interval)
	stats := s.mustCycle(nil)
	s.EqualValues(1, stats.cleared, "a complete list without it clears the mark")

	s.si.set(func(si *standIn) { si.regressed = []standInIssue{back} })
	s.clock.Advance(interval)
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemBack, back, 1)}, p, "it came back again")
}

// Sentry reopens a resolved issue for an event from any environment, so the
// production list can hold an issue only stage has seen again.
func (s *WatcherSuite) TestRegressionWaitsForAProductionEvent() {
	s.baseline()
	back := goIssue("4100000005", "GO-HTTP-5", 30*24*time.Hour)
	back.Substatus = "regressed"
	s.si.set(func(si *standIn) { si.regressed = []standInIssue{back} })

	stats := s.mustCycle(nil)
	p, _ := s.sent.take()
	s.Empty(p, "no production event in the last hour")
	s.Zero(stats.backNotices)
	s.Equal(1, stats.regressedQuiet)

	s.si.set(func(si *standIn) { si.counts = map[string]int{"GO-HTTP-5": 1} })
	s.clock.Advance(interval)
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemBack, back, 1)}, p, "production saw it")
}

// A mark set after a read began is newer than that read's list, so the
// read's clear keeps it.
func (s *WatcherSuite) TestClearKeepsMarksNewerThanTheRead() {
	st := store{db: s.db}
	ctx := context.Background()
	readStart := suiteNow
	claimed, err := st.claimBack(ctx, 4100000006, readStart.Add(time.Second))
	s.Require().NoError(err)
	s.Require().True(claimed)

	n, err := st.clearRegressed(ctx, nil, readStart)
	s.Require().NoError(err)
	s.Zero(n)

	n, err = st.clearRegressed(ctx, []int64{4100000099}, readStart.Add(2*time.Second))
	s.Require().NoError(err)
	s.EqualValues(1, n)
}

// A regressed list cut off by the page cap clears nothing.
func (s *WatcherSuite) TestIncompleteRegressedListClearsNothing() {
	s.baseline()
	st := store{db: s.db}
	_, err := st.claimBack(context.Background(), 4100000007, suiteNow.Add(-time.Hour))
	s.Require().NoError(err)

	snap := snapshot{counts: map[string]int{}, regressedWhole: false}
	var stats cycleStats
	s.Require().NoError(s.watcher().announce(context.Background(), snap, suiteNow, &stats))
	s.Zero(stats.cleared)
}

// ──────────────────────────────────────────────
// Spiking
// ──────────────────────────────────────────────

func (s *WatcherSuite) TestSpikeRules() {
	s.baseline()
	known := goIssue("4100000010", "GO-HTTP-A", 30*24*time.Hour)
	s.si.set(func(si *standIn) { si.active = []standInIssue{known}; si.counts = map[string]int{"GO-HTTP-A": 25} })

	s.mustCycle(nil)
	p, _ := s.sent.take()
	s.Empty(p, "25 events is not more than 25")

	s.si.set(func(si *standIn) { si.counts = map[string]int{"GO-HTTP-A": 26} })
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemSpiking, known, 26)}, p)

	s.clock.Advance(23 * time.Hour)
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Empty(p, "at most one spike notice per issue per 24 hours")

	s.clock.Advance(time.Hour)
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemSpiking, known, 26)}, p)
}

// No spike notice within an hour of the issue's own new or back notice.
func (s *WatcherSuite) TestNoSpikeWithinAnHourOfItsOwnNotice() {
	s.baseline()
	fresh := goIssue("4100000011", "GO-HTTP-B", 5*time.Minute)
	s.si.set(func(si *standIn) { si.fresh = []standInIssue{fresh}; si.counts = map[string]int{"GO-HTTP-B": 40} })

	s.mustCycle(nil)
	p, _ := s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemNew, fresh, 40)}, p, "the new notice only")

	s.clock.Advance(59 * time.Minute)
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Empty(p)

	s.clock.Advance(time.Minute)
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemSpiking, fresh, 40)}, p)

	back := goIssue("4100000012", "GO-HTTP-C", 30*24*time.Hour)
	back.Substatus = "regressed"
	s.si.set(func(si *standIn) {
		si.fresh = nil
		si.regressed = []standInIssue{back}
		si.counts = map[string]int{"GO-HTTP-C": 90}
	})
	s.mustCycle(nil)
	p, _ = s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemBack, back, 90)}, p, "the back notice only")
}

// ──────────────────────────────────────────────
// Cap per cycle
// ──────────────────────────────────────────────

// freshIssues returns n issues first seen a minute ago, each with one event in
// the last hour, numbered from first.
func freshIssues(first, n int) ([]standInIssue, map[string]int) {
	var issues []standInIssue
	counts := map[string]int{}
	for i := first; i < first+n; i++ {
		shortID := "GO-HTTP-F" + strconv.Itoa(i)
		issues = append(issues, goIssue(strconv.Itoa(4100000100+i), shortID, time.Minute))
		counts[shortID] = 1
	}
	return issues, counts
}

// A cycle claims at most maxProblemNoticesPerCycle problem notices, new
// first, then back, then spiking. What it leaves stays unclaimed, with
// nothing written for it, and the next cycle sends it.
func (s *WatcherSuite) TestProblemNoticesPerCycleAreCapped() {
	back := goIssue("4100000200", "GO-HTTP-BK", 30*24*time.Hour)
	back.Substatus = "regressed"
	spiking := goIssue("4100000201", "GO-HTTP-SP", 30*24*time.Hour)

	s.Run("new", func() {
		s.SetupTest()
		s.baseline()
		fresh, counts := freshIssues(0, maxProblemNoticesPerCycle+2)
		s.si.set(func(si *standIn) { si.fresh = fresh; si.counts = counts })

		stats := s.mustCycle(nil)
		p, _ := s.sent.take()
		s.Len(p, maxProblemNoticesPerCycle)
		s.True(stats.capReached)
		var rows int64
		s.Require().NoError(s.db.Raw(`SELECT count(*) FROM sentry_issue_notices`).Scan(&rows).Error)
		s.EqualValues(maxProblemNoticesPerCycle, rows, "the two left over have no row")

		stats = s.mustCycle(nil)
		p, _ = s.sent.take()
		s.Equal([]notification.SentryProblem{
			problemOf(notification.SentryProblemNew, fresh[maxProblemNoticesPerCycle], 1),
			problemOf(notification.SentryProblemNew, fresh[maxProblemNoticesPerCycle+1], 1),
		}, p)
		s.False(stats.capReached)
	})

	s.Run("back", func() {
		s.SetupTest()
		s.baseline()
		fresh, counts := freshIssues(0, maxProblemNoticesPerCycle)
		counts["GO-HTTP-BK"] = 2
		s.si.set(func(si *standIn) { si.fresh = fresh; si.regressed = []standInIssue{back}; si.counts = counts })

		stats := s.mustCycle(nil)
		p, _ := s.sent.take()
		s.Len(p, maxProblemNoticesPerCycle)
		s.Zero(stats.backNotices)
		s.True(stats.capReached)
		var marked int64
		s.Require().NoError(s.db.Raw(`SELECT count(*) FROM sentry_issue_notices WHERE issue_id = 4100000200`).Scan(&marked).Error)
		s.Zero(marked, "the regression left over is not marked")

		s.mustCycle(nil)
		p, _ = s.sent.take()
		s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemBack, back, 2)}, p)
	})

	s.Run("spiking", func() {
		s.SetupTest()
		s.baseline()
		fresh, counts := freshIssues(0, maxProblemNoticesPerCycle-1)
		counts["GO-HTTP-BK"] = 2
		counts["GO-HTTP-SP"] = 30
		s.si.set(func(si *standIn) {
			si.fresh = fresh
			si.regressed = []standInIssue{back}
			si.active = []standInIssue{spiking}
			si.counts = counts
		})

		stats := s.mustCycle(nil)
		p, _ := s.sent.take()
		s.Len(p, maxProblemNoticesPerCycle)
		s.Equal(1, stats.backNotices)
		s.Zero(stats.spikes)
		s.True(stats.capReached)

		stats = s.mustCycle(nil)
		p, _ = s.sent.take()
		s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemSpiking, spiking, 30)}, p)
		s.False(stats.capReached)

		s.mustCycle(nil)
		p, _ = s.sent.take()
		s.Empty(p, "nothing is sent twice")
	})
}

// ──────────────────────────────────────────────
// Exactly once
// ──────────────────────────────────────────────

// Two cycles that read at the same time, as two instances during a deploy
// would, send each notice once. Both wait at their reads' last request, so
// neither has claimed anything when both go on to claim.
func (s *WatcherSuite) TestTwoConcurrentCyclesSendEachNoticeOnce() {
	for round := 0; round < 10; round++ {
		s.SetupTest()
		s.baseline()
		fresh := goIssue("4100000020", "GO-HTTP-N", 5*time.Minute)
		back := goIssue("4100000021", "GO-HTTP-R", 30*24*time.Hour)
		back.Substatus = "regressed"
		spiking := goIssue("4100000022", "GO-HTTP-S", 30*24*time.Hour)

		var arrived sync.WaitGroup
		arrived.Add(2)
		s.si.set(func(si *standIn) {
			si.fresh = []standInIssue{fresh}
			si.regressed = []standInIssue{back}
			si.active = []standInIssue{spiking}
			si.counts = map[string]int{"GO-HTTP-N": 3, "GO-HTTP-R": 4, "GO-HTTP-S": 50}
			si.beforeActive = func() { arrived.Done(); arrived.Wait() }
		})

		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = s.cycle(nil)
			}()
		}
		wg.Wait()
		s.Require().NoError(errs[0])
		s.Require().NoError(errs[1])

		p, _ := s.sent.take()
		s.ElementsMatch([]notification.SentryProblem{
			problemOf(notification.SentryProblemNew, fresh, 3),
			problemOf(notification.SentryProblemBack, back, 4),
			problemOf(notification.SentryProblemSpiking, spiking, 50),
		}, p, "round %d", round)
	}
}

// ──────────────────────────────────────────────
// Which problems
// ──────────────────────────────────────────────

// Info and debug levels, resolved issues and rows whose identifiers are not
// Sentry's shapes send nothing.
func (s *WatcherSuite) TestOnlyUnresolvedErrorsAndWarningsWithValidIDs() {
	s.baseline()
	info := goIssue("4100000030", "GO-HTTP-I", time.Minute)
	info.Level = "info"
	resolved := goIssue("4100000031", "GO-HTTP-J", time.Minute)
	resolved.Status = "resolved"
	badShort := goIssue("4100000032", "go-http-k <b>", time.Minute)
	badID := goIssue("not-a-number", "GO-HTTP-L", time.Minute)
	warning := goIssue("4100000033", "GO-HTTP-W", time.Minute)
	warning.Level = "warning"
	fatal := goIssue("4100000034", "GO-HTTP-F", time.Minute)
	fatal.Level = "fatal"
	s.si.set(func(si *standIn) { si.fresh = []standInIssue{info, resolved, badShort, badID, warning, fatal} })

	stats := s.mustCycle(nil)
	p, _ := s.sent.take()
	s.ElementsMatch([]notification.SentryProblem{
		problemOf(notification.SentryProblemNew, warning, 0),
		problemOf(notification.SentryProblemNew, fatal, 0),
	}, p)
	s.Equal(2, stats.invalidRows)
}

// A notice is built from the IDs, level, count and link alone: none of the
// issue's text reaches it or the cycle's log line.
func (s *WatcherSuite) TestNoErrorTextReachesANoticeOrALog() {
	logger, buf := testlog.NewJSONCapture(slog.LevelDebug)
	s.logger = logger
	fresh := goIssue("4100000040", "GO-HTTP-T", time.Minute)
	s.si.set(func(si *standIn) { si.fresh = []standInIssue{fresh} })

	w := s.watcher()
	w.runCycle(context.Background())
	p, _ := s.sent.take()
	s.Require().Len(p, 1)
	s.NotContains(strings.ToLower(buf.String()), errorTextMarker)
	s.NotContains(buf.String(), testToken)
}

// ──────────────────────────────────────────────
// Failure
// ──────────────────────────────────────────────

// failQuietly runs the failed cycles of w that come before a run's notice.
func (s *WatcherSuite) failQuietly(w *Watcher) {
	for i := 1; i < failuresBeforeNotice; i++ {
		stats, err := s.cycle(w)
		s.Error(err)
		s.False(stats.unreadableNoticeSent)
		_, u := s.sent.take()
		s.Empty(u, "failed read %d in a row", i)
		s.clock.Advance(interval)
	}
}

func (s *WatcherSuite) TestFailedReadsAnnounceOncePerRun() {
	s.baseline()
	w := s.watcher()
	for _, tc := range []struct {
		status string
		fail   func(http.ResponseWriter)
	}{
		{"401", func(rw http.ResponseWriter) { rw.WriteHeader(http.StatusUnauthorized) }},
		{"403", func(rw http.ResponseWriter) { rw.WriteHeader(http.StatusForbidden) }},
		{"500", func(rw http.ResponseWriter) { rw.WriteHeader(http.StatusInternalServerError) }},
		{"unreadable answer", func(rw http.ResponseWriter) { _, _ = rw.Write([]byte("<html>maintenance</html>")) }},
	} {
		s.si.set(func(si *standIn) { si.fail = tc.fail })
		since := dbTime(s.clock.Now()).Format(time.RFC3339)
		s.failQuietly(w)
		stats, err := s.cycle(w)
		s.Error(err)
		s.True(stats.unreadableNoticeSent)
		_, u := s.sent.take()
		s.Equal([]string{tc.status + " since " + since}, u, "Since is the run's first failure")

		s.clock.Advance(interval)
		stats, err = s.cycle(w)
		s.Error(err)
		s.False(stats.unreadableNoticeSent)
		s.clock.Advance(interval)
		restarted := s.watcher()
		s.failQuietly(restarted)
		stats, err = s.cycle(restarted)
		s.Error(err)
		s.False(stats.unreadableNoticeSent)
		_, u = s.sent.take()
		s.Empty(u, "no second notice until a read succeeds, by this watcher or one after a restart")

		s.si.set(func(si *standIn) { si.fail = nil })
		s.clock.Advance(interval)
		s.mustCycle(w)
	}
}

// Reads that fail now and then, never failuresBeforeNotice in a row, send
// nothing however many there are.
func (s *WatcherSuite) TestShortRunsOfFailedReadsStayQuiet() {
	s.baseline()
	w := s.watcher()
	for range 4 {
		s.si.set(func(si *standIn) { si.fail = func(rw http.ResponseWriter) { rw.WriteHeader(http.StatusBadGateway) } })
		s.failQuietly(w)
		s.si.set(func(si *standIn) { si.fail = nil })
		s.mustCycle(w)
		s.clock.Advance(interval)
	}
	_, u := s.sent.take()
	s.Empty(u)
}

// Reads that get no answer in time send the notice with Status "no answer",
// and nothing else.
func (s *WatcherSuite) TestTimedOutReadAnnouncesNoAnswer() {
	s.baseline()
	release := make(chan struct{})
	defer close(release)
	s.si.set(func(si *standIn) { si.fail = func(http.ResponseWriter) { <-release } })
	w := s.watcher()
	w.client.http.Timeout = 20 * time.Millisecond

	since := dbTime(s.clock.Now()).Format(time.RFC3339)
	s.failQuietly(w)
	_, err := s.cycle(w)
	s.Error(err)
	p, u := s.sent.take()
	s.Empty(p)
	s.Equal([]string{"no answer since " + since}, u)
}

// A failed read stops neither the server nor the notices: the cycle returns,
// and the next successful read announces what it finds.
func (s *WatcherSuite) TestFailureThenRecovery() {
	s.baseline()
	s.si.set(func(si *standIn) { si.fail = func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) } })
	w := s.watcher()
	s.failQuietly(w)
	_, err := s.cycle(w)
	s.Error(err)

	fresh := goIssue("4100000050", "GO-HTTP-Z", time.Minute)
	s.si.set(func(si *standIn) {
		si.fail = nil
		si.fresh = []standInIssue{fresh}
		si.counts = map[string]int{"GO-HTTP-Z": 5}
	})
	s.clock.Advance(interval)
	s.mustCycle(w)
	p, u := s.sent.take()
	s.Equal([]notification.SentryProblem{problemOf(notification.SentryProblemNew, fresh, 5)}, p)
	s.Len(u, 1, "only the failure's own notice")

	var failing int64
	s.Require().NoError(s.db.Raw(`SELECT count(*) FROM sentry_watch_state WHERE failing_since IS NOT NULL`).Scan(&failing).Error)
	s.Zero(failing)
}

// A 429 is a failed read, and the watch makes no request before the time it
// names: a wait inside the next interval is waited out, a longer one skips
// the cycle. Skipped cycles count towards the "could not be read" notice, so a
// long wait does not delay it.
func (s *WatcherSuite) Test429HonoursTheRetryTime() {
	s.baseline()
	w := s.watcher()
	s.si.set(func(si *standIn) {
		si.fail = func(rw http.ResponseWriter) {
			rw.Header().Set("Retry-After", "240")
			rw.WriteHeader(http.StatusTooManyRequests)
		}
	})
	_, err := s.cycle(w)
	s.Error(err)

	s.si.set(func(si *standIn) { si.fail = nil })
	s.clock.Advance(time.Minute)
	before := len(s.si.recorded())
	s.mustCycle(w)
	s.Equal([]time.Duration{3 * time.Minute}, s.clock.waits(), "waited the 4 minutes the 429 named, less the minute already passed")
	s.Greater(len(s.si.recorded()), before)

	s.si.set(func(si *standIn) {
		si.fail = func(rw http.ResponseWriter) {
			rw.Header().Set("Retry-After", "3600")
			rw.WriteHeader(http.StatusTooManyRequests)
		}
	})
	since := dbTime(s.clock.Now()).Format(time.RFC3339)
	_, err = s.cycle(w)
	s.Error(err)
	s.si.set(func(si *standIn) { si.fail = nil })
	s.clock.Advance(interval)
	before = len(s.si.recorded())
	stats := s.mustCycle(w)
	s.True(stats.skipped)
	_, u := s.sent.take()
	s.Empty(u)

	s.clock.Advance(interval)
	stats = s.mustCycle(w)
	s.True(stats.skipped)
	s.True(stats.unreadableNoticeSent)
	_, u = s.sent.take()
	s.Equal([]string{"429 since " + since}, u)
	s.Equal(before, len(s.si.recorded()), "no request before the retry time")
}

// ──────────────────────────────────────────────
// Shutdown
// ──────────────────────────────────────────────

// Cancelling the loop's context ends a request in flight, and Stop returns
// well inside main's backgroundStopTimeout of 3 s.
func (s *WatcherSuite) TestStopEndsARequestInFlight() {
	release := make(chan struct{})
	defer close(release)
	reached := make(chan struct{}, 1)
	s.si.set(func(si *standIn) {
		si.fail = func(http.ResponseWriter) {
			reached <- struct{}{}
			<-release
		}
	})
	w := s.watcher()
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		s.FailNow("the first cycle never reached Sentry")
	}

	start := time.Now()
	cancel()
	w.Stop()
	s.Less(time.Since(start), time.Second)
	_, u := s.sent.take()
	s.Empty(u, "a shutdown is not a failed read")
}
