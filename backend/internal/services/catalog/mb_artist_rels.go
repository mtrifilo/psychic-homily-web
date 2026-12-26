package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// PSY-1382 MusicBrainz artist-rels → graph edges.
//
// MB mapping (locked after live spike on Sonic Youth / Thurston Moore /
// Chelsea Wolfe / Dan Snaith / Burial):
//
//	"member of band" (type-id 5be4c609-9afa-4ea0-910b-12ffb71e3821)
//	  → RelationshipTypeMemberOf
//	"is person"      (type-id dd9886f2-1dfe-4270-97db-283f6839a666)
//	  → RelationshipTypeSideProject
//	    MusicBrainz has no true "side project" relation. "is person" links a
//	    legal name to a performance name (Dan Snaith ↔ Caribou / Daphni) and is
//	    the closest automated signal for alternate artist identities. True band
//	    side-projects (Chelsea Wolfe → Mrs. Piss) stay "member of band" → member_of.
//	All other artist-rels types (married, parent, sibling, collaboration,
//	supporting musician, …) are ignored.
//
// Include ended=true rows (fan-recognizable history). Same pair may appear many
// times (per-instrument attrs; ended+current duplicates) — MapMBArtistRels
// dedupes to one intent per (peerMBID, edgeType). Missing peers (no local
// musicbrainz_artist_id match) are skipped, never stubbed. Score is binary 1.0.

const (
	mbRelTypeMemberOfBand = "member of band"
	mbRelTypeIsPerson     = "is person"
)

// MBArtistRel is the catalog-local view of one MusicBrainz artist-rels row so
// this package need not import pipeline (PSY-1246 cycle constraint). The
// mbadapter package bridges pipeline.MusicBrainzClient → this type.
type MBArtistRel struct {
	Type       string
	TypeID     string
	Direction  string
	Ended      bool
	Attributes []string
	PeerMBID   string
	PeerName   string
	PeerType   string
}

// artistArtistRelsClient hands each pass its own MusicBrainz lookups.
type artistArtistRelsClient interface {
	// ForPass returns the lookups for one pass. Whether they still retry
	// declines depends only on that pass's own lookups, never on another
	// pass's, before or running beside it.
	ForPass() MBArtistRelsLookups
}

// MBArtistRelsLookups looks up MusicBrainz artist-artist relations for an
// MBID. The report says what the lookup sent and what decline handling did,
// whether or not it failed. A lookup that sent requests and failed because
// MusicBrainz declined every one returns an error wrapping
// ErrMBLookupDeclined; one that sent no request because a Retry-After pause
// was running returns an error wrapping ErrMBLookupNotSent; one MusicBrainz
// answered with "not found" returns an error wrapping ErrMBArtistNotFound.
type MBArtistRelsLookups interface {
	// LookupArtistArtistRelations waits out declines and retries them.
	LookupArtistArtistRelations(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error)
	// LookupArtistArtistRelationsOnce never waits: it sends the lookup once at
	// the shared pace, or refuses it unsent while a Retry-After pause is
	// running. Its errors never wrap ErrMBRetriesSuspended.
	LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error)
}

// mbArtistRelsPassBackoffWaitLimit bounds a pass's total back-off wait. Once
// the pass has waited this long, its remaining lookups never wait: each takes
// at most one pacing slot. So on top of its unretried duration a pass waits at
// most this limit plus the waits of the one lookup during which the total
// crosses it, which keeps its retries. Two hours is sized from an estimate of
// about 1.2 hours of waiting for a full pass whose declines clear on the first
// retry, which fits under it; a pass whose declines come four or five in a row
// would otherwise wait for more than a day.
const mbArtistRelsPassBackoffWaitLimit = 2 * time.Hour

var (
	// ErrMBLookupDeclined marks a lookup that sent requests and failed because
	// MusicBrainz declined every one the client allowed.
	ErrMBLookupDeclined = errors.New("musicbrainz declined the lookup")
	// ErrMBLookupNotSent marks a lookup the client refused without sending
	// any request, because a pause MusicBrainz asked for with Retry-After was
	// running. It never matches ErrMBLookupDeclined.
	ErrMBLookupNotSent = errors.New("musicbrainz lookup not sent during a Retry-After pause")
	// ErrMBRetriesSuspended comes beside ErrMBLookupDeclined or
	// ErrMBLookupNotSent on a lookup the client did not retry because the
	// pass's last lookups before it gave up in a row.
	ErrMBRetriesSuspended = errors.New("musicbrainz client stopped retrying after consecutive give-ups")
	// ErrMBArtistNotFound marks a lookup MusicBrainz answered with "not
	// found": it has no artist with that id.
	ErrMBArtistNotFound = errors.New("musicbrainz has no artist with that id")
)

// MBLookupReport is what the MusicBrainz client's decline handling did during
// one lookup.
type MBLookupReport struct {
	// Requests counts requests the lookup handed to the HTTP client, retries
	// included, whatever the answer; one that then failed to connect counts.
	Requests int
	// Declines counts attempts MusicBrainz declined.
	Declines int
	// Retries counts attempts made again after a declined attempt, or after
	// one refused unsent during a Retry-After pause.
	Retries int
	// BackoffWait is the time the lookup waited for the client's back-off.
	BackoffWait time.Duration
	// RetryAfter is the last Retry-After value MusicBrainz sent; empty when none.
	RetryAfter string
	// Sample is the first declined response of the lookup; nil when none.
	Sample *MBDeclineSample
}

// MBDeclineSample is what one declined MusicBrainz response said, trimmed to
// one line per value for logs.
type MBDeclineSample struct {
	StatusCode       int
	RetryAfter       string
	RateLimitHeaders string
	Body             string
}

// SetArtistRelsClient injects the MusicBrainz artist-rels client (via
// mbadapter). Without a client DeriveMusicBrainzArtistRels only logs why and
// returns a result with Skipped set: it reads and writes no link.
func (s *ArtistRelationshipService) SetArtistRelsClient(c artistArtistRelsClient) {
	s.mbRels = c
}

// mbArtistEdgeIntent is one deduped peer edge before local-ID resolution.
type mbArtistEdgeIntent struct {
	PeerMBID string
	RelType  string // catalogm.RelationshipTypeMemberOf | SideProject
	Ended    bool   // true if ANY contributing MB row had ended=true
}

// MapMBArtistRels converts MusicBrainz artist-rels into edge intents.
// Pure / unit-testable — no DB or HTTP.
func MapMBArtistRels(rels []MBArtistRel) []mbArtistEdgeIntent {
	seen := make(map[string]*mbArtistEdgeIntent, len(rels))
	order := make([]string, 0, len(rels))

	for _, r := range rels {
		relType := mapMBRelType(r.Type)
		if relType == "" || r.PeerMBID == "" {
			continue
		}
		key := r.PeerMBID + "\x00" + relType
		if existing, ok := seen[key]; ok {
			if r.Ended {
				existing.Ended = true
			}
			continue
		}
		intent := &mbArtistEdgeIntent{
			PeerMBID: r.PeerMBID,
			RelType:  relType,
			Ended:    r.Ended,
		}
		seen[key] = intent
		order = append(order, key)
	}

	out := make([]mbArtistEdgeIntent, 0, len(order))
	for _, key := range order {
		out = append(out, *seen[key])
	}
	return out
}

func mapMBRelType(mbType string) string {
	switch mbType {
	case mbRelTypeMemberOfBand:
		return catalogm.RelationshipTypeMemberOf
	case mbRelTypeIsPerson:
		return catalogm.RelationshipTypeSideProject
	default:
		return ""
	}
}

func mbDetailType(relType string) string {
	switch relType {
	case catalogm.RelationshipTypeMemberOf:
		return mbRelTypeMemberOfBand
	case catalogm.RelationshipTypeSideProject:
		return mbRelTypeIsPerson
	default:
		return ""
	}
}

// DeriveMusicBrainzArtistRels walks every artist with a musicbrainz_artist_id,
// fetches artist-rels, maps to member_of / side_project, and reconciles via
// upsertAndReconcileDerived (PSY-1332). Idempotent and re-runnable.
//
// Full rebuild each cycle (~1 req/s × N MBIDs). Acceptable on the 24h ticker.
// The pass looks artists up in listArtistsInLookupOrder's order, so a pass
// that stops early leaves the artists answered most recently for the next.
// Each definite answer (relations, none, or not found) is recorded as the
// artist's last answer, with the time it arrived, only after the pass has
// saved its links; any other outcome records nothing. A dry run, and a pass
// that returns an error, record nothing.
//
// A pass that finds ctx done before it starts writing links returns ctx's
// error and writes no link and no answer: it checks before every lookup,
// after a failed lookup, and once more after the last lookup. The link and
// answer writes take no context, so a pass already writing them when ctx ends
// finishes them and returns nil.
//
// A lookup failing with ErrMBRetriesSuspended ends the lookups early; the
// artists left are counted as not attempted, and the pass upserts only, with
// no stale reconcile.
//
// Each pass has its own back-off wait allowance (see
// mbArtistRelsPassBackoffWaitLimit). Every lookup that starts once the pass's
// total wait has reached it uses LookupArtistArtistRelationsOnce and never
// waits. The first of those the client refuses unsent ends the lookups, and
// it and the artists left are counted as not attempted. The stale reconcile
// runs only after a pass that looked up every artist with no failed lookup.
func (s *ArtistRelationshipService) DeriveMusicBrainzArtistRels(ctx context.Context) (contracts.MusicBrainzArtistRelsResult, error) {
	return s.deriveMusicBrainzArtistRels(ctx, MusicBrainzArtistRelsOptions{})
}

// MusicBrainzArtistRelsOptions configures a derive/CLI run.
type MusicBrainzArtistRelsOptions struct {
	// Limit caps how many MBID artists we LOOK UP (0 = all). Peer resolution
	// still uses the full in-DB MBID map so edges to artists outside the limit
	// still resolve.
	Limit int
	// DryRun collects edges but skips upsertAndReconcileDerived.
	DryRun bool
	// BackoffWaitLimit, when positive, replaces
	// mbArtistRelsPassBackoffWaitLimit for this run.
	BackoffWaitLimit time.Duration
}

// DeriveMusicBrainzArtistRelsWithOptions is the CLI entrypoint (limit / dry-run).
func (s *ArtistRelationshipService) DeriveMusicBrainzArtistRelsWithOptions(ctx context.Context, opts MusicBrainzArtistRelsOptions) (contracts.MusicBrainzArtistRelsResult, error) {
	return s.deriveMusicBrainzArtistRels(ctx, opts)
}

func (s *ArtistRelationshipService) deriveMusicBrainzArtistRels(ctx context.Context, opts MusicBrainzArtistRelsOptions) (contracts.MusicBrainzArtistRelsResult, error) {
	var result contracts.MusicBrainzArtistRelsResult
	if s.db == nil {
		return result, fmt.Errorf("database not initialized")
	}
	if s.mbRels == nil {
		result.Skipped = true
		if shared.EnvServiceDisabled(contracts.MusicBrainzArtistLinksDisableFlag) {
			slog.Info(contracts.MusicBrainzArtistLinksDisableFlag + "=1: skipping member_of and side_project links from MusicBrainz; stored links are kept")
		} else {
			slog.Warn("DeriveMusicBrainzArtistRels: no MusicBrainz client wired; skipping")
		}
		return result, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	found, result, err := s.findMusicBrainzArtistRels(ctx, opts)
	if err != nil {
		return result, err
	}
	if opts.DryRun {
		result.MemberOfUpserted = int64(len(found.memberOf))
		result.SideProjectUpserted = int64(len(found.sideProject))
		return result, nil
	}

	memberCount, err := s.persistDerived(catalogm.RelationshipTypeMemberOf, found.memberOf, found.runStart, found.complete)
	if err != nil {
		return result, fmt.Errorf("member_of persist: %w", err)
	}
	sideCount, err := s.persistDerived(catalogm.RelationshipTypeSideProject, found.sideProject, found.runStart, found.complete)
	if err != nil {
		return result, fmt.Errorf("side_project persist: %w", err)
	}
	result.MemberOfUpserted = memberCount
	result.SideProjectUpserted = sideCount

	// The links are saved, so a failed answer write only puts those artists
	// first again next pass; it does not fail the pass.
	if notRecorded, firstErr := s.recordLastAnswers(found.answers); notRecorded > 0 {
		slog.Warn("musicbrainz artist-rels pass could not record some answers",
			"answers_not_recorded", notRecorded, "first_error", firstErr)
	}
	return result, nil
}

// mbFoundLinks is what one pass's lookups found, before anything is saved.
type mbFoundLinks struct {
	memberOf, sideProject []catalogm.ArtistRelationship
	// answers are the definite answers to record once the links are saved.
	answers []mbLastAnswer
	// notFound are the artists whose id MusicBrainz does not have.
	notFound []mbArtistRow
	runStart time.Time
	// complete is set when every artist with an id was looked up and answered
	// with relations or none, so a stored link the pass did not find is stale.
	complete bool
}

// findMusicBrainzArtistRels makes one pass's lookups and maps the answers to
// links. It writes nothing. The service's MusicBrainz client must be set.
func (s *ArtistRelationshipService) findMusicBrainzArtistRels(ctx context.Context, opts MusicBrainzArtistRelsOptions) (mbFoundLinks, contracts.MusicBrainzArtistRelsResult, error) {
	var found mbFoundLinks
	var result contracts.MusicBrainzArtistRelsResult
	allWithMBID, err := s.listArtistsInLookupOrder()
	if err != nil {
		return found, result, err
	}

	// Peers resolve against every artist with an id, whatever the lookup order
	// or limit. Ids are not unique, so an id two artists share resolves to the
	// higher artist id, the same artist on every pass.
	mbidToID := make(map[string]uint, len(allWithMBID))
	for _, a := range allWithMBID {
		if prev, ok := mbidToID[a.MusicBrainzArtistID]; !ok || a.ID > prev {
			mbidToID[a.MusicBrainzArtistID] = a.ID
		}
	}

	artists := allWithMBID
	if opts.Limit > 0 && opts.Limit < len(artists) {
		artists = artists[:opts.Limit]
	}
	result.ArtistsScanned = len(artists)

	runStart := time.Now()
	memberRels := make([]catalogm.ArtistRelationship, 0)
	sideRels := make([]catalogm.ArtistRelationship, 0)
	memberSeen := make(map[[2]uint]struct{})
	sideSeen := make(map[[2]uint]struct{})
	lastRetryAfter := ""
	var firstDecline *MBDeclineSample
	lookups := s.mbRels.ForPass()
	waitLimit := mbArtistRelsPassBackoffWaitLimit
	if opts.BackoffWaitLimit > 0 {
		waitLimit = opts.BackoffWaitLimit
	}

	stoppedEarly := false
	// Definite answers wait here until the pass's links are saved; a pass that
	// returns before then records none of them.
	answers := make([]mbLastAnswer, 0, len(artists))
	rememberAnswer := func(a mbArtistRow) {
		answers = append(answers, mbLastAnswer{
			ArtistID:            a.ID,
			MusicBrainzArtistID: a.MusicBrainzArtistID,
			AnsweredAt:          time.Now(),
		})
	}

lookups:
	for i, a := range artists {
		if err := ctx.Err(); err != nil {
			return found, result, err
		}

		// The limit is checked as each lookup starts, so the lookup during
		// which the total crosses it finishes its own retries: the retrying
		// lookups wait past the limit by at most that one lookup's waits.
		lookup := lookups.LookupArtistArtistRelations
		afterWaitLimit := result.BackoffWait >= waitLimit
		if afterWaitLimit {
			if !result.BackoffWaitLimitReached {
				result.BackoffWaitLimitReached = true
				slog.Info("musicbrainz artist-rels pass reached its back-off wait limit; the remaining lookups do not wait or retry",
					"lookups_done", i,
					"lookups_left", len(artists)-i,
					"backoff_wait_ms", result.BackoffWait.Milliseconds(),
					"backoff_wait_limit_ms", waitLimit.Milliseconds(),
				)
			}
			lookup = lookups.LookupArtistArtistRelationsOnce
		}

		rels, report, err := lookup(ctx, a.MusicBrainzArtistID)
		notSent := errors.Is(err, ErrMBLookupNotSent)
		if afterWaitLimit && !notSent {
			result.LookupsAfterWaitLimit++
		}
		result.RequestsSent += report.Requests
		result.LookupRetries += report.Retries
		result.BackoffWait += report.BackoffWait
		if report.RetryAfter != "" {
			lastRetryAfter = report.RetryAfter
		}
		if firstDecline == nil {
			firstDecline = report.Sample
		}
		if err != nil {
			// A lookup cut short by ctx is the pass ending, not a MusicBrainz failure.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return found, result, ctxErr
			}
			// Declined and unsent lookups are reported once per pass, below.
			suspended := errors.Is(err, ErrMBRetriesSuspended)
			switch {
			case notSent:
				// After the wait limit, or once retries are suspended, the
				// next lookups would be refused unsent too, so the pass stops
				// and this artist counts as not attempted.
				if afterWaitLimit || suspended {
					result.LookupsNotAttempted += len(artists) - i
					stoppedEarly = true
					break lookups
				}
				result.LookupsNotAttempted++
				continue
			case errors.Is(err, ErrMBLookupDeclined):
				result.LookupsFailed++
				result.LookupsGaveUp++
			default:
				// Not found is a definite answer, so it is remembered, but it
				// still counts as failed: the stale reconcile needs every
				// artist's relations.
				result.LookupsFailed++
				if errors.Is(err, ErrMBArtistNotFound) {
					result.LookupsNotFound++
					found.notFound = append(found.notFound, a)
					rememberAnswer(a)
				}
				slog.Warn("musicbrainz artist-rels lookup failed",
					"artist_id", a.ID, "mbid", a.MusicBrainzArtistID, "error", err)
			}
			// Once retries are suspended because the lookups keep giving up,
			// the rest would only be declined too, so the pass stops. A
			// decline after the wait limit alone does not stop it.
			if suspended {
				result.LookupsNotAttempted += len(artists) - i - 1
				stoppedEarly = i < len(artists)-1
				break lookups
			}
			continue
		}
		if report.Declines > 0 {
			result.LookupsDeclinedRecovered++
		}
		rememberAnswer(a)

		for _, intent := range MapMBArtistRels(rels) {
			peerID, ok := mbidToID[intent.PeerMBID]
			if !ok {
				result.PeersSkipped++
				continue
			}
			if peerID == a.ID {
				continue
			}
			src, tgt := catalogm.CanonicalOrder(a.ID, peerID)
			key := [2]uint{src, tgt}

			detail, _ := json.Marshal(map[string]interface{}{
				"mb_type": mbDetailType(intent.RelType),
				"ended":   intent.Ended,
			})
			detailRaw := json.RawMessage(detail)

			rel := catalogm.ArtistRelationship{
				SourceArtistID:   src,
				TargetArtistID:   tgt,
				RelationshipType: intent.RelType,
				Score:            1.0,
				AutoDerived:      true,
				Detail:           &detailRaw,
			}

			switch intent.RelType {
			case catalogm.RelationshipTypeMemberOf:
				if _, dup := memberSeen[key]; dup {
					continue
				}
				memberSeen[key] = struct{}{}
				memberRels = append(memberRels, rel)
			case catalogm.RelationshipTypeSideProject:
				if _, dup := sideSeen[key]; dup {
					continue
				}
				sideSeen[key] = struct{}{}
				sideRels = append(sideRels, rel)
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return found, result, err
	}

	// One line per pass from the first declined response, whether or not the
	// lookup recovered.
	if firstDecline != nil {
		slog.Info("musicbrainz artist-rels decline sample",
			"status", firstDecline.StatusCode,
			"retry_after", firstDecline.RetryAfter,
			"x_ratelimit_headers", firstDecline.RateLimitHeaders,
			"body", firstDecline.Body,
		)
	}

	// Full PSY-1332 stale-reconcile only when we looked up every intended
	// artist successfully. A transient MB failure mid-run would otherwise
	// delete still-valid edges for artists we never re-fetched. Partial
	// (--limit) runs also upsert-only so they cannot wipe the rest of the graph.
	// A dry run writes nothing.
	fullPass := opts.Limit <= 0 && !opts.DryRun
	reconcile := fullPass && result.LookupsFailed == 0 && result.LookupsNotAttempted == 0

	// The one summary line per pass for its failed and unattempted lookups;
	// failures other than declines are also logged per artist above.
	if result.LookupsFailed > 0 || result.LookupsNotAttempted > 0 {
		retryAfter := lastRetryAfter
		if retryAfter == "" {
			retryAfter = "none sent"
		}
		msg := "musicbrainz artist-rels lookups failed"
		if result.LookupsFailed == 0 {
			msg = "musicbrainz artist-rels lookups not attempted"
		}
		if fullPass {
			msg += "; stale reconcile skipped"
		}
		slog.Warn(msg,
			"requests_sent", result.RequestsSent,
			"lookups_failed", result.LookupsFailed,
			"lookups_gave_up", result.LookupsGaveUp,
			"lookups_not_found", result.LookupsNotFound,
			"stopped_early", stoppedEarly,
			"lookups_not_attempted", result.LookupsNotAttempted,
			"backoff_wait_limit_reached", result.BackoffWaitLimitReached,
			"lookups_after_wait_limit", result.LookupsAfterWaitLimit,
			"artists_scanned", result.ArtistsScanned,
			"last_retry_after", retryAfter,
		)
	}

	found.memberOf, found.sideProject = memberRels, sideRels
	found.answers, found.runStart, found.complete = answers, runStart, reconcile
	return found, result, nil
}

// persistDerived writes one MusicBrainz pass's links of relType. Only a
// reconcile pass sweeps the job's facts it no longer found; a pass that is
// partial or had a failed lookup writes its links and its rows on them only.
func (s *ArtistRelationshipService) persistDerived(relType string, rels []catalogm.ArtistRelationship, runStart time.Time, reconcile bool) (int64, error) {
	if !reconcile && len(rels) == 0 {
		return 0, nil
	}
	return s.writeComputedLinks(relType, rels, runStart, reconcile)
}
