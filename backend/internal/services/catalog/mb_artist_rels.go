package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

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
// MBID. The report says what decline handling did during the lookup, whether
// or not it failed; a lookup that failed because MusicBrainz kept declining it
// returns an error wrapping ErrMBLookupDeclined.
type MBArtistRelsLookups interface {
	// LookupArtistArtistRelations waits out declines and retries them.
	LookupArtistArtistRelations(ctx context.Context, mbid string) ([]MBArtistRel, MBLookupReport, error)
	// LookupArtistArtistRelationsOnce never waits: it sends the lookup once at
	// the shared pace, or refuses it unsent while a Retry-After pause is
	// running. A decline either way wraps ErrMBLookupDeclined and never
	// ErrMBRetriesSuspended.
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
	// ErrMBLookupDeclined marks a lookup that failed because MusicBrainz
	// declined it on every attempt the client allowed.
	ErrMBLookupDeclined = errors.New("musicbrainz declined the lookup")
	// ErrMBRetriesSuspended marks a declined lookup the client did not retry
	// because the pass's last lookups before it gave up in a row. errors.Is
	// matches ErrMBLookupDeclined on it too.
	ErrMBRetriesSuspended = fmt.Errorf("%w: client stopped retrying after consecutive give-ups", ErrMBLookupDeclined)
)

// MBLookupReport is what the MusicBrainz client's decline handling did during
// one lookup.
type MBLookupReport struct {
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
// fetches artist-rels, maps to member_of / side_project, and reconciles via
// upsertAndReconcileDerived (PSY-1332). Idempotent and re-runnable.
//
// Full rebuild each cycle (~1 req/s × N MBIDs). Acceptable on the 24h ticker.
// A pass that finds ctx done before it starts writing returns ctx's error and
// writes nothing: it checks before every lookup, after a failed lookup, and
// once more after the last lookup. The writes take no context, so a pass
// already writing when ctx ends finishes them and returns nil.
//
// A lookup failing with ErrMBRetriesSuspended ends the lookups early; the
// artists left are counted as not attempted, and like any failed lookup it
// means upsert only, with no stale reconcile.
//
// Each pass has its own back-off wait allowance (see
// mbArtistRelsPassBackoffWaitLimit). Every lookup that starts once the pass's
// total wait has reached it uses LookupArtistArtistRelationsOnce and never
// waits, and the pass still visits every artist.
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
		slog.Warn("DeriveMusicBrainzArtistRels: no MusicBrainz client wired; skipping")
		return result, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	type mbidRow struct {
		ID                  uint   `gorm:"column:id"`
		MusicBrainzArtistID string `gorm:"column:musicbrainz_artist_id"`
	}
	var allWithMBID []mbidRow
	if err := s.db.Model(&catalogm.Artist{}).
		Select("id, musicbrainz_artist_id").
		Where("musicbrainz_artist_id IS NOT NULL AND musicbrainz_artist_id <> ''").
		Order("id ASC").
		Find(&allWithMBID).Error; err != nil {
		return result, fmt.Errorf("list artists with mbid: %w", err)
	}

	mbidToID := make(map[string]uint, len(allWithMBID))
	for _, a := range allWithMBID {
		mbidToID[a.MusicBrainzArtistID] = a.ID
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

	for i, a := range artists {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		// The limit is checked as each lookup starts, so the lookup during
		// which the total crosses it finishes its own retries: the retrying
		// lookups wait past the limit by at most that one lookup's waits.
		lookup := lookups.LookupArtistArtistRelations
		if result.BackoffWait >= waitLimit {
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
			result.LookupsAfterWaitLimit++
		}

		rels, report, err := lookup(ctx, a.MusicBrainzArtistID)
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
			result.LookupsFailed++
			// Declined lookups are reported once per pass, below. Once the pass's
			// lookups stop retrying because they keep giving up, the pass stops:
			// the rest would only be declined too. ErrMBRetriesSuspended also
			// matches ErrMBLookupDeclined, so it is checked first.
			if errors.Is(err, ErrMBRetriesSuspended) {
				result.LookupsGaveUp++
				result.LookupsNotAttempted = len(artists) - i - 1
				break
			}
			if errors.Is(err, ErrMBLookupDeclined) {
				result.LookupsGaveUp++
				continue
			}
			slog.Warn("musicbrainz artist-rels lookup failed",
				"artist_id", a.ID, "mbid", a.MusicBrainzArtistID, "error", err)
			continue
		}
		if report.Declines > 0 {
			result.LookupsDeclinedRecovered++
		}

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

	// Full PSY-1332 stale-reconcile only when we looked up every intended
	// artist successfully. A transient MB failure mid-run would otherwise
	// delete still-valid edges for artists we never re-fetched. Partial
	// (--limit) runs also upsert-only so they cannot wipe the rest of the graph.
	// A dry run writes nothing.
	fullPass := opts.Limit <= 0 && !opts.DryRun
	reconcile := fullPass && result.LookupsFailed == 0

	// The one summary line per pass for its failed lookups, declined or not;
	// failures other than declines are also logged per artist above.
	if result.LookupsFailed > 0 {
		retryAfter := lastRetryAfter
		if retryAfter == "" {
			retryAfter = "none sent"
		}
		msg := "musicbrainz artist-rels lookups failed"
		if fullPass {
			msg = "musicbrainz artist-rels lookups failed; stale reconcile skipped"
		}
		slog.Warn(msg,
			"lookups_failed", result.LookupsFailed,
			"lookups_gave_up", result.LookupsGaveUp,
			"stopped_early", result.LookupsNotAttempted > 0,
			"lookups_not_attempted", result.LookupsNotAttempted,
			"backoff_wait_limit_reached", result.BackoffWaitLimitReached,
			"lookups_after_wait_limit", result.LookupsAfterWaitLimit,
			"artists_scanned", result.ArtistsScanned,
			"last_retry_after", retryAfter,
		)
	}

	if opts.DryRun {
		result.MemberOfUpserted = int64(len(memberRels))
		result.SideProjectUpserted = int64(len(sideRels))
		return result, nil
	}

	memberCount, err := s.persistDerived(catalogm.RelationshipTypeMemberOf, memberRels, runStart, reconcile)
	if err != nil {
		return result, fmt.Errorf("member_of persist: %w", err)
	}
	sideCount, err := s.persistDerived(catalogm.RelationshipTypeSideProject, sideRels, runStart, reconcile)
	if err != nil {
		return result, fmt.Errorf("side_project persist: %w", err)
	}
	result.MemberOfUpserted = memberCount
	result.SideProjectUpserted = sideCount
	return result, nil
}

// persistDerived upserts a derived set; when reconcile is true it also sweeps
// stale auto_derived rows of that type (PSY-1332).
// Either way the computed rows of the type get their assertion rows in the
// same transaction.
func (s *ArtistRelationshipService) persistDerived(relType string, rels []catalogm.ArtistRelationship, runStart time.Time, reconcile bool) (int64, error) {
	if reconcile {
		return s.upsertAndReconcileDerived(relType, rels, runStart)
	}
	if s.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}
	if len(rels) == 0 {
		return 0, nil
	}
	for i := range rels {
		rels[i].CreatedAt = runStart
		rels[i].UpdatedAt = runStart
	}
	var upserted int64
	err := s.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "source_artist_id"}, {Name: "target_artist_id"}, {Name: "relationship_type"}},
			DoUpdates: clause.AssignmentColumns([]string{"score", "detail", "updated_at"}),
		}).CreateInBatches(&rels, derivedUpsertBatchSize)
		if res.Error != nil {
			return fmt.Errorf("%s batch upsert: %w", relType, res.Error)
		}
		upserted = res.RowsAffected
		return assertComputedRelationships(tx, relType)
	})
	if err != nil {
		return 0, err
	}
	return upserted, nil
}
