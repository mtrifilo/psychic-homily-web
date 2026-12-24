package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

// Ids used across the tests. mbChelsea and mbConverge are the MusicBrainz ids
// the saved browses credit; mbEmma, mbMarissa and the release group ids are
// made up, since the tests need not match the saved credits and the saved
// release browses do not name their release group.
const (
	mbChelsea   = "60e8e938-365e-4429-a141-4c79eb49588d"
	mbEmma      = "f0a1e7a6-1e3c-4b27-8b1c-5f5f6b8e0b6e"
	mbMarissa   = "0b6f2b5c-6a8e-4f0c-9d55-0f6a3d1e2c11"
	mbConverge  = "fa31e7d4-a03a-4110-98fc-f8826e95ec25"
	rgHissSpun  = "00000000-0000-4000-8000-0000000000e1"
	rgBloodmoon = "00000000-0000-4000-8000-0000000000e2"
	rgMarked    = "00000000-0000-4000-8000-0000000000e3"
	rgChambers  = "00000000-0000-4000-8000-0000000000e4"
	rgCrimes    = "00000000-0000-4000-8000-0000000000e5"
	rgNotOurs   = "00000000-0000-4000-8000-0000000000e9"
)

// fixtureReleases returns the releases of a saved release-group browse in
// testdata, each tagged with release group rg as an artist browse with
// inc=release-groups returns them (rg "" leaves them untagged).
func fixtureReleases(t *testing.T, name, rg string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/release-group-" + name + ".json")
	require.NoError(t, err)
	var page struct {
		Releases []map[string]any `json:"releases"`
	}
	require.NoError(t, json.Unmarshal(raw, &page))
	if rg != "" {
		for _, r := range page.Releases {
			r["release-group"] = map[string]any{"id": rg, "primary-type": "Album"}
		}
	}
	return page.Releases
}

// pageBody encodes one browse page holding releases out of count.
func pageBody(t *testing.T, count, offset int, releases ...[]map[string]any) []byte {
	t.Helper()
	all := []map[string]any{}
	for _, rs := range releases {
		all = append(all, rs...)
	}
	raw, err := json.Marshal(map[string]any{"release-count": count, "release-offset": offset, "releases": all})
	require.NoError(t, err)
	return raw
}

// fakePages answers page requests from a map keyed "<kind>/<mbid>/<offset>",
// an answer being a body or an error, and counts what it is asked. A key
// with no answer is an error.
type fakePages struct {
	mu      sync.Mutex
	answers map[string]any
	asked   []string
}

func pageKey(kind, mbid string, offset int) string {
	return kind + "/" + mbid + "/" + strconv.Itoa(offset)
}

func (f *fakePages) answer(kind string) func(context.Context, string, int) ([]byte, error) {
	return func(ctx context.Context, mbid string, offset int) ([]byte, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		key := pageKey(kind, mbid, offset)
		f.asked = append(f.asked, key)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch a := f.answers[key].(type) {
		case []byte:
			return a, nil
		case error:
			return nil, a
		case func() ([]byte, error):
			return a()
		default:
			return nil, fmt.Errorf("unexpected request %s", key)
		}
	}
}

func (f *fakePages) pages() browsePages {
	return browsePages{artist: f.answer(browseByArtist), releaseGroup: f.answer(browseByReleaseGroup)}
}

// fakeSource names the in-process fake in a cache and a report.
const fakeSource = "in-process fake"

func (f *fakePages) api() musicBrainzAPI {
	return musicBrainzAPI{source: fakeSource, pages: f.pages()}
}

func (f *fakePages) askedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

// standardAnswers is the MusicBrainz the walk tests see:
//   - Chelsea Wolfe: two pages; Hiss Spun's five pressings, then the joint
//     Bloodmoon pressing and a release of a group not ours;
//   - Emma Ruth Rundle: Marked for Death only, so May Our Chambers needs the
//     per-album browse;
//   - Marissa Nadler: For My Crimes;
//   - Converge: both Bloodmoon pressings.
func standardAnswers(t *testing.T) map[string]any {
	bloodmoon := fixtureReleases(t, "bloodmoon", rgBloodmoon)
	notOurs := fixtureReleases(t, "marked-for-death", rgNotOurs)[:1]
	return map[string]any{
		pageKey(browseByArtist, mbChelsea, 0):        pageBody(t, 7, 0, fixtureReleases(t, "hiss-spun", rgHissSpun)),
		pageKey(browseByArtist, mbChelsea, 5):        pageBody(t, 7, 5, bloodmoon[:1], notOurs),
		pageKey(browseByArtist, mbEmma, 0):           pageBody(t, 2, 0, fixtureReleases(t, "marked-for-death", rgMarked)),
		pageKey(browseByArtist, mbMarissa, 0):        pageBody(t, 5, 0, fixtureReleases(t, "for-my-crimes", rgCrimes)),
		pageKey(browseByArtist, mbConverge, 0):       pageBody(t, 2, 0, bloodmoon),
		pageKey(browseByReleaseGroup, rgChambers, 0): pageBody(t, 6, 0, fixtureReleases(t, "may-our-chambers", "")),
	}
}

// fakeMusicBrainzHandler serves answers over HTTP at /release, keyed as
// fakePages keys them; a missing key is a 404. The first declineFirst
// requests are declined with a 503. requests counts every request.
func fakeMusicBrainzHandler(answers map[string]any, declineFirst int64, requests *int64, mu *sync.Mutex) http.Handler {
	return fakeMusicBrainzHandlerDeclining(answers, func(n int64) bool { return n <= declineFirst }, requests, mu)
}

// fakeMusicBrainzHandlerDeclining is fakeMusicBrainzHandler declining with a
// 503 the n-th request (from 1) when decline(n) holds.
func fakeMusicBrainzHandlerDeclining(answers map[string]any, decline func(n int64) bool, requests *int64, mu *sync.Mutex) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*requests++
		n := *requests
		mu.Unlock()
		if decline(n) {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		kind, mbid := browseByArtist, q.Get("artist")
		if mbid == "" {
			kind, mbid = browseByReleaseGroup, q.Get("release-group")
		}
		offset, _ := strconv.Atoi(q.Get("offset"))
		if r.URL.Path != "/release" || q.Get("fmt") != "json" || q.Get("limit") != "100" || !strings.Contains(q.Get("inc"), "labels") {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		body, ok := answers[pageKey(kind, mbid, offset)].([]byte)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
}
