package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// The relation types MapMBArtistRels turns into links, for a client whose
// source names them another way.
const (
	MBRelTypeMemberOfBand = mbRelTypeMemberOfBand
	MBRelTypeIsPerson     = mbRelTypeIsPerson
)

// mbLinkTypes are the link types a MusicBrainz pass computes.
var mbLinkTypes = []string{catalogm.RelationshipTypeMemberOf, catalogm.RelationshipTypeSideProject}

// A plan may always remove mbRemovalFloor links; above that, up to
// mbRemovalPercent of the stored computed links.
const (
	mbRemovalPercent = 5
	mbRemovalFloor   = 3
)

// MBArtistLink is one member_of or side_project link in a plan.
type MBArtistLink struct {
	Type             string `json:"type"`
	SourceArtistID   uint   `json:"source_artist_id"`
	TargetArtistID   uint   `json:"target_artist_id"`
	SourceArtistName string `json:"source_artist_name"`
	TargetArtistName string `json:"target_artist_name"`
	// Ended is what a written link will say about the relation; a link that is
	// removed or kept has it false.
	Ended bool `json:"ended"`
	// StoredEnded is what a refreshed link says about the relation until then.
	StoredEnded bool `json:"stored_ended"`
	// StoredAt is when what the plan would undo was stored: when a pass last
	// wrote a computed link, or when a person made theirs. Zero for an added
	// link.
	StoredAt time.Time `json:"stored_at,omitzero"`
	// AnsweredAt is, for an added link, when MusicBrainz itself last answered
	// for one of its artists. That answer may have lacked the link, or named an
	// artist not stored here then. Zero when it never answered.
	AnsweredAt time.Time `json:"answered_at,omitzero"`
}

// MBArtistRef is one artist whose id the source does not have.
type MBArtistRef struct {
	ID                  uint
	Name                string
	MusicBrainzArtistID string `gorm:"column:musicbrainz_artist_id"`
}

// MBArtistLinkPlan is what a complete MusicBrainz source would change in the
// stored member_of and side_project links. Each list is sorted by type and
// artist ids.
type MBArtistLinkPlan struct {
	// ArtistsWithID counts the artists looked up.
	ArtistsWithID int
	// StoredComputed counts the stored computed links of both types.
	StoredComputed int

	Add []MBArtistLink
	// Refresh are computed links whose stored evidence, score or source record
	// differs from what the pass writes.
	Refresh []MBArtistLink
	Remove  []MBArtistLink

	// Held are links the source does not give that stay because an artist is in
	// NotFound: with an artist unanswered, a missing link proves nothing.
	Held     []MBArtistLink
	NotFound []MBArtistRef
	// Kept are links the source does not give that stay because a person, or
	// another source, asserts them.
	Kept []MBArtistLink
}

// RemovalLimit is the most links the plan may remove without being told to.
func (p MBArtistLinkPlan) RemovalLimit() int {
	return max(mbRemovalFloor, p.StoredComputed*mbRemovalPercent/100)
}

// MBArtistLinkReview configures ReviewMusicBrainzArtistLinks.
type MBArtistLinkReview struct {
	// Load returns lookups that can answer every id in mbids.
	Load func(ctx context.Context, mbids []string) (MBArtistRelsLookups, error)
	// Review sees the plan before anything is written. Its error ends the run
	// with nothing written.
	Review func(MBArtistLinkPlan) error
	// Apply writes the plan once Review has accepted it; otherwise the run's
	// transaction is read-only.
	Apply bool
}

// ErrMBArtistLinksCommitUnknown marks a run whose commit failed, so its plan
// may or may not have been applied.
var ErrMBArtistLinksCommitUnknown = errors.New("the commit failed; the plan may or may not have been applied")

// ReviewMusicBrainzArtistLinks plans the member_of and side_project links from
// a source that can answer for every artist at once, and with Apply writes
// exactly that plan or nothing. The answers are mapped as in
// DeriveMusicBrainzArtistRels, and a link they do not give goes stale by the
// same rule. It differs in what it writes: only computed links that change. A link a person
// made, its source records included, is never written, and neither are the
// artists' last answers, which order the lookups at MusicBrainz itself.
//
// Everything runs in one repeatable-read transaction. When someone else
// meanwhile changes a link the plan writes, or an artist on one, its
// MusicBrainz id included, the write fails and leaves nothing written.
func (s *ArtistRelationshipService) ReviewMusicBrainzArtistLinks(ctx context.Context, opts MBArtistLinkReview) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}
	committing := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if opts.Apply {
			if err := tx.Exec("SET LOCAL lock_timeout = '15s'").Error; err != nil {
				return err
			}
		}
		pass := *s
		pass.db = tx
		found, err := pass.findLinksFrom(ctx, opts.Load)
		if err != nil {
			return err
		}
		plan, err := planMBArtistLinks(tx, found)
		if err != nil {
			return err
		}
		if err := opts.Review(plan); err != nil {
			return err
		}
		if !opts.Apply {
			return nil
		}
		if err := pass.applyMBArtistLinks(plan, found); err != nil {
			return err
		}
		committing = true
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: !opts.Apply})
	if err != nil && committing {
		return fmt.Errorf("%w: %w", ErrMBArtistLinksCommitUnknown, err)
	}
	return err
}

// onePassLookups serves a pass whose lookups were made for it alone.
type onePassLookups struct{ MBArtistRelsLookups }

func (l onePassLookups) ForPass() MBArtistRelsLookups { return l.MBArtistRelsLookups }

// findLinksFrom runs one pass over lookups that load returns for every stored
// id. The only answer besides relations it accepts is "not found".
func (s *ArtistRelationshipService) findLinksFrom(ctx context.Context, load func(context.Context, []string) (MBArtistRelsLookups, error)) (mbFoundLinks, error) {
	artists, err := s.listArtistsInLookupOrder()
	if err != nil {
		return mbFoundLinks{}, err
	}
	mbids := make([]string, len(artists))
	for i, a := range artists {
		mbids[i] = a.MusicBrainzArtistID
	}
	lookups, err := load(ctx, mbids)
	if err != nil {
		return mbFoundLinks{}, err
	}
	s.SetArtistRelsClient(onePassLookups{lookups})
	found, result, err := s.findMusicBrainzArtistRels(ctx, MusicBrainzArtistRelsOptions{})
	if err != nil {
		return mbFoundLinks{}, err
	}
	if result.LookupsFailed != len(found.notFound) || result.LookupsNotAttempted > 0 {
		return mbFoundLinks{}, fmt.Errorf("%d lookups failed and %d were not made; no plan can be drawn from a partial pass",
			result.LookupsFailed-len(found.notFound), result.LookupsNotAttempted)
	}
	return found, nil
}

func (f mbFoundLinks) ofType(relType string) []catalogm.ArtistRelationship {
	if relType == catalogm.RelationshipTypeSideProject {
		return f.sideProject
	}
	return f.memberOf
}

// mbEvidence is the detail a MusicBrainz pass stores on its links.
type mbEvidence struct {
	MBType string `json:"mb_type"`
	Ended  bool   `json:"ended"`
}

// evidenceOf reads a link's stored detail; one that is missing or holds
// anything else equals no evidence a pass writes.
func evidenceOf(detail *json.RawMessage) mbEvidence {
	var e mbEvidence
	if detail == nil || json.Unmarshal(*detail, &e) != nil {
		return mbEvidence{}
	}
	return e
}

// planMBArtistLinks compares what a pass found with every stored link.
func planMBArtistLinks(tx *gorm.DB, found mbFoundLinks) (MBArtistLinkPlan, error) {
	var plan MBArtistLinkPlan
	var artists []MBArtistRef
	if err := tx.Raw(`SELECT id, name, COALESCE(musicbrainz_artist_id, '') AS musicbrainz_artist_id FROM artists`).Scan(&artists).Error; err != nil {
		return plan, fmt.Errorf("read artist names: %w", err)
	}
	byID := make(map[uint]MBArtistRef, len(artists))
	for _, a := range artists {
		byID[a.ID] = a
		if a.MusicBrainzArtistID != "" {
			plan.ArtistsWithID++
		}
	}
	answeredAt, err := lastAnswerTimes(tx)
	if err != nil {
		return plan, err
	}
	for _, a := range found.notFound {
		plan.NotFound = append(plan.NotFound, byID[a.ID])
	}
	slices.SortFunc(plan.NotFound, func(a, b MBArtistRef) int { return int(a.ID) - int(b.ID) })

	for _, relType := range mbLinkTypes {
		source, err := computedSourceFor(relType)
		if err != nil {
			return plan, err
		}
		link := func(pair linkPair, ended bool) MBArtistLink {
			return MBArtistLink{
				Type: relType, SourceArtistID: pair[0], TargetArtistID: pair[1],
				SourceArtistName: byID[pair[0]].Name, TargetArtistName: byID[pair[1]].Name, Ended: ended,
			}
		}
		notGiven := func(r catalogm.ArtistRelationship) MBArtistLink {
			l := link(linkPair{r.SourceArtistID, r.TargetArtistID}, false)
			// Votes move a hand-made link's updated_at; only passes move a
			// computed one's.
			l.StoredAt = r.CreatedAt.UTC()
			if r.AutoDerived {
				l.StoredAt = r.UpdatedAt.UTC()
			}
			return l
		}
		var rows []catalogm.ArtistRelationship
		if err := tx.Where("relationship_type = ?", relType).
			Order("source_artist_id, target_artist_id").Find(&rows).Error; err != nil {
			return plan, fmt.Errorf("read stored %s links: %w", relType, err)
		}
		stored := make(map[linkPair]catalogm.ArtistRelationship, len(rows))
		for _, r := range rows {
			stored[linkPair{r.SourceArtistID, r.TargetArtistID}] = r
			if r.AutoDerived {
				plan.StoredComputed++
			}
		}

		rels := slices.Clone(found.ofType(relType))
		slices.SortFunc(rels, func(a, b catalogm.ArtistRelationship) int {
			if a.SourceArtistID != b.SourceArtistID {
				return int(a.SourceArtistID) - int(b.SourceArtistID)
			}
			return int(a.TargetArtistID) - int(b.TargetArtistID)
		})
		foundPairs := pairsOf(rels)
		facts, err := planComputedFacts(tx, relType, source, foundPairs)
		if err != nil {
			return plan, err
		}
		for _, r := range rels {
			pair := linkPair{r.SourceArtistID, r.TargetArtistID}
			evidence := evidenceOf(r.Detail)
			have, ok := stored[pair]
			switch {
			case !ok:
				l := link(pair, evidence.Ended)
				for _, id := range pair {
					if at := answeredAt[id]; at.After(l.AnsweredAt) {
						l.AnsweredAt = at
					}
				}
				plan.Add = append(plan.Add, l)
			case !have.AutoDerived:
				// Made by a person: not ours to write.
			case have.Score != r.Score || evidenceOf(have.Detail) != evidence || slices.Contains(facts.missingRows, pair):
				l := link(pair, evidence.Ended)
				l.StoredEnded = evidenceOf(have.Detail).Ended
				l.StoredAt = have.UpdatedAt.UTC()
				plan.Refresh = append(plan.Refresh, l)
			}
		}
		for _, r := range rows {
			pair := linkPair{r.SourceArtistID, r.TargetArtistID}
			if _, ok := foundPairs[pair]; ok {
				continue
			}
			switch {
			case !slices.Contains(facts.staleLinks, pair):
				plan.Kept = append(plan.Kept, notGiven(r))
			case !found.complete:
				plan.Held = append(plan.Held, notGiven(r))
			default:
				plan.Remove = append(plan.Remove, notGiven(r))
			}
		}
	}
	return plan, nil
}

// lockArtistsOf keeps the artists of links as they are until the transaction
// ends. Under repeatable read it fails when one changed after the snapshot: a
// changed MusicBrainz id leaves the link rows alone, so nothing else would.
func lockArtistsOf(tx *gorm.DB, links []MBArtistLink) error {
	ids := make([]int64, 0, 2*len(links))
	for _, l := range links {
		ids = append(ids, int64(l.SourceArtistID), int64(l.TargetArtistID))
	}
	if err := tx.Exec(`SELECT 1 FROM artists WHERE id = ANY(?::bigint[]) ORDER BY id FOR SHARE`, pq.Array(ids)).Error; err != nil {
		return fmt.Errorf("lock the artists of the plan: %w", err)
	}
	return nil
}

// applyMBArtistLinks writes the plan drawn from found and checks that no
// change is left over. Any error is for the caller to roll back on.
func (s *ArtistRelationshipService) applyMBArtistLinks(plan MBArtistLinkPlan, found mbFoundLinks) error {
	if err := lockArtistsOf(s.db, slices.Concat(plan.Add, plan.Refresh, plan.Remove)); err != nil {
		return err
	}
	for _, relType := range mbLinkTypes {
		source, err := computedSourceFor(relType)
		if err != nil {
			return err
		}
		write := map[linkPair]struct{}{}
		for _, l := range slices.Concat(plan.Add, plan.Refresh) {
			if l.Type == relType {
				write[linkPair{l.SourceArtistID, l.TargetArtistID}] = struct{}{}
			}
		}
		rels := slices.DeleteFunc(slices.Clone(found.ofType(relType)), func(r catalogm.ArtistRelationship) bool {
			_, ok := write[linkPair{r.SourceArtistID, r.TargetArtistID}]
			return !ok
		})
		if _, err := s.persistDerived(relType, rels, found.runStart, false); err != nil {
			return err
		}
		var stale []linkPair
		for _, l := range plan.Remove {
			if l.Type == relType {
				stale = append(stale, linkPair{l.SourceArtistID, l.TargetArtistID})
			}
		}
		if _, err := removeStaleComputedFacts(s.db, relType, source, computedFactPlan{staleLinks: stale}, found.runStart); err != nil {
			return err
		}
	}
	left, err := planMBArtistLinks(s.db, found)
	if err != nil {
		return err
	}
	if n := len(left.Add) + len(left.Refresh) + len(left.Remove); n > 0 {
		return fmt.Errorf("%d planned changes did not take effect", n)
	}
	return nil
}
