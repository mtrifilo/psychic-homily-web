package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/services/contracts"
	servicesshared "psychic-homily-backend/internal/services/shared"
)

// GET /radio/station-previews answers, for a short list of station slugs, each
// station's newest aired episode and its now-playing payload in one request.

const (
	// maxStationPreviewSlugs is the number of stations the home's radio section
	// shows (STATIONS in frontend/features/home/components/LatestRadioShows.tsx);
	// a longer list from that page fails the whole request, so the two move
	// together. A longer list is refused rather than fanned out: every station
	// costs a slug lookup, an episode query and possibly provider calls, all on
	// one request of the anonymous per-IP read budget.
	maxStationPreviewSlugs = 3

	// maxStationPreviewSlugLength bounds one slug. Station slugs are short
	// words joined by hyphens; anything longer cannot name a station.
	maxStationPreviewSlugLength = 100

	// stationPreviewWaitBudget bounds how long the request waits for any one
	// station. Each live provider HTTP call is already capped at 3s
	// (radioLiveFetchTimeout in the catalog service), but that does not cap a
	// station: KEXP makes two calls in sequence, database reads surround them,
	// and a request that arrives during another request's cache fill waits for
	// that fill. 4s lets a single-call provider use its whole call budget; a
	// cold KEXP fetch whose two calls together pass it answers "timeout" even
	// though the service would still succeed. A station past the bound answers
	// "timeout"; its read keeps running and, on success, fills the now-playing
	// cache for the next request.
	stationPreviewWaitBudget = 4 * time.Second
)

// Outcome of one station, or of one half of it. A station that is not "ok"
// carries the same value in both halves and no data.
const (
	stationPreviewStatusOK       = "ok"
	stationPreviewStatusNotFound = "not_found"
	stationPreviewStatusError    = "error"
	stationPreviewStatusTimeout  = "timeout"
)

var (
	// errStationPreviewWaitOver marks a read abandoned because the wait bound
	// passed or the client went away.
	errStationPreviewWaitOver = errors.New("station preview wait bound passed")
	// errStationPreviewReadPanicked is the result of a read that panicked.
	errStationPreviewReadPanicked = errors.New("station preview read panicked")
)

// RadioStationPreviewReader is what the station previews endpoint reads.
type RadioStationPreviewReader interface {
	ResolveStationIDBySlug(slug string) (uint, error)
	GetStationEpisodes(stationID uint, limit, offset int) ([]*contracts.RadioStationEpisodeRow, int64, error)
	GetStationNowPlaying(stationID uint) (*contracts.RadioNowPlayingResponse, error)
}

// RadioStationPreviewsHandler serves GET /radio/station-previews.
type RadioStationPreviewsHandler struct {
	reader     RadioStationPreviewReader
	waitBudget time.Duration
}

// NewRadioStationPreviewsHandler creates a RadioStationPreviewsHandler.
func NewRadioStationPreviewsHandler(reader RadioStationPreviewReader) *RadioStationPreviewsHandler {
	return &RadioStationPreviewsHandler{reader: reader, waitBudget: stationPreviewWaitBudget}
}

// GetRadioStationPreviewsRequest names the stations to preview. maxLength is a
// coarse transport bound; the per-slug rules are checked in
// parseStationPreviewSlugs.
type GetRadioStationPreviewsRequest struct {
	Slugs string `query:"slugs" required:"true" minLength:"1" maxLength:"512" doc:"Comma-separated station slugs: 1 to 3, no repeats. Each is matched as a slug only; a numeric ID answers not_found unless a station has that slug." example:"kexp,wfmu,nts-radio"`
}

// RadioStationPreview is one requested station's previews. LatestEpisode and
// NowPlaying are sent as null whenever their status says so, although the
// generated TypeScript types them as present: Huma cannot mark a struct
// reference nullable.
type RadioStationPreview struct {
	Slug                string                             `json:"slug" doc:"The requested slug"`
	Status              string                             `json:"status" enum:"ok,not_found,error,timeout" doc:"Outcome of the station lookup: ok, not_found, error, or timeout past the wait bound. When not ok, both halves carry this status and no data; when ok, each half has its own status."`
	LatestEpisode       *contracts.RadioStationEpisodeRow  `json:"latest_episode" doc:"The station's newest aired episode. Null when latest_episode_status is not ok, or when it is ok and the station has none."`
	LatestEpisodeStatus string                             `json:"latest_episode_status" enum:"ok,not_found,error,timeout" doc:"Outcome of the latest-episode read"`
	NowPlaying          *contracts.RadioNowPlayingResponse `json:"now_playing" doc:"The same payload as GET /radio-stations/{slug}/now-playing. Null when now_playing_status is not ok."`
	NowPlayingStatus    string                             `json:"now_playing_status" enum:"ok,not_found,error,timeout" doc:"Outcome of the now-playing read"`
}

// GetRadioStationPreviewsResponse carries one preview per requested slug.
type GetRadioStationPreviewsResponse struct {
	Body struct {
		Stations []RadioStationPreview `json:"stations" doc:"One entry per requested slug, in request order"`
	}
}

// GetRadioStationPreviewsHandler handles GET /radio/station-previews. Only a
// malformed slug list fails the request (422). Each station answers on its
// own: an unknown slug, a failed read, or a read still running when the wait
// bound passes marks that station (or that half of it) in a 200 and never
// holds the other stations.
func (h *RadioStationPreviewsHandler) GetRadioStationPreviewsHandler(ctx context.Context, req *GetRadioStationPreviewsRequest) (*GetRadioStationPreviewsResponse, error) {
	slugs, err := parseStationPreviewSlugs(req.Slugs)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}

	waitCtx, cancel := context.WithTimeout(ctx, h.waitBudget)
	defer cancel()

	stations := make([]RadioStationPreview, len(slugs))
	var wg sync.WaitGroup
	for i, slug := range slugs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stations[i] = h.previewStation(waitCtx, slug)
		}()
	}
	wg.Wait()

	resp := &GetRadioStationPreviewsResponse{}
	resp.Body.Stations = stations
	return resp, nil
}

// parseStationPreviewSlugs splits and checks the slug list: 1 to
// maxStationPreviewSlugs non-empty slugs, none longer than
// maxStationPreviewSlugLength, no repeats, each valid UTF-8 with no control
// characters. Surrounding spaces are trimmed. The byte checks keep garbage
// out of the database, where an invalid encoding is a query error (logged as
// a failure) rather than a miss.
func parseStationPreviewSlugs(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	if len(parts) > maxStationPreviewSlugs {
		return nil, fmt.Errorf("slugs names %d stations; at most %d are allowed", len(parts), maxStationPreviewSlugs)
	}
	slugs := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		slug := strings.TrimSpace(part)
		switch {
		case slug == "":
			return nil, errors.New("slugs contains an empty station slug")
		case len(slug) > maxStationPreviewSlugLength:
			return nil, fmt.Errorf("a station slug is longer than %d characters", maxStationPreviewSlugLength)
		case !utf8.ValidString(slug) || strings.IndexFunc(slug, unicode.IsControl) >= 0:
			return nil, errors.New("a station slug contains invalid characters")
		case seen[slug]:
			return nil, errors.New("a station slug is repeated")
		}
		seen[slug] = true
		slugs = append(slugs, slug)
	}
	return slugs, nil
}

// previewStation resolves one slug, then starts its two halves together so a
// slow provider behind now-playing does not hold the episode back. Both waits
// share ctx's deadline and awaitRead prefers a delivered result, so awaiting
// them one after the other neither adds time nor misreports a finished half.
func (h *RadioStationPreviewsHandler) previewStation(ctx context.Context, slug string) RadioStationPreview {
	stationID, err := awaitRead(ctx, startRead(func() (uint, error) {
		return h.reader.ResolveStationIDBySlug(slug)
	}))
	if err == nil && ctx.Err() != nil {
		// The lookup finished just as the wait ended; starting reads nobody
		// will wait for would only add load.
		err = errStationPreviewWaitOver
	}
	if err != nil {
		status := classifyStationPreviewError(err)
		logStationPreviewFailure(ctx, slug, "resolve", status, err)
		return RadioStationPreview{Slug: slug, Status: status, LatestEpisodeStatus: status, NowPlayingStatus: status}
	}

	episodesRead := startRead(func() ([]*contracts.RadioStationEpisodeRow, error) {
		rows, _, err := h.reader.GetStationEpisodes(stationID, 1, 0)
		return rows, err
	})
	nowPlayingRead := startRead(func() (*contracts.RadioNowPlayingResponse, error) {
		return h.reader.GetStationNowPlaying(stationID)
	})

	preview := RadioStationPreview{Slug: slug, Status: stationPreviewStatusOK}
	episodes, err := awaitRead(ctx, episodesRead)
	preview.LatestEpisodeStatus = classifyStationPreviewError(err)
	if err != nil {
		logStationPreviewFailure(ctx, slug, "latest_episode", preview.LatestEpisodeStatus, err)
	} else if len(episodes) > 0 {
		preview.LatestEpisode = episodes[0]
	}

	preview.NowPlaying, err = awaitRead(ctx, nowPlayingRead)
	preview.NowPlayingStatus = classifyStationPreviewError(err)
	if err != nil {
		logStationPreviewFailure(ctx, slug, "now_playing", preview.NowPlayingStatus, err)
	}
	return preview
}

// stationPreviewRead is one read's result, delivered once on its channel.
type stationPreviewRead[T any] struct {
	value T
	err   error
}

// startRead runs read on its own goroutine and returns the channel its result
// arrives on. The channel is buffered, so a read nobody waits for any more
// still finishes without blocking. The service reads take no context and
// cannot be cancelled; an abandoned read runs to completion and its result is
// dropped. GoSafe contains a panic (and reports it with its stack); the
// deferred send still delivers errStationPreviewReadPanicked, so the caller
// answers "error" at once instead of waiting out the bound.
func startRead[T any](read func() (T, error)) <-chan stationPreviewRead[T] {
	done := make(chan stationPreviewRead[T], 1)
	servicesshared.GoSafe(context.Background(), "radio_station_preview_read", func() {
		out := stationPreviewRead[T]{err: errStationPreviewReadPanicked}
		defer func() { done <- out }()
		out.value, out.err = read()
	})
	return done
}

// awaitRead waits for a started read until ctx is done, then returns
// errStationPreviewWaitOver. A result already delivered wins over a done ctx:
// select picks at random among ready cases, and a half that finished early
// must not be reported as timed out because the other half used the budget.
func awaitRead[T any](ctx context.Context, read <-chan stationPreviewRead[T]) (T, error) {
	select {
	case out := <-read:
		return out.value, out.err
	default:
	}
	select {
	case out := <-read:
		return out.value, out.err
	case <-ctx.Done():
		var zero T
		return zero, errStationPreviewWaitOver
	}
}

// classifyStationPreviewError maps a read's error onto a preview status.
func classifyStationPreviewError(err error) string {
	if err == nil {
		return stationPreviewStatusOK
	}
	if errors.Is(err, errStationPreviewWaitOver) {
		return stationPreviewStatusTimeout
	}
	var radioErr *apperrors.RadioError
	if errors.As(err, &radioErr) && radioErr.Code == apperrors.CodeRadioStationNotFound {
		return stationPreviewStatusNotFound
	}
	return stationPreviewStatusError
}

// logStationPreviewFailure records a station-level failure. These never
// surface as an HTTP error status, so this line is the only trace of them.
// An unknown slug is expected input, not a failure, and is not logged. A wait
// ended by the client leaving is not a slow station either: only a passed
// deadline logs as a timeout, so the warning keeps meaning provider or
// database slowness.
func logStationPreviewFailure(ctx context.Context, slug, read, status string, err error) {
	switch status {
	case stationPreviewStatusTimeout:
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return
		}
		logger.FromContext(ctx).Warn("radio_station_preview_timeout",
			"station_slug", slug, "read", read)
	case stationPreviewStatusError:
		logger.FromContext(ctx).Error("radio_station_preview_failed",
			"station_slug", slug, "read", read, "error", err.Error())
	}
}
