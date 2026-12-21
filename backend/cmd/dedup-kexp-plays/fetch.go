package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"psychic-homily-backend/internal/services/catalog"
)

// playlistFetcher returns the plays KEXP files under one broadcast plus the
// plays KEXP filed under no broadcast that aired inside its window.
// *catalog.KEXPProvider implements it; each of its requests waits on the
// provider's own rate limiter.
type playlistFetcher interface {
	FetchPlaylist(episodeExternalID string) ([]catalog.RadioPlayImport, error)
}

// fetchStats counts the playlist fetches the plan step made.
type fetchStats struct {
	// Fetched counts FetchPlaylist calls made, Failed those that returned an
	// error. Each call makes one broadcast detail request and, when KEXP
	// returns the broadcast with a start time, one or more plays page
	// requests.
	Fetched int `json:"playlist_fetches_made"`
	Failed  int `json:"playlist_fetches_failed"`
	// FromCache counts broadcasts answered from the cache directory.
	FromCache int `json:"playlist_answers_from_cache"`
	// NotFetchable counts episodes with no numeric KEXP broadcast id.
	NotFetchable int `json:"episodes_without_kexp_broadcast_id"`
}

// errKEXPBackOff stops the plan run: KEXP answered 429 or 503, so no further
// request is made. Answers already saved in the cache directory are reused by
// the next run.
var errKEXPBackOff = errors.New("KEXP answered 429 or 503; stopped asking")

// kexpAsksToBackOff reports whether a fetch failed because KEXP answered 429
// (too many requests) or 503 (unavailable).
func kexpAsksToBackOff(err error) bool {
	var httpErr *catalog.RadioHTTPError
	return errors.As(err, &httpErr) &&
		(httpErr.StatusCode == http.StatusTooManyRequests || httpErr.StatusCode == http.StatusServiceUnavailable)
}

// kexpBroadcastIDPattern is the shape of a KEXP broadcast id: digits only, so
// it is safe both in the request path and as a cache file name.
var kexpBroadcastIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

// realKEXPSource names the real KEXP API in cache entries. It is a label, not
// a request URL: the provider owns the URL it fetches.
const realKEXPSource = "https://api.kexp.org"

// cachedAnswer is one broadcast's successful answer as stored in the cache
// directory, one file per broadcast id.
type cachedAnswer struct {
	ExternalID string `json:"external_id"`
	// Source is the API the answer came from: realKEXPSource or a fake API's
	// base URL. An entry is reused only by a run asking the same source.
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetched_at"`
	PlayIDs   []string  `json:"play_ids"`
}

// answerCache stores answers that list at least one play and were fetched at
// least filingSettleTime after the broadcast started. A re-run fetches again
// every broadcast whose fetch failed or answered empty (a 404 on the
// broadcast, a broadcast with no start_time, or no plays), so a transient
// empty answer is not kept.
type answerCache struct {
	dir    string
	source string
	now    func() time.Time
}

func newAnswerCache(dir, source string, now func() time.Time) (*answerCache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating cache directory %s: %w", dir, err)
	}
	return &answerCache{dir: dir, source: source, now: now}, nil
}

func (c *answerCache) path(externalID string) string {
	return filepath.Join(c.dir, externalID+".json")
}

// settled reports whether an answer fetched at fetchedAt for a broadcast that
// started at startsAt is final. A broadcast with no known start never is.
func settled(startsAt *time.Time, fetchedAt time.Time) bool {
	return startsAt != nil && !fetchedAt.Before(startsAt.Add(filingSettleTime))
}

// load returns the cached answer for externalID, whose episode started at
// startsAt. ok is false when there is no usable entry; an unreadable entry,
// or one from another source, for another broadcast or fetched before the
// broadcast settled, is reported in err and the broadcast is fetched again.
func (c *answerCache) load(externalID string, startsAt *time.Time) (ids map[string]bool, ok bool, err error) {
	raw, err := os.ReadFile(c.path(externalID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var entry cachedAnswer
	if err := json.Unmarshal(raw, &entry); err != nil {
		return nil, false, fmt.Errorf("parsing cache entry %s: %w", c.path(externalID), err)
	}
	switch {
	case entry.ExternalID != externalID:
		return nil, false, fmt.Errorf("cache entry %s names broadcast %q", c.path(externalID), entry.ExternalID)
	case entry.Source != c.source:
		return nil, false, fmt.Errorf("cache entry %s came from %q, this run asks %q", c.path(externalID), entry.Source, c.source)
	case !settled(startsAt, entry.FetchedAt):
		return nil, false, fmt.Errorf("cache entry %s was fetched %s, before the broadcast settled", c.path(externalID), entry.FetchedAt.Format(time.RFC3339))
	}
	ids = make(map[string]bool, len(entry.PlayIDs))
	for _, id := range entry.PlayIDs {
		ids[id] = true
	}
	return ids, true, nil
}

// store writes the answer through a temporary file and a rename, so an
// interrupted run never leaves a partial entry under the final name. It
// writes nothing for an empty answer or one fetched before the broadcast
// settled.
func (c *answerCache) store(externalID string, startsAt *time.Time, fetchedAt time.Time, ids map[string]bool) error {
	if len(ids) == 0 || !settled(startsAt, fetchedAt) {
		return nil
	}
	entry := cachedAnswer{ExternalID: externalID, Source: c.source, FetchedAt: fetchedAt.UTC(), PlayIDs: make([]string, 0, len(ids))}
	for id := range ids {
		entry.PlayIDs = append(entry.PlayIDs, id)
	}
	sort.Strings(entry.PlayIDs)
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, externalID+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(raw)
	if werr == nil {
		werr = tmp.Sync()
	}
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), c.path(externalID))
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("writing cache entry for broadcast %s: %w", externalID, werr)
	}
	return nil
}

// fetchAnswers asks KEXP, one broadcast at a time, for each episode in
// episodeIDs' answer (see playlistFetcher), reusing cached answers. An empty
// answer counts as an answer for this run. A failed fetch leaves the episode
// with no answer and the run goes on, except that a 429 or 503 stops the run
// with errKEXPBackOff; a cache write failure also stops the run, since a long
// plan must be resumable.
func fetchAnswers(episodeIDs []uint, episodes map[uint]episodeInfo, fetcher playlistFetcher, cache *answerCache, progress io.Writer) (map[uint]episodeAnswer, fetchStats, error) {
	var stats fetchStats
	answers := make(map[uint]episodeAnswer, len(episodeIDs))
	byBroadcast := map[string]episodeAnswer{}

	for i, id := range episodeIDs {
		ext := episodes[id].ExternalID
		prefix := fmt.Sprintf("[%d/%d] episode %d", i+1, len(episodeIDs), id)
		if !kexpBroadcastIDPattern.MatchString(ext) {
			stats.NotFetchable++
			answers[id] = episodeAnswer{NotFetchable: true}
			_, _ = fmt.Fprintf(progress, "%s: no KEXP broadcast id (%q), not fetched\n", prefix, ext)
			continue
		}
		if a, seen := byBroadcast[ext]; seen {
			answers[id] = a
			continue
		}

		startsAt := episodes[id].StartsAt
		ids, ok, err := cache.load(ext, startsAt)
		if err != nil {
			_, _ = fmt.Fprintf(progress, "%s: ignoring cache entry: %v\n", prefix, err)
		}
		if ok {
			stats.FromCache++
			a := episodeAnswer{Answered: true, PlayIDs: ids}
			answers[id], byBroadcast[ext] = a, a
			_, _ = fmt.Fprintf(progress, "%s (KEXP %s): %d plays (cached)\n", prefix, ext, len(ids))
			continue
		}

		stats.Fetched++
		fetchedAt := cache.now()
		plays, err := fetcher.FetchPlaylist(ext)
		if err != nil && kexpAsksToBackOff(err) {
			_, _ = fmt.Fprintf(progress, "%s (KEXP %s): KEXP ASKED US TO SLOW DOWN: %v\n", prefix, ext, err)
			return nil, stats, fmt.Errorf("%w (episode %d, KEXP %s): %w", errKEXPBackOff, id, ext, err)
		}
		if err != nil {
			stats.Failed++
			a := episodeAnswer{}
			answers[id], byBroadcast[ext] = a, a
			_, _ = fmt.Fprintf(progress, "%s (KEXP %s): FETCH FAILED: %v\n", prefix, ext, err)
			continue
		}
		ids = make(map[string]bool, len(plays))
		for _, p := range plays {
			if p.ProviderPlayID != nil && *p.ProviderPlayID != "" {
				ids[*p.ProviderPlayID] = true
			}
		}
		if err := cache.store(ext, startsAt, fetchedAt, ids); err != nil {
			return nil, stats, err
		}
		a := episodeAnswer{Answered: true, PlayIDs: ids}
		answers[id], byBroadcast[ext] = a, a
		_, _ = fmt.Fprintf(progress, "%s (KEXP %s): %d plays\n", prefix, ext, len(ids))
	}
	return answers, stats, nil
}
