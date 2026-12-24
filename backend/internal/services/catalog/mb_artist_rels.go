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

// mbArtistRelsNightlyArtists is how many artists the nightly pass asks
// MusicBrainz about, the first ones in lookup order. Owner decision,
// 2026-12-23: "250 a night". It counts artists asked, whatever the answer: a
// failed lookup is not made up for with another artist.
const mbArtistRelsNightlyArtists = 250

// mbArtistRelsNightlyExtraLookups is how many of the nightly pass's lookups
// may go to artists out of turn, to confirm that a link is gone. The other 200
// or more follow the lookup order.
const mbArtistRelsNightlyExtraLookups = 50

// mbRelationshipTypes are the link types this job computes.
var mbRelationshipTypes = []string{
	catalogm.RelationshipTypeMemberOf,
	catalogm.RelationshipTypeSideProject,
}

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

// MBLookupReport is what one lookup did beside its relations: the MusicBrainz
// client's decline handling, and which artist answered.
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
	// CurrentMBID is the id of the artist MusicBrainz answered with, which is
	// not the id asked about when that one was merged into another. Empty when
	// the lookup failed.
	CurrentMBID string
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
// mbadapter). A nil client makes DeriveMusicBrainzArtistRels a no-op
// that returns a zero result — tests and lean boots stay safe.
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
// fetches artist-rels, maps to member_of / side_project, saves the links it
// found, and then removes the ones MusicBrainz no longer lists. Idempotent and
// re-runnable. The nightly job runs the same pass over
// mbArtistRelsNightlyArtists artists.
//
// The pass looks artists up in listArtistsInLookupOrder's order, so a pass
// that stops early leaves the artists answered most recently for the next.
// Each definite answer (relations, none, or not found) is recorded as the
// artist's last answer, with the time it arrived, only after the pass has
// saved its links; any other outcome records nothing. A dry run, and a pass
// that returns an error, record nothing.
//
// A link is removed only when the pass read the relations of both of its
// artists and neither answer lists it (see mbAnswers.dropped), and never when
// more artists would lose links than the removal bounds allow. The removal comes after
// both link saves. If it fails, the pass logs the error, removes nothing and
// still records its answers, so one bad link cannot hold the same artists at
// the front of the order.
//
// A pass that finds ctx done before it starts writing links returns ctx's
// error and writes no link and no answer: it checks before every lookup,
// after a failed lookup, and once more after the last lookup. It checks again
// before the removal: a pass whose ctx ended during its link saves keeps those
// links, removes nothing, records no answer and returns ctx's error. The
// writes take no context, so a removal already started finishes, and the
// answers after it are recorded.
//
// A lookup failing with ErrMBRetriesSuspended ends the lookups early; the
// artists left are counted as not attempted.
//
// Each pass has its own back-off wait allowance (see
// mbArtistRelsPassBackoffWaitLimit). Every lookup that starts once the pass's
// total wait has reached it uses LookupArtistArtistRelationsOnce and never
// waits. The first of those the client refuses unsent ends the lookups, and
// it and the artists left are counted as not attempted.
func (s *ArtistRelationshipService) DeriveMusicBrainzArtistRels(ctx context.Context) (contracts.MusicBrainzArtistRelsResult, error) {
	return s.deriveMusicBrainzArtistRels(ctx, MusicBrainzArtistRelsOptions{})
}

// MusicBrainzArtistRelsOptions configures the nightly pass or a CLI run.
type MusicBrainzArtistRelsOptions struct {
	// Limit caps how many MBID artists we LOOK UP (0 = all). Peer resolution
	// still uses the full in-DB MBID map so edges to artists outside the limit
	// still resolve.
	Limit int
	// ExtraLookups is how many of the Limit lookups may go to artists out of
	// lookup order: the other artist of a stored link that an asked artist's
	// answer does not list, so that one pass can confirm the link is gone. It
	// has no use without a limit, since every artist is then looked up.
	ExtraLookups int
	// DryRun writes and removes nothing; the result's link counts say what
	// the run would have done.
	DryRun bool
	// BackoffWaitLimit, when positive, replaces
	// mbArtistRelsPassBackoffWaitLimit for this run.
	BackoffWaitLimit time.Duration
}

// DeriveMusicBrainzArtistRelsWithOptions is the nightly job's and the CLI's
// entrypoint. The admin trigger runs the unlimited DeriveMusicBrainzArtistRels.
func (s *ArtistRelationshipService) DeriveMusicBrainzArtistRelsWithOptions(ctx context.Context, opts MusicBrainzArtistRelsOptions) (contracts.MusicBrainzArtistRelsResult, error) {
	return s.deriveMusicBrainzArtistRels(ctx, opts)
}

func (s *ArtistRelationshipService) deriveMusicBrainzArtistRels(ctx context.Context, opts MusicBrainzArtistRelsOptions) (contracts.MusicBrainzArtistRelsResult, error) {
	var result contracts.MusicBrainzArtistRelsResult
	if s.db == nil {
		return result, fmt.Errorf("database not initialized")
	}
	if s.mbRels == nil {
		slog.Warn("DeriveMusicBrainzArtistRels: no MusicBrainz client wired; skipping")
		return result, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	allWithMBID, err := s.listArtistsInLookupOrder()
	if err != nil {
		return result, err
	}

	storedLinks, err := s.storedMBLinksByArtist()
	if err != nil {
		return result, err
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

	places := len(allWithMBID)
	if opts.Limit > 0 {
		places = min(places, opts.Limit)
	}
	queue := newMBLookupQueue(allWithMBID, places, opts.ExtraLookups)
	result.ArtistsEligible = len(allWithMBID)
	result.ArtistsScanned = places

	runStart := time.Now()
	foundRels := make(map[string][]catalogm.ArtistRelationship, len(mbRelationshipTypes))
	found := make(map[string]map[linkPair]struct{}, len(mbRelationshipTypes))
	for _, relType := range mbRelationshipTypes {
		found[relType] = make(map[linkPair]struct{})
	}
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
	lastAnswers := make([]mbLastAnswer, 0, places)
	answers := newMBAnswers(allWithMBID)
	rememberAnswer := func(a mbArtistRow) {
		lastAnswers = append(lastAnswers, mbLastAnswer{
			ArtistID:            a.ID,
			MusicBrainzArtistID: a.MusicBrainzArtistID,
			AnsweredAt:          time.Now(),
		})
	}

lookups:
	for done := 0; ; done++ {
		a, extra, ok := queue.pop()
		if !ok {
			break
		}
		if err := ctx.Err(); err != nil {
			return result, err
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
					"lookups_done", done,
					"lookups_left", places-done,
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
		if extra && !notSent {
			result.ExtraLookups++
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
				return result, ctxErr
			}
			// Declined and unsent lookups are reported once per pass, below.
			suspended := errors.Is(err, ErrMBRetriesSuspended)
			switch {
			case notSent:
				// After the wait limit, or once retries are suspended, the
				// next lookups would be refused unsent too, so the pass stops
				// and this artist counts as not attempted.
				if afterWaitLimit || suspended {
					result.LookupsNotAttempted += places - done
					stoppedEarly = true
					break lookups
				}
				result.LookupsNotAttempted++
				continue
			case errors.Is(err, ErrMBLookupDeclined):
				result.LookupsFailed++
				result.LookupsGaveUp++
			default:
				// Not found is remembered as the artist's last answer, but it
				// says nothing about the artist's relations, so it counts as
				// failed and protects the artist's links from removal.
				result.LookupsFailed++
				if errors.Is(err, ErrMBArtistNotFound) {
					result.LookupsNotFound++
					rememberAnswer(a)
				}
				slog.Warn("musicbrainz artist-rels lookup failed",
					"artist_id", a.ID, "mbid", a.MusicBrainzArtistID, "error", err)
			}
			// Once retries are suspended because the lookups keep giving up,
			// the rest would only be declined too, so the pass stops. A
			// decline after the wait limit alone does not stop it.
			if suspended {
				result.LookupsNotAttempted += places - done - 1
				stoppedEarly = done < places-1
				break lookups
			}
			continue
		}
		if report.Declines > 0 {
			result.LookupsDeclinedRecovered++
		}
		rememberAnswer(a)
		intents := MapMBArtistRels(rels)
		answers.add(a, report.CurrentMBID, intents)

		for _, intent := range intents {
			peerID, ok := mbidToID[intent.PeerMBID]
			if !ok {
				result.PeersSkipped++
				continue
			}
			if peerID == a.ID {
				continue
			}
			src, tgt := catalogm.CanonicalOrder(a.ID, peerID)
			key := linkPair{src, tgt}
			if _, dup := found[intent.RelType][key]; dup {
				continue
			}
			found[intent.RelType][key] = struct{}{}

			detail, _ := json.Marshal(map[string]interface{}{
				"mb_type": mbDetailType(intent.RelType),
				"ended":   intent.Ended,
			})
			detailRaw := json.RawMessage(detail)

			foundRels[intent.RelType] = append(foundRels[intent.RelType], catalogm.ArtistRelationship{
				SourceArtistID:   src,
				TargetArtistID:   tgt,
				RelationshipType: intent.RelType,
				Score:            1.0,
				AutoDerived:      true,
				Detail:           &detailRaw,
			})
		}

		// The answers so far do not match these links to both artists, so the
		// other artist's is needed to tell whether they are gone. Links of an
		// id two artists share are never removed, so they need none.
		for _, link := range storedLinks[a.ID] {
			if _, ok := found[link.RelType][link.Pair]; ok {
				continue
			}
			other := link.Pair[0]
			if other == a.ID {
				other = link.Pair[1]
			}
			if !answers.sharesID(a.MusicBrainzArtistID) && !answers.sharesID(queue.byID[other].MusicBrainzArtistID) {
				queue.addExtra(other)
			}
		}
	}

	result.ArtistsAsked = result.ArtistsScanned - result.LookupsNotAttempted

	if err := ctx.Err(); err != nil {
		return result, err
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

	if opts.DryRun {
		result.MemberOfUpserted = int64(len(foundRels[catalogm.RelationshipTypeMemberOf]))
		result.SideProjectUpserted = int64(len(foundRels[catalogm.RelationshipTypeSideProject]))
		s.runMBRemoval(&result, found, answers, runStart, true)
		return result, nil
	}

	memberCount, err := s.writeComputedLinks(catalogm.RelationshipTypeMemberOf, foundRels[catalogm.RelationshipTypeMemberOf], runStart, false)
	if err != nil {
		return result, fmt.Errorf("member_of persist: %w", err)
	}
	sideCount, err := s.writeComputedLinks(catalogm.RelationshipTypeSideProject, foundRels[catalogm.RelationshipTypeSideProject], runStart, false)
	if err != nil {
		return result, fmt.Errorf("side_project persist: %w", err)
	}
	result.MemberOfUpserted = memberCount
	result.SideProjectUpserted = sideCount

	if err := ctx.Err(); err != nil {
		return result, err
	}
	s.runMBRemoval(&result, found, answers, runStart, false)

	// The links are saved, so a failed answer write only puts those artists
	// first again next pass; it does not fail the pass.
	if notRecorded, firstErr := s.recordLastAnswers(lastAnswers); notRecorded > 0 {
		slog.Warn("musicbrainz artist-rels pass could not record some answers",
			"answers_not_recorded", notRecorded, "first_error", firstErr)
	}
	return result, nil
}

// runMBRemoval runs a pass's removal step, or previews it, adds what it did to
// result and logs it. The links it drops are named here because a deleted link
// leaves no other record.
func (s *ArtistRelationshipService) runMBRemoval(result *contracts.MusicBrainzArtistRelsResult, found map[string]map[linkPair]struct{}, answers mbAnswers, runStart time.Time, preview bool) {
	removal, err := s.removeDroppedMBLinks(found, answers, runStart, preview)
	if err != nil {
		result.LinkRemovalFailed = true
		slog.Error("musicbrainz artist-rels pass could not remove dropped links", "error", err)
		return
	}
	if len(removal.dropped) == 0 {
		return
	}
	attrs := []any{
		"links_dropped", len(removal.dropped),
		"artists_losing_links", removal.artists,
		"artists_allowed", removal.allowed,
		"types_over_share", removal.typesOverShare,
		"artists_answered", len(answers.byArtist),
		"dry_run", preview,
	}
	for _, names := range removal.linkNames() {
		slog.Info("musicbrainz artist-rels links MusicBrainz no longer lists",
			"links", names, "withheld", removal.withheld, "dry_run", preview)
	}
	if removal.withheld {
		result.LinkRemovalsWithheld = len(removal.dropped)
		slog.Warn("musicbrainz artist-rels pass removed no links: implausibly many artists would lose some", attrs...)
		return
	}
	result.LinksRemoved = removal.linksRemoved
	result.LinksKeptByOtherSource = removal.linksKept
	slog.Info("musicbrainz artist-rels pass removed dropped links", attrs...)
}
