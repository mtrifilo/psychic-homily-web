package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

const (
	kexpBaseURL        = "https://api.kexp.org"
	kexpUserAgent      = "PsychicHomily/1.0 (radio-playlist-indexer)"
	kexpDefaultTimeout = 30 * time.Second
	kexpRateLimit      = 1 * time.Second
	// kexpHostMapBroadcastSampleSize is the number of recent broadcasts the
	// provider walks to build the program_id → host_name map used by
	// DiscoverShows. KEXP's /v2/programs/ endpoint does NOT carry host info,
	// so we derive it from the most recent broadcasts (where each show has a
	// resolved `host_names` array). 1000 broadcasts spans ~166 days at 6
	// shows/day, which covers every actively-aired program with margin.
	kexpHostMapBroadcastSampleSize = 1000
)

// KEXPProvider implements RadioPlaylistProvider for KEXP's v2 REST API.
type KEXPProvider struct {
	httpClient  *http.Client
	baseURL     string
	rateLimiter *time.Ticker
}

// NewKEXPProvider creates a new KEXP provider with rate limiting.
func NewKEXPProvider() *KEXPProvider {
	return &KEXPProvider{
		httpClient: &http.Client{
			Timeout: kexpDefaultTimeout,
		},
		baseURL:     kexpBaseURL,
		rateLimiter: time.NewTicker(kexpRateLimit),
	}
}

// NewKEXPProviderWithClient creates a KEXP provider with a custom HTTP client and base URL.
// Exported for testing with httptest servers.
func NewKEXPProviderWithClient(client *http.Client, baseURL string) *KEXPProvider {
	return &KEXPProvider{
		httpClient:  client,
		baseURL:     baseURL,
		rateLimiter: time.NewTicker(1 * time.Millisecond), // fast for tests
	}
}

// Close stops the rate limiter ticker. Should be called when the provider is no longer needed.
func (p *KEXPProvider) Close() {
	if p.rateLimiter != nil {
		p.rateLimiter.Stop()
	}
}

// DiscoverShows returns all KEXP programs (shows).
//
// PSY-509: KEXP's /v2/programs/ endpoint does NOT include host info on the
// program object — there are no `host_ids` or `host_names` fields. To attach
// host_name to each program we walk a slice of the most recent /v2/shows/
// (broadcast-level) records and build a program_id → host_names map; each
// broadcast carries a resolved `host_names` array. Host-map fetch failures
// are non-fatal: programs are still returned, just without host_name.
func (p *KEXPProvider) DiscoverShows() ([]RadioShowImport, error) {
	var allShows []RadioShowImport

	// Build program_id → host_name map from recent broadcasts.
	// Errors are logged and treated as non-fatal so program discovery still
	// works even if the host-mapping lookup fails.
	hostMap, err := p.fetchProgramHostNames()
	if err != nil {
		slog.Warn("kexp: failed to build program→host map; host_name will be nil for discovered shows",
			"error", err,
		)
		hostMap = make(map[int]string)
	} else if len(hostMap) == 0 {
		slog.Warn("kexp: program→host map is empty after fetching broadcasts; host_name will be nil for discovered shows")
	}

	url := fmt.Sprintf("%s/v2/programs/?limit=100", p.baseURL)
	for url != "" {
		<-p.rateLimiter.C

		resp, err := p.doGet(url)
		if err != nil {
			return nil, fmt.Errorf("fetching programs: %w", err)
		}

		var page kexpProgramsResponse
		if err := json.Unmarshal(resp, &page); err != nil {
			return nil, fmt.Errorf("parsing programs response: %w", err)
		}

		for _, prog := range page.Results {
			show := RadioShowImport{
				ExternalID: strconv.Itoa(prog.ID),
				Name:       prog.Name,
			}
			if prog.Description != "" {
				desc := prog.Description
				show.Description = &desc
			}
			if prog.ImageURI != "" {
				img := prog.ImageURI
				show.ImageURL = &img
			}
			// Attach host_name from broadcast-derived map. Programs that have
			// not aired in the broadcast sample window will have no entry —
			// that's fine, host_name stays nil and admins can fill it in.
			if name, ok := hostMap[prog.ID]; ok && name != "" {
				n := name
				show.HostName = &n
			}

			// PSY-405: intentionally leave ArchiveURL nil for discovered shows.
			// KEXP's per-show URL casing is not derivable from the API name
			// (e.g. "90.TEEN" → /shows/90.-teen/, "Astral Plane" → lowercased
			// /shows/astral-plane/). Any fabricated URL is wrong for roughly
			// 20 of 26 active programs. Admins set the canonical archive URL
			// via the edit drawer; the 6 seed-level shows already have one.

			allShows = append(allShows, show)
		}

		url = page.Next
	}

	return allShows, nil
}

// FetchNewEpisodes returns KEXP "shows" (broadcasts) for a program within [since, until].
// A zero until means no upper bound.
//
// NOTE: The KEXP API's program_id query parameter is silently ignored — the
// endpoint returns ALL broadcasts regardless of which program was requested.
// We still pass it (in case KEXP fixes this) but filter client-side by
// comparing each broadcast's program_id to the requested showExternalID.
func (p *KEXPProvider) FetchNewEpisodes(showExternalID string, since time.Time, until time.Time) ([]RadioEpisodeImport, error) {
	var allEpisodes []RadioEpisodeImport

	programID, err := strconv.Atoi(showExternalID)
	if err != nil {
		return nil, fmt.Errorf("invalid KEXP program ID %q: %w", showExternalID, err)
	}

	sinceStr := since.UTC().Format(time.RFC3339)
	url := fmt.Sprintf("%s/v2/shows/?program_id=%s&start_time_after=%s&limit=100&ordering=start_time",
		p.baseURL, showExternalID, sinceStr)

	if !until.IsZero() {
		untilStr := until.UTC().Format(time.RFC3339)
		url += "&start_time_before=" + untilStr
	}

	for url != "" {
		<-p.rateLimiter.C

		resp, err := p.doGet(url)
		if err != nil {
			return nil, fmt.Errorf("fetching episodes: %w", err)
		}

		var page kexpShowsResponse
		if err := json.Unmarshal(resp, &page); err != nil {
			return nil, fmt.Errorf("parsing shows response: %w", err)
		}

		for _, show := range page.Results {
			// Client-side filter: KEXP API ignores program_id param.
			if show.ProgramID != programID {
				continue
			}
			ep := parseKEXPEpisode(show, showExternalID)
			allEpisodes = append(allEpisodes, ep)
		}

		url = page.Next
	}

	return allEpisodes, nil
}

// KEXPPlaylistWindowFallback is added to a broadcast's start_time when the
// show detail response does not include an end_time. Programs are typically
// 1-4 hours long, so 5 hours covers the whole broadcast; the window reaches
// into the following broadcasts, whose filed plays FetchPlaylist drops by
// their `show` id (unfiled ones inside the window are kept; see
// kexpPlayBelongs).
const KEXPPlaylistWindowFallback = 5 * time.Hour

// kexpPlaylistFetchLeadIn starts the plays request this long before
// start_time, so a play filed under the broadcast but logged shortly before
// its start_time is fetched; the fetch range only bounds the request, and a
// play's `show` id decides whether it belongs.
const kexpPlaylistFetchLeadIn = 10 * time.Minute

// kexpPlaylistFetchTail ends the plays request this long after the window
// end, so a play filed under the broadcast that airs past end_time or the
// fallback end is fetched; the fetch range only bounds the request, and a
// play's `show` id decides whether it belongs. A filed play later than this
// is not fetched.
//
// It is defined as the playlist settle tail so that it can never exceed it: a
// longer fetch tail would let a playlist be marked final while a play inside
// the fetch range could still be filed. The two have the same length but not
// the same anchor (see RadioPlaylistSettleTail). Changing the settle tail
// changes this request range too.
const kexpPlaylistFetchTail = catalogm.RadioPlaylistSettleTail

// FetchPlaylist returns track plays for a KEXP "show" (episode).
//
// KEXP's /v2/plays endpoint does NOT support a show_id filter -- passing one is
// silently ignored and every request returns the global plays list. Instead we
// filter by broadcast time window using airdate_after/airdate_before:
//
//  1. GET /v2/shows/{id}/ to resolve the broadcast's start_time and end_time.
//  2. The broadcast window is [start_time, end_time). If end_time is missing,
//     it ends at start_time + KEXPPlaylistWindowFallback.
//  3. GET /v2/plays/?airdate_after=...&airdate_before=...&play_type=trackplay
//     over the fetch range, the window widened by kexpPlaylistFetchLeadIn and
//     kexpPlaylistFetchTail, and paginate via the `next` cursor.
//  4. Keep the plays that belong to this broadcast (kexpPlayBelongs): a play
//     KEXP files under this broadcast anywhere in the fetch range, or a play
//     with no filing inside the broadcast window (or with an air time that
//     does not parse). Positions number the kept plays densely from 0.
//
// PSY-1126: the /v2/plays endpoint's `next` cursor is computed against the
// FULL global plays archive (~millions of rows) and ignores the airdate
// window when deciding whether more pages exist. So `next` is non-empty even
// after the last in-window play -- and stays non-empty for tens of thousands
// of empty pages while offset walks the entire archive. Following it blindly
// (the original `for url != ""` loop) never terminates in practice: with the
// 1s rate limiter it would take ~10 hours / ~36k requests per episode, so the
// import is always interrupted before FetchPlaylist returns and the episode is
// persisted with ZERO plays. We therefore stop paginating as soon as a page
// returns no rows, or a row airs at or after the fetch range end. Results are
// ordered by airdate ascending; a fallback fetch range spans 5h40m, about 70-85
// trackplays at 12-15 plays/hour, which is close to the 100-row page size, so
// a range can take a second page. The loop follows `next` across pages until
// one of the two stops fires, which bounds the request count either way.
//
// If the broadcast is not found (404) we return an empty playlist rather than
// an error so callers can continue processing other episodes.
func (p *KEXPProvider) FetchPlaylist(episodeExternalID string) ([]RadioPlayImport, error) {
	// Step 1: fetch the broadcast to get its time window.
	showDetailURL := fmt.Sprintf("%s/v2/shows/%s/", p.baseURL, episodeExternalID)

	<-p.rateLimiter.C
	resp, err := p.doGet(showDetailURL)
	if err != nil {
		// KEXP returned a non-200 (including 404 for missing broadcasts) --
		// treat as "no plays" so the import pipeline can continue.
		if strings.Contains(err.Error(), "status 404") {
			return nil, nil
		}
		return nil, fmt.Errorf("fetching show detail: %w", err)
	}

	var show kexpShow
	if err := json.Unmarshal(resp, &show); err != nil {
		return nil, fmt.Errorf("parsing show detail response: %w", err)
	}

	if show.StartTime == "" {
		return nil, nil
	}

	startTime, err := time.Parse(time.RFC3339, show.StartTime)
	if err != nil {
		return nil, fmt.Errorf("parsing show start_time %q: %w", show.StartTime, err)
	}

	// Use end_time when the detail response carries one; otherwise the window
	// ends at the fixed fallback. endTime is never zero below this block.
	var endTime time.Time
	if show.EndTime != "" {
		parsed, err := time.Parse(time.RFC3339, show.EndTime)
		if err == nil && parsed.After(startTime) {
			endTime = parsed
		}
	}
	if endTime.IsZero() {
		endTime = startTime.Add(KEXPPlaylistWindowFallback)
	}

	// Step 2: fetch plays over the widened range, keeping those that belong to
	// this broadcast. A non-numeric external id parses to 0, which attributes
	// every play by the broadcast window alone.
	broadcastID, _ := strconv.Atoi(episodeExternalID)
	window := kexpBroadcastWindow{start: startTime, end: endTime}
	fetchStart := startTime.Add(-kexpPlaylistFetchLeadIn)
	fetchEnd := endTime.Add(kexpPlaylistFetchTail)
	var allPlays []RadioPlayImport
	position := 0
	unfiledPlays := 0

	url := fmt.Sprintf("%s/v2/plays/?airdate_after=%s&airdate_before=%s&play_type=trackplay&limit=100&ordering=airdate",
		p.baseURL,
		fetchStart.UTC().Format(time.RFC3339),
		fetchEnd.UTC().Format(time.RFC3339),
	)

	for url != "" {
		<-p.rateLimiter.C

		resp, err := p.doGet(url)
		if err != nil {
			return nil, fmt.Errorf("fetching plays: %w", err)
		}

		var page kexpPlaysResponse
		if err := json.Unmarshal(resp, &page); err != nil {
			return nil, fmt.Errorf("parsing plays response: %w", err)
		}

		// PSY-1126: an EMPTY results page is the real end-of-playlist signal.
		// KEXP keeps returning `next` (offset-walking the whole archive) long
		// after the in-window plays are exhausted, so the `next` cursor is not
		// trustworthy as a loop condition -- but once the airdate window is
		// consumed KEXP returns pages with zero results. We key termination off
		// the raw result count (not the count of kept plays) so a page that
		// happens to contain only airbreaks, or only plays filed under another
		// broadcast, does not prematurely stop a window whose plays continue
		// onto the next page.
		pastRange := false

		for _, kPlay := range page.Results {
			// Results are ordered by airdate ascending. Once a play airs at or
			// after the fetch range end, every later play is also out of range,
			// so we can stop. This bounds a range that spans >1 page and guards
			// against the airdate filter being ignored entirely.
			aired, airedErr := time.Parse(time.RFC3339, kPlay.Airdate)
			if airedErr == nil && !aired.Before(fetchEnd) {
				pastRange = true
				break
			}

			// Defensive: filter again even though the API was asked to return
			// only trackplays, in case future API changes relax that filter.
			if kPlay.PlayType != "trackplay" {
				continue
			}

			if !kexpPlayBelongs(kPlay, broadcastID, aired, airedErr == nil, window) {
				continue
			}
			if broadcastID != 0 && kPlay.BroadcastID == 0 {
				unfiledPlays++
			}

			play := parseKEXPPlay(kPlay, position)
			allPlays = append(allPlays, play)
			position++
		}

		// Stop when this page returned no rows (range exhausted -> KEXP now
		// emits empty pages) or when we crossed the fetch range end. Either
		// signals we've consumed the range; following `next` further only
		// walks empty pages.
		if len(page.Results) == 0 || pastRange {
			break
		}

		url = page.Next
	}

	// unfiledPlays counts the kept trackplays that carried no broadcast id while
	// this broadcast has one. They were attributed by the broadcast window
	// alone, which also keeps a neighbouring broadcast's plays that air inside
	// it; the warning makes that fallback visible.
	if unfiledPlays > 0 {
		slog.Warn("kexp: trackplays without a broadcast id kept by air time",
			"episode_external_id", episodeExternalID,
			"unfiled_plays", unfiledPlays,
		)
	}

	return allPlays, nil
}

// kexpBroadcastWindow is a broadcast's own air window, [start, end).
type kexpBroadcastWindow struct {
	start, end time.Time
}

// kexpPlayBelongs reports whether a play fetched for broadcast broadcastID
// belongs to it. KEXP files every play under one broadcast, and a play near a
// boundary can air after the next broadcast's start_time while still filed
// under the earlier one, so the filing decides, not the air time. A play with
// no filing (BroadcastID zero), or fetched for a broadcast with no numeric id (zero),
// belongs only when it aired inside the broadcast window; one whose air time
// does not parse (airedOK false) is kept, as the time window cannot place it.
func kexpPlayBelongs(play kexpPlay, broadcastID int, aired time.Time, airedOK bool, window kexpBroadcastWindow) bool {
	if play.BroadcastID != 0 && broadcastID != 0 {
		return int(play.BroadcastID) == broadcastID
	}
	if !airedOK {
		return true
	}
	return !aired.Before(window.start) && aired.Before(window.end)
}

// kexpBroadcastRef is a play's `show` broadcast id. Any value other than a JSON
// integer literal (null, a string, a float such as 66783.0, an object) decodes
// to 0, and an absent field stays 0, so a change in the field's shape turns
// attribution off instead of failing the whole page.
type kexpBroadcastRef int

func (r *kexpBroadcastRef) UnmarshalJSON(b []byte) error {
	var n int
	if err := json.Unmarshal(b, &n); err != nil {
		n = 0
	}
	*r = kexpBroadcastRef(n)
	return nil
}

// =============================================================================
// Internal helpers
// =============================================================================

// doGet performs an HTTP GET with the KEXP user agent and returns the response body.
func (p *KEXPProvider) doGet(url string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("User-Agent", kexpUserAgent)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // deferred Close; nothing actionable on failure

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		// PSY-887: wrap with RadioHTTPError so the fetch-service circuit
		// breaker can classify (429 → transient, other non-OK → permanent)
		// via errors.As without parsing the error string.
		return nil, newRadioHTTPError("KEXP API", resp.StatusCode, string(body))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response body: %w", err)
	}

	return body, nil
}

// fetchProgramHostNames builds a program_id → host_name map by walking the
// most recent broadcasts on /v2/shows/.
//
// PSY-509: KEXP's /v2/programs/ endpoint omits host info entirely (no
// host_ids, no host_names). The /v2/shows/ endpoint, however, includes a
// resolved `host_names` array on every broadcast. Sampling the most-recent
// broadcasts and keeping the first host_names seen per program gives us a
// best-effort mapping for every actively-aired program in O(1) batches of
// API calls.
//
// Returns a partial map plus an error if pagination fails; caller is
// expected to log and continue with the (possibly empty) partial map.
func (p *KEXPProvider) fetchProgramHostNames() (map[int]string, error) {
	hostMap := make(map[int]string)

	pageLimit := 100
	if kexpHostMapBroadcastSampleSize < pageLimit {
		pageLimit = kexpHostMapBroadcastSampleSize
	}

	url := fmt.Sprintf("%s/v2/shows/?ordering=-start_time&limit=%d", p.baseURL, pageLimit)
	pagesFetched := 0
	totalSeen := 0

	for url != "" && totalSeen < kexpHostMapBroadcastSampleSize {
		<-p.rateLimiter.C

		resp, err := p.doGet(url)
		if err != nil {
			slog.Warn("kexp: error fetching shows for host map",
				"error", err,
				"pages_fetched", pagesFetched,
				"programs_resolved", len(hostMap),
			)
			return hostMap, fmt.Errorf("fetching shows for host map: %w", err)
		}

		var page kexpShowListingsResponse
		if err := json.Unmarshal(resp, &page); err != nil {
			slog.Warn("kexp: error parsing shows response for host map",
				"error", err,
				"pages_fetched", pagesFetched,
				"programs_resolved", len(hostMap),
			)
			return hostMap, fmt.Errorf("parsing shows response for host map: %w", err)
		}

		pagesFetched++
		for _, sh := range page.Results {
			totalSeen++
			if sh.Program == 0 {
				continue
			}
			// Skip if we already have this program — keeps the most recent
			// host attribution because results are ordered by -start_time.
			if _, ok := hostMap[sh.Program]; ok {
				continue
			}
			if len(sh.HostNames) == 0 {
				continue
			}
			// Some KEXP broadcasts (overnight automation, "Guest DJ" filler)
			// have empty-string entries — filter those out.
			var clean []string
			for _, n := range sh.HostNames {
				if n != "" {
					clean = append(clean, n)
				}
			}
			if len(clean) == 0 {
				continue
			}
			hostMap[sh.Program] = strings.Join(clean, ", ")
		}

		url = page.Next
	}

	slog.Info("kexp: built program→host map from recent broadcasts",
		"pages_fetched", pagesFetched,
		"broadcasts_scanned", totalSeen,
		"programs_resolved", len(hostMap),
	)

	return hostMap, nil
}

// parseKEXPEpisode converts a KEXP show (broadcast) into our episode import DTO.
//
// PSY-813: The /v2/shows/ LIST endpoint (used by FetchNewEpisodes) does NOT
// include `end_time` or `archive_url` on its result objects — only the
// /v2/shows/{id}/ DETAIL endpoint (used by FetchPlaylist) carries them. As a
// result, episodes imported via FetchNewEpisodes ALWAYS land with
// DurationMinutes == nil and ArchiveURL == nil. The defensive `!= ""` guards
// below make that nil outcome graceful instead of a panic or garbage value.
// If/when callers need duration or archive URL populated, they must round-trip
// through the detail endpoint (currently only FetchPlaylist does so, and only
// to compute its playlist time window — it does not back-fill the episode
// record).
func parseKEXPEpisode(show kexpShow, programExternalID string) RadioEpisodeImport {
	ep := RadioEpisodeImport{
		ExternalID:     strconv.Itoa(show.ID),
		ShowExternalID: programExternalID,
	}

	// Parse start_time to extract air_date and air_time, and PRESERVE the full
	// RFC3339 instants as the episode's frozen air window (PSY-1152) — previously
	// these were decomposed into date/time/duration and the instants discarded.
	if show.StartTime != "" {
		if t, err := time.Parse(time.RFC3339, show.StartTime); err == nil {
			airDate := t.Format("2006-01-02")
			airTime := t.Format("15:04:05")
			ep.AirDate = airDate
			ep.AirTime = &airTime
			start := t
			ep.StartsAt = &start

			// Window end + duration, only for a forward window (end > start). A
			// backwards end < start (clock-skewed feed) would violate the DB
			// air-window CHECK (ends_at >= starts_at) and drop the whole episode;
			// the strict end.After(t) guard also skips a pointless zero-length
			// end == start window. Leave EndsAt nil instead (unbounded → never
			// falsely live), mirroring the dur > 0 guard.
			if show.EndTime != "" {
				if end, err := time.Parse(time.RFC3339, show.EndTime); err == nil && end.After(t) {
					ep.EndsAt = &end
					if dur := int(end.Sub(t).Minutes()); dur > 0 {
						ep.DurationMinutes = &dur
					}
				}
			}
		}
	}

	if show.ProgramName != "" {
		name := show.ProgramName
		ep.Title = &name
	}

	if show.ArchiveURL != "" {
		archive := show.ArchiveURL
		ep.ArchiveURL = &archive
	}

	return ep
}

// kexpLivePlaysLimit is how many recent plays the live now-playing fetch
// pulls: 1 current + headroom for 4 distinct recent artists even with
// back-to-back same-artist spins and interleaved airbreaks.
const kexpLivePlaysLimit = 10

// FetchLiveNowPlaying returns KEXP's current broadcast (PSY-1022).
// KEXP is single-stream, so channel is ignored.
//
// Two time-boxed calls: /v2/shows/?limit=1 (current program + hosts — the
// play record carries only a broadcast-instance id, not the program) and
// /v2/plays/?limit=N (current track + recent plays). KEXP broadcasts 24/7,
// so a successful shows lookup means on-air.
func (p *KEXPProvider) FetchLiveNowPlaying(_ string) (*RadioLiveNowPlaying, error) {
	showBody, err := radioLiveGet(p.httpClient, fmt.Sprintf("%s/v2/shows/?limit=1", p.baseURL), kexpUserAgent, "KEXP API")
	if err != nil {
		return nil, fmt.Errorf("fetching current show: %w", err)
	}
	var shows kexpLiveShowsResponse
	if err := json.Unmarshal(showBody, &shows); err != nil {
		return nil, fmt.Errorf("parsing current show response: %w", err)
	}
	if len(shows.Results) == 0 || shows.Results[0].ProgramName == "" {
		return nil, nil // no current broadcast reported
	}
	current := shows.Results[0]

	live := &RadioLiveNowPlaying{ShowName: current.ProgramName}
	if current.Program > 0 {
		ext := strconv.Itoa(current.Program)
		live.ShowExternalID = &ext
	}
	if host := strings.Join(nonEmptyStrings(current.HostNames), ", "); host != "" {
		live.HostName = &host
	}

	playsBody, err := radioLiveGet(p.httpClient, fmt.Sprintf("%s/v2/plays/?limit=%d", p.baseURL, kexpLivePlaysLimit), kexpUserAgent, "KEXP API")
	if err != nil {
		return nil, fmt.Errorf("fetching current plays: %w", err)
	}
	var plays kexpPlaysResponse
	if err := json.Unmarshal(playsBody, &plays); err != nil {
		return nil, fmt.Errorf("parsing current plays response: %w", err)
	}

	for i, kPlay := range plays.Results {
		if kPlay.PlayType != "trackplay" || kPlay.Artist == "" {
			continue // airbreaks carry no track
		}
		play := parseKEXPPlay(kPlay, 0)
		if i == 0 {
			// The newest play is only "now playing" if it's the head of the
			// feed; a leading airbreak means we're between tracks.
			live.CurrentTrack = &play
		} else {
			live.RecentTracks = append(live.RecentTracks, play)
		}
	}

	return live, nil
}

// FetchCurrentAirings returns KEXP's currently-airing broadcast as a windowed
// episode import (PSY-1509). KEXP is single-stream, so channel is ignored.
//
// Two time-boxed calls:
//   - /v2/shows/?limit=1 — the current broadcast instance (id, program,
//     program_name, start_time). The API publishes no end_time on broadcasts
//     (neither the list nor the detail response carries the field — the
//     long-standing PSY-813 observation), so the end bound comes from…
//   - /v2/timeslots/ — KEXP's weekly grid (weekday, start_time, end_time per
//     program), from which the slot covering this broadcast yields the airing's
//     end instant. No covering slot (a special broadcast) → EndsAt stays nil —
//     honest degradation: the row is created but can never be "live", and the
//     end-resolution failure never drops the airing itself.
func (p *KEXPProvider) FetchCurrentAirings(_ string) ([]RadioAiring, error) {
	body, err := radioLiveGet(p.httpClient, fmt.Sprintf("%s/v2/shows/?limit=1", p.baseURL), kexpUserAgent, "KEXP API")
	if err != nil {
		return nil, fmt.Errorf("fetching current broadcast: %w", err)
	}
	var page kexpLiveShowsResponse
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("parsing current broadcast response: %w", err)
	}
	if len(page.Results) == 0 {
		return nil, nil
	}
	current := page.Results[0]
	if current.ID <= 0 || current.Program <= 0 || current.StartTime == "" {
		return nil, nil // not an identifiable airing — never guess
	}
	start, err := time.Parse(time.RFC3339, current.StartTime)
	if err != nil {
		return nil, fmt.Errorf("parsing current broadcast start_time %q: %w", current.StartTime, err)
	}

	airDate := start.Format("2006-01-02")
	airTime := start.Format("15:04:05")
	ep := RadioEpisodeImport{
		ExternalID:     strconv.Itoa(current.ID),
		ShowExternalID: strconv.Itoa(current.Program),
		AirDate:        airDate,
		AirTime:        &airTime,
		StartsAt:       &start,
	}
	if current.ProgramName != "" {
		title := current.ProgramName
		ep.Title = &title
	}
	if end := p.resolveAiringEnd(current.Program, start); end != nil {
		ep.EndsAt = end
		if dur := int(end.Sub(start).Minutes()); dur > 0 {
			ep.DurationMinutes = &dur
		}
	}
	return []RadioAiring{{
		ShowExternalID: strconv.Itoa(current.Program),
		ShowName:       current.ProgramName,
		Episode:        ep,
	}}, nil
}

// kexpTimeslotStartGraceMinutes tolerates a broadcast starting slightly BEFORE
// its grid slot (a DJ handing over a couple of minutes early). Late starts
// (observed: Drive Time at 16:01:04 for a 16:00 slot) are covered by the slot
// window itself — including a late start that slips past midnight, which is
// matched against the PREVIOUS calendar day's slot (see the day-offset loop).
const kexpTimeslotStartGraceMinutes = 10

// kexpTimeslotMaxPages caps the timeslot-grid pagination walk. The grid is
// small today (~59 rows, one page), but the endpoint is paginated like every
// other KEXP list endpoint, so we follow `next` rather than silently reading
// only page one — a program whose slot sorted past the first page would
// otherwise never resolve an end bound. The cap (500 rows) is a runaway guard
// for this fast-ticker path, not a real limit.
const kexpTimeslotMaxPages = 5

// resolveAiringEnd resolves a KEXP broadcast's end instant from the /v2/timeslots/
// weekly grid: the date-valid slot for the same program whose window covers the
// broadcast's start — checked against BOTH the start's own calendar day and the
// previous day, because a slot that wraps past midnight (e.g. Friday 23:00–01:00)
// must still cover a broadcast that starts a few minutes after midnight (Saturday
// 00:05): that broadcast's weekday no longer matches the slot's, but the slot is
// still in progress. Best-effort — any failure (fetch, parse, no covering slot)
// returns nil so the airing is still ingested, just unbounded (never falsely live).
func (p *KEXPProvider) resolveAiringEnd(programID int, start time.Time) *time.Time {
	url := fmt.Sprintf("%s/v2/timeslots/?limit=100", p.baseURL)
	for pages := 0; url != "" && pages < kexpTimeslotMaxPages; pages++ {
		body, err := radioLiveGet(p.httpClient, url, kexpUserAgent, "KEXP API")
		if err != nil {
			slog.Warn("kexp: fetching timeslot grid for airing end failed", "error", err)
			return nil
		}
		var page kexpTimeslotsResponse
		if err := json.Unmarshal(body, &page); err != nil {
			slog.Warn("kexp: parsing timeslot grid for airing end failed", "error", err)
			return nil
		}
		for i := range page.Results {
			if end := timeslotAiringEnd(&page.Results[i], programID, start); end != nil {
				return end
			}
		}
		url = page.Next
	}
	return nil
}

// timeslotAiringEnd reports the end instant a single grid slot implies for the
// broadcast, or nil when the slot doesn't cover it. dayOffset 0 checks the
// slot materialized on the broadcast's own local calendar day; -1 checks the
// previous day's materialization (a midnight-wrapping slot still in progress).
func timeslotAiringEnd(slot *kexpTimeslot, programID int, start time.Time) *time.Time {
	if slot.Program != programID {
		return nil
	}
	s, sok := clockMinutes(slot.StartTime)
	e, eok := clockMinutes(slot.EndTime)
	if !sok || !eok {
		return nil
	}
	if e == s {
		return nil // malformed zero-length slot — NOT a 24h wrap; never match it
	}
	if e < s {
		e += 24 * 60 // slot wraps past midnight
	}
	startClock := start.Hour()*60 + start.Minute()

	for _, dayOffset := range []int{0, -1} {
		day := start.AddDate(0, 0, dayOffset)
		// KEXP weekday convention is ISO-like: 1=Monday … 7=Sunday (verified
		// against a known Thursday broadcast → weekday 4). Go: 0=Sunday.
		if slot.Weekday != (int(day.Weekday())+6)%7+1 {
			continue
		}
		// Slot validity range against the slot's own calendar day
		// (start_date/end_date are dates; end_date null = open).
		dayDate := day.Format("2006-01-02")
		if slot.StartDate != "" && dayDate < slot.StartDate {
			continue
		}
		if slot.EndDate != nil && *slot.EndDate != "" && dayDate > *slot.EndDate {
			continue
		}
		// The broadcast's clock position relative to the slot's day: a start on
		// the day AFTER the slot's day sits 24h into the slot's timeline.
		c := startClock - dayOffset*24*60
		if !clockInWindow(c, s-kexpTimeslotStartGraceMinutes, e) {
			continue
		}
		// End instant: the slot's calendar day at the slot's end clock, in the
		// broadcast's own zone offset; a wrapped end lands on the next day.
		endDay := day
		endMins := e
		if endMins >= 24*60 {
			endDay = day.AddDate(0, 0, 1)
			endMins -= 24 * 60
		}
		end := time.Date(endDay.Year(), endDay.Month(), endDay.Day(), endMins/60, endMins%60, 0, 0, start.Location())
		if !end.After(start) {
			continue // defensive: never emit a non-forward window; the other day offset may still cover
		}
		return &end
	}
	return nil
}

// clockMinutes parses an "HH:MM:SS" grid clock into minutes since midnight.
func clockMinutes(clock string) (int, bool) {
	t, err := time.Parse("15:04:05", clock)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// clockInWindow reports whether clock minutes c lies in [from, to).
func clockInWindow(c, from, to int) bool {
	return c >= from && c < to
}

// nonEmptyStrings filters empty entries (defensive against sparse host_names).
func nonEmptyStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// parseKEXPPlay converts a KEXP play into our play import DTO.
func parseKEXPPlay(kPlay kexpPlay, position int) RadioPlayImport {
	play := RadioPlayImport{
		Position:          position,
		ArtistName:        kPlay.Artist,
		IsLivePerformance: kPlay.IsLive,
		IsRequest:         kPlay.IsRequest,
	}

	// KEXP plays carry a stable numeric id; stringify it (plain "12345", not
	// namespaced — dedup_key is scoped per episode_id) so re-imports dedup by id
	// rather than by content hash. Guard id <= 0 (missing/zero) → leave nil so the
	// content-hash fallback applies and we never write an empty dedup_key.
	if kPlay.ID > 0 {
		pid := strconv.Itoa(kPlay.ID)
		play.ProviderPlayID = &pid
	}

	if kPlay.Song != "" {
		play.TrackTitle = &kPlay.Song
	}
	if kPlay.Album != "" {
		play.AlbumTitle = &kPlay.Album
	}
	if len(kPlay.Labels) > 0 && kPlay.Labels[0] != "" {
		label := kPlay.Labels[0]
		play.LabelName = &label
	}
	if kPlay.ReleaseDate != "" {
		if year := parseReleaseYear(kPlay.ReleaseDate); year > 0 {
			play.ReleaseYear = &year
		}
	}
	if kPlay.RotationStatus != "" {
		play.RotationStatus = &kPlay.RotationStatus
	}
	if kPlay.Comment != "" {
		play.DJComment = &kPlay.Comment
	}
	// MusicBrainz IDs — `artist_ids` is an array; take the first.
	if len(kPlay.ArtistIDs) > 0 && kPlay.ArtistIDs[0] != "" {
		mbArtist := kPlay.ArtistIDs[0]
		play.MusicBrainzArtistID = &mbArtist
	}
	if kPlay.MusicBrainzReleaseID != "" {
		play.MusicBrainzReleaseID = &kPlay.MusicBrainzReleaseID
	}
	if kPlay.MusicBrainzRecordingID != "" {
		play.MusicBrainzRecordingID = &kPlay.MusicBrainzRecordingID
	}

	// Parse air timestamp
	if kPlay.Airdate != "" {
		if t, err := time.Parse(time.RFC3339, kPlay.Airdate); err == nil {
			play.AirTimestamp = &t
		}
	}

	return play
}

// parseReleaseYear extracts a year from a date string.
// Handles: "2026", "2026-01-15", "2026-01-15T00:00:00Z", etc.
func parseReleaseYear(dateStr string) int {
	if len(dateStr) < 4 {
		return 0
	}
	year, err := strconv.Atoi(dateStr[:4])
	if err != nil {
		return 0
	}
	if year < 1900 || year > 2100 {
		return 0
	}
	return year
}

// =============================================================================
// KEXP API response types (not exported — internal to provider)
// =============================================================================

type kexpPaginatedResponse struct {
	Next  string `json:"next"`
	Count int    `json:"count"`
}

type kexpProgramsResponse struct {
	kexpPaginatedResponse
	Results []kexpProgram `json:"results"`
}

type kexpProgram struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ImageURI    string `json:"image_uri"`
	// PSY-509: KEXP's /v2/programs/ endpoint does NOT carry host info on
	// programs (no host_ids, no host_names). Host attribution is derived
	// from the broadcast-level /v2/shows/ endpoint via fetchProgramHostNames.
	IsActive bool `json:"is_active"`
}

// kexpShowListing models the broadcast-level /v2/shows/ response used by
// fetchProgramHostNames. Note this differs from kexpShow (used by
// FetchNewEpisodes/FetchPlaylist): the listing uses the API's actual field
// names (`program`, `host_names`) instead of the legacy `program_id` /
// id-based shape that the older code paths assume.
type kexpShowListingsResponse struct {
	kexpPaginatedResponse
	Results []kexpShowListing `json:"results"`
}

type kexpShowListing struct {
	ID        int      `json:"id"`
	Program   int      `json:"program"`
	HostNames []string `json:"host_names"`
}

type kexpShowsResponse struct {
	kexpPaginatedResponse
	Results []kexpShow `json:"results"`
}

// kexpLiveShowsResponse is the /v2/shows/?limit=1 shape shared by the live
// now-playing fetch (program reference, display name, resolved host names —
// kexpShow drops host_names; kexpShowListing drops program_name) and the
// airing-feed ingestion (PSY-1509: additionally the broadcast instance's own
// id + start instant).
type kexpLiveShowsResponse struct {
	Results []struct {
		ID          int      `json:"id"`
		Program     int      `json:"program"`
		ProgramName string   `json:"program_name"`
		HostNames   []string `json:"host_names"`
		StartTime   string   `json:"start_time"`
	} `json:"results"`
}

// kexpTimeslotsResponse models /v2/timeslots/ — KEXP's weekly grid, the only
// place the API publishes an end bound for a broadcast (the /v2/shows list and
// detail responses carry no end_time — see FetchCurrentAirings). weekday is
// ISO-like (1=Monday). Paginated like every other KEXP list endpoint.
type kexpTimeslotsResponse struct {
	kexpPaginatedResponse
	Results []kexpTimeslot `json:"results"`
}

type kexpTimeslot struct {
	Program   int     `json:"program"`
	Weekday   int     `json:"weekday"`
	StartDate string  `json:"start_date"`
	EndDate   *string `json:"end_date"`
	StartTime string  `json:"start_time"`
	EndTime   string  `json:"end_time"`
}

type kexpShow struct {
	ID int `json:"id"`
	// The API names the program reference `program` (an int program ID), not
	// `program_id`. The wrong tag left ProgramID at 0, so FetchNewEpisodes'
	// client-side program filter dropped every broadcast.
	ProgramID   int    `json:"program"`
	ProgramName string `json:"program_name"`
	StartTime   string `json:"start_time"`
	EndTime     string `json:"end_time"`
	ArchiveURL  string `json:"archive_url"`
}

type kexpPlaysResponse struct {
	kexpPaginatedResponse
	Results []kexpPlay `json:"results"`
}

type kexpPlay struct {
	ID             int      `json:"id"`
	PlayType       string   `json:"play_type"`
	Airdate        string   `json:"airdate"`
	Artist         string   `json:"artist"`
	Song           string   `json:"song"`
	Album          string   `json:"album"`
	Labels         []string `json:"labels"`
	ReleaseDate    string   `json:"release_date"`
	RotationStatus string   `json:"rotation_status"`
	IsLive         bool     `json:"is_live"`
	IsRequest      bool     `json:"is_request"`
	Comment        string   `json:"comment"`
	// KEXP exposes MusicBrainz artist IDs as an array (`artist_ids`); release
	// and recording are scalars (`release_id`, `recording_id`). There is no
	// `is_new` field on the play.
	ArtistIDs              []string `json:"artist_ids"`
	MusicBrainzReleaseID   string   `json:"release_id"`
	MusicBrainzRecordingID string   `json:"recording_id"`
	// BroadcastID is the id of the broadcast KEXP files the play under (wire
	// name `show`; the same id as the episode's external id, not the program
	// id). Zero when the field is absent, null or not a whole number.
	BroadcastID kexpBroadcastRef `json:"show"`
}
