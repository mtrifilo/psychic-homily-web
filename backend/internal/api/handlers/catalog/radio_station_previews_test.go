package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/services/contracts"
)

// fakeStationPreviewReader answers the three home stations by slug. Each hook
// left nil answers from the fixture; a test overrides one hook to make one
// station slow, failing or panicking.
type fakeStationPreviewReader struct {
	resolve    func(slug string) (uint, error)
	episodes   func(stationID uint, limit, offset int) ([]*contracts.RadioStationEpisodeRow, int64, error)
	nowPlaying func(stationID uint) (*contracts.RadioNowPlayingResponse, error)
	calls      atomic.Int32
}

var homeStationIDs = map[string]uint{"kexp": 1, "wfmu": 2, "nts-radio": 3}

func (f *fakeStationPreviewReader) ResolveStationIDBySlug(slug string) (uint, error) {
	f.calls.Add(1)
	if f.resolve != nil {
		return f.resolve(slug)
	}
	if id, ok := homeStationIDs[slug]; ok {
		return id, nil
	}
	return 0, apperrors.ErrRadioStationNotFound(0)
}

func (f *fakeStationPreviewReader) GetStationEpisodes(stationID uint, limit, offset int) ([]*contracts.RadioStationEpisodeRow, int64, error) {
	f.calls.Add(1)
	if f.episodes != nil {
		return f.episodes(stationID, limit, offset)
	}
	return []*contracts.RadioStationEpisodeRow{fixtureEpisode(stationID)}, 40, nil
}

func (f *fakeStationPreviewReader) GetStationNowPlaying(stationID uint) (*contracts.RadioNowPlayingResponse, error) {
	f.calls.Add(1)
	if f.nowPlaying != nil {
		return f.nowPlaying(stationID)
	}
	return fixtureNowPlaying(stationID), nil
}

func fixtureEpisode(stationID uint) *contracts.RadioStationEpisodeRow {
	return &contracts.RadioStationEpisodeRow{ID: stationID * 100, StationID: stationID, ShowName: fmt.Sprintf("show-%d", stationID)}
}

func fixtureNowPlaying(stationID uint) *contracts.RadioNowPlayingResponse {
	return &contracts.RadioNowPlayingResponse{
		Source:        contracts.NowPlayingSourceLive,
		OnAir:         stationID != 2,
		RecentArtists: []contracts.RadioEpisodePreviewArtist{},
	}
}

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

// assertHealthyPreview checks a station that read both halves from the fixture.
func assertHealthyPreview(t *testing.T, got RadioStationPreview, slug string) {
	t.Helper()
	id := homeStationIDs[slug]
	if got.Slug != slug || got.Status != stationPreviewStatusOK {
		t.Errorf("%s: slug/status = %q/%q, want %q/ok", slug, got.Slug, got.Status, slug)
	}
	if got.LatestEpisodeStatus != stationPreviewStatusOK || got.LatestEpisode == nil || got.LatestEpisode.ID != id*100 {
		t.Errorf("%s: latest episode = %q %+v, want ok with episode %d", slug, got.LatestEpisodeStatus, got.LatestEpisode, id*100)
	}
	if got.NowPlayingStatus != stationPreviewStatusOK || got.NowPlaying == nil || got.NowPlaying.OnAir != (id != 2) {
		t.Errorf("%s: now playing = %q %+v, want ok with on_air %v", slug, got.NowPlayingStatus, got.NowPlaying, id != 2)
	}
}

func TestStationPreviews_ThreeStations(t *testing.T) {
	var limits atomic.Int64
	reader := &fakeStationPreviewReader{
		episodes: func(stationID uint, limit, offset int) ([]*contracts.RadioStationEpisodeRow, int64, error) {
			if limit != 1 || offset != 0 {
				limits.Add(1)
			}
			return []*contracts.RadioStationEpisodeRow{fixtureEpisode(stationID)}, 40, nil
		},
	}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "kexp,wfmu,nts-radio")

	if len(got) != 3 {
		t.Fatalf("got %d stations, want 3", len(got))
	}
	for i, slug := range []string{"kexp", "wfmu", "nts-radio"} {
		assertHealthyPreview(t, got[i], slug)
	}
	if limits.Load() != 0 {
		t.Errorf("the episodes read was asked for something other than limit 1, offset 0")
	}
}

func TestStationPreviews_EmptyStationIsOKWithNoEpisode(t *testing.T) {
	reader := &fakeStationPreviewReader{
		episodes: func(uint, int, int) ([]*contracts.RadioStationEpisodeRow, int64, error) {
			return []*contracts.RadioStationEpisodeRow{}, 0, nil
		},
	}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "kexp")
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

func TestStationPreviews_CapMatchesTheHome(t *testing.T) {
	// The home's radio section shows three stations; the cap is that number.
	if maxStationPreviewSlugs != 3 {
		t.Errorf("maxStationPreviewSlugs = %d, want 3 (the home's station count)", maxStationPreviewSlugs)
	}
	got := getPreviews(t, newPreviewsHandler(&fakeStationPreviewReader{}, time.Second), " kexp , wfmu,nts-radio ")
	if len(got) != 3 || got[0].Slug != "kexp" || got[2].Slug != "nts-radio" {
		t.Errorf("a list at the cap with spaces = %+v, want three trimmed slugs in order", got)
	}
}

func TestStationPreviews_UnknownSlugAnswersPerStation(t *testing.T) {
	reader := &fakeStationPreviewReader{}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "kexp,no-such-station,nts-radio")

	assertHealthyPreview(t, got[0], "kexp")
	assertHealthyPreview(t, got[2], "nts-radio")
	unknown := got[1]
	if unknown.Slug != "no-such-station" || unknown.Status != stationPreviewStatusNotFound {
		t.Errorf("unknown slug = %q/%q, want no-such-station/not_found", unknown.Slug, unknown.Status)
	}
	if unknown.LatestEpisodeStatus != stationPreviewStatusNotFound || unknown.NowPlayingStatus != stationPreviewStatusNotFound {
		t.Errorf("unknown slug halves = %q/%q, want not_found/not_found", unknown.LatestEpisodeStatus, unknown.NowPlayingStatus)
	}
	if unknown.LatestEpisode != nil || unknown.NowPlaying != nil {
		t.Errorf("unknown slug carries data: %+v", unknown)
	}
}

func TestStationPreviews_NumericSlugIsNotAnID(t *testing.T) {
	var resolved []string
	reader := &fakeStationPreviewReader{
		resolve: func(slug string) (uint, error) {
			resolved = append(resolved, slug)
			return 0, apperrors.ErrRadioStationNotFound(0)
		},
	}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "1")
	if got[0].Status != stationPreviewStatusNotFound || len(resolved) != 1 || resolved[0] != "1" {
		t.Errorf("numeric slug: status %q, resolved %v; want not_found via a slug lookup of \"1\"", got[0].Status, resolved)
	}
}

func TestStationPreviews_OneFailingStation(t *testing.T) {
	reader := &fakeStationPreviewReader{
		nowPlaying: func(stationID uint) (*contracts.RadioNowPlayingResponse, error) {
			if stationID == 2 {
				return nil, errors.New("db down")
			}
			return fixtureNowPlaying(stationID), nil
		},
	}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "kexp,wfmu,nts-radio")

	assertHealthyPreview(t, got[0], "kexp")
	assertHealthyPreview(t, got[2], "nts-radio")
	failing := got[1]
	if failing.Status != stationPreviewStatusOK || failing.NowPlayingStatus != stationPreviewStatusError || failing.NowPlaying != nil {
		t.Errorf("failing now-playing = status %q, half %q %+v; want ok, error, nil", failing.Status, failing.NowPlayingStatus, failing.NowPlaying)
	}
	if failing.LatestEpisodeStatus != stationPreviewStatusOK || failing.LatestEpisode == nil {
		t.Errorf("the other half of the failing station = %q %+v, want ok with its episode", failing.LatestEpisodeStatus, failing.LatestEpisode)
	}
}

func TestStationPreviews_StationLookupFailure(t *testing.T) {
	reader := &fakeStationPreviewReader{
		resolve: func(slug string) (uint, error) {
			if slug == "wfmu" {
				return 0, errors.New("connection refused")
			}
			return homeStationIDs[slug], nil
		},
	}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "kexp,wfmu,nts-radio")

	assertHealthyPreview(t, got[0], "kexp")
	assertHealthyPreview(t, got[2], "nts-radio")
	if got[1].Status != stationPreviewStatusError || got[1].LatestEpisodeStatus != stationPreviewStatusError || got[1].NowPlayingStatus != stationPreviewStatusError {
		t.Errorf("failed lookup = %+v, want error in the station and both halves", got[1])
	}
}

func TestStationPreviews_PanickingReadIsAnError(t *testing.T) {
	reader := &fakeStationPreviewReader{
		episodes: func(stationID uint, _, _ int) ([]*contracts.RadioStationEpisodeRow, int64, error) {
			if stationID == 3 {
				panic("nil map")
			}
			return []*contracts.RadioStationEpisodeRow{fixtureEpisode(stationID)}, 1, nil
		},
	}
	got := getPreviews(t, newPreviewsHandler(reader, time.Second), "kexp,nts-radio")

	assertHealthyPreview(t, got[0], "kexp")
	if got[1].LatestEpisodeStatus != stationPreviewStatusError || got[1].NowPlayingStatus != stationPreviewStatusOK {
		t.Errorf("panicking episodes read = %q, now playing %q; want error, ok", got[1].LatestEpisodeStatus, got[1].NowPlayingStatus)
	}
}

// blockUntilReleased returns a channel the slow read waits on, released when
// the test ends so the abandoned goroutine finishes.
func blockUntilReleased(t *testing.T) chan struct{} {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return release
}

// A provider that never answers within the bound holds neither the request
// nor the other stations past the wait budget.
func TestStationPreviews_OneSlowStationIsBounded(t *testing.T) {
	release := blockUntilReleased(t)
	reader := &fakeStationPreviewReader{
		nowPlaying: func(stationID uint) (*contracts.RadioNowPlayingResponse, error) {
			if stationID == 1 {
				<-release
			}
			return fixtureNowPlaying(stationID), nil
		},
	}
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
	assertHealthyPreview(t, got[1], "wfmu")
	assertHealthyPreview(t, got[2], "nts-radio")
	slow := got[0]
	if slow.Status != stationPreviewStatusOK || slow.NowPlayingStatus != stationPreviewStatusTimeout || slow.NowPlaying != nil {
		t.Errorf("slow now-playing = status %q, half %q %+v; want ok, timeout, nil", slow.Status, slow.NowPlayingStatus, slow.NowPlaying)
	}
	if slow.LatestEpisodeStatus != stationPreviewStatusOK || slow.LatestEpisode == nil {
		t.Errorf("the slow station's episode = %q %+v, want ok with its episode", slow.LatestEpisodeStatus, slow.LatestEpisode)
	}
}

func TestStationPreviews_SlowStationLookupIsBounded(t *testing.T) {
	release := blockUntilReleased(t)
	reader := &fakeStationPreviewReader{
		resolve: func(slug string) (uint, error) {
			if slug == "nts-radio" {
				<-release
			}
			return homeStationIDs[slug], nil
		},
	}
	got := getPreviews(t, newPreviewsHandler(reader, 50*time.Millisecond), "kexp,nts-radio")

	assertHealthyPreview(t, got[0], "kexp")
	if got[1].Status != stationPreviewStatusTimeout || got[1].LatestEpisodeStatus != stationPreviewStatusTimeout || got[1].NowPlayingStatus != stationPreviewStatusTimeout {
		t.Errorf("slow lookup = %+v, want timeout in the station and both halves", got[1])
	}
}

// A client that goes away releases the request at once rather than at the
// end of the budget.
func TestStationPreviews_ClientCancelEndsTheWait(t *testing.T) {
	release := blockUntilReleased(t)
	reader := &fakeStationPreviewReader{
		nowPlaying: func(uint) (*contracts.RadioNowPlayingResponse, error) {
			<-release
			return nil, nil
		},
	}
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
