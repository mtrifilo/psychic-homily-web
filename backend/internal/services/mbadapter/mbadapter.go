// Package mbadapter bridges the shared pipeline.MusicBrainzClient to the catalog
// image-enricher interfaces (catalog's musicBrainzArtistAPI / musicBrainzReleaseSearcher),
// producing catalog.MBArtistCandidate / catalog.MBReleaseGroupCandidate.
//
// It is the ONE home for that bridge (PSY-1248): the adapters + their mapping
// helpers were previously copy-pasted in three near-identical places (the
// imageenrich sweep + both cmd/backfill-* CLIs), a drift trap if the catalog
// candidate types ever gain a field.
//
// It lives in its own leaf package — NOT in catalog, where the candidate types
// live — because catalog must not import pipeline: pipeline's (internal) tests
// import catalog, so a catalog→pipeline edge would cycle (the constraint PSY-1246
// was relocated to honor). A dedicated leaf also keeps the dependency direction
// right: the sweep service AND the backfill CLIs depend DOWN on this adapter, none
// of them on each other.
package mbadapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/pipeline"
)

// ArtistAdapter satisfies catalog's musicBrainzArtistAPI using the shared MB client.
type ArtistAdapter struct {
	client *pipeline.MusicBrainzClient
}

// NewArtistAdapter wraps the shared MusicBrainz client for artist enrichment.
func NewArtistAdapter(client *pipeline.MusicBrainzClient) ArtistAdapter {
	return ArtistAdapter{client: client}
}

func (a ArtistAdapter) SearchArtistCandidates(ctx context.Context, name string) ([]catalog.MBArtistCandidate, error) {
	raw, err := a.client.SearchArtistCandidates(ctx, name)
	if err != nil {
		return nil, err
	}
	return ToMBArtistCandidates(raw), nil
}

func (a ArtistAdapter) LookupArtistURLs(ctx context.Context, mbid string) ([]string, error) {
	rels, err := a.client.LookupArtistURLRelations(ctx, mbid)
	if err != nil {
		return nil, err
	}
	return ToURLResources(rels), nil
}

// ReleaseAdapter satisfies catalog's musicBrainzReleaseSearcher using the shared MB client.
type ReleaseAdapter struct {
	client *pipeline.MusicBrainzClient
}

// NewReleaseAdapter wraps the shared MusicBrainz client for release-cover enrichment.
func NewReleaseAdapter(client *pipeline.MusicBrainzClient) ReleaseAdapter {
	return ReleaseAdapter{client: client}
}

func (a ReleaseAdapter) SearchReleaseGroups(ctx context.Context, artist, title string, limit int) ([]catalog.MBReleaseGroupCandidate, error) {
	raw, err := a.client.SearchReleaseGroups(ctx, artist, title, limit)
	if err != nil {
		return nil, err
	}
	out := make([]catalog.MBReleaseGroupCandidate, 0, len(raw))
	for _, rg := range raw {
		out = append(out, catalog.MBReleaseGroupCandidate{
			MBID:             rg.ID,
			Title:            rg.Title,
			ArtistNames:      FlattenArtistNames(rg.ArtistCredit),
			FirstReleaseDate: rg.FirstReleaseDate,
		})
	}
	return out, nil
}

// ArtistRelsAdapter satisfies catalog's artist-rels client using the shared MB
// client (PSY-1382 member_of / side_project backfill). It serves only passes
// that run outside any HTTP request, so every pass waits out declines.
type ArtistRelsAdapter struct {
	client *pipeline.MusicBrainzClient
}

// NewArtistRelsAdapter wraps the shared MusicBrainz client for artist-rels.
// client is one from pipeline.NewMusicBrainzClient, which never retries; the
// lookups that send once use it as it is.
func NewArtistRelsAdapter(client *pipeline.MusicBrainzClient) ArtistRelsAdapter {
	return ArtistRelsAdapter{client: client}
}

// ForPass returns lookups whose retrying lookup uses a fresh WithDeclineRetry
// view of the client, so a pass's retries stop only on that pass's own
// give-ups, and whose send-once lookup uses the plain client.
func (a ArtistRelsAdapter) ForPass() catalog.MBArtistRelsLookups {
	return artistRelsPass{retrying: a.client.WithDeclineRetry(), once: a.client}
}

// artistRelsPass is one pass's lookups over one retrying view and the plain
// client.
type artistRelsPass struct {
	retrying *pipeline.MusicBrainzClient
	once     *pipeline.MusicBrainzClient
}

// LookupArtistArtistRelations reports what the client sent and its decline
// handling for the lookup. Its errors are mapped as toArtistRelsResult says,
// with catalog.ErrMBRetriesSuspended added when the pass had stopped
// retrying.
func (a artistRelsPass) LookupArtistArtistRelations(ctx context.Context, mbid string) ([]catalog.MBArtistRel, catalog.MBLookupReport, error) {
	var stats pipeline.DeclineStats
	raw, err := a.retrying.WithDeclineStats(&stats).LookupArtistArtistRelations(ctx, mbid)
	return toArtistRelsResult(raw, stats, err, true)
}

// LookupArtistArtistRelationsOnce makes the lookup on the plain client, which
// never waits on a decline: it sends once at the shared pace, or, while a
// Retry-After pause is running, refuses the lookup unsent. Its errors are
// mapped as toArtistRelsResult says and never wrap
// catalog.ErrMBRetriesSuspended.
func (a artistRelsPass) LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]catalog.MBArtistRel, catalog.MBLookupReport, error) {
	var stats pipeline.DeclineStats
	raw, err := a.once.WithDeclineStats(&stats).LookupArtistArtistRelations(ctx, mbid)
	return toArtistRelsResult(raw, stats, err, false)
}

// toArtistRelsResult maps one lookup's outcome and stats to the catalog
// types. A final decline of a lookup that sent no request wraps
// catalog.ErrMBLookupNotSent; of one that sent any, catalog.ErrMBLookupDeclined.
// When canSuspend is set and the client had stopped retrying, either comes
// with catalog.ErrMBRetriesSuspended. A 404 wraps catalog.ErrMBArtistNotFound.
// The client's own error stays in the chain.
func toArtistRelsResult(raw *pipeline.MBArtistArtistRelations, stats pipeline.DeclineStats, err error, canSuspend bool) ([]catalog.MBArtistRel, catalog.MBLookupReport, error) {
	report := catalog.MBLookupReport{
		Requests:    stats.Requests,
		Declines:    stats.Declines,
		Retries:     stats.Retries,
		BackoffWait: stats.BackoffWait,
		RetryAfter:  stats.RetryAfter,
	}
	if s := stats.Sample; s != nil {
		report.Sample = &catalog.MBDeclineSample{
			StatusCode:       s.StatusCode,
			RetryAfter:       s.RetryAfter,
			RateLimitHeaders: s.RateLimitHeaders,
			Body:             s.Body,
		}
	}
	if err != nil {
		var declined *pipeline.DeclinedError
		var status *pipeline.MBStatusError
		switch {
		case errors.As(err, &declined):
			outcome := catalog.ErrMBLookupDeclined
			if stats.Requests == 0 {
				outcome = catalog.ErrMBLookupNotSent
			}
			if declined.RetriesSuspended && canSuspend {
				err = fmt.Errorf("%w: %w: %w", catalog.ErrMBRetriesSuspended, outcome, err)
			} else {
				err = fmt.Errorf("%w: %w", outcome, err)
			}
		case errors.As(err, &status) && status.StatusCode == http.StatusNotFound:
			err = fmt.Errorf("%w: %w", catalog.ErrMBArtistNotFound, err)
		}
		return nil, report, err
	}
	report.CurrentMBID = raw.ID
	return ToMBArtistRels(raw.Relations), report, nil
}

// ToMBArtistRels maps pipeline artist-rels to the catalog-local type.
func ToMBArtistRels(raw []pipeline.MBArtistRelation) []catalog.MBArtistRel {
	out := make([]catalog.MBArtistRel, 0, len(raw))
	for _, r := range raw {
		rel := catalog.MBArtistRel{
			Type:       r.Type,
			TypeID:     r.TypeID,
			Direction:  r.Direction,
			Ended:      r.Ended,
			Attributes: r.Attributes,
		}
		if r.Artist != nil {
			rel.PeerMBID = r.Artist.ID
			rel.PeerName = r.Artist.Name
			rel.PeerType = r.Artist.Type
		}
		out = append(out, rel)
	}
	return out
}

// ToMBArtistCandidates maps MusicBrainz search results to the catalog candidate type.
func ToMBArtistCandidates(raw []pipeline.MBArtistResult) []catalog.MBArtistCandidate {
	out := make([]catalog.MBArtistCandidate, 0, len(raw))
	for _, r := range raw {
		out = append(out, catalog.MBArtistCandidate{MBID: r.ID, Name: r.Name})
	}
	return out
}

// ToURLResources flattens MusicBrainz url-relations to their resource URLs,
// dropping empty entries.
func ToURLResources(rels []pipeline.MBURLRelation) []string {
	urls := make([]string, 0, len(rels))
	for _, r := range rels {
		if r.URL.Resource != "" {
			urls = append(urls, r.URL.Resource)
		}
	}
	return urls
}

// FlattenArtistNames collects the credited + canonical artist names from a
// release-group's artist credit, giving the strict matcher both forms to match
// against. The credited name is the form printed on the release (may be an alias /
// "feat." rendering); the canonical name is the artist's MusicBrainz name. Empty
// names are skipped, and the canonical is omitted when it equals the credited.
func FlattenArtistNames(credits []pipeline.MBArtistCredit) []string {
	names := make([]string, 0, len(credits)*2)
	for _, ac := range credits {
		if ac.Name != "" {
			names = append(names, ac.Name)
		}
		if ac.Artist.Name != "" && ac.Artist.Name != ac.Name {
			names = append(names, ac.Artist.Name)
		}
	}
	return names
}
