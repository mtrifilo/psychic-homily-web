package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	apperrors "psychic-homily-backend/internal/errors"
	adminm "psychic-homily-backend/internal/models/admin"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// AuditActionMergeVenues is the action name recorded when an admin merges venues.
const AuditActionMergeVenues = "merge_venues"

// errPreviewRollback aborts the merge transaction after the work is done but
// before it commits. It never escapes mergeVenues.
//
// Preview and commit run the SAME code and differ only in whether this error is
// returned at the end. That is the point: the alternative — a second set of
// COUNT queries mirroring each mutation — is two implementations of one rule
// that drift apart the moment either side is edited, and the count that matters
// most here (which shows collide on show_dedup_keys_artist_venue_date_uniq) is
// exactly the one whose definition must not drift from the mutation it guards.
var errPreviewRollback = errors.New("venue merge preview rollback")

// venueFKTables is every table holding a real foreign key to venues.id. Each
// one is either re-pointed explicitly by the steps below or deliberately left
// to its cascade, as its entry says.
//
// Keeping this list is not redundant with the database's own constraints: four
// of the five cascade on delete, so a table that this merge does NOT handle
// would not fail loudly when the losing venue is deleted — its rows would
// silently disappear. venue_confirmations is exactly that case, and the
// PSY-1581 one-off migration predates it.
//
// TestVenueForeignKeysAreAllHandled fails if a migration adds another.
var venueFKTables = []string{
	"festival_artists",
	"festival_venues",
	"show_artists",
	// show_dedup_keys is DERIVED, and the only entry here that takes no explicit
	// step: its rows are rebuilt from show_venues by trigger, so re-pointing
	// show_venues below already re-points it. It is listed because this is a
	// completeness inventory, where an unlisted table and a forgotten one look
	// the same.
	"show_dedup_keys",
	"show_venues",
	"venue_confirmations",
	// venue_show_alert_batch (PSY-1895) cascades too, and losing it is quiet in
	// a particular way: the alerts already delivered for the losing venue keep
	// their inbox rows, but those rows render their show list from THIS table at
	// read time, so the cascade would leave a user looking at "3 new shows" above
	// an empty list. Re-pointed by repointVenueShowAlertBatchVenues.
	"venue_show_alert_batch",
	// venue_address_lookups is the one table deliberately NOT re-pointed: its
	// rows record address-backfill attempts keyed to the losing venue's own
	// name, website, and pages, which say nothing about the canonical venue,
	// and the canonical venue keeps its own rows. The losing venue's rows go
	// with it through ON DELETE CASCADE.
	"venue_address_lookups",
}

// PreviewMergeVenues reports what MergeVenues(canonicalID, mergeFromID) would
// change, without committing any of it.
func (s *VenueService) PreviewMergeVenues(canonicalID, mergeFromID uint) (*contracts.MergeVenueResult, error) {
	result, _, err := s.mergeVenues(canonicalID, mergeFromID, mergeOptions{preview: true})
	return result, err
}

// mergeOptions selects how mergeVenues runs.
type mergeOptions struct {
	// preview rolls the transaction back once every mutation has run and every
	// count has been taken.
	preview bool
	// samePlace refuses, on the locked rows, venues whose VenuePlaceKey differs.
	samePlace bool
}

// VenuePlaceKey is a venue's city and state compared trimmed and
// case-insensitively, because rows written by hand and by ingest differ in
// both. The same-place merge refuses two venues whose keys differ. It is
// stricter than utils.VenueIdentity, which reads "IL" and "Illinois" as one,
// because a merge deletes a row.
func VenuePlaceKey(v *catalogm.Venue) string {
	return strings.ToLower(strings.TrimSpace(v.City)) + "|" + strings.ToLower(strings.TrimSpace(v.State))
}

// errDifferentPlaces refuses a merge between venues in different places.
func errDifferentPlaces(canonical, mergeFrom *catalogm.Venue) error {
	return apperrors.ErrVenueMergeInvalid(fmt.Sprintf(
		"venues are in different places: %q is in %s, %s and %q is in %s, %s",
		mergeFrom.Name, mergeFrom.City, mergeFrom.State,
		canonical.Name, canonical.City, canonical.State))
}

// PreviewMergeVenuesInSamePlace is PreviewMergeVenues that refuses venues in
// different cities or states, deciding on the locked rows.
func (s *VenueService) PreviewMergeVenuesInSamePlace(canonicalID, mergeFromID uint) (*contracts.MergeVenueResult, error) {
	result, _, err := s.mergeVenues(canonicalID, mergeFromID, mergeOptions{preview: true, samePlace: true})
	return result, err
}

// MergeVenuesInSamePlace is MergeVenues that refuses venues in different cities
// or states. The check runs on the rows the merge has locked, so a venue cannot
// move between the check and the merge.
func (s *VenueService) MergeVenuesInSamePlace(canonicalID, mergeFromID, actorUserID uint) (*contracts.MergeVenueResult, error) {
	return s.commitMergeVenues(canonicalID, mergeFromID, actorUserID, mergeOptions{samePlace: true})
}

// auditMergedVenueSlugKey is the merge audit metadata key holding the merged
// venue's slug.
const auditMergedVenueSlugKey = "merged_venue_slug"

// WasMergedInto reports whether the merge audit trail records a venue with
// mergedSlug merged into canonicalID. Once a merged venue's row is deleted this
// record is the only place its slug survives, so it is how a reviewed merge
// list recognises a merge it already applied. A merge whose audit write was
// lost reads as not merged.
func (s *VenueService) WasMergedInto(mergedSlug string, canonicalID uint) (bool, error) {
	if s.db == nil {
		return false, fmt.Errorf("database not initialized")
	}
	var found bool
	err := s.db.Raw(`SELECT EXISTS (
		SELECT 1 FROM audit_logs
		 WHERE action = ? AND entity_type = 'venue' AND entity_id = ?
		   AND metadata->>? = ?)`,
		AuditActionMergeVenues, canonicalID, auditMergedVenueSlugKey, mergedSlug).Scan(&found).Error
	if err != nil {
		return false, fmt.Errorf("read merge audit trail: %w", err)
	}
	return found, nil
}

// MergeVenues folds mergeFromID into canonicalID: every reference to the losing
// venue is re-pointed at the canonical one, shows that would collide are
// deduplicated first, and the losing venue row is deleted.
//
// The whole merge is one transaction — a failure at any step leaves the
// database exactly as it was, never half-merged.
//
// Field data is NOT combined: the canonical venue keeps its own name, address
// and links untouched. Choosing which record's details survive is a judgment
// call, so it stays with the admin, who picks the canonical id.
//
// PRIVACY: an unverified venue's address history, and the contributor-authored
// summary prose beside it, are withheld from the anonymous revision routes, and
// this merge deletes the venue that gate reads.
// reassignVenueRevisions preserves the redaction across the re-point;
// stored history is not edited and verified-into-verified merges are
// unaffected. Merges predating that column are not backfilled.
//
// The marker carries BOTH halves without knowing about either: it routes the row
// to redactVenueRevision, which masks the private fields and drops the summary,
// so nothing here has to be taught about prose.
func (s *VenueService) MergeVenues(canonicalID, mergeFromID, actorUserID uint) (*contracts.MergeVenueResult, error) {
	return s.commitMergeVenues(canonicalID, mergeFromID, actorUserID, mergeOptions{})
}

// commitMergeVenues runs the merge for real and, once it has committed, queues
// its audit row. opts.preview is ignored.
func (s *VenueService) commitMergeVenues(canonicalID, mergeFromID, actorUserID uint, opts mergeOptions) (*contracts.MergeVenueResult, error) {
	opts.preview = false
	result, mergedSlug, err := s.mergeVenues(canonicalID, mergeFromID, opts)
	if err != nil {
		return nil, err
	}

	// Fire-and-forget audit log after the transaction commits, matching
	// MergeTags. Errors are logged, never surfaced to the caller.
	shared.SubmitAuditWrite("venue_merge_audit_log", func() {
		s.writeMergeAuditLog(actorUserID, result, mergedSlug)
	})

	return result, nil
}

// mergeVenues is the single implementation behind both the preview and the
// commit. With opts.preview the transaction is rolled back after every
// mutation has run and every count has been taken; with opts.samePlace venues
// in different places are refused before any write.
//
// A preview therefore costs the same work as a real merge and holds the same
// row locks for its duration. That is a deliberate trade: this is an admin-only
// path used a handful of times, and paying it buys a preview that cannot
// disagree with the merge it previews.
//
// mergedSlug is the losing venue's slug as it was locked, empty when it had
// none. It is returned beside the result rather than inside it because it is
// recorded in the audit row, not reported to the API.
//
// NOTE: result is accumulated in place inside the closure (EntityRefsMoved sums
// across tables). The closure is therefore NOT safe to retry — wrapping this in
// a retry loop would double the counts. GORM's Transaction does not retry.
func (s *VenueService) mergeVenues(canonicalID, mergeFromID uint, opts mergeOptions) (result *contracts.MergeVenueResult, mergedSlug string, err error) {
	if s.db == nil {
		return nil, "", fmt.Errorf("database not initialized")
	}
	if canonicalID == 0 || mergeFromID == 0 {
		return nil, "", apperrors.ErrVenueMergeInvalid("canonical_venue_id and merge_from_venue_id are required")
	}
	if canonicalID == mergeFromID {
		return nil, "", apperrors.ErrVenueMergeInvalid("cannot merge a venue into itself")
	}

	result = &contracts.MergeVenueResult{
		CanonicalVenueID: canonicalID,
		MergedVenueID:    mergeFromID,
	}

	err = s.db.Transaction(func(tx *gorm.DB) error {
		canonical, mergeFrom, err := lockMergeVenues(tx, canonicalID, mergeFromID)
		if err != nil {
			return err
		}
		if opts.samePlace && VenuePlaceKey(canonical) != VenuePlaceKey(mergeFrom) {
			return errDifferentPlaces(canonical, mergeFrom)
		}
		result.CanonicalVenueName = canonical.Name
		result.MergedVenueName = mergeFrom.Name
		if mergeFrom.Slug != nil {
			mergedSlug = *mergeFrom.Slug
		}

		if err := buildDuplicateShowMap(tx, canonicalID, mergeFromID); err != nil {
			return err
		}
		if err := tx.Raw("SELECT COUNT(*) FROM venue_merge_dup").Scan(&result.DuplicateShows).Error; err != nil {
			return fmt.Errorf("failed to count duplicate shows: %w", err)
		}

		if err := rescueSupportActs(tx, canonicalID, result); err != nil {
			return err
		}
		if err := rescueTextActs(tx, result); err != nil {
			return err
		}
		if err := deleteDuplicateShows(tx); err != nil {
			return err
		}
		if err := reassignShows(tx, canonicalID, mergeFromID, result); err != nil {
			return err
		}
		if err := reassignFestivals(tx, canonicalID, mergeFromID, result); err != nil {
			return err
		}
		if err := reassignConfirmations(tx, canonicalID, mergeFromID, result); err != nil {
			return err
		}
		if err := reassignVenueRevisions(tx, canonicalID, mergeFrom, result); err != nil {
			return err
		}
		if err := reassignVenueEditHistory(tx, canonicalID, mergeFromID, result); err != nil {
			return err
		}
		if err := reassignEntityRefs(tx, canonicalID, mergeFromID, result); err != nil {
			return err
		}
		// After the entity refs, the order the artist and tag merges lock these
		// tables in, so two merges cannot each hold what the other waits for.
		if err := reassignNotificationFilters(tx, canonicalID, mergeFromID, result); err != nil {
			return err
		}
		if err := reassignVenueAlertRows(tx, canonicalID, mergeFromID, result); err != nil {
			return err
		}
		if err := recordMergedAwaySlug(tx, entityTypeVenue, canonicalID, mergeFromID); err != nil {
			return err
		}

		if err := tx.Delete(&catalogm.Venue{}, mergeFromID).Error; err != nil {
			return fmt.Errorf("failed to delete merged venue: %w", err)
		}

		if opts.preview {
			return errPreviewRollback
		}
		return nil
	})

	// A preview rolled back on purpose; everything it measured is still valid.
	if errors.Is(err, errPreviewRollback) {
		return result, mergedSlug, nil
	}
	if err != nil {
		var venueErr *apperrors.VenueError
		if errors.As(err, &venueErr) {
			return nil, "", err
		}
		return nil, "", fmt.Errorf("venue merge failed: %w", err)
	}

	return result, mergedSlug, nil
}

// lockMergeVenues loads both venues under a row lock so two concurrent merges
// touching the same venue serialize instead of interleaving.
//
// The rows are locked in ascending id order regardless of which one is the
// canonical venue: two admins merging the same pair in OPPOSITE directions
// (A→B and B→A) would otherwise grab them in opposite orders and deadlock.
//
// Two explicit statements rather than one `ORDER BY id FOR UPDATE`, because
// that would leave the ordering guarantee up to the query planner — it happens
// to put LockRows above Sort today, but nothing in the contract says it must.
// Here the order is in the code, where it can be read and relied on.
func lockMergeVenues(tx *gorm.DB, canonicalID, mergeFromID uint) (*catalogm.Venue, *catalogm.Venue, error) {
	first, second := canonicalID, mergeFromID
	if second < first {
		first, second = second, first
	}

	loaded := make(map[uint]*catalogm.Venue, 2)
	for _, id := range []uint{first, second} {
		var v catalogm.Venue
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&v, id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, apperrors.ErrVenueNotFound(id)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("failed to lock venue %d: %w", id, err)
		}
		loaded[id] = &v
	}

	return loaded[canonicalID], loaded[mergeFromID], nil
}

// buildDuplicateShowMap materializes, for each show on the losing venue, the
// show on the canonical venue that it duplicates.
//
// "Duplicate" is defined to match show_dedup_keys_artist_venue_date_uniq exactly
// — a losing show collides if any of its (artist_id, event_date) pairs already
// exists on the canonical venue. That is precisely the condition that would make
// the venue_id reassignment below violate the constraint, so the mapping and the
// constraint cannot drift apart.
//
// Read from show_dedup_keys and not from show_artists' denormalized columns,
// which name only the LOWEST venue of a multi-venue bill: mapped from those, a
// show listed at the losing venue as its second room is invisible here and its
// collision surfaces as an aborted merge instead of a merged pair.
//
// DISTINCT ON picks one winner deterministically when the canonical venue has
// more than one show on the same date.
//
// A show with no artist holds no key, so it never maps: a night that both venues
// list under one title stays twice on the canonical venue. Nothing forces a
// choice there, and the delete below strands the bookmarks of the show it drops,
// so somebody who saved that copy keeps it.
//
// The `w.show_id <> l.show_id` guard is load-bearing rather than defensive: a
// show listed at BOTH venues holds a key row at each, so without it that show
// maps as its own duplicate and is DELETED as the loser while also being treated
// as the survivor. reassignShows collapses such a show onto the canonical venue
// on its own, which is why matching it here is not merely unnecessary but wrong.
//
// ON COMMIT DROP ties the temp table's lifetime to this transaction, so it
// cannot leak onto the pooled connection whether the merge commits or a preview
// rolls back.
func buildDuplicateShowMap(tx *gorm.DB, canonicalID, mergeFromID uint) error {
	err := tx.Exec(`
		CREATE TEMP TABLE venue_merge_dup ON COMMIT DROP AS
		SELECT DISTINCT ON (l.show_id)
		       l.show_id AS loser_show,
		       w.show_id AS winner_show
		FROM show_dedup_keys l
		JOIN show_dedup_keys w
		  ON w.artist_id  = l.artist_id
		 AND w.event_date = l.event_date
		 AND w.venue_id   = ?
		 AND w.show_id   <> l.show_id
		WHERE l.venue_id = ?
		ORDER BY l.show_id, w.show_id
	`, canonicalID, mergeFromID).Error
	if err != nil {
		return fmt.Errorf("failed to build duplicate show map: %w", err)
	}
	return nil
}

// rescueSupportActs moves bill entries off each doomed duplicate show onto the
// show that survives it, BEFORE the duplicate is deleted.
//
// A duplicate pair is not always a clean copy — some duplicates list an artist
// the surviving show does not. Deleting the losing show outright would drop
// those associations silently (show_artists cascades on show_id), so any
// non-colliding artist moves across first.
//
// Both guards are load-bearing: the first keeps the move from violating
// show_dedup_keys_artist_venue_date_uniq, the second from violating the
// (show_id, artist_id) primary key. Position is offset rather than reused so
// rescued acts append after the surviving bill instead of competing with it for
// ordering.
//
// The first guard asks about every room the surviving show plays, not just the
// canonical venue, because arriving on that bill gives the rescued act a key at
// each of them, dated by the SURVIVING show rather than by the denormalized
// column on the row being moved — that column is nullable, and a NULL there
// would make the guard match nothing and wave the collision through. It excludes
// the two shows in the pair itself: the loser's own keys leave with the loser,
// and a key already held by the winner means the winner already bills this act,
// which the second guard is what refuses.
func rescueSupportActs(tx *gorm.DB, canonicalID uint, result *contracts.MergeVenueResult) error {
	r := tx.Exec(`
		UPDATE show_artists sa
		SET show_id  = d.winner_show,
		    venue_id = ?,
		    position = 100 + sa.position
		FROM venue_merge_dup d
		JOIN shows ws ON ws.id = d.winner_show
		WHERE sa.show_id = d.loser_show
		  AND NOT EXISTS (
		        SELECT 1
		        FROM show_venues wv
		        JOIN show_dedup_keys k
		          ON k.artist_id  = sa.artist_id
		         AND k.venue_id   = wv.venue_id
		         AND k.event_date = ws.event_date
		        WHERE wv.show_id = d.winner_show
		          AND k.show_id NOT IN (d.loser_show, d.winner_show)
		      )
		  AND NOT EXISTS (
		        SELECT 1 FROM show_artists w2
		        WHERE w2.show_id   = d.winner_show
		          AND w2.artist_id = sa.artist_id
		      )
	`, canonicalID)
	if r.Error != nil {
		return fmt.Errorf("failed to rescue support acts: %w", r.Error)
	}
	result.SupportActsRescued = r.RowsAffected
	return nil
}

// rescueTextActs is rescueSupportActs for the text-only names on a doomed bill,
// which cascade with the show as its artists do. It runs after it, so a name the
// surviving show now bills as an artist is not billed twice.
//
// The names go to the end of the loser's chain (venueMergeSurvivorsCTE), because
// a winner that is a loser itself is deleted with whatever it holds.
func rescueTextActs(tx *gorm.DB, result *contracts.MergeVenueResult) error {
	var pairs []struct {
		LoserShow    uint
		SurvivorShow uint
	}
	if err := tx.Raw(venueMergeSurvivorsCTE + " SELECT loser_show, survivor_show FROM survivor ORDER BY loser_show").
		Scan(&pairs).Error; err != nil {
		return fmt.Errorf("failed to read duplicate show map: %w", err)
	}
	for _, pair := range pairs {
		moved, _, err := moveShowTextActs(tx, pair.SurvivorShow, pair.LoserShow)
		if err != nil {
			return fmt.Errorf("failed to rescue text acts: %w", err)
		}
		result.SupportActsRescued += moved
	}
	return nil
}

// deleteDuplicateShows removes the losing shows the map identified.
// show_artists, show_text_acts and show_venues all cascade on show_id, so their
// rows go too, which is why rescueSupportActs and rescueTextActs run first.
func deleteDuplicateShows(tx *gorm.DB) error {
	// venue_show_alert_batch memberships have to move off the losing shows FIRST.
	//
	// This delete does NOT route through MergeDuplicateShow, so none of that
	// function's re-points run for these shows — and venue_show_alert_batch's
	// foreign key CASCADES, so the memberships are destroyed here rather than
	// stranded. reassignVenueAlertRows runs later and would find nothing left to
	// move, which is exactly the outcome venueFKTables claims this table was
	// added to prevent: a delivered alert still saying "3 new shows" above a
	// list that lost one.
	//
	// Same delete-then-move shape as repointVenueShowAlertBatchShows, against the
	// same natural key. The drop is required because one event listed at both
	// venues on the same day is the ordinary case for a real duplicate pair, and
	// the winner will already hold that row.
	if err := tx.Exec(`
		DELETE FROM venue_show_alert_batch l
		USING venue_merge_dup d
		WHERE l.show_id = d.loser_show
		  AND EXISTS (
		        SELECT 1 FROM venue_show_alert_batch w
		        WHERE w.show_id = d.winner_show
		          AND w.venue_id = l.venue_id
		          AND w.alert_day = l.alert_day
		      )
	`).Error; err != nil {
		return fmt.Errorf("failed to drop conflicting venue alert batch rows: %w", err)
	}
	if err := tx.Exec(`
		UPDATE venue_show_alert_batch l
		   SET show_id = d.winner_show
		  FROM venue_merge_dup d
		 WHERE l.show_id = d.loser_show
	`).Error; err != nil {
		return fmt.Errorf("failed to move venue alert batch rows: %w", err)
	}

	// KNOWN GAP, recorded rather than implied (PSY-1868).
	//
	// It reaches further now than it used to, which is worth saying plainly.
	// buildDuplicateShowMap reads show_dedup_keys, so it finds collisions at
	// every room of a bill where it used to see only the lowest. Those pairs
	// previously aborted the merge on the constraint; now they resolve, and
	// resolving means the losing show arrives HERE and strands its references
	// like any other. Wider coverage is the point of the change, and this is its
	// cost until the gap below is closed.
	//
	// PSY-1868 wired sweepEntityRefsForDelete into the six delete methods for the
	// six INVENTORIED catalog entity types (venue, artist, show, release, label,
	// festival). This set-based delete is not one of them, so every
	// entity_type='show' row for a losing show is stranded exactly as an artist
	// delete used to strand its own — bookmarks, crate items, tags (and their
	// share of tags.usage_count), comments, reports and history. The one
	// exception is entity_former_slugs, which moveDuplicateShowSlugs re-points
	// at each winner below, because a losing show's slug is recorded nowhere
	// else once its row is gone.
	//
	// It is NOT the only remaining stranding delete in this package, and saying so
	// is the point of writing this down. RadioService.DeleteShow and
	// RadioService.DeleteStation (radio.go) and TagService.DeleteTag plus the bulk
	// delete in tag_low_quality.go still sweep no inventoried table (the tag
	// deletes drop their entity_former_slugs rows and nothing else), and 'radio_show',
	// 'tag' and 'scene' are live user_bookmarks.entity_type values with no foreign
	// key behind them. Those are outside the six-type vocabulary this sweep
	// speaks, so each needs its own reference surface verified before it can be
	// wired up; none of them is covered by any guard added here.
	//
	// It is deliberately NOT fixed here, because a sweep is the wrong repair. A
	// losing show in this set has a WINNER (venue_merge_dup.winner_show), so its
	// references should be RE-POINTED the way MergeDuplicateShow re-points them,
	// not deleted. That is the PSY-1834 / PSY-1869 merge-side treatment, it needs
	// this path routed through MergeDuplicateShow or given the same per-table
	// provenance decisions, and it belongs in a ticket of its own rather than
	// smuggled into a delete-path change.
	if err := moveDuplicateShowSlugs(tx); err != nil {
		return err
	}
	if err := tx.Exec(`
		DELETE FROM shows s
		USING venue_merge_dup d
		WHERE s.id = d.loser_show
	`).Error; err != nil {
		return fmt.Errorf("failed to delete duplicate shows: %w", err)
	}
	return nil
}

// moveDuplicateShowSlugs points every losing show's slug, and the former slugs
// it already had, at the show that survives it, as MergeDuplicateShow does for
// a merge it runs. It must run before the losing shows are deleted, while
// their slugs can still be read.
//
// The survivor is the end of the loser's chain in venue_merge_dup, not its
// mapped winner: a show attached to both rooms can be the winner of one loser
// and itself a loser to another show, and both losers are deleted. A loser
// whose chain ends in no surviving show records nothing.
func moveDuplicateShowSlugs(tx *gorm.DB) error {
	if err := tx.Exec(venueMergeSurvivorsCTE+`
		UPDATE entity_former_slugs f
		   SET entity_id = v.survivor_show
		  FROM survivor v
		 WHERE f.entity_type = ?
		   AND f.entity_id = v.loser_show
	`, string(entityTypeShow)).Error; err != nil {
		return fmt.Errorf("failed to move duplicate shows' former slugs: %w", err)
	}
	if err := tx.Exec(venueMergeSurvivorsCTE+`
		INSERT INTO entity_former_slugs (entity_type, former_slug, entity_id)
		SELECT ?, s.slug, v.survivor_show
		  FROM survivor v
		  JOIN shows s ON s.id = v.loser_show
		 WHERE s.slug IS NOT NULL
		   AND s.slug <> ''`+upsertFormerSlugTail, string(entityTypeShow)).Error; err != nil {
		return fmt.Errorf("failed to record duplicate shows' slugs: %w", err)
	}
	return nil
}

// venueMergeSurvivorsCTE names, as "survivor", each loser in venue_merge_dup
// with the show its chain of winners ends at: the first winner that is not a
// loser itself. The depth bound stops a cycle, whose losers get no survivor.
const venueMergeSurvivorsCTE = `
	WITH RECURSIVE chain (loser_show, survivor_show, depth) AS (
		SELECT loser_show, winner_show, 1 FROM venue_merge_dup
		UNION ALL
		SELECT c.loser_show, d.winner_show, c.depth + 1
		  FROM chain c
		  JOIN venue_merge_dup d ON d.loser_show = c.survivor_show
		 WHERE c.depth < 64
	),
	survivor AS (
		SELECT DISTINCT ON (loser_show) loser_show, survivor_show
		  FROM chain
		 WHERE survivor_show NOT IN (SELECT loser_show FROM venue_merge_dup)
		 ORDER BY loser_show, depth
	)`

// reassignShows re-points the surviving (non-duplicate) shows at the canonical
// venue. The show_venues delete covers the case where one show was somehow
// attached to BOTH venue records, which would collide on the
// (show_id, venue_id) primary key.
func reassignShows(tx *gorm.DB, canonicalID, mergeFromID uint, result *contracts.MergeVenueResult) error {
	if err := tx.Exec(`
		DELETE FROM show_venues sv
		WHERE sv.venue_id = ?
		  AND EXISTS (
		        SELECT 1 FROM show_venues w
		        WHERE w.show_id = sv.show_id AND w.venue_id = ?
		      )
	`, mergeFromID, canonicalID).Error; err != nil {
		return fmt.Errorf("failed to drop conflicting show_venues: %w", err)
	}

	r := tx.Exec("UPDATE show_venues SET venue_id = ? WHERE venue_id = ?", canonicalID, mergeFromID)
	if r.Error != nil {
		return fmt.Errorf("failed to move show_venues: %w", r.Error)
	}
	result.ShowVenuesMoved = r.RowsAffected

	r = tx.Exec("UPDATE show_artists SET venue_id = ? WHERE venue_id = ?", canonicalID, mergeFromID)
	if r.Error != nil {
		return fmt.Errorf("failed to move show_artists: %w", r.Error)
	}
	result.ShowArtistsMoved = r.RowsAffected
	return nil
}

// reassignFestivals moves festival references. festival_venues is unique on
// (festival_id, venue_id); festival_artists.venue_id is a plain nullable FK
// with no uniqueness, so it just takes the update.
func reassignFestivals(tx *gorm.DB, canonicalID, mergeFromID uint, result *contracts.MergeVenueResult) error {
	if err := tx.Exec(`
		DELETE FROM festival_venues fv
		WHERE fv.venue_id = ?
		  AND EXISTS (
		        SELECT 1 FROM festival_venues w
		        WHERE w.festival_id = fv.festival_id AND w.venue_id = ?
		      )
	`, mergeFromID, canonicalID).Error; err != nil {
		return fmt.Errorf("failed to drop conflicting festival_venues: %w", err)
	}

	r := tx.Exec("UPDATE festival_venues SET venue_id = ? WHERE venue_id = ?", canonicalID, mergeFromID)
	if r.Error != nil {
		return fmt.Errorf("failed to move festival_venues: %w", r.Error)
	}
	result.FestivalVenuesMoved = r.RowsAffected

	if err := lockLineupRows(tx, "venue_id", mergeFromID); err != nil {
		return err
	}
	r = tx.Exec("UPDATE festival_artists SET venue_id = ? WHERE venue_id = ?", canonicalID, mergeFromID)
	if r.Error != nil {
		return fmt.Errorf("failed to move festival_artists: %w", r.Error)
	}
	result.FestivalArtistsMoved = r.RowsAffected
	return nil
}

// reassignConfirmations moves venue_confirmations, which is keyed
// (user_id, venue_id) — a user who vouched for BOTH records keeps one row.
//
// This table has ON DELETE CASCADE, so skipping it would not orphan anything:
// it would silently DESTROY the losing venue's confirmations when the venue row
// goes. Those are user contributions, so they move.
func reassignConfirmations(tx *gorm.DB, canonicalID, mergeFromID uint, result *contracts.MergeVenueResult) error {
	if err := tx.Exec(`
		DELETE FROM venue_confirmations l
		WHERE l.venue_id = ?
		  AND EXISTS (
		        SELECT 1 FROM venue_confirmations w
		        WHERE w.venue_id = ? AND w.user_id = l.user_id
		      )
	`, mergeFromID, canonicalID).Error; err != nil {
		return fmt.Errorf("failed to drop conflicting venue_confirmations: %w", err)
	}

	r := tx.Exec("UPDATE venue_confirmations SET venue_id = ? WHERE venue_id = ?", canonicalID, mergeFromID)
	if r.Error != nil {
		return fmt.Errorf("failed to move venue_confirmations: %w", r.Error)
	}
	result.ConfirmationsMoved = r.RowsAffected
	return nil
}

// reassignNotificationFilters rewrites notification_filters.venue_ids, a
// bigint[] with no foreign key — a stale id there would linger silently.
// A filter that already tracked the canonical venue holds it once afterwards.
func reassignNotificationFilters(tx *gorm.DB, canonicalID, mergeFromID uint, result *contracts.MergeVenueResult) error {
	updated, err := repointFilterIDs(tx, "venue_ids", canonicalID, mergeFromID)
	if err != nil {
		return err
	}
	result.FiltersUpdated = updated
	return nil
}

// reassignVenueRevisions moves the losing venue's revision history onto the
// canonical venue, stamping it when that venue was unverified so the read-time
// address redaction survives the re-point. See the privacy section of the
// revisiondiff package doc for the policy; repointRevisions is the mechanism.
//
// A verified loser gets noRedactionCarryover rather than a clear: nothing was
// being withheld, and any mark already on those rows came off an EARLIER
// unverified venue, so a chain of merges cannot launder an address that a
// single merge withholds.
//
// The whole venue is the parameter rather than an id plus a flag: both facts
// come off the row lockMergeVenues already locked, and splitting them would let
// a future edit pass one venue's id with another's verification state.
//
// The count joins EntityRefsMoved, which is what it counted toward when
// revisions were re-pointed inside the reassignEntityRefs loop.
//
// This does not scrub anything. The stored diff keeps the real address, which
// is what rollback and the moderation surfaces read; only the anonymous read
// path masks it.
//
// KNOWN BOUNDARY, admin-triggered: a marked row's value can still reach an
// anonymous reader through Rollback, which writes the stored address onto the
// venue the revision NOW points at, and records the rollback as a fresh
// (unmarked) revision carrying that value. Before the merge that was an
// unverified venue and the live payload withheld it; after it, the canonical
// venue is verified and publishes it, so the new revision is consistent with
// the address the venue now serves rather than a second leak. Keeping the
// stored value is what makes rollback possible at all, so this stays an
// explicit admin action rather than another gate.
func reassignVenueRevisions(tx *gorm.DB, canonicalID uint, mergeFrom *catalogm.Venue, result *contracts.MergeVenueResult) error {
	provenance := stampFromUnverifiedVenue
	if mergeFrom.Verified {
		provenance = noRedactionCarryover
	}

	moved, err := repointRevisions(tx, entityTypeVenue, canonicalID, mergeFrom.ID, provenance)
	if err != nil {
		return err
	}
	result.EntityRefsMoved += moved
	return nil
}

// reassignVenueEditHistory moves the losing venue's contributor edit history
// onto the canonical venue.
//
// Both tables move with editHistoryCarriesNoRedaction, which for venues is the
// claim that most deserves checking, since venues are the entity that HAS a
// redaction gate. It holds because that gate is on the revision routes: edit
// content here reaches only its own submitter and admins, and the anonymous
// reader sees only venueEditCounts' aggregate. A count carries no address.
//
// Split out of reassignEntityRefs rather than left in the loop so the decision
// is made once, in the open, instead of being implied by a table's presence in
// a list. Both stay named in refsRepointedElsewhere so the schema-coverage
// guard still counts them as handled.
//
// The counts join EntityRefsMoved, which is what they counted toward inside the
// loop. Rows dropped as duplicates are not added, also matching the loop, which
// only ever counted the UPDATE.
func reassignVenueEditHistory(tx *gorm.DB, canonicalID, mergeFromID uint, result *contracts.MergeVenueResult) error {
	for _, table := range []editHistoryTable{pendingEditsHistory, entityEditAuditHistory} {
		moved, _, err := repointEditHistory(
			tx, table, entityTypeVenue, canonicalID, mergeFromID, editHistoryCarriesNoRedaction)
		if err != nil {
			return err
		}
		result.EntityRefsMoved += moved
	}
	return nil
}

// reassignEntityRefs walks the shared polymorphic inventory, dropping rows that
// would collide on a unique key before moving the rest onto the canonical venue,
// and folds the per-table counts into the merge summary.
//
// Rows dropped as duplicates are logged rather than summed: EntityRefsMoved has
// always counted only the UPDATE, and a merge that deletes a user's bookmark or
// crate item should leave a trace even though the admin-facing summary has no
// field for it.
func reassignEntityRefs(tx *gorm.DB, canonicalID, mergeFromID uint, result *contracts.MergeVenueResult) error {
	moved, dropped, err := repointEntityRefs(
		tx, polymorphicEntityRefs, entityTypeVenue, canonicalID, mergeFromID)
	if err != nil {
		return err
	}
	for _, count := range moved {
		result.EntityRefsMoved += count
	}
	logDroppedEntityRefs(entityTypeVenue, canonicalID, mergeFromID, dropped)
	return nil
}

// reassignVenueAlertRows moves the two venue-alert references the steps above
// cannot see, and it has to run BEFORE the losing venue is deleted.
//
// Neither is reachable from the inventory loop, for different reasons:
//
//   - notification_log rows of entity_type 'venue_show_alert' hold a VENUE id in
//     entity_id, but the loop keys on entity_type = 'venue', so its UPDATE
//     matches none of them. Left behind they point at a deleted venue and the
//     user's inbox row loses its name and link.
//   - venue_show_alert_batch is a real foreign key, so it does not fail loudly
//     either — it CASCADES. The alert rows survive and render their show list
//     from that table at read time, so the cascade turns "3 new shows" into a
//     heading above nothing.
//
// Both counts fold into EntityRefsMoved rather than adding fields to the
// admin-facing result. They are entity references being moved, which is what
// that counter has always meant, and a merge summary is not the place a second
// pair of numbers earns its API surface. Drops are logged, matching every other
// destructive step here.
func reassignVenueAlertRows(tx *gorm.DB, canonicalID, mergeFromID uint, result *contracts.MergeVenueResult) error {
	logMoved, logDropped, err := repointVenueShowAlertLogs(tx, canonicalID, mergeFromID)
	if err != nil {
		return err
	}
	result.EntityRefsMoved += logMoved
	if logDropped > 0 {
		logDroppedEntityRefs(entityTypeVenue, canonicalID, mergeFromID,
			map[string]int64{"notification_log (venue_show_alert)": logDropped})
	}

	batchMoved, batchDropped, err := repointVenueShowAlertBatchVenues(tx, canonicalID, mergeFromID)
	if err != nil {
		return err
	}
	result.EntityRefsMoved += batchMoved
	if batchDropped > 0 {
		logDroppedEntityRefs(entityTypeVenue, canonicalID, mergeFromID,
			map[string]int64{"venue_show_alert_batch": batchDropped})
	}
	return nil
}

// writeMergeAuditLog records a venue merge in the audit log.
// Fire-and-forget — errors are logged but never fail the parent operation.
//
// merged_venue_slug is the losing venue's address at the moment it was deleted.
// Nothing else keeps it once the row is gone, and it is how a reviewed merge
// list recognises a row it has already applied.
func (s *VenueService) writeMergeAuditLog(actorID uint, result *contracts.MergeVenueResult, mergedSlug string) {
	if s.db == nil {
		return
	}

	metadata := map[string]interface{}{
		"merged_venue_id":        result.MergedVenueID,
		"merged_venue_name":      result.MergedVenueName,
		auditMergedVenueSlugKey:  mergedSlug,
		"canonical_venue_name":   result.CanonicalVenueName,
		"duplicate_shows":        result.DuplicateShows,
		"support_acts_rescued":   result.SupportActsRescued,
		"show_venues_moved":      result.ShowVenuesMoved,
		"show_artists_moved":     result.ShowArtistsMoved,
		"festival_venues_moved":  result.FestivalVenuesMoved,
		"festival_artists_moved": result.FestivalArtistsMoved,
		"confirmations_moved":    result.ConfirmationsMoved,
		"filters_updated":        result.FiltersUpdated,
		"entity_refs_moved":      result.EntityRefsMoved,
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		slog.Default().Error("failed to marshal venue merge audit metadata", "error", err)
		return
	}

	raw := json.RawMessage(metadataJSON)
	var actor *uint
	if actorID > 0 {
		actor = &actorID
	}

	auditLog := adminm.AuditLog{
		ActorID:    actor,
		Action:     AuditActionMergeVenues,
		EntityType: "venue",
		EntityID:   result.CanonicalVenueID,
		Metadata:   &raw,
		CreatedAt:  time.Now().UTC(),
	}

	if err := s.db.Create(&auditLog).Error; err != nil {
		slog.Default().Error("failed to write venue merge audit log", "error", err)
	}
}
