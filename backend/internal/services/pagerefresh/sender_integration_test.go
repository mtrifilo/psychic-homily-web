package pagerefresh

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testlog"
	"psychic-homily-backend/internal/testutil"
)

// SenderSuite runs the sender against a fully migrated database, so the facts
// it drains are the ones the page_refresh_queue triggers record, and against a
// stub receiver.
type SenderSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	seq    int
}

func TestSenderIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	suite.Run(t, new(SenderSuite))
}

func (s *SenderSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
}

func (s *SenderSuite) TearDownSuite() { s.testDB.Cleanup() }

// SetupTest empties the catalog tables first and the queue last, because
// emptying the catalog tables records facts of its own.
func (s *SenderSuite) SetupTest() {
	for _, stmt := range []string{
		"DELETE FROM release_labels",
		"DELETE FROM artist_releases",
		"DELETE FROM releases",
		"DELETE FROM labels",
		"DELETE FROM artists",
		"DELETE FROM page_refresh_queue",
	} {
		s.Require().NoError(s.db.Exec(stmt).Error, stmt)
	}
}

// ──────────────────────────────────────────────
// Fixtures
// ──────────────────────────────────────────────

func (s *SenderSuite) exec(sql string, args ...any) {
	s.Require().NoError(s.db.Exec(sql, args...).Error, sql)
}

func (s *SenderSuite) insertID(sql string, args ...any) uint {
	var id uint
	s.Require().NoError(s.db.Raw(sql+" RETURNING id", args...).Scan(&id).Error, sql)
	return id
}

func (s *SenderSuite) createRelease(slug string) uint {
	return s.insertID(`INSERT INTO releases (title, slug) VALUES (?, ?)`, "Record "+slug, slug)
}

func (s *SenderSuite) createArtist(slug *string) uint {
	s.seq++
	return s.insertID(`INSERT INTO artists (name, slug) VALUES (?, ?)`, fmt.Sprintf("Band %d", s.seq), slug)
}

func (s *SenderSuite) createLabel(slug string) uint {
	return s.insertID(`INSERT INTO labels (name, slug) VALUES (?, ?)`, "Label "+slug, slug)
}

func (s *SenderSuite) clearFacts() { s.exec(`DELETE FROM page_refresh_queue`) }

// settle ages every fact past the settle delay, as if the run came later.
func (s *SenderSuite) settle() {
	s.exec(`UPDATE page_refresh_queue SET created_at = created_at - interval '1 minute'`)
}

// pastBackoff ages every pending fact's last attempt by d.
func (s *SenderSuite) pastBackoff(d time.Duration) {
	s.exec(`UPDATE page_refresh_queue SET updated_at = updated_at - make_interval(secs => ?) WHERE status = 'pending'`,
		d.Seconds())
}

func (s *SenderSuite) rows() []catalogm.PageRefreshQueueItem {
	var rows []catalogm.PageRefreshQueueItem
	s.Require().NoError(s.db.Order("id").Find(&rows).Error)
	return rows
}

// newSender returns a sender posting to serverURL that logs nowhere; a test
// that reads the logs builds its sender inside testlog.Capture instead.
func (s *SenderSuite) newSender(serverURL string) *Sender {
	return newSender(s.db, testSettings(serverURL), "", slog.New(slog.DiscardHandler))
}

// okSender returns a receiver that accepts every request and a sender posting
// to it.
func (s *SenderSuite) okSender() (*stubReceiver, *Sender) {
	stub := newStubReceiver(s.T(), ok())
	return stub, s.newSender(stub.server.URL)
}

func (s *SenderSuite) run(sender *Sender) runStats {
	stats, _ := sender.run(context.Background())
	return stats
}

// sentEntries flattens every request's body in order.
func sentEntries(stub *stubReceiver) []entry {
	var out []entry
	for _, r := range stub.received() {
		out = append(out, r.body...)
	}
	return out
}

func ok() http.HandlerFunc { return answer(http.StatusOK, `{"accepted":1,"skipped":0,"paths":1}`) }

// ──────────────────────────────────────────────
// What is sent
// ──────────────────────────────────────────────

func (s *SenderSuite) TestReleaseTitleChange_SendsTheCurrentAndFormerSlug() {
	id := s.createRelease("old-title")
	s.clearFacts()
	s.exec(`UPDATE releases SET title = 'New Title', slug = 'new-title' WHERE id = ?`, id)
	s.settle()

	stub, sender := s.okSender()
	stats := s.run(sender)

	s.Equal([]entry{{Type: "release", Slug: "new-title"}, {Type: "release", Slug: "old-title"}}, sentEntries(stub))
	s.Equal(1, stats.sent)
	for _, row := range s.rows() {
		s.Equal(catalogm.PageRefreshStatusDone, row.Status)
		s.Nil(row.LastError)
	}
}

func (s *SenderSuite) TestAFreshFactWaitsForTheSettleDelay() {
	s.createRelease("a-record")

	stub, sender := s.okSender()
	stats := s.run(sender)

	s.Zero(stats.claimed)
	s.Empty(stub.received())
	row := s.rows()[0]
	s.Equal(catalogm.PageRefreshStatusPending, row.Status)
	s.Zero(row.Attempts)
}

func (s *SenderSuite) TestArtistSlugChange_IsSentAsARename() {
	slug := "old-band"
	id := s.createArtist(&slug)
	s.clearFacts()
	s.exec(`UPDATE artists SET name = 'New Band', slug = 'new-band' WHERE id = ?`, id)
	s.settle()

	stub, sender := s.okSender()
	s.run(sender)

	s.Equal([]entry{
		{Type: "artist", Slug: "new-band", Renamed: true},
		{Type: "artist", Slug: "old-band", Renamed: true},
	}, sentEntries(stub))
}

func (s *SenderSuite) TestLabelDelete_SendsItsFormerSlugAsARename() {
	id := s.createLabel("gone-label")
	s.exec(`DELETE FROM labels WHERE id = ?`, id)
	s.settle()

	stub, sender := s.okSender()
	s.run(sender)

	s.Equal([]entry{{Type: "label", Slug: "gone-label", Renamed: true}}, sentEntries(stub))
}

// A pending artist fact whose artist no longer exists carries the deleted
// row's slug as its former slug; that slug is sent as a rename and the fact
// is finished.
func (s *SenderSuite) TestArtistDeleted_SendsItsFormerSlugAsARenameAndFinishesTheFact() {
	slug := "gone-band"
	id := s.createArtist(&slug)
	s.clearFacts()
	s.exec(`DELETE FROM artists WHERE id = ?`, id)
	s.settle()

	stub, sender := s.okSender()
	stats := s.run(sender)

	s.Equal([]entry{{Type: "artist", Slug: "gone-band", Renamed: true}}, sentEntries(stub))
	s.Equal(1, stats.sent)
	rows := s.rows()
	s.Require().Len(rows, 1)
	s.Equal(catalogm.PageRefreshStatusDone, rows[0].Status)
	s.Nil(rows[0].LastError)
}

// A credit write records an artist fact with no former slug; it is a plain
// entry, so it refreshes the artist's own pages and not every page that
// shows an artist's name.
func (s *SenderSuite) TestCreditWrite_SendsAPlainArtistEntry() {
	artistSlug := "a-band"
	artistID := s.createArtist(&artistSlug)
	releaseID := s.createRelease("a-record")
	s.clearFacts()
	s.exec(`INSERT INTO artist_releases (artist_id, release_id) VALUES (?, ?)`, artistID, releaseID)
	s.settle()

	stub, sender := s.okSender()
	s.run(sender)

	s.ElementsMatch([]entry{{Type: "artist", Slug: "a-band"}, {Type: "release", Slug: "a-record"}}, sentEntries(stub))
}

// KNOWN GAP, pinned on purpose: see TestEntriesFor_KnownGap_NameChangeThatKeepsTheSlugIsAPlainEntry.
func (s *SenderSuite) TestKnownGap_ArtistNameChangeThatKeepsTheSlugIsAPlainEntry() {
	slug := "the-band"
	id := s.createArtist(&slug)
	s.clearFacts()
	s.exec(`UPDATE artists SET name = 'THE BAND' WHERE id = ?`, id)
	s.settle()

	stub, sender := s.okSender()
	s.run(sender)

	s.Equal([]entry{{Type: "artist", Slug: "the-band", Renamed: false}}, sentEntries(stub))
}

func (s *SenderSuite) TestDeletedRelease_SendsOnlyItsFormerSlug() {
	id := s.createRelease("gone-record")
	s.clearFacts()
	s.exec(`DELETE FROM releases WHERE id = ?`, id)
	s.settle()

	stub, sender := s.okSender()
	s.run(sender)

	s.Equal([]entry{{Type: "release", Slug: "gone-record"}}, sentEntries(stub))
}

// A release deleted between its write and the send has no current slug; only
// the slug a fact carries is sent.
func (s *SenderSuite) TestReleaseDeletedBeforeTheSend_SendsWhatTheFactsCarry() {
	id := s.createRelease("short-lived")
	s.exec(`DELETE FROM releases WHERE id = ?`, id)
	s.settle()

	stub, sender := s.okSender()
	stats := s.run(sender)

	s.Equal([]entry{{Type: "release", Slug: "short-lived"}}, sentEntries(stub))
	s.Equal(2, stats.sent, "the insert's fact and the delete's fact are both delivered")
}

func (s *SenderSuite) TestNoUsableSlug_FinishesTheFactUnsentWithAReason() {
	id := s.createArtist(nil)
	s.clearFacts()
	s.exec(`UPDATE artists SET name = 'Renamed' WHERE id = ?`, id)
	s.exec(`INSERT INTO page_refresh_queue (entity_type, entity_id) VALUES ('release', 999999)`)
	s.settle()

	stub, sender := s.okSender()
	stats := s.run(sender)

	s.Empty(stub.received(), "nothing to send, so no request")
	s.Equal(2, stats.skipped)
	for _, row := range s.rows() {
		s.Equal(catalogm.PageRefreshStatusDone, row.Status)
		s.Require().NotNil(row.LastError)
		s.Equal(reasonNoUsableSlug, *row.LastError)
	}
}

func (s *SenderSuite) TestFactsForOneEntityCollapseToOneEntryPerSlug() {
	id := s.createRelease("first")
	s.clearFacts()
	s.exec(`UPDATE releases SET description = 'a' WHERE id = ?`, id)
	s.exec(`UPDATE releases SET description = 'b' WHERE id = ?`, id)
	s.exec(`UPDATE releases SET slug = 'second' WHERE id = ?`, id)
	s.exec(`UPDATE releases SET slug = 'third' WHERE id = ?`, id)
	s.settle()

	stub, sender := s.okSender()
	stats := s.run(sender)

	s.Len(stub.received(), 1)
	s.Equal([]entry{
		{Type: "release", Slug: "third"},
		{Type: "release", Slug: "first"},
		{Type: "release", Slug: "second"},
	}, sentEntries(stub))
	s.Equal(4, stats.claimed)
	s.Equal(1, stats.entities)
	s.Equal(4, stats.sent)
}

func (s *SenderSuite) TestRequestsCarryAtMost100Entries() {
	s.exec(`INSERT INTO releases (title, slug) SELECT 'Record ' || n, 'record-' || n FROM generate_series(1, 150) n`)
	s.settle()

	stub, sender := s.okSender()
	stats := s.run(sender)

	got := stub.received()
	s.Require().Len(got, 2)
	s.Len(got[0].body, 100)
	s.Len(got[1].body, 50)
	s.Equal(150, stats.sent)
}

// ──────────────────────────────────────────────
// Failure
// ──────────────────────────────────────────────

// A failed request returns its facts with the status; the retry waits out a
// backoff that doubles; after the row's last attempt the fact is failed.
func (s *SenderSuite) TestAFailingReceiverIsRetriedWithBackoffThenFailed() {
	s.createRelease("a-record")
	s.settle()

	stub := newStubReceiver(s.T(), answer(http.StatusInternalServerError, `{}`))
	var row catalogm.PageRefreshQueueItem
	logs := testlog.Capture(s.T(), func() {
		sender := newSender(s.db, testSettings(stub.server.URL), "", slog.Default())

		_, err := sender.run(context.Background())
		s.Error(err)
		row = s.rows()[0]
		s.Equal(catalogm.PageRefreshStatusPending, row.Status)
		s.Equal(1, row.Attempts)
		s.Equal("request 1 of 1 failed: HTTP 500", *row.LastError)

		s.run(sender)
		s.Len(stub.received(), 1, "not retried before the backoff")
		s.pastBackoff(retryBackoff - 10*time.Second)
		s.run(sender)
		s.Len(stub.received(), 1, "not retried just short of the backoff")

		s.pastBackoff(20 * time.Second)
		s.run(sender)
		s.Len(stub.received(), 2, "retried once the backoff passed")
		s.Equal(2, s.rows()[0].Attempts)

		s.pastBackoff(2*retryBackoff - 10*time.Second)
		s.run(sender)
		s.Len(stub.received(), 2, "the second backoff is twice the first")

		s.pastBackoff(20 * time.Second)
		stats := s.run(sender)
		s.Len(stub.received(), 3)
		row = s.rows()[0]
		s.Equal(catalogm.PageRefreshStatusFailed, row.Status)
		s.Equal(3, row.Attempts)
		s.Equal("request 1 of 1 failed: HTTP 500", *row.LastError)
		s.Equal(1, stats.gaveUp)

		s.pastBackoff(time.Hour)
		s.run(sender)
		s.Len(stub.received(), 3, "a failed fact is never sent again")
	})
	s.Contains(logs, "facts failed after their last attempt")
	s.Contains(logs, fmt.Sprintf("release:%d", row.EntityID))
}

// Every non-2xx is a failure, a 3xx included: a redirect is neither followed
// nor treated as delivery, and a 401 (what a receiver without the secret
// answers) is retried like the rest.
func (s *SenderSuite) TestNon2xxAnswersAreRetried() {
	for _, status := range []int{http.StatusFound, http.StatusUnauthorized, http.StatusNotFound} {
		s.Run(fmt.Sprint(status), func() {
			s.SetupTest()
			s.createRelease("a-record")
			s.settle()

			elsewhere := newStubReceiver(s.T(), ok())
			stub := newStubReceiver(s.T(), func(w http.ResponseWriter, r *http.Request) {
				if status == http.StatusFound {
					http.Redirect(w, r, elsewhere.server.URL+revalidatePath, status)
					return
				}
				w.WriteHeader(status)
			})
			sender := s.newSender(stub.server.URL)
			s.run(sender)

			row := s.rows()[0]
			s.Equal(catalogm.PageRefreshStatusPending, row.Status)
			s.Equal(1, row.Attempts)
			s.Equal(fmt.Sprintf("request 1 of 1 failed: HTTP %d", status), *row.LastError)
			s.Empty(elsewhere.received())
		})
	}
}

func (s *SenderSuite) TestNoAnswerInTimeIsRetried() {
	s.createRelease("a-record")
	s.settle()

	stub := newStubReceiver(s.T(), hang(s.T()))
	sender := s.newSender(stub.server.URL)
	sender.client.http.Timeout = 100 * time.Millisecond
	s.run(sender)

	row := s.rows()[0]
	s.Equal(catalogm.PageRefreshStatusPending, row.Status)
	s.Equal(1, row.Attempts)
	s.Contains(*row.LastError, "no answer within")
}

// The run stops at the first failed request: the requests before it are
// delivered, its facts are retried, and the facts of requests never tried go
// back without spending an attempt.
func (s *SenderSuite) TestAFailedRequestStopsTheRun() {
	s.exec(`INSERT INTO releases (title, slug) SELECT 'Record ' || n, 'record-' || n FROM generate_series(1, 250) n`)
	s.settle()

	var calls atomic.Int32
	stub := newStubReceiver(s.T(), func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		ok()(w, r)
	})
	sender := s.newSender(stub.server.URL)
	stats := s.run(sender)

	s.Len(stub.received(), 2)
	s.Equal(100, stats.sent)
	s.Equal(100, stats.failed)
	s.Equal(50, stats.returned)

	counts := map[string]int{}
	for _, row := range s.rows() {
		counts[fmt.Sprintf("%s/%d", row.Status, row.Attempts)]++
	}
	s.Equal(map[string]int{"done/1": 100, "pending/1": 100, "pending/0": 50}, counts)
}

// An entity whose entries straddle two requests is delivered only when both
// succeed: a failure of either request retries all of its facts.
func (s *SenderSuite) TestAnEntitySplitAcrossTwoRequestsIsDeliveredOnlyWhenBothSucceed() {
	for name, failingCall := range map[string]int32{"second request fails": 2, "first request fails": 1} {
		s.Run(name, func() {
			s.SetupTest()
			s.exec(`INSERT INTO releases (title, slug) SELECT 'Record ' || n, 'record-' || n FROM generate_series(1, 99) n`)
			split := s.createRelease("split-old")
			s.exec(`UPDATE releases SET slug = 'split-new' WHERE id = ?`, split)
			s.settle()
			// Claimed last, so its two entries (current, then former) are
			// entries 100 and 101: one in each request.
			s.exec(`UPDATE page_refresh_queue SET created_at = created_at + interval '1 second' WHERE entity_id = ?`, split)

			var calls atomic.Int32
			stub := newStubReceiver(s.T(), func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == failingCall {
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				ok()(w, r)
			})
			stats := s.run(s.newSender(stub.server.URL))

			got := stub.received()
			s.Require().Len(got, int(failingCall))
			s.Equal(entry{Type: "release", Slug: "split-new"}, got[0].body[99])

			splitStatuses := map[string]int{}
			for _, row := range s.rows() {
				if row.EntityID == split {
					splitStatuses[fmt.Sprintf("%s/%d", row.Status, row.Attempts)]++
				}
			}
			s.Equal(map[string]int{"pending/1": 2}, splitStatuses, "neither of the split entity's facts is done")
			if failingCall == 2 {
				s.Equal(99, stats.sent)
				s.Equal(2, stats.failed)
			} else {
				s.Zero(stats.sent)
				s.Equal(101, stats.failed)
			}
			s.Zero(stats.returned)
		})
	}
}

// The receiver's own skipped count, from each successful answer, is summed
// into the run's stats; the facts still finish as delivered.
func (s *SenderSuite) TestTheReceiversSkippedCountsAreSummed() {
	s.exec(`INSERT INTO releases (title, slug) SELECT 'Record ' || n, 'record-' || n FROM generate_series(1, 150) n`)
	s.settle()

	stub := newStubReceiver(s.T(), answer(http.StatusOK, `{"accepted":98,"skipped":2,"paths":98}`))
	stats := s.run(s.newSender(stub.server.URL))

	s.Len(stub.received(), 2)
	s.Equal(4, stats.receiverSkipped)
	s.Equal(150, stats.sent)
	for _, row := range s.rows() {
		s.Equal(catalogm.PageRefreshStatusDone, row.Status)
	}
}

// A shutdown during a request returns the facts without spending an attempt.
func (s *SenderSuite) TestAShutdownMidRequestRefundsTheAttempt() {
	s.createRelease("a-record")
	s.settle()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := newStubReceiver(s.T(), func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})
	sender := s.newSender(stub.server.URL)
	_, err := sender.run(ctx)

	s.NoError(err, "a shutdown is not a delivery failure")
	row := s.rows()[0]
	s.Equal(catalogm.PageRefreshStatusPending, row.Status)
	s.Zero(row.Attempts)
}

// The run's own deadline passing mid-request returns the facts untouched, like
// a shutdown, but the run reports an error so its log line and run row do not
// read as a success.
func (s *SenderSuite) TestARunThatOutlivesItsDeadlineReportsAnError() {
	s.createRelease("a-record")
	s.settle()

	stub := newStubReceiver(s.T(), hang(s.T()))
	sender := s.newSender(stub.server.URL)
	// Long enough for the claim to finish first on a slow runner; the stub
	// holds the request until the deadline ends it.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stats, err := sender.run(ctx)

	s.Require().Error(err)
	s.Contains(err.Error(), "run timed out after 0 of 1 requests")
	s.Equal(1, stats.returned)
	row := s.rows()[0]
	s.Equal(catalogm.PageRefreshStatusPending, row.Status)
	s.Zero(row.Attempts)
	s.Nil(row.LastError)
}

// A timed-out run's line is at error and still carries the oldest pending age,
// read after the run's own context has ended.
func (s *SenderSuite) TestATimedOutRunLineCarriesTheOldestPendingAge() {
	s.createRelease("a-record")
	s.settle()
	stub := newStubReceiver(s.T(), hang(s.T()))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	logs := testlog.Capture(s.T(), func() {
		newSender(s.db, testSettings(stub.server.URL), "", slog.Default()).runCycle(ctx)
	})

	s.Contains(logs, `level=ERROR msg="page refresh: run failed"`)
	s.Contains(logs, "run timed out")
	s.NotContains(logs, "oldest_pending_age=0s", "the fact returned to pending has an age")
}

func (s *SenderSuite) TestAFactStrandedInProcessingIsReclaimed() {
	s.createRelease("a-record")
	s.exec(`UPDATE page_refresh_queue SET status = 'processing', attempts = 1,
	        updated_at = NOW() - make_interval(secs => ?)`, (staleReclaim + time.Minute).Seconds())

	stub, sender := s.okSender()
	s.run(sender)

	s.Equal(catalogm.PageRefreshStatusPending, s.rows()[0].Status)

	s.settle()
	s.pastBackoff(retryBackoff + time.Minute)
	s.run(sender)
	s.Equal(catalogm.PageRefreshStatusDone, s.rows()[0].Status)
	s.Len(stub.received(), 1)
}

// A fact stranded in processing after its last attempt is failed, not retried.
func (s *SenderSuite) TestAFactStrandedOnItsLastAttemptIsFailed() {
	s.createRelease("a-record")
	s.exec(`UPDATE page_refresh_queue SET status = 'processing', attempts = max_attempts,
	        updated_at = NOW() - make_interval(secs => ?)`, (staleReclaim + time.Minute).Seconds())

	stub, sender := s.okSender()
	s.run(sender)

	row := s.rows()[0]
	s.Equal(catalogm.PageRefreshStatusFailed, row.Status)
	s.Equal(reasonStranded, *row.LastError)
	s.Empty(stub.received())
}

// ──────────────────────────────────────────────
// Bounds, standing down, logs
// ──────────────────────────────────────────────

func (s *SenderSuite) TestOldFactsExpireUnsentAndFinishedFactsArePruned() {
	s.createRelease("a-record")
	s.exec(`UPDATE page_refresh_queue SET created_at = NOW() - make_interval(secs => ?)`, (maxFactAge + time.Hour).Seconds())

	stub, sender := s.okSender()
	stats := s.run(sender)

	s.Empty(stub.received())
	s.EqualValues(1, stats.expired)
	row := s.rows()[0]
	s.Equal(catalogm.PageRefreshStatusFailed, row.Status)
	s.Equal(reasonExpired, *row.LastError)

	s.exec(`UPDATE page_refresh_queue SET updated_at = NOW() - make_interval(secs => ?)`, (retention - time.Hour).Seconds())
	s.run(sender)
	s.Len(s.rows(), 1, "kept until the retention passes")

	s.exec(`UPDATE page_refresh_queue SET updated_at = NOW() - make_interval(secs => ?)`, (retention + time.Hour).Seconds())
	stats = s.run(sender)
	s.Empty(s.rows())
	s.EqualValues(1, stats.pruned)
}

// A sender without usable settings sends nothing, and still expires and
// prunes so the queue stays bounded.
func (s *SenderSuite) TestAStandingDownSenderSendsNothingButKeepsTheQueueBounded() {
	s.createRelease("fresh")
	s.createRelease("old")
	s.createRelease("finished")
	s.settle()
	s.exec(`UPDATE page_refresh_queue SET created_at = NOW() - make_interval(secs => ?)
	        WHERE entity_id = (SELECT id FROM releases WHERE slug = 'old')`, (maxFactAge + time.Hour).Seconds())
	s.exec(`UPDATE page_refresh_queue SET status = 'done', updated_at = NOW() - make_interval(secs => ?)
	        WHERE entity_id = (SELECT id FROM releases WHERE slug = 'finished')`, (retention + time.Hour).Seconds())

	sender := newSender(s.db, settings{}, SecretEnvVar+" is not set", slog.New(slog.DiscardHandler))
	stats, err := sender.run(context.Background())

	s.NoError(err)
	s.Zero(stats.claimed)
	s.EqualValues(1, stats.expired)
	s.EqualValues(1, stats.pruned)
	statuses := map[string]int{}
	for _, row := range s.rows() {
		statuses[row.Status]++
	}
	s.Equal(map[string]int{"pending": 1, "failed": 1}, statuses)
}

// Neither secret reaches a log line, whether the run delivers or fails.
func (s *SenderSuite) TestNoSecretReachesTheLogs() {
	for name, status := range map[string]int{"delivered": http.StatusOK, "failed": http.StatusInternalServerError} {
		s.Run(name, func() {
			s.SetupTest()
			s.createRelease("a-record")
			s.settle()

			stub := newStubReceiver(s.T(), answer(status, `{}`))
			cfg := testSettings(stub.server.URL)
			cfg.bypass = testBypass

			logs := testlog.Capture(s.T(), func() {
				sender := newSender(s.db, cfg, "", slog.Default())
				sender.Start(context.Background())
				sender.runCycle(context.Background())
				sender.Stop()
			})

			s.Contains(logs, "page refresh sender started", "the capture saw the sender's logger")
			s.Contains(logs, "page refresh: run", "the capture saw the run line")
			s.Contains(logs, "claimed=1")
			s.NotContains(logs, testSecret)
			s.NotContains(logs, testBypass)
			s.Equal(testSecret, stub.received()[0].headers.Get(secretHeader), "the secret was sent")
		})
	}
}

func (s *SenderSuite) TestTheStandingDownLineNamesTheReasonOnce() {
	logs := testlog.Capture(s.T(), func() {
		sender := newSender(s.db, settings{}, SecretEnvVar+" is shorter than 32 characters", slog.Default())
		sender.Start(context.Background())
		sender.Stop()
	})

	s.Equal(1, strings.Count(logs, "page refresh sender standing down"))
	s.Contains(logs, "PAGE_REFRESH_SECRET is shorter than 32 characters")
}

// After the startup warning, the run line is what shows a sender standing
// down: at info while a fact waits, with standing_down=true.
func (s *SenderSuite) TestAStandingDownSendersRunLineSaysSo() {
	s.createRelease("a-record")
	s.settle()

	logs := testlog.Capture(s.T(), func() {
		newSender(s.db, settings{}, TargetURLEnvVar+" is not set", slog.Default()).runCycle(context.Background())
	})

	s.Contains(logs, `level=INFO msg="page refresh: run complete"`)
	s.Contains(logs, "standing_down=true")
	s.Equal(catalogm.PageRefreshStatusPending, s.rows()[0].Status)
}

// A run that claims nothing still logs at info while a fact is pending, here
// one waiting out its backoff, and carries that fact's age.
func (s *SenderSuite) TestARunWithAPendingFactLogsAtInfoWithItsAge() {
	s.exec(`INSERT INTO page_refresh_queue (entity_type, entity_id, attempts, created_at, updated_at)
	        VALUES ('release', 1, 1, NOW() - interval '10 minutes', NOW())`)
	stub, _ := s.okSender()

	logs := testlog.Capture(s.T(), func() {
		newSender(s.db, testSettings(stub.server.URL), "", slog.Default()).runCycle(context.Background())
	})

	s.Contains(logs, `level=INFO msg="page refresh: run complete"`)
	s.Contains(logs, "claimed=0")
	s.Contains(logs, "standing_down=false")
	// The run's own queries take a moment, so the age is 10m plus a few
	// seconds at most.
	age := regexp.MustCompile(`oldest_pending_age=10m(\d+)s`).FindStringSubmatch(logs)
	s.Require().NotNil(age, "the run line carries the fact's age")
	extra, err := strconv.Atoi(age[1])
	s.Require().NoError(err)
	s.LessOrEqual(extra, 5)
	s.Empty(stub.received())
}

// Only a run over an empty queue that changed nothing logs at debug.
func (s *SenderSuite) TestARunOverAnEmptyQueueLogsAtDebug() {
	stub, _ := s.okSender()

	logs := testlog.Capture(s.T(), func() {
		newSender(s.db, testSettings(stub.server.URL), "", slog.Default()).runCycle(context.Background())
	})

	s.Contains(logs, `level=DEBUG msg="page refresh: run complete"`)
	s.Contains(logs, "oldest_pending_age=0s")
	s.NotContains(logs, "level=INFO")
}

// With the process run store installed, the started loop sends at boot rather
// than after a catch-up slot, and records the run row that overdue alerting
// reads.
func (s *SenderSuite) TestTheStartedLoopSendsAtBootAndRecordsItsRun() {
	previous := shared.DefaultRunStore()
	shared.SetDefaultRunStore(shared.NewGormRunStore(s.db))
	s.T().Cleanup(func() { shared.SetDefaultRunStore(previous) })
	s.exec(`DELETE FROM background_service_runs WHERE name = ?`, LoopName)

	s.createRelease("boot-record")
	s.settle()
	stub, sender := s.okSender()

	completedRuns := func() int64 {
		var n int64
		s.Require().NoError(s.db.Raw(
			`SELECT COALESCE(MAX(run_count), 0) FROM background_service_runs
			 WHERE name = ? AND last_completed_at IS NOT NULL`, LoopName,
		).Scan(&n).Error)
		return n
	}

	sender.Start(context.Background())
	deadline := time.Now().Add(10 * time.Second)
	for completedRuns() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	sender.Stop()

	s.Equal(int64(1), completedRuns(), "one boot cycle, well inside the 30s interval")
	s.Equal([]entry{{Type: "release", Slug: "boot-record"}}, sentEntries(stub))
}
