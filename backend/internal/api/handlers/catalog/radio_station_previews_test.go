package catalog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/services/contracts"
)

// readMisbehaviour makes one station's read slow, failing or panicking. A
// station with no entry answers from the fixture.
type readMisbehaviour struct {
	block <-chan struct{} // wait for this before answering
	err   error           // answer with this error
	panic bool            // panic instead of answering
}

func (m readMisbehaviour) apply() error {
	if m.block != nil {
		<-m.block
	}
	if m.panic {
		panic("nil map")
	}
	return m.err
}

// fakeStationPreviewReader answers the three home stations from a fixture,
// except where a misbehaviour map names the slug (resolve) or station ID
// (episodes, now playing).
type fakeStationPreviewReader struct {
	resolveBy    map[string]readMisbehaviour
	episodesBy   map[uint]readMisbehaviour
	nowPlayingBy map[uint]readMisbehaviour
	calls        atomic.Int32
}

// homeStationIDs is read-only: abandoned reads from earlier tests may still
// read it.
var homeStationIDs = map[string]uint{"kexp": 1, "wfmu": 2, "nts-radio": 3, "empty-station": emptyStationID}

func (f *fakeStationPreviewReader) ResolveStationIDBySlug(slug string) (uint, error) {
	f.calls.Add(1)
	if err := f.resolveBy[slug].apply(); err != nil {
		return 0, err
	}
	if id, ok := homeStationIDs[slug]; ok {
		return id, nil
	}
	return 0, apperrors.ErrRadioStationNotFound(0)
}

func (f *fakeStationPreviewReader) GetStationEpisodes(stationID uint, limit, offset int) ([]*contracts.RadioStationEpisodeRow, int64, error) {
	f.calls.Add(1)
	if limit != 1 || offset != 0 {
		return nil, 0, fmt.Errorf("episodes read with limit %d offset %d, want 1 and 0", limit, offset)
	}
	if err := f.episodesBy[stationID].apply(); err != nil {
		return nil, 0, err
	}
	if stationID == emptyStationID {
		return []*contracts.RadioStationEpisodeRow{}, 0, nil
	}
	return []*contracts.RadioStationEpisodeRow{{ID: stationID * 100, StationID: stationID}}, 40, nil
}

func (f *fakeStationPreviewReader) GetStationNowPlaying(stationID uint) (*contracts.RadioNowPlayingResponse, error) {
	f.calls.Add(1)
	if err := f.nowPlayingBy[stationID].apply(); err != nil {
		return nil, err
	}
	return &contracts.RadioNowPlayingResponse{Source: contracts.NowPlayingSourceLive, OnAir: stationID != 2}, nil
}

// emptyStationID is a station with no aired episodes.
const emptyStationID = 9

func newPreviewsHandler(reader *fakeStationPreviewReader, budget time.Duration) *RadioStationPreviewsHandler {
	h := NewRadioStationPreviewsHandler(reader)
	h.waitBudget = budget
	return h
}

func getPreviews(t *testing.T, h *RadioStationPreviewsHandler, slugs string) []RadioStationPreview {
	t.Helper()
	resp, err := h.GetRadioStationPreviewsHandler(context.Background(), &GetRadioStationPreviewsRequest{Slugs: slugs})
	if err != nil {
		t.Fatalf("GetRadioStationPreviewsHandler(%q): unexpected error %v", slugs, err)
	}
	return resp.Body.Stations
}

// blockUntilTestEnds returns a channel a slow read waits on, released when the
// test ends so the abandoned goroutine finishes.
func blockUntilTestEnds(t *testing.T) <-chan struct{} {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return release
}

// assertHealthyHalves checks each named half read from the fixture.
func assertHealthyHalves(t *testing.T, got RadioStationPreview, episode, nowPlaying bool) {
	t.Helper()
	id := homeStationIDs[got.Slug]
	if got.Status != stationPreviewStatusOK {
		t.Errorf("%s: status = %q, want ok", got.Slug, got.Status)
	}
	if episode && (got.LatestEpisodeStatus != stationPreviewStatusOK || got.LatestEpisode == nil || got.LatestEpisode.ID != id*100) {
		t.Errorf("%s: latest episode = %q %+v, want ok with episode %d", got.Slug, got.LatestEpisodeStatus, got.LatestEpisode, id*100)
	}
	if nowPlaying && (got.NowPlayingStatus != stationPreviewStatusOK || got.NowPlaying == nil || got.NowPlaying.OnAir != (id != 2)) {
		t.Errorf("%s: now playing = %q %+v, want ok with on_air %v", got.Slug, got.NowPlayingStatus, got.NowPlaying, id != 2)
	}
}

func assertHealthy(t *testing.T, got RadioStationPreview, slug string) {
	t.Helper()
	if got.Slug != slug {
		t.Errorf("slug = %q, want %q", got.Slug, slug)
	}
	assertHealthyHalves(t, got, true, true)
}

// assertStationFailed checks a station that failed as a whole: the station and
// both halves carry status, and neither half carries data.
func assertStationFailed(t *testing.T, got RadioStationPreview, slug, status string) {
	t.Helper()
	if got.Slug != slug || got.Status != status || got.LatestEpisodeStatus != status || got.NowPlayingStatus != status {
		t.Errorf("%s: statuses = %q/%q/%q, want %s throughout", slug, got.Status, got.LatestEpisodeStatus, got.NowPlayingStatus, status)
	}
	if got.LatestEpisode != nil || got.NowPlaying != nil {
		t.Errorf("%s: a failed station carries data: %+v", slug, got)
	}
}

func TestStationPreviews_ThreeStations(t *testing.T) {
	got := getPreviews(t, newPreviewsHandler(&fakeStationPreviewReader{}, time.Second), " kexp , wfmu,nts-radio ")
	if len(got) != 3 {
		t.Fatalf("got %d stations, want 3", len(got))
	}
	for i, slug := range []string{"kexp", "wfmu", "nts-radio"} {
		assertHealthy(t, got[i], slug)
	}
}

func TestStationPreviews_EmptyStationIsOKWithNoEpisode(t *testing.T) {
	got := getPreviews(t, newPreviewsHandler(&fakeStationPreviewReader{}, time.Second), "empty-station")
	if got[0].LatestEpisodeStatus != stationPreviewStatusOK || got[0].LatestEpisode != nil {
		t.Errorf("latest episode = %q %+v, want ok with no episode", got[0].LatestEpisodeStatus, got[0].LatestEpisode)
	}
}

func TestStationPreviews_SlugListIsCappedAndChecked(t *testing.T) {
	cases := map[string]string{
		"more than the cap": "kexp,wfmu,nts-radio,wfmu-drummer",
		"empty item":        "kexp,,wfmu",
		"trailing comma":    "kexp,",
		"blank item":        "kexp, ,wfmu",
		"repeated slug":     "kexp,wfmu,kexp",
		"repeat after trim": "kexp, kexp",
		"slug too long":     strings.Repeat("a", maxStationPreviewSlugLength+1),
		"invalid utf-8":     "kexp,\xff",
		"nul byte":          "ke\x00xp",
		"control character": "kexp\nwfmu",
	}
	for name, slugs := range cases {
		t.Run(name, func(t *testing.T) {
			reader := &fakeStationPreviewReader{}
			_, err := newPreviewsHandler(reader, time.Second).GetRadioStationPreviewsHandler(context.Background(), &GetRadioStationPreviewsRequest{Slugs: slugs})
			testhelpers.AssertHumaError(t, err, 422)
			if n := reader.calls.Load(); n != 0 {
				t.Errorf("a refused list still made %d reads", n)
			}
		})
	}
}

func TestStationPreviews_UnknownSlugAnswersPerStation(t *testing.T) {
	got := getPreviews(t, newPreviewsHandler(&fakeStationPreviewReader{}, time.Second), "kexp,no-such-station,nts-radio")
	assertHealthy(t, got[0], "kexp")
	assertStationFailed(t, got[1], "no-such-station", stationPreviewStatusNotFound)
	assertHealthy(t, got[2], "nts-radio")
}

// A numeric slug is looked up as a slug, never parsed as a station ID.
func TestStationPreviews_NumericSlugIsNotAnID(t *testing.T) {
	got := getPreviews(t, newPreviewsHandler(&fakeStationPreviewReader{}, time.Second), "1")
	assertStationFailed(t, got[0], "1", stationPreviewStatusNotFound)
}

func TestStationPreviews_OneFailingStation(t *testing.T) {
	reader := &fakeStationPreviewReader{nowPlayingBy: map[uint]readMisbehaviour{2: {err: errors.New("db down")}}}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "kexp,wfmu,nts-radio")

	assertHealthy(t, got[0], "kexp")
	assertHealthy(t, got[2], "nts-radio")
	assertHealthyHalves(t, got[1], true, false)
	if got[1].NowPlayingStatus != stationPreviewStatusError || got[1].NowPlaying != nil {
		t.Errorf("failing now playing = %q %+v, want error with no payload", got[1].NowPlayingStatus, got[1].NowPlaying)
	}
}

func TestStationPreviews_StationLookupFailure(t *testing.T) {
	reader := &fakeStationPreviewReader{resolveBy: map[string]readMisbehaviour{"wfmu": {err: errors.New("connection refused")}}}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "kexp,wfmu,nts-radio")

	assertHealthy(t, got[0], "kexp")
	assertStationFailed(t, got[1], "wfmu", stationPreviewStatusError)
	assertHealthy(t, got[2], "nts-radio")
}

// A panicking read answers "error" at once, without waiting out the bound.
func TestStationPreviews_PanickingReadIsAnError(t *testing.T) {
	reader := &fakeStationPreviewReader{episodesBy: map[uint]readMisbehaviour{3: {panic: true}}}
	start := time.Now()
	got := getPreviews(t, newPreviewsHandler(reader, time.Minute), "kexp,nts-radio")
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("a panicking read took %v to answer", elapsed)
	}

	assertHealthy(t, got[0], "kexp")
	assertHealthyHalves(t, got[1], false, true)
	if got[1].LatestEpisodeStatus != stationPreviewStatusError || got[1].LatestEpisode != nil {
		t.Errorf("panicking episodes read = %q %+v, want error with no episode", got[1].LatestEpisodeStatus, got[1].LatestEpisode)
	}
}

// A provider that never answers within the bound holds neither the request
// nor the other stations past the wait budget.
func TestStationPreviews_OneSlowStationIsBounded(t *testing.T) {
	reader := &fakeStationPreviewReader{nowPlayingBy: map[uint]readMisbehaviour{1: {block: blockUntilTestEnds(t)}}}
	const budget = 50 * time.Millisecond
	start := time.Now()
	got := getPreviews(t, newPreviewsHandler(reader, budget), "kexp,wfmu,nts-radio")
	elapsed := time.Since(start)

	if elapsed > 2*time.Second {
		t.Fatalf("request took %v with a %v budget; the slow station held it", elapsed, budget)
	}
	if elapsed < budget {
		t.Errorf("request returned after %v, before the %v budget; the slow read was not waited for", elapsed, budget)
	}
	assertHealthy(t, got[1], "wfmu")
	assertHealthy(t, got[2], "nts-radio")
	assertHealthyHalves(t, got[0], true, false)
	if got[0].NowPlayingStatus != stationPreviewStatusTimeout || got[0].NowPlaying != nil {
		t.Errorf("slow now playing = %q %+v, want timeout with no payload", got[0].NowPlayingStatus, got[0].NowPlaying)
	}
}

// The half awaited second finished long before the first half used up the
// budget; it must still answer ok, never lose a race against the deadline.
func TestStationPreviews_FinishedHalfIsNotReportedAsTimedOut(t *testing.T) {
	for i := 0; i < 20; i++ {
		reader := &fakeStationPreviewReader{episodesBy: map[uint]readMisbehaviour{1: {block: blockUntilTestEnds(t)}}}
		got := getPreviews(t, newPreviewsHandler(reader, 20*time.Millisecond), "kexp")
		if got[0].LatestEpisodeStatus != stationPreviewStatusTimeout {
			t.Fatalf("run %d: slow episode half = %q, want timeout", i, got[0].LatestEpisodeStatus)
		}
		assertHealthyHalves(t, got[0], false, true)
	}
}

func TestStationPreviews_SlowStationLookupIsBounded(t *testing.T) {
	reader := &fakeStationPreviewReader{resolveBy: map[string]readMisbehaviour{"nts-radio": {block: blockUntilTestEnds(t)}}}
	got := getPreviews(t, newPreviewsHandler(reader, 50*time.Millisecond), "kexp,nts-radio")

	assertHealthy(t, got[0], "kexp")
	assertStationFailed(t, got[1], "nts-radio", stationPreviewStatusTimeout)
}

// Only a passed deadline logs a timeout warning; a client that left does not
// read as a slow station.
func TestStationPreviews_TimeoutLogOnlyForPassedDeadline(t *testing.T) {
	logged := func(ctx context.Context) string {
		var buf bytes.Buffer
		ctx = logger.NewContext(ctx, slog.New(slog.NewTextHandler(&buf, nil)))
		logStationPreviewFailure(ctx, "kexp", "now_playing", stationPreviewStatusTimeout, errStationPreviewWaitOver)
		return buf.String()
	}

	expired, cancelExpired := context.WithTimeout(context.Background(), 0)
	defer cancelExpired()
	if out := logged(expired); !strings.Contains(out, "radio_station_preview_timeout") {
		t.Errorf("passed deadline logged %q, want a radio_station_preview_timeout line", out)
	}

	gone, cancelGone := context.WithCancel(context.Background())
	cancelGone()
	if out := logged(gone); out != "" {
		t.Errorf("a client that left logged %q, want nothing", out)
	}
}

// A client that goes away releases the request at once rather than at the
// end of the budget.
func TestStationPreviews_ClientCancelEndsTheWait(t *testing.T) {
	reader := &fakeStationPreviewReader{nowPlayingBy: map[uint]readMisbehaviour{1: {block: blockUntilTestEnds(t)}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	resp, err := newPreviewsHandler(reader, time.Minute).GetRadioStationPreviewsHandler(ctx, &GetRadioStationPreviewsRequest{Slugs: "kexp"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("a cancelled request waited %v", elapsed)
	}
	// The lookup may or may not win the race with the cancelled context; the
	// now-playing half is timeout either way.
	if st := resp.Body.Stations[0]; st.NowPlayingStatus != stationPreviewStatusTimeout || st.NowPlaying != nil {
		t.Errorf("cancelled request = %+v, want the unanswered half marked timeout", st)
	}
}
