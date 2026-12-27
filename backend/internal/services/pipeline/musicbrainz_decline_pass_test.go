package pipeline_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/mbadapter"
	"psychic-homily-backend/internal/services/pipeline"
	"psychic-homily-backend/internal/testutil"
)

// fakeMBRelsServer answers artist-rels lookups at /artist/{mbid} from rels,
// declining with 503 every request for which decline(n) is true (n counts
// requests from 1), and answering 404 for an mbid in notFound. It records when
// each request arrived and which mbid it asked for.
type fakeMBRelsServer struct {
	server     *httptest.Server
	mu         sync.Mutex
	times      []time.Time
	mbids      []string
	notFound   map[string]bool
	decline    func(n int) bool
	retryAfter string
	rels       map[string]string
}

func newFakeMBRelsServer(t *testing.T, rels map[string]string, decline func(n int) bool) *fakeMBRelsServer {
	t.Helper()
	f := &fakeMBRelsServer{decline: decline, rels: rels}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mbid := strings.TrimPrefix(r.URL.Path, "/artist/")
		f.mu.Lock()
		f.times = append(f.times, time.Now())
		f.mbids = append(f.mbids, mbid)
		declined := f.decline(len(f.times))
		retryAfter := f.retryAfter
		notFound := f.notFound[mbid]
		f.mu.Unlock()
		if declined {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.Header().Set("X-RateLimit-Limit", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("The MusicBrainz web server is currently busy. Please try again later."))
			return
		}
		if notFound {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"Not Found"}`))
			return
		}
		body, ok := f.rels[mbid]
		if !ok {
			body = `{"relations":[]}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeMBRelsServer) requests() []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Time(nil), f.times...)
}

// requestedMBIDs returns the mbid of every request, in arrival order, and
// forgets them.
func (f *fakeMBRelsServer) requestedMBIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.mbids
	f.mbids = nil
	return out
}

// setNotFound makes the server answer 404 for each of mbids.
func (f *fakeMBRelsServer) setNotFound(mbids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notFound = map[string]bool{}
	for _, m := range mbids {
		f.notFound[m] = true
	}
}

func (f *fakeMBRelsServer) set(decline func(n int) bool, retryAfter string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decline = decline
	f.retryAfter = retryAfter
}

// syncBuffer is a log sink safe for concurrent writers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// lines returns the logged lines containing every substr.
func (b *syncBuffer) lines(substrs ...string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, line := range strings.Split(b.buf.String(), "\n") {
		matches := line != ""
		for _, s := range substrs {
			matches = matches && strings.Contains(line, s)
		}
		if matches {
			out = append(out, line)
		}
	}
	return out
}

// passWarns returns the WARN lines the artist-rels pass logged.
func passWarns(logs *syncBuffer) []string {
	return logs.lines("level=WARN", "musicbrainz artist-rels")
}

// captureSlog sends the default slog logger to a buffer for the test.
func captureSlog(t *testing.T) *syncBuffer {
	t.Helper()
	logs := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return logs
}

func memberOf(peer string) string {
	return fmt.Sprintf(`{"relations":[{"type":"member of band","direction":"forward","artist":{"id":%q,"name":"peer","type":"Group"}}]}`, peer)
}

type passFixture struct {
	db  *gorm.DB
	ids map[string]uint
}

// seed creates one artist per mbid and a stale auto-derived member_of edge
// between the first and last, which no lookup returns.
func (p *passFixture) seed(t *testing.T, mbids []string) {
	t.Helper()
	sqlDB, err := p.db.DB()
	require.NoError(t, err)
	_, err = sqlDB.Exec("DELETE FROM artist_relationships")
	require.NoError(t, err)
	_, err = sqlDB.Exec("DELETE FROM artists")
	require.NoError(t, err)

	p.ids = map[string]uint{}
	for _, mbid := range mbids {
		slug := fmt.Sprintf("%s-%d", mbid, time.Now().UnixNano())
		id := mbid
		a := &catalogm.Artist{Name: mbid, Slug: &slug, MusicBrainzArtistID: &id}
		require.NoError(t, p.db.Create(a).Error)
		p.ids[mbid] = a.ID
	}
	src, tgt := catalogm.CanonicalOrder(p.ids[mbids[0]], p.ids[mbids[len(mbids)-1]])
	require.NoError(t, p.db.Create(&catalogm.ArtistRelationship{
		SourceArtistID: src, TargetArtistID: tgt,
		RelationshipType: catalogm.RelationshipTypeMemberOf,
		Score:            1.0, AutoDerived: true,
		CreatedAt: time.Now().Add(-time.Hour), UpdatedAt: time.Now().Add(-time.Hour),
	}).Error)
}

func (p *passFixture) staleEdgeKept(t *testing.T, first, last string) bool {
	t.Helper()
	src, tgt := catalogm.CanonicalOrder(p.ids[first], p.ids[last])
	var n int64
	require.NoError(t, p.db.Model(&catalogm.ArtistRelationship{}).
		Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?", src, tgt, catalogm.RelationshipTypeMemberOf).
		Count(&n).Error)
	return n == 1
}

// newPassService wires the real adapter over mb, as the container does.
func newPassService(db *gorm.DB, mb *pipeline.MusicBrainzClient) *catalog.ArtistRelationshipService {
	svc := catalog.NewArtistRelationshipService(db)
	svc.SetArtistRelsClient(mbadapter.NewArtistRelsAdapter(mb))
	return svc
}

// runPass derives artist-rels through the real client, adapter and pass.
func runPass(t *testing.T, db *gorm.DB, mb *pipeline.MusicBrainzClient) passOutcome {
	t.Helper()
	svc := newPassService(db, mb)
	start := time.Now()
	result, err := svc.DeriveMusicBrainzArtistRels(context.Background())
	require.NoError(t, err)
	return passOutcome{result: result, took: time.Since(start)}
}

type passOutcome struct {
	result contracts.MusicBrainzArtistRelsResult
	took   time.Duration
}

// TestDeclineBackoff_NightlyPass drives the real MusicBrainz client, the real
// adapter and the real deriveMusicBrainzArtistRels against a fake MusicBrainz.
func TestDeclineBackoff_NightlyPass(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	tdb := testutil.SetupTestPostgres(t)
	t.Cleanup(tdb.Cleanup)
	p := &passFixture{db: tdb.DB}

	t.Run("declines the first three requests, then recovers and reconciles", func(t *testing.T) {
		logs := captureSlog(t)
		p.seed(t, []string{"mbid-a", "mbid-b", "mbid-c"})
		fake := newFakeMBRelsServer(t, map[string]string{
			"mbid-a": memberOf("mbid-b"),
			"mbid-b": memberOf("mbid-a"),
		}, func(n int) bool { return n <= 3 })
		base := 50 * time.Millisecond
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, base, time.Second, 11, 3)

		out := runPass(t, p.db, mb)
		r := out.result

		arrivals := fake.requests()
		require.Len(t, arrivals, 6, "three declined attempts, then one request per artist")
		for i := 1; i <= 3; i++ {
			gap := arrivals[i].Sub(arrivals[i-1])
			t.Logf("request %d left %v after request %d (pause %v)", i+1, gap.Round(time.Millisecond), i, base<<(i-1))
			assert.GreaterOrEqual(t, gap, base<<(i-1))
		}
		t.Logf("result: lookups_failed=%d lookups_declined_recovered=%d lookup_retries=%d lookups_gave_up=%d backoff_wait=%v took=%v",
			r.LookupsFailed, r.LookupsDeclinedRecovered, r.LookupRetries, r.LookupsGaveUp, r.BackoffWait.Round(time.Millisecond), out.took.Round(time.Millisecond))
		assert.Equal(t, 0, r.LookupsFailed)
		assert.Equal(t, 1, r.LookupsDeclinedRecovered)
		assert.Equal(t, 3, r.LookupRetries)
		// Each wait starts just after its pause began, so allow a little less.
		assert.GreaterOrEqual(t, r.BackoffWait, 7*base-10*time.Millisecond)
		assert.False(t, p.staleEdgeKept(t, "mbid-a", "mbid-c"), "the stale reconcile ran and removed the stale edge")

		samples := logs.lines("decline sample")
		require.Len(t, samples, 1, "one decline sample line per pass")
		t.Logf("log: %s", samples[0])
		assert.Contains(t, samples[0], "status=503")
		assert.Contains(t, samples[0], "X-Ratelimit-Limit=1")
		assert.Contains(t, samples[0], "currently busy")
		assert.Empty(t, passWarns(logs), "a pass that recovered logs no WARN")
	})

	t.Run("always declines: gives up, stops early, skips the reconcile", func(t *testing.T) {
		logs := captureSlog(t)
		mbids := []string{"mbid-1", "mbid-2", "mbid-3", "mbid-4", "mbid-5", "mbid-6", "mbid-7", "mbid-8"}
		p.seed(t, mbids)
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return true })
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, time.Millisecond, 4*time.Millisecond, 2, 3)

		out := runPass(t, p.db, mb)
		r := out.result

		t.Logf("result: requests=%d lookups_failed=%d lookups_gave_up=%d lookups_not_attempted=%d took=%v",
			len(fake.requests()), r.LookupsFailed, r.LookupsGaveUp, r.LookupsNotAttempted, out.took.Round(time.Millisecond))
		assert.Len(t, fake.requests(), 3*3+1, "three lookups of three attempts, then one suspended attempt")
		assert.Equal(t, 4, r.LookupsFailed)
		assert.Equal(t, 4, r.LookupsGaveUp)
		assert.Equal(t, 4, r.LookupsNotAttempted)
		assert.Less(t, out.took, 5*time.Second)
		assert.True(t, p.staleEdgeKept(t, "mbid-1", "mbid-8"), "no stale reconcile after failed lookups")

		warns := passWarns(logs)
		require.Len(t, warns, 1, "one WARN per pass, none per artist")
		t.Logf("log: %s", warns[0])
		assert.Contains(t, warns[0], "stopped_early=true")
		assert.Contains(t, warns[0], "lookups_not_attempted=4")
		assert.Contains(t, warns[0], `last_retry_after="none sent"`)
	})

	t.Run("random declines at 40% never stop the pass", func(t *testing.T) {
		mbids := make([]string, 60)
		for i := range mbids {
			mbids[i] = fmt.Sprintf("mbid-r%02d", i)
		}
		p.seed(t, mbids)
		rnd := rand.New(rand.NewSource(2868))
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return rnd.Float64() < 0.4 })
		mb := pipeline.NewMusicBrainzClientForTest(fake.server.URL, 0, time.Microsecond, 2*time.Microsecond, 11, 3)

		r := runPass(t, p.db, mb).result

		t.Logf("result: requests=%d lookups_failed=%d lookups_declined_recovered=%d lookup_retries=%d",
			len(fake.requests()), r.LookupsFailed, r.LookupsDeclinedRecovered, r.LookupRetries)
		assert.Greater(t, r.LookupRetries, 10, "the fake declined a real share")
		assert.Equal(t, 0, r.LookupsFailed)
		assert.Equal(t, 0, r.LookupsNotAttempted)
		assert.False(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "the stale reconcile ran")
	})

	t.Run("a pass that stopped early does not stop the next pass", func(t *testing.T) {
		logs := captureSlog(t)
		mbids := []string{"mbid-n1", "mbid-n2", "mbid-n3", "mbid-n4", "mbid-n5", "mbid-n6"}
		p.seed(t, mbids)
		fake := newFakeMBRelsServer(t, nil, func(int) bool { return true })
		fake.set(func(int) bool { return true }, "0")
		svc := newPassService(p.db, pipeline.NewMusicBrainzClientForTest(fake.server.URL, time.Millisecond, time.Millisecond, 4*time.Millisecond, 2, 3))

		first, err := svc.DeriveMusicBrainzArtistRels(context.Background())
		require.NoError(t, err)
		assert.Equal(t, 2, first.LookupsNotAttempted, "the first pass stopped early")
		warns := passWarns(logs)
		require.Len(t, warns, 1)
		assert.Contains(t, warns[0], "last_retry_after=0")
		samples := logs.lines("decline sample")
		require.Len(t, samples, 1)
		assert.Contains(t, samples[0], "status=503")
		assert.Contains(t, samples[0], "retry_after=0")

		declinedOnce := false
		fake.set(func(int) bool {
			if declinedOnce {
				return false
			}
			declinedOnce = true
			return true
		}, "")
		second, err := svc.DeriveMusicBrainzArtistRels(context.Background())
		require.NoError(t, err)
		assert.Equal(t, 0, second.LookupsFailed, "the next pass retries its first decline")
		assert.Equal(t, 0, second.LookupsNotAttempted)
		assert.Equal(t, 1, second.LookupsDeclinedRecovered)
		assert.False(t, p.staleEdgeKept(t, mbids[0], mbids[len(mbids)-1]), "the stale reconcile ran")
	})
}
