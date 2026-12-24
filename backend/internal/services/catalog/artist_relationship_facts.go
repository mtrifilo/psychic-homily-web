package catalog

import (
	"fmt"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// An artist link holds one assertion row per source that asserts it. A job
// that computes links of one type writes and removes only rows of its own
// source; a person's row and any other source's row are never touched by it.
// What auto_derived means, and the one function that changes it on an
// existing link, are stated at joinComputedRelationship.

// linkPair is a canonical (source_artist_id, target_artist_id) pair.
type linkPair [2]uint

// derivedUpsertBatchSize chunks the computed upsert so a large derive
// (shared_label spans every co-labeled pair) never builds one oversized INSERT.
const derivedUpsertBatchSize = 500

// computedFactBatchSize bounds how many pairs one fact statement (row insert,
// vote delete, link delete, row delete) carries as primary-key arrays.
const computedFactBatchSize = 5000

// computedLinkUpsert is the conflict clause every computed writer upserts
// with. A computed link takes the fresh score; a hand-made link keeps the
// vote score it has. Detail (the job's evidence) and updated_at are written
// either way, and created_at and votes are never touched.
func computedLinkUpsert() clause.OnConflict {
	return clause.OnConflict{
		Columns: []clause.Column{{Name: "source_artist_id"}, {Name: "target_artist_id"}, {Name: "relationship_type"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"score":      gorm.Expr("CASE WHEN artist_relationships.auto_derived THEN excluded.score ELSE artist_relationships.score END"),
			"detail":     gorm.Expr("excluded.detail"),
			"updated_at": gorm.Expr("excluded.updated_at"),
		}),
	}
}

// computedSourceFor returns the source a job records on computed links of
// relType. A job's row must be of a computed source: a person-side row on a
// link a job writes as auto_derived would break the auto_derived invariant.
func computedSourceFor(relType string) (string, error) {
	source, ok := catalogm.ComputedRelationshipSource(relType)
	if !ok {
		return "", fmt.Errorf("%s: no source is defined for computed links of this type", relType)
	}
	if !catalogm.IsComputedConnectionFactSource(source) {
		return "", fmt.Errorf("%s: computed links record %q, which is not a computed source", relType, source)
	}
	return source, nil
}

// upsertAndReconcileDerived persists a job's complete result for relType and
// reconciles the stored links to it; see writeComputedLinks.
func (s *ArtistRelationshipService) upsertAndReconcileDerived(relType string, rels []catalogm.ArtistRelationship, runStart time.Time) (int64, error) {
	return s.writeComputedLinks(relType, rels, runStart, true)
}

// writeComputedLinks persists rels, one job's result for relType, in one
// transaction, so a reader never sees a half-reconciled graph and a failure
// leaves the prior graph intact:
//
//   - every link in rels is upserted in batches with computedLinkUpsert,
//     stamped created_at (on insert) and updated_at = runStart;
//   - every link in rels carries the job's assertion row (assertComputedFacts),
//     a hand-made link included;
//   - when sweep is true, rels is the job's complete result and the job's facts
//     outside it are removed (removeStaleComputedFacts). A caller whose result
//     may be incomplete passes false.
//
// It returns the rows the upsert affected.
func (s *ArtistRelationshipService) writeComputedLinks(relType string, rels []catalogm.ArtistRelationship, runStart time.Time, sweep bool) (int64, error) {
	if s.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}
	source, err := computedSourceFor(relType)
	if err != nil {
		return 0, err
	}

	var upserted int64
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if len(rels) > 0 {
			for i := range rels {
				rels[i].CreatedAt = runStart
				rels[i].UpdatedAt = runStart
			}
			res := tx.Clauses(computedLinkUpsert()).CreateInBatches(&rels, derivedUpsertBatchSize)
			if res.Error != nil {
				return fmt.Errorf("%s batch upsert: %w", relType, res.Error)
			}
			upserted = res.RowsAffected
		}
		plan, err := planComputedFacts(tx, relType, source, pairsOf(rels))
		if err != nil {
			return err
		}
		if err := assertComputedFacts(tx, relType, source, plan.missingRows, runStart); err != nil {
			return err
		}
		if !sweep {
			return nil
		}
		_, _, err = removeStaleComputedFacts(tx, relType, source, plan, runStart)
		return err
	})
	if err != nil {
		return 0, err
	}
	return upserted, nil
}

// pairsOf returns the distinct pairs of rels.
func pairsOf(rels []catalogm.ArtistRelationship) map[linkPair]struct{} {
	pairs := make(map[linkPair]struct{}, len(rels))
	for _, r := range rels {
		pairs[linkPair{r.SourceArtistID, r.TargetArtistID}] = struct{}{}
	}
	return pairs
}

// pairChunks splits pairs into source and target id arrays of at most
// computedFactBatchSize pairs each.
func pairChunks(pairs []linkPair) [][2][]int64 {
	var chunks [][2][]int64
	for start := 0; start < len(pairs); start += computedFactBatchSize {
		end := min(start+computedFactBatchSize, len(pairs))
		srcs := make([]int64, 0, end-start)
		tgts := make([]int64, 0, end-start)
		for _, p := range pairs[start:end] {
			srcs = append(srcs, int64(p[0]))
			tgts = append(tgts, int64(p[1]))
		}
		chunks = append(chunks, [2][]int64{srcs, tgts})
	}
	return chunks
}

// computedLinkFacts is what a job needs to know about one stored link.
type computedLinkFacts struct {
	SourceArtistID uint `gorm:"column:source_artist_id"`
	TargetArtistID uint `gorm:"column:target_artist_id"`
	AutoDerived    bool `gorm:"column:auto_derived"`
	HasOwnRow      bool `gorm:"column:has_own_row"`
	HasOtherRow    bool `gorm:"column:has_other_row"`
}

// computedFactPlan is what one job's result means for the stored links of its
// type at the time it is read:
//
//   - missingRows: found links that lack the job's row;
//   - staleLinks: computed links outside the result that no other source
//     asserts, to be deleted;
//   - staleRows: other links outside the result that hold the job's row, to
//     lose only that row.
type computedFactPlan struct {
	missingRows, staleLinks, staleRows []linkPair
}

// staleWhere returns the plan's stale links and rows whose pair keep accepts.
func (p computedFactPlan) staleWhere(keep func(linkPair) bool) computedFactPlan {
	var out computedFactPlan
	for _, pair := range p.staleLinks {
		if keep(pair) {
			out.staleLinks = append(out.staleLinks, pair)
		}
	}
	for _, pair := range p.staleRows {
		if keep(pair) {
			out.staleRows = append(out.staleRows, pair)
		}
	}
	return out
}

// planComputedFacts reads every stored link of relType with which sources
// assert it and sorts the links against found, the job's result.
func planComputedFacts(tx *gorm.DB, relType, source string, found map[linkPair]struct{}) (computedFactPlan, error) {
	var facts []computedLinkFacts
	if err := tx.Raw(`
		SELECT r.source_artist_id, r.target_artist_id, r.auto_derived,
		       COALESCE(bool_or(a.source = ?), false) AS has_own_row,
		       COALESCE(bool_or(a.source <> ?), false) AS has_other_row
		FROM artist_relationships r
		LEFT JOIN artist_relationship_assertions a
		  ON a.source_artist_id = r.source_artist_id
		 AND a.target_artist_id = r.target_artist_id
		 AND a.relationship_type = r.relationship_type
		WHERE r.relationship_type = ?
		GROUP BY r.source_artist_id, r.target_artist_id, r.relationship_type`,
		source, source, relType).Scan(&facts).Error; err != nil {
		return computedFactPlan{}, fmt.Errorf("%s load link sources: %w", relType, err)
	}

	var plan computedFactPlan
	for _, f := range facts {
		pair := linkPair{f.SourceArtistID, f.TargetArtistID}
		if _, ok := found[pair]; ok {
			if !f.HasOwnRow {
				plan.missingRows = append(plan.missingRows, pair)
			}
			continue
		}
		if f.AutoDerived && !f.HasOtherRow {
			plan.staleLinks = append(plan.staleLinks, pair)
		} else if f.HasOwnRow {
			plan.staleRows = append(plan.staleRows, pair)
		}
	}
	return plan, nil
}

// assertComputedFacts gives the link of every pair in pairs the assertion row
// of source, whether the link is computed or hand-made; a row already there is
// kept. A new row's created_at is when the job first asserted the link: the
// link's own created_at on a computed link, which a job created, and runStart
// on a hand-made link, which a person created. A pair with no stored link is
// skipped.
func assertComputedFacts(tx *gorm.DB, relType, source string, pairs []linkPair, runStart time.Time) error {
	for _, chunk := range pairChunks(pairs) {
		if err := tx.Exec(`
			INSERT INTO artist_relationship_assertions
				(source_artist_id, target_artist_id, relationship_type, source, created_at)
			SELECT r.source_artist_id, r.target_artist_id, r.relationship_type, ?,
			       CASE WHEN r.auto_derived THEN r.created_at ELSE ?::timestamptz END
			FROM unnest(?::bigint[], ?::bigint[]) AS f(source_artist_id, target_artist_id)
			JOIN artist_relationships r
			  ON r.source_artist_id = f.source_artist_id
			 AND r.target_artist_id = f.target_artist_id
			 AND r.relationship_type = ?
			ON CONFLICT DO NOTHING`,
			source, runStart, pq.Array(chunk[0]), pq.Array(chunk[1]), relType).Error; err != nil {
			return fmt.Errorf("%s record link sources: %w", relType, err)
		}
	}
	return nil
}

// removeStaleComputedFacts removes the facts of source that its job no longer
// finds, as plan sorted them against the job's result for relType:
//
//   - a stale link is deleted, its votes first and its rows by cascade;
//   - a stale row is deleted on its own; its link keeps its other rows, its
//     score and its votes, and the removed job's evidence (detail and
//     backbone_significance) is cleared to NULL, as a new hand-made link has.
//
// Neither delete touches a computed link written at or after runStart: only
// this job writes a computed link, so an overlapping pass of it found the link
// and it keeps its facts until the next pass. A hand-made link's updated_at
// also moves with every vote, so its stale row is removed whatever that time
// is; a row an overlapping pass found again is re-added by the next pass that
// finds it.
//
// The link delete is safe against a concurrent person only because a person's
// add changes the link row itself (joinComputedRelationship clears
// auto_derived): Postgres re-checks a waiting DELETE's WHERE against the new
// version of the locked link row, and the auto_derived and updated_at tests
// then fail. The NOT EXISTS test sees only rows committed before the statement
// began. It returns the number of links deleted, and of links that lost only
// this job's row.
func removeStaleComputedFacts(tx *gorm.DB, relType, source string, plan computedFactPlan, runStart time.Time) (deleted, cleared int64, err error) {
	// The predicate the vote delete and the link delete share, after the pair
	// arrays: the link is computed, was last written before this pass, and no
	// source but this job's asserts it. Its arguments are relType, runStart,
	// source.
	const onlyThisJob = `r.relationship_type = ? AND r.auto_derived
		  AND r.updated_at < ?::timestamptz
		  AND NOT EXISTS (
			SELECT 1 FROM artist_relationship_assertions a
			WHERE a.source_artist_id = r.source_artist_id
			  AND a.target_artist_id = r.target_artist_id
			  AND a.relationship_type = r.relationship_type
			  AND a.source <> ?)`

	for _, chunk := range pairChunks(plan.staleLinks) {
		args := []interface{}{pq.Array(chunk[0]), pq.Array(chunk[1]), relType, runStart, source}
		// Votes first: their foreign key to the link has no ON DELETE clause.
		if err := tx.Exec(`
			DELETE FROM artist_relationship_votes v
			USING unnest(?::bigint[], ?::bigint[]) AS f(source_artist_id, target_artist_id),
			      artist_relationships r
			WHERE r.source_artist_id = f.source_artist_id
			  AND r.target_artist_id = f.target_artist_id
			  AND `+onlyThisJob+`
			  AND v.source_artist_id = r.source_artist_id
			  AND v.target_artist_id = r.target_artist_id
			  AND v.relationship_type = r.relationship_type`, args...).Error; err != nil {
			return 0, 0, fmt.Errorf("%s reconcile votes: %w", relType, err)
		}
		res := tx.Exec(`
			DELETE FROM artist_relationships r
			USING unnest(?::bigint[], ?::bigint[]) AS f(source_artist_id, target_artist_id)
			WHERE r.source_artist_id = f.source_artist_id
			  AND r.target_artist_id = f.target_artist_id
			  AND `+onlyThisJob, args...)
		if res.Error != nil {
			return 0, 0, fmt.Errorf("%s reconcile stale links: %w", relType, res.Error)
		}
		deleted += res.RowsAffected
	}

	// A stale link the delete above kept because a person added their fact
	// meanwhile still loses this job's row, so it is swept with the rest. Only
	// links that lose a row here and still exist get their evidence cleared.
	stale := append(append([]linkPair{}, plan.staleRows...), plan.staleLinks...)
	for _, chunk := range pairChunks(stale) {
		res := tx.Exec(`
			WITH gone AS (
				DELETE FROM artist_relationship_assertions a
				USING unnest(?::bigint[], ?::bigint[]) AS f(source_artist_id, target_artist_id),
				      artist_relationships r
				WHERE r.source_artist_id = f.source_artist_id
				  AND r.target_artist_id = f.target_artist_id
				  AND r.relationship_type = ?
				  AND (NOT r.auto_derived OR r.updated_at < ?::timestamptz)
				  AND a.source_artist_id = r.source_artist_id
				  AND a.target_artist_id = r.target_artist_id
				  AND a.relationship_type = r.relationship_type
				  AND a.source = ?
				RETURNING a.source_artist_id, a.target_artist_id, a.relationship_type
			)
			UPDATE artist_relationships r
			SET detail = NULL, backbone_significance = NULL
			FROM gone g
			WHERE r.source_artist_id = g.source_artist_id
			  AND r.target_artist_id = g.target_artist_id
			  AND r.relationship_type = g.relationship_type`,
			pq.Array(chunk[0]), pq.Array(chunk[1]), relType, runStart, source)
		if res.Error != nil {
			return 0, 0, fmt.Errorf("%s reconcile stale link sources: %w", relType, res.Error)
		}
		cleared += res.RowsAffected
	}
	return deleted, cleared, nil
}
