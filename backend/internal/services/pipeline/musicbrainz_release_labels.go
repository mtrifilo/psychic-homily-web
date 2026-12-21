package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// ReleaseLabelBrowseMaxPages bounds one release browse with labels at 2,000
// releases. WalkReleaseLabelPages stops there and reports the browse as
// truncated, so a stale count cannot loop forever and a longer list is never
// cut silently.
const ReleaseLabelBrowseMaxPages = 20

// MBLabelReleasePage is one page of a release browse with labels.
type MBLabelReleasePage struct {
	Count    int              `json:"release-count"`
	Offset   int              `json:"release-offset"`
	Releases []MBLabelRelease `json:"releases"`
}

// MBLabelRelease is one release (a pressing of an album) with its labels and
// artist credit. ReleaseGroup is nil unless the request included
// release-groups.
type MBLabelRelease struct {
	ID           string             `json:"id"`
	Title        string             `json:"title"`
	Status       string             `json:"status"`
	Date         string             `json:"date"`
	Country      string             `json:"country"`
	ReleaseGroup *MBReleaseGroupRef `json:"release-group"`
	LabelInfo    []MBLabelInfo      `json:"label-info"`
	ArtistCredit []MBArtistCredit   `json:"artist-credit"`
}

// MBReleaseGroupRef is the release group a browsed release belongs to.
type MBReleaseGroupRef struct {
	ID string `json:"id"`
}

// MBLabelInfo is one label entry on a release. Label is nil when MusicBrainz
// holds a catalog number with no label.
type MBLabelInfo struct {
	CatalogNumber *string  `json:"catalog-number"`
	Label         *MBLabel `json:"label"`
}

// MBLabel is a MusicBrainz label as a release's label-info names it.
type MBLabel struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	SortName       string `json:"sort-name"`
	Type           string `json:"type"`
	Disambiguation string `json:"disambiguation"`
}

// ReleaseLabelPageFetch returns the body of the page of one release browse
// with labels that starts at offset.
type ReleaseLabelPageFetch func(ctx context.Context, offset int) ([]byte, error)

// ReleaseLabelWalk says how one release browse with labels ended.
type ReleaseLabelWalk struct {
	// Pages counts the pages decoded.
	Pages int
	// Releases counts the releases visited.
	Releases int
	// Count is the release count the last page reported.
	Count int
	// Truncated reports that ReleaseLabelBrowseMaxPages pages were walked and
	// the last page's count says more releases remain.
	Truncated bool
}

// NewMusicBrainzClientWithTransport returns a client with the pace, back-off,
// timeout and User-Agent of NewMusicBrainzClient that sends every request,
// redirects included, through transport to baseURL, or to MusicBrainz's API
// when baseURL is empty.
func NewMusicBrainzClientWithTransport(transport http.RoundTripper, baseURL string) *MusicBrainzClient {
	c := NewMusicBrainzClient()
	c.client.Transport = transport
	if baseURL != "" {
		c.baseURL = baseURL
	}
	return c
}

// FetchArtistReleaseLabelPage returns the raw body of one page of the releases
// crediting an artist, with labels, release groups and artist credits, as
// MusicBrainz sent it with HTTP 200. Each call is one request at the shared
// pace; the caller pages by the count each page reports (see
// WalkReleaseLabelPages).
func (c *MusicBrainzClient) FetchArtistReleaseLabelPage(ctx context.Context, artistMBID string, offset int) ([]byte, error) {
	return c.fetchReleaseLabelPage(ctx, "artist", artistMBID, "labels+release-groups+artist-credits", offset)
}

// FetchReleaseGroupReleaseLabelPage returns the raw body of one page of the
// releases of one release group, with labels and artist credits, as
// MusicBrainz sent it with HTTP 200. Its releases carry no release group; they
// all belong to rgMBID.
func (c *MusicBrainzClient) FetchReleaseGroupReleaseLabelPage(ctx context.Context, rgMBID string, offset int) ([]byte, error) {
	return c.fetchReleaseLabelPage(ctx, "release-group", rgMBID, "labels+artist-credits", offset)
}

// fetchReleaseLabelPage sends one release browse keyed on key=mbid. The
// include list is a fixed literal whose '+' separators MusicBrainz reads as
// list separators; mbid is query-escaped so it cannot alter the request.
func (c *MusicBrainzClient) fetchReleaseLabelPage(ctx context.Context, key, mbid, inc string, offset int) ([]byte, error) {
	if !IsValidMBID(mbid) {
		return nil, fmt.Errorf("musicbrainz release browse by %s: %q is not a MusicBrainz id", key, mbid)
	}
	if offset < 0 {
		return nil, fmt.Errorf("musicbrainz release browse by %s: negative offset %d", key, offset)
	}
	browseURL := fmt.Sprintf("%s/release?%s=%s&inc=%s&fmt=json&limit=%d&offset=%d",
		c.baseURL, key, url.QueryEscape(mbid), inc, browseReleasePageSize, offset)
	body, err := c.get(ctx, browseURL)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz release browse by %s failed: %w", key, err)
	}
	return body, nil
}

// DecodeReleaseLabelPage decodes one page of a release browse with labels.
func DecodeReleaseLabelPage(body []byte) (MBLabelReleasePage, error) {
	var page MBLabelReleasePage
	if err := json.Unmarshal(body, &page); err != nil {
		return MBLabelReleasePage{}, fmt.Errorf("failed to parse musicbrainz release browse response: %w", err)
	}
	return page, nil
}

// WalkReleaseLabelPages pages through one release browse with labels, starting
// at offset 0 and advancing by the number of releases each page returned,
// until the count a page reports is reached, a page comes back empty, or
// ReleaseLabelBrowseMaxPages pages are walked. It decodes one page at a time
// and hands each page's releases to visit before fetching the next, so no
// more than one body is held. It checks ctx before each page. On error the
// walk so far is returned with it.
func WalkReleaseLabelPages(ctx context.Context, fetch ReleaseLabelPageFetch, visit func([]MBLabelRelease)) (ReleaseLabelWalk, error) {
	var walk ReleaseLabelWalk
	offset := 0
	for walk.Pages < ReleaseLabelBrowseMaxPages {
		if err := ctx.Err(); err != nil {
			return walk, err
		}
		body, err := fetch(ctx, offset)
		if err != nil {
			return walk, err
		}
		page, err := DecodeReleaseLabelPage(body)
		if err != nil {
			return walk, err
		}
		walk.Pages++
		walk.Count = page.Count
		walk.Releases += len(page.Releases)
		visit(page.Releases)
		offset += len(page.Releases)
		if len(page.Releases) == 0 || offset >= page.Count {
			return walk, nil
		}
	}
	walk.Truncated = true
	return walk, nil
}
