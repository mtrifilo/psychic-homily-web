package pagerefresh

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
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

func (s *SenderSuite) newSender(serverURL string) (*Sender, *syncBuffer) {
	buf := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return newSender(s.db, testSettings(serverURL), "", logger), buf
}

// syncBuffer lets the sender's logger and the test share a buffer.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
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

func sortedEntries(entries []entry) []entry {
	out := append([]entry(nil), entries...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Slug < out[j].Slug
	})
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
	s.run(sender)

	s.Equal([]entry{{Type: "artist", Slug: "a-band"}, {Type: "release", Slug: "a-record"}}, sortedEntries(sentEntries(stub)))
}

// KNOWN GAP, pinned on purpose: see TestEntriesFor_KnownGap_NameChangeThatKeepsTheSlugIsAPlainEntry.
func (s *SenderSuite) TestKnownGap_ArtistNameChangeThatKeepsTheSlugIsAPlainEntry() {
	slug := "the-band"
	id := s.createArtist(&slug)
	s.clearFacts()
	s.exec(`UPDATE artists SET name = 'THE BAND' WHERE id = ?`, id)
	s.settle()

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
	s.run(sender)

	s.Equal([]entry{{Type: "artist", Slug: "the-band", Renamed: false}}, sentEntries(stub))
}

func (s *SenderSuite) TestDeletedRelease_SendsOnlyItsFormerSlug() {
	id := s.createRelease("gone-record")
	s.clearFacts()
	s.exec(`DELETE FROM releases WHERE id = ?`, id)
	s.settle()

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
	s.run(sender)

	s.Equal([]entry{{Type: "release", Slug: "gone-record"}}, sentEntries(stub))
}

// A release deleted between its write and the send has no current slug; only
// the slug a fact carries is sent.
func (s *SenderSuite) TestReleaseDeletedBeforeTheSend_SendsWhatTheFactsCarry() {
	id := s.createRelease("short-lived")
	s.exec(`DELETE FROM releases WHERE id = ?`, id)
	s.settle()

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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
	sender, logs := s.newSender(stub.server.URL)

	_, err := sender.run(context.Background())
	s.Error(err)
	row := s.rows()[0]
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
	s.Contains(logs.String(), "facts failed after their last attempt")
	s.Contains(logs.String(), fmt.Sprintf("release:%d", row.EntityID))

	s.pastBackoff(time.Hour)
	s.run(sender)
	s.Len(stub.received(), 3, "a failed fact is never sent again")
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
			sender, _ := s.newSender(stub.server.URL)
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

	release := make(chan struct{})
	defer close(release)
	stub := newStubReceiver(s.T(), func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	sender, _ := s.newSender(stub.server.URL)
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
	sender, _ := s.newSender(stub.server.URL)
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
	sender, _ := s.newSender(stub.server.URL)
	_, err := sender.run(ctx)

	s.NoError(err, "a shutdown is not a delivery failure")
	row := s.rows()[0]
	s.Equal(catalogm.PageRefreshStatusPending, row.Status)
	s.Zero(row.Attempts)
}

func (s *SenderSuite) TestAFactStrandedInProcessingIsReclaimed() {
	s.createRelease("a-record")
	s.exec(`UPDATE page_refresh_queue SET status = 'processing', attempts = 1,
	        updated_at = NOW() - make_interval(secs => ?)`, (staleReclaim + time.Minute).Seconds())

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
	s.run(sender)

	s.Equal(catalogm.PageRefreshStatusPending, s.rows()[0].Status)

	s.settle()
	s.pastBackoff(retryBackoff + time.Minute)
	s.run(sender)
	s.Equal(catalogm.PageRefreshStatusDone, s.rows()[0].Status)
	s.Len(stub.received(), 1)
}

// ──────────────────────────────────────────────
// Bounds, standing down, logs
// ──────────────────────────────────────────────

func (s *SenderSuite) TestOldFactsExpireUnsentAndFinishedFactsArePruned() {
	s.createRelease("a-record")
	s.exec(`UPDATE page_refresh_queue SET created_at = NOW() - make_interval(secs => ?)`, (maxFactAge + time.Hour).Seconds())

	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)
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

	var buf syncBuffer
	sender := newSender(s.db, settings{}, SecretEnvVar+" is not set",
		slog.New(slog.NewTextHandler(&buf, nil)))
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
			var buf syncBuffer
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			cfg := testSettings(stub.server.URL)
			cfg.bypass = testBypass
			sender := newSender(s.db, cfg, "", logger)

			sender.Start(context.Background())
			sender.runCycle(context.Background())
			sender.Stop()

			logs := buf.String()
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
	var buf syncBuffer
	sender := newSender(s.db, settings{}, SecretEnvVar+" is shorter than 32 characters",
		slog.New(slog.NewTextHandler(&buf, nil)))
	sender.Start(context.Background())
	sender.Stop()

	logs := buf.String()
	s.Equal(1, strings.Count(logs, "page refresh sender standing down"))
	s.Contains(logs, "PAGE_REFRESH_SECRET is shorter than 32 characters")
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
	stub := newStubReceiver(s.T(), ok())
	sender, _ := s.newSender(stub.server.URL)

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
