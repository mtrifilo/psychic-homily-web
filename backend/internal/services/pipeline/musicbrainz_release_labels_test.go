package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	labelTestArtistMBID = "60e8e938-365e-4429-a141-4c79eb49588d"
	labelTestRGMBID     = "00000000-0000-4000-8000-000000000001"
)

func readLabelFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return raw
}

// The artist-keyed page asks for labels, release groups and artist credits
// at the largest page size and returns MusicBrainz's body byte for byte.
func TestFetchArtistReleaseLabelPage_RequestShapeAndRawBody(t *testing.T) {
	body := readLabelFixture(t, "artist-browse-labels-HANDMADE.json")
	var gotQuery, gotPath, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotUA = r.URL.Path, r.URL.RawQuery, r.Header.Get("User-Agent")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	got, err := newMusicBrainzTestClient(srv.URL).FetchArtistReleaseLabelPage(context.Background(), labelTestArtistMBID, 200)
	require.NoError(t, err)

	assert.Equal(t, body, got, "raw body returned unchanged")
	assert.Equal(t, "/release", gotPath)
	assert.Equal(t, "artist="+labelTestArtistMBID+"&inc=labels+release-groups+artist-credits&fmt=json&limit=100&offset=200", gotQuery)
	assert.Equal(t, mbUserAgent, gotUA)
}

// The per-album page is keyed on the release group and does not ask for
// release groups.
func TestFetchReleaseGroupReleaseLabelPage_RequestShape(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"release-count":0,"release-offset":0,"releases":[]}`))
	}))
	defer srv.Close()

	_, err := newMusicBrainzTestClient(srv.URL).FetchReleaseGroupReleaseLabelPage(context.Background(), labelTestRGMBID, 0)
	require.NoError(t, err)
	assert.Equal(t, "release-group="+labelTestRGMBID+"&inc=labels+artist-credits&fmt=json&limit=100&offset=0", gotQuery)
}

// An id that is not a MusicBrainz id, or a negative offset, sends nothing.
func TestFetchReleaseLabelPage_RefusesBadInputWithoutARequest(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	defer srv.Close()
	c := newMusicBrainzTestClient(srv.URL)

	for _, id := range []string{"", "  ", "not-an-id", labelTestRGMBID + "&inc=url-rels", "../" + labelTestRGMBID} {
		_, err := c.FetchArtistReleaseLabelPage(context.Background(), id, 0)
		assert.Error(t, err, id)
		_, err = c.FetchReleaseGroupReleaseLabelPage(context.Background(), id, 0)
		assert.Error(t, err, id)
	}
	_, err := c.FetchArtistReleaseLabelPage(context.Background(), labelTestArtistMBID, -1)
	assert.Error(t, err)
	assert.Zero(t, requests.Load())
}

// A real release-group browse with labels (saved from MusicBrainz) decodes
// its labels, catalog numbers, statuses, countries and credits; it carries no
// release group because the request did not include one.
func TestDecodeReleaseLabelPage_RealReleaseGroupBrowse(t *testing.T) {
	page, err := DecodeReleaseLabelPage(readLabelFixture(t, "release-browse-labels-hiss-spun.json"))
	require.NoError(t, err)

	assert.Equal(t, 5, page.Count)
	require.Len(t, page.Releases, 5)
	labels := map[string]int{}
	for _, r := range page.Releases {
		assert.Nil(t, r.ReleaseGroup)
		assert.Equal(t, "Official", r.Status)
		require.Len(t, r.ArtistCredit, 1)
		assert.Equal(t, "Chelsea Wolfe", r.ArtistCredit[0].Artist.Name)
		require.Len(t, r.LabelInfo, 1)
		require.NotNil(t, r.LabelInfo[0].Label)
		assert.Equal(t, "Original Production", r.LabelInfo[0].Label.Type)
		labels[r.LabelInfo[0].Label.Name]++
	}
	assert.Equal(t, map[string]int{"Sargent House": 4, "Daymare Recordings": 1}, labels)

	jp := page.Releases[2]
	assert.Equal(t, "b441b3c0-dcd1-4c40-81d5-b546195a53ec", jp.ID)
	assert.Equal(t, "JP", jp.Country)
	assert.Equal(t, "2017-09-20", jp.Date)
	require.NotNil(t, jp.LabelInfo[0].CatalogNumber)
	assert.Equal(t, "DYMC-287", *jp.LabelInfo[0].CatalogNumber)
	assert.Nil(t, page.Releases[0].LabelInfo[0].CatalogNumber, "a null catalog number stays nil")
}

// The artist-keyed shape (hand-made from MusicBrainz's documented JSON, not
// a saved response) decodes the release group on each release, a label entry
// with no label, and a release with no label entries.
func TestDecodeReleaseLabelPage_HandMadeArtistBrowse(t *testing.T) {
	page, err := DecodeReleaseLabelPage(readLabelFixture(t, "artist-browse-labels-HANDMADE.json"))
	require.NoError(t, err)

	require.Len(t, page.Releases, 3)
	require.NotNil(t, page.Releases[0].ReleaseGroup)
	assert.Equal(t, labelTestRGMBID, page.Releases[0].ReleaseGroup.ID)
	assert.Equal(t, "00000000-0000-4000-8000-000000000002", page.Releases[2].ReleaseGroup.ID)
	require.Len(t, page.Releases[1].LabelInfo, 1)
	assert.Nil(t, page.Releases[1].LabelInfo[0].Label)
	assert.Empty(t, page.Releases[2].LabelInfo)
	assert.Len(t, page.Releases[2].ArtistCredit, 2)
}

// A body that is not a release page, such as an error object served with
// HTTP 200, is refused.
func TestDecodeReleaseLabelPage_RejectsBodiesThatAreNotPages(t *testing.T) {
	for _, body := range []string{`{"releases": [`, `{"error": "The MusicBrainz web server is currently busy."}`, `{}`, `{"release-count": 3}`, `{"releases": []}`, `[]`} {
		_, err := DecodeReleaseLabelPage([]byte(body))
		assert.Error(t, err, body)
	}
	page, err := DecodeReleaseLabelPage([]byte(`{"release-count": 0, "releases": []}`))
	require.NoError(t, err)
	assert.Empty(t, page.Releases)
}

// Pages of one browse that disagree on the count stop the walk before the
// later page is visited.
func TestWalkReleaseLabelPages_CountChangeStopsTheWalk(t *testing.T) {
	visited := 0
	_, err := WalkReleaseLabelPages(context.Background(), func(_ context.Context, offset int) ([]byte, error) {
		if offset == 0 {
			return []byte(`{"release-count":3,"releases":[{"id":"a"},{"id":"b"}]}`), nil
		}
		return []byte(`{"release-count":4,"releases":[{"id":"c"},{"id":"d"}]}`), nil
	}, func(rs []MBLabelRelease) { visited += len(rs) })
	require.ErrorIs(t, err, ErrReleasePagesDisagree)
	assert.Equal(t, 2, visited)
}

// pagedFetch serves pages of releases named by index, holding count releases
// in all and returning at most size per page.
func pagedFetch(count, size int, offsets *[]int) ReleaseLabelPageFetch {
	return func(_ context.Context, offset int) ([]byte, error) {
		*offsets = append(*offsets, offset)
		var rels []string
		for i := offset; i < count && i < offset+size; i++ {
			rels = append(rels, fmt.Sprintf(`{"id":"r%d"}`, i))
		}
		return fmt.Appendf(nil, `{"release-count":%d,"release-offset":%d,"releases":[%s]}`, count, offset, strings.Join(rels, ",")), nil
	}
}

// Paging advances by the releases each page returned, not by the requested
// limit, so a short page (MusicBrainz caps a page's tracks) skips nothing.
func TestWalkReleaseLabelPages_AdvancesByReturnedCount(t *testing.T) {
	var offsets []int
	var ids []string
	walk, err := WalkReleaseLabelPages(context.Background(), pagedFetch(5, 2, &offsets), func(rs []MBLabelRelease) {
		for _, r := range rs {
			ids = append(ids, r.ID)
		}
	})
	require.NoError(t, err)
	assert.Equal(t, []int{0, 2, 4}, offsets)
	assert.Equal(t, []string{"r0", "r1", "r2", "r3", "r4"}, ids)
	assert.Equal(t, ReleaseLabelWalk{Pages: 3, Releases: 5, Count: 5}, walk)
}

// An empty page before the count is reached is a disagreement, not the end
// of the browse; an empty browse with a count of 0 is complete.
func TestWalkReleaseLabelPages_EmptyPageBeforeTheCountDisagrees(t *testing.T) {
	calls := 0
	_, err := WalkReleaseLabelPages(context.Background(), func(_ context.Context, offset int) ([]byte, error) {
		calls++
		if offset == 0 {
			return []byte(`{"release-count":3,"releases":[{"id":"a"},{"id":"b"}]}`), nil
		}
		return []byte(`{"release-count":3,"releases":[]}`), nil
	}, func([]MBLabelRelease) {})
	require.ErrorIs(t, err, ErrReleasePagesDisagree)
	assert.Equal(t, 2, calls)

	walk, err := WalkReleaseLabelPages(context.Background(), func(context.Context, int) ([]byte, error) {
		return []byte(`{"release-count":0,"releases":[]}`), nil
	}, func([]MBLabelRelease) {})
	require.NoError(t, err)
	assert.Equal(t, ReleaseLabelWalk{Pages: 1}, walk)
}

// A browse longer than the bound is walked to the bound and reported as
// truncated.
func TestWalkReleaseLabelPages_TruncatesAtTheBound(t *testing.T) {
	var offsets []int
	walk, err := WalkReleaseLabelPages(context.Background(), pagedFetch(ReleaseLabelBrowseMaxPages*2+1, 2, &offsets), func([]MBLabelRelease) {})
	require.NoError(t, err)
	assert.Len(t, offsets, ReleaseLabelBrowseMaxPages)
	assert.True(t, walk.Truncated)
	assert.Equal(t, ReleaseLabelBrowseMaxPages*2, walk.Releases)

	offsets = nil
	walk, err = WalkReleaseLabelPages(context.Background(), pagedFetch(ReleaseLabelBrowseMaxPages*2, 2, &offsets), func([]MBLabelRelease) {})
	require.NoError(t, err)
	assert.False(t, walk.Truncated, "exactly the bound is complete")
}

// A first page whose count is more than the bound's full pages hold ends
// the walk at once as truncated.
func TestWalkReleaseLabelPages_CountPastTheBoundTruncatesAfterOnePage(t *testing.T) {
	var offsets []int
	walk, err := WalkReleaseLabelPages(context.Background(), pagedFetch(ReleaseLabelBrowseMaxPages*browseReleasePageSize+1, browseReleasePageSize, &offsets), func([]MBLabelRelease) {})
	require.NoError(t, err)
	assert.Equal(t, []int{0}, offsets)
	assert.True(t, walk.Truncated)
}

// A failed page returns the walk so far with the error; a cancelled context
// stops before the next page is fetched.
func TestWalkReleaseLabelPages_ErrorsAndCancellation(t *testing.T) {
	boom := errors.New("boom")
	var offsets []int
	inner := pagedFetch(10, 2, &offsets)
	walk, err := WalkReleaseLabelPages(context.Background(), func(ctx context.Context, offset int) ([]byte, error) {
		if offset == 4 {
			return nil, boom
		}
		return inner(ctx, offset)
	}, func([]MBLabelRelease) {})
	require.ErrorIs(t, err, boom)
	assert.Equal(t, 2, walk.Pages)

	ctx, cancel := context.WithCancel(context.Background())
	offsets = nil
	inner = pagedFetch(10, 2, &offsets)
	_, err = WalkReleaseLabelPages(ctx, func(ctx context.Context, offset int) ([]byte, error) {
		cancel()
		return inner(ctx, offset)
	}, func([]MBLabelRelease) {})
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, []int{0}, offsets)

	_, err = WalkReleaseLabelPages(context.Background(), func(context.Context, int) ([]byte, error) {
		return []byte("not json"), nil
	}, func([]MBLabelRelease) {})
	assert.Error(t, err)
}

// On a retrying view a declined page is sent again and its body returned;
// once giveUpLimit pages in a row have given up, the next decline carries
// RetriesSuspended.
func TestFetchReleaseLabelPage_RetryingViewRetriesThenSuspends(t *testing.T) {
	var requests atomic.Int32
	declineAll := atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if declineAll.Load() || n == 1 {
			http.Error(w, `{"error": "busy"}`, http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"release-count":0,"releases":[]}`))
	}))
	defer srv.Close()

	c := newMusicBrainzTestClient(srv.URL)
	c.declineRetries = 1
	var stats DeclineStats
	view := c.WithDeclineRetry().WithDeclineStats(&stats)
	body, err := view.FetchArtistReleaseLabelPage(context.Background(), labelTestArtistMBID, 0)
	require.NoError(t, err)
	assert.JSONEq(t, `{"release-count":0,"releases":[]}`, string(body))
	assert.Equal(t, int32(2), requests.Load())
	assert.Equal(t, 1, stats.Declines)
	assert.Equal(t, 1, stats.Retries)

	declineAll.Store(true)
	for i := 0; i < c.giveUpLimit; i++ {
		_, err := view.FetchArtistReleaseLabelPage(context.Background(), labelTestArtistMBID, 0)
		var declined *DeclinedError
		require.ErrorAs(t, err, &declined)
		assert.False(t, declined.RetriesSuspended, "give-up %d", i+1)
	}
	_, err = view.FetchReleaseGroupReleaseLabelPage(context.Background(), labelTestRGMBID, 0)
	var declined *DeclinedError
	require.ErrorAs(t, err, &declined)
	assert.True(t, declined.RetriesSuspended)
}

// The injected transport carries every request, with the shared pace,
// back-off, timeout and User-Agent; an empty base URL keeps MusicBrainz's API.
func TestNewMusicBrainzClientWithTransport(t *testing.T) {
	var sent atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"release-count":0,"releases":[]}`))
	}))
	defer srv.Close()
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent.Add(1)
		return http.DefaultTransport.RoundTrip(r)
	})

	c := NewMusicBrainzClientWithTransport(rt, srv.URL)
	_, err := c.FetchReleaseGroupReleaseLabelPage(context.Background(), labelTestRGMBID, 0)
	require.NoError(t, err)
	assert.Equal(t, int32(1), sent.Load())

	def := NewMusicBrainzClient()
	assert.Equal(t, def.rateLimit, c.rateLimit)
	assert.Equal(t, def.backoffBase, c.backoffBase)
	assert.Equal(t, def.declineRetries, c.declineRetries)
	assert.Equal(t, def.giveUpLimit, c.giveUpLimit)
	assert.Equal(t, def.client.Timeout, c.client.Timeout)
	assert.Nil(t, def.client.Transport, "the default client keeps the default transport")
	assert.Equal(t, mbBaseURL, NewMusicBrainzClientWithTransport(rt, "").baseURL)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
