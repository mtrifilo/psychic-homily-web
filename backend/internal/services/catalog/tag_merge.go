package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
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

// tagEntityRefs is the part of the polymorphic inventory a tag merge moves.
//
// The other tables that can name a tag by entity_type are not moved: audit_logs
// records which tag an admin acted on, and page_refresh_queue holds facts about
// a change (entityChangeFactTables). No writer stores a tag in the rest.
var tagEntityRefs = []entityRef{formerSlugRef, userBookmarkRef}

// tagFKColumns is every column holding a foreign key to tags.id, spelled
// "table.column".
//
//   - entity_tags, tag_votes, tag_aliases: moved to the target, each with a
//     collision rule of its own (moveEntityTags, moveVotes, moveAliases). They
//     CASCADE, so a column missed here loses its rows with no error.
//   - tags.parent_id: left alone. It is ON DELETE SET NULL, so the source's
//     children become top-level tags, and the target keeps its own parent.
var tagFKColumns = []string{
	"entity_tags.tag_id",
	"tag_aliases.tag_id",
	"tag_votes.tag_id",
	"tags.parent_id",
}

// tagUnconstrainedIDColumns is every column holding tag ids with no foreign key
// and no entity_type, so nothing in the database enforces it. Both are
// rewritten by repointTagFilters.
var tagUnconstrainedIDColumns = []string{
	"notification_filters.exclude_tag_ids",
	"notification_filters.tag_ids",
}

// tagFollowAndFilterMoves is what a merge did to the rows of people who chose
// one of the tags. It is recorded in the audit log.
type tagFollowAndFilterMoves struct {
	movedFollows   int64
	skippedFollows int64
	updatedFilters int64
	// unresolvedFilterIDs are the filters that still hold the source's id. See
	// repointTagFilters.
	unresolvedFilterIDs []uint
}

// AuditActionMergeTags is the action name recorded when an admin merges tags.
const AuditActionMergeTags = "merge_tags"

// PreviewMergeTags computes what a MergeTags call would do, without mutating state.
// Returns (nil, err) on validation error; (preview, nil) on success.
func (s *TagService) PreviewMergeTags(sourceID, targetID uint) (*contracts.MergeTagsPreview, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	source, target, err := s.loadMergeTags(s.db, sourceID, targetID)
	if err != nil {
		return nil, err
	}

	preview := &contracts.MergeTagsPreview{
		SourceName: source.Name,
		TargetName: target.Name,
	}

	moved, skipped, err := countEntityTagMoves(s.db, source.ID, target.ID)
	if err != nil {
		return nil, err
	}
	preview.MovedEntityTags = moved
	preview.SkippedEntityTags = skipped

	movedVotes, skippedVotes, err := countVoteMoves(s.db, source.ID, target.ID)
	if err != nil {
		return nil, err
	}
	preview.MovedVotes = movedVotes
	preview.SkippedVotes = skippedVotes

	// Split moved votes by sign so the merge dialog can show
	// "N upvotes, M downvotes" (PSY-487). The split mirrors the same conflict
	// rules used by countVoteMoves — votes that would be skipped because the
	// target already has a vote from that user on that entity are excluded.
	movedUp, movedDown, err := countVoteMovesBySign(s.db, source.ID, target.ID)
	if err != nil {
		return nil, err
	}
	preview.MovedUpvotes = movedUp
	preview.MovedDownvotes = movedDown

	var aliasCount int64
	if err := s.db.Model(&catalogm.TagAlias{}).Where("tag_id = ?", source.ID).Count(&aliasCount).Error; err != nil {
		return nil, fmt.Errorf("failed to count source aliases: %w", err)
	}
	preview.SourceAliasesCount = aliasCount

	// The links a merge run against this snapshot would destroy. It is the
	// resolution the merge itself runs, so the two answer the same rules; they
	// read different snapshots, and an edit to either tag between the preview
	// and the confirm is resolved again inside the merge transaction, which is
	// the answer that decides what is written. Empty rather than nil, so the
	// dialog reads a list whether or not anything is lost.
	_, discarded := catalogm.ResolveTagLinkMerge(source, target)
	preview.DiscardedLinks = make([]contracts.MergeTagsDiscardedLink, 0, len(discarded))
	for _, d := range discarded {
		preview.DiscardedLinks = append(preview.DiscardedLinks, contracts.MergeTagsDiscardedLink{
			Field:       d.Field,
			SourceValue: d.SourceValue,
			TargetValue: d.TargetValue,
		})
	}

	return preview, nil
}

// countVoteMovesBySign breaks the MovedVotes total into upvotes/downvotes so
// the merge preview UI can display per-sign counters. Conflict semantics
// match countVoteMoves: a source vote conflicting with a target vote (same
// user + entity) is excluded from both buckets — it'll be dropped in favor of
// the target's existing vote when the merge runs.
func countVoteMovesBySign(db *gorm.DB, sourceID, targetID uint) (up, down int64, err error) {
	type signRow struct {
		Vote  int
		Count int64
	}
	var rows []signRow
	err = db.Raw(`
		SELECT src.vote AS vote, COUNT(*) AS count
		FROM tag_votes src
		WHERE src.tag_id = ?
		  AND NOT EXISTS (
			SELECT 1 FROM tag_votes tgt
			WHERE tgt.tag_id = ?
			  AND tgt.entity_type = src.entity_type
			  AND tgt.entity_id   = src.entity_id
			  AND tgt.user_id     = src.user_id
		  )
		GROUP BY src.vote
	`, sourceID, targetID).Scan(&rows).Error
	if err != nil {
		return 0, 0, fmt.Errorf("failed to split vote moves by sign: %w", err)
	}
	for _, r := range rows {
		switch r.Vote {
		case 1:
			up = r.Count
		case -1:
			down = r.Count
		}
	}
	return up, down, nil
}

// MergeTags moves all entity_tags, tag_votes, follows and notification filters
// from source to target, creates an alias from source.name → target, re-points
// existing aliases of source to target, and deletes the source tag. Runs in a
// single transaction. Returns zeroed result on error.
//
// Rules:
//   - Entity-tag conflicts: if target is already applied to the same entity,
//     the source row is deleted (not double-applied).
//   - Vote conflicts: existing target vote wins; source vote is dropped.
//   - Aliases on source are re-pointed to target. If an alias name collides
//     with an alias already on the target, the existing target alias wins. One
//     spelled like the target's own name is dropped: a tag is never its own
//     alias.
//   - Follows: a user who follows both keeps the follow on target.
//   - Notification filters: source's id becomes target's in both tag columns. A
//     filter that includes one of the two tags and excludes the other is left as
//     it is and named in the audit log (see repointTagFilters).
//   - source.name becomes an alias on target. Collisions abort the merge.
//   - The source's slug and its former slugs become former slugs of target.
//   - is_official carries forward: if either source or target is official, the
//     result is official (union semantics — safe default that never loses the
//     official designation).
//   - Outbound links carry forward per column: the target takes the source's
//     website, instagram or bandcamp for each of those columns it holds none
//     of. A column both hold keeps the target's value, and the source's is
//     destroyed with the source row; PreviewMergeTags names each one.
//   - The source's description is not carried and dies with the row. Which
//     prose describes the merged tag is an admin judgment, not a rule.
//
// Both rows are locked in ascending ID order, so two merges touching the same
// tag serialize rather than reading the same link columns as empty.
//
// actorUserID is used only for the post-commit audit log (fire-and-forget).
func (s *TagService) MergeTags(sourceID, targetID uint, actorUserID uint) (*contracts.MergeTagsResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if sourceID == 0 || targetID == 0 {
		return nil, apperrors.ErrTagMergeInvalid("source and target IDs are required")
	}
	if sourceID == targetID {
		return nil, apperrors.ErrTagMergeInvalid("cannot merge a tag into itself")
	}

	var (
		result         contracts.MergeTagsResult
		sourceName     string
		targetName     string
		mergedTagID    uint
		carriedLinks   []string
		discardedLinks []catalogm.TagLinkDiscard
		people         tagFollowAndFilterMoves
	)

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := lockTagRows(tx, sourceID, targetID); err != nil {
			return err
		}
		source, target, err := s.loadMergeTags(tx, sourceID, targetID)
		if err != nil {
			return err
		}
		sourceName = source.Name
		targetName = target.Name
		mergedTagID = target.ID

		// Reject merge when source.name is already an alias on a different
		// canonical tag — the DB unique index on LOWER(alias) will also reject
		// this, but checking here surfaces a clean error instead of a 500.
		var existingAlias catalogm.TagAlias
		err = tx.Where("LOWER(alias) = LOWER(?)", source.Name).First(&existingAlias).Error
		if err == nil && existingAlias.TagID != target.ID {
			return apperrors.ErrTagMergeAliasConflict(source.Name, existingAlias.TagID)
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("failed to check alias collision: %w", err)
		}

		// 1. Entity tags.
		moved, skipped, err := moveEntityTags(tx, source.ID, target.ID)
		if err != nil {
			return err
		}
		result.MovedEntityTags = moved
		result.SkippedEntityTags = skipped

		// 2. Votes.
		movedVotes, skippedVotes, err := moveVotes(tx, source.ID, target.ID)
		if err != nil {
			return err
		}
		result.MovedVotes = movedVotes
		result.SkippedVotes = skippedVotes

		// 3. Aliases: re-point source's aliases to target. If an alias name
		// already exists on the target, drop the source copy (target's alias wins).
		movedAliases, err := moveAliases(tx, source.ID, target.ID)
		if err != nil {
			return err
		}
		result.MovedAliases = movedAliases

		// 4. Create alias: source.name → target. Skip if target already has this alias.
		aliasExists := existingAlias.TagID == target.ID && strings.EqualFold(existingAlias.Alias, source.Name)
		if !aliasExists {
			// Also check that source.name doesn't collide with target.name (edge case).
			if !strings.EqualFold(source.Name, target.Name) {
				if err := tx.Create(&catalogm.TagAlias{TagID: target.ID, Alias: source.Name}).Error; err != nil {
					return fmt.Errorf("failed to create alias: %w", err)
				}
				result.AliasCreated = true
			}
		}

		// 5. The source's address, and every address it had before, lead to the
		// target from here on, and its followers follow the target.
		if err := recordMergedAwaySlug(tx, entityTypeTag, target.ID, source.ID); err != nil {
			return err
		}
		refsMoved, refsDropped, err := repointEntityRefs(
			tx, tagEntityRefs, entityTypeTag, target.ID, source.ID)
		if err != nil {
			return err
		}
		people.movedFollows = refsMoved[userBookmarkRef.table]
		people.skippedFollows = refsDropped[userBookmarkRef.table]

		// 6. Notification filters.
		people.updatedFilters, people.unresolvedFilterIDs, err = repointTagFilters(tx, target.ID, source.ID)
		if err != nil {
			return err
		}

		// 7. Delete source tag. FK cascades would normally zap child rows, but
		// we've already moved everything off source; this is the final cleanup.
		if err := tx.Delete(&catalogm.Tag{}, source.ID).Error; err != nil {
			return fmt.Errorf("failed to delete source tag: %w", err)
		}

		// 8. Recompute target.usage_count from actual entity_tags: cheaper and
		// more reliable than arithmetic over movedEntityTags, which could drift
		// if anything else touches the rows concurrently.
		var count int64
		if err := tx.Model(&catalogm.EntityTag{}).Where("tag_id = ?", target.ID).Count(&count).Error; err != nil {
			return fmt.Errorf("failed to recount usage: %w", err)
		}

		// 9. Everything the merge changes on the target row, in one statement:
		// the recounted usage, the official flag carried forward when either tag
		// was official, and each link column the target holds none of. A link
		// column both tags answer for keeps the target's value; what that costs
		// is resolved here and recorded in the audit log, because the source row
		// is deleted above and nothing else remembers the value.
		updates, discarded := catalogm.ResolveTagLinkMerge(source, target)
		discardedLinks = discarded
		carriedLinks = make([]string, 0, len(updates))
		for column := range updates {
			carriedLinks = append(carriedLinks, column)
		}
		sort.Strings(carriedLinks)

		updates["usage_count"] = count
		if source.IsOfficial && !target.IsOfficial {
			updates["is_official"] = true
		}
		if err := tx.Model(&catalogm.Tag{}).Where("id = ?", target.ID).Updates(updates).Error; err != nil {
			return fmt.Errorf("failed to update the merged tag: %w", err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	// Fire-and-forget audit log after the transaction commits, matching the
	// convention used in neighboring admin services. Errors inside LogAction
	// are logged but never bubble up.
	shared.SubmitAuditWrite("tag_merge_audit_log", func() {
		s.writeMergeAuditLog(actorUserID, sourceID, mergedTagID, sourceName, targetName, &result,
			carriedLinks, discardedLinks, people)
	})

	return &result, nil
}

// lockTagRows takes a row lock on both tags in ascending ID order, so two
// merges touching the same tag serialize instead of both reading a link column
// as empty and the later write winning.
//
// Ascending order, and two statements: a single IN (...) ignores the order and
// would let two merges take the locks in opposite orders and deadlock.
//
// A missing row is not an error here. loadMergeTags reads the same rows
// immediately after and reports the not-found that names which tag.
func lockTagRows(tx *gorm.DB, sourceID, targetID uint) error {
	first, second := sourceID, targetID
	if first > second {
		first, second = second, first
	}
	for _, id := range []uint{first, second} {
		var locked catalogm.Tag
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&locked, id).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("failed to lock tag %d: %w", id, err)
		}
	}
	return nil
}

// loadMergeTags resolves source and target, and rejects circular merges.
func (s *TagService) loadMergeTags(db *gorm.DB, sourceID, targetID uint) (*catalogm.Tag, *catalogm.Tag, error) {
	var source catalogm.Tag
	if err := db.First(&source, sourceID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, apperrors.ErrTagNotFound(sourceID)
		}
		return nil, nil, fmt.Errorf("failed to load source: %w", err)
	}
	var target catalogm.Tag
	if err := db.First(&target, targetID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, apperrors.ErrTagNotFound(targetID)
		}
		return nil, nil, fmt.Errorf("failed to load target: %w", err)
	}

	// Guard against circular merge: if source is already an alias of target,
	// or target is already an alias of source, the relationship is ambiguous.
	var aliasOfTarget catalogm.TagAlias
	err := db.Where("tag_id = ? AND LOWER(alias) = LOWER(?)", target.ID, source.Name).First(&aliasOfTarget).Error
	if err == nil {
		return nil, nil, apperrors.ErrTagMergeInvalid(
			fmt.Sprintf("'%s' is already an alias of '%s'", source.Name, target.Name),
		)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, fmt.Errorf("failed to check existing alias relationship: %w", err)
	}

	return &source, &target, nil
}

// moveEntityTags moves source's entity_tag rows to target. Rows where target
// already has the same (entity_type, entity_id) are deleted instead (no
// double-application).
func moveEntityTags(db *gorm.DB, sourceID, targetID uint) (moved, skipped int64, err error) {
	// Delete source rows whose (entity_type, entity_id) already exist on target.
	del := db.Exec(`
		DELETE FROM entity_tags
		WHERE tag_id = ?
		  AND EXISTS (
			SELECT 1 FROM entity_tags et2
			WHERE et2.tag_id = ?
			  AND et2.entity_type = entity_tags.entity_type
			  AND et2.entity_id   = entity_tags.entity_id
		  )
	`, sourceID, targetID)
	if del.Error != nil {
		return 0, 0, fmt.Errorf("failed to drop conflicting entity_tags: %w", del.Error)
	}
	skipped = del.RowsAffected

	// Remaining source rows: re-point to target.
	upd := db.Model(&catalogm.EntityTag{}).Where("tag_id = ?", sourceID).Update("tag_id", targetID)
	if upd.Error != nil {
		return 0, 0, fmt.Errorf("failed to move entity_tags: %w", upd.Error)
	}
	moved = upd.RowsAffected

	return moved, skipped, nil
}

// countEntityTagMoves is the preview-only counterpart to moveEntityTags.
func countEntityTagMoves(db *gorm.DB, sourceID, targetID uint) (moved, skipped int64, err error) {
	var total int64
	if err := db.Model(&catalogm.EntityTag{}).Where("tag_id = ?", sourceID).Count(&total).Error; err != nil {
		return 0, 0, fmt.Errorf("failed to count source entity_tags: %w", err)
	}
	var conflicts int64
	err = db.Raw(`
		SELECT COUNT(*) FROM entity_tags src
		WHERE src.tag_id = ?
		  AND EXISTS (
			SELECT 1 FROM entity_tags tgt
			WHERE tgt.tag_id = ?
			  AND tgt.entity_type = src.entity_type
			  AND tgt.entity_id   = src.entity_id
		  )
	`, sourceID, targetID).Scan(&conflicts).Error
	if err != nil {
		return 0, 0, fmt.Errorf("failed to count entity_tag conflicts: %w", err)
	}
	return total - conflicts, conflicts, nil
}

// moveVotes moves source's tag_vote rows to target. Rows where target already
// has a vote for the same (entity_type, entity_id, user_id) are deleted — the
// target's existing vote wins.
func moveVotes(db *gorm.DB, sourceID, targetID uint) (moved, skipped int64, err error) {
	del := db.Exec(`
		DELETE FROM tag_votes
		WHERE tag_id = ?
		  AND EXISTS (
			SELECT 1 FROM tag_votes tv2
			WHERE tv2.tag_id = ?
			  AND tv2.entity_type = tag_votes.entity_type
			  AND tv2.entity_id   = tag_votes.entity_id
			  AND tv2.user_id     = tag_votes.user_id
		  )
	`, sourceID, targetID)
	if del.Error != nil {
		return 0, 0, fmt.Errorf("failed to drop conflicting tag_votes: %w", del.Error)
	}
	skipped = del.RowsAffected

	upd := db.Model(&catalogm.TagVote{}).Where("tag_id = ?", sourceID).Update("tag_id", targetID)
	if upd.Error != nil {
		return 0, 0, fmt.Errorf("failed to move tag_votes: %w", upd.Error)
	}
	moved = upd.RowsAffected

	return moved, skipped, nil
}

// countVoteMoves is the preview-only counterpart to moveVotes.
func countVoteMoves(db *gorm.DB, sourceID, targetID uint) (moved, skipped int64, err error) {
	var total int64
	if err := db.Model(&catalogm.TagVote{}).Where("tag_id = ?", sourceID).Count(&total).Error; err != nil {
		return 0, 0, fmt.Errorf("failed to count source votes: %w", err)
	}
	var conflicts int64
	err = db.Raw(`
		SELECT COUNT(*) FROM tag_votes src
		WHERE src.tag_id = ?
		  AND EXISTS (
			SELECT 1 FROM tag_votes tgt
			WHERE tgt.tag_id = ?
			  AND tgt.entity_type = src.entity_type
			  AND tgt.entity_id   = src.entity_id
			  AND tgt.user_id     = src.user_id
		  )
	`, sourceID, targetID).Scan(&conflicts).Error
	if err != nil {
		return 0, 0, fmt.Errorf("failed to count vote conflicts: %w", err)
	}
	return total - conflicts, conflicts, nil
}

// writeMergeAuditLog records a tag merge in the audit log.
// Fire-and-forget — errors are logged but never fail the parent operation.
func (s *TagService) writeMergeAuditLog(actorID, sourceID, targetID uint, sourceName, targetName string,
	result *contracts.MergeTagsResult, carriedLinks []string, discardedLinks []catalogm.TagLinkDiscard,
	people tagFollowAndFilterMoves,
) {
	if s.db == nil {
		return
	}

	// discarded_links records the values themselves, not a count: the source row
	// is deleted by the merge, so this entry is the only place a destroyed link
	// still exists.
	discarded := make([]map[string]string, 0, len(discardedLinks))
	for _, d := range discardedLinks {
		discarded = append(discarded, map[string]string{
			"field": d.Field,
			"lost":  d.SourceValue,
			"kept":  d.TargetValue,
		})
	}

	metadata := map[string]interface{}{
		"source_tag_id":       sourceID,
		"source_tag_name":     sourceName,
		"target_tag_name":     targetName,
		"moved_entity_tags":   result.MovedEntityTags,
		"moved_votes":         result.MovedVotes,
		"skipped_entity_tags": result.SkippedEntityTags,
		"skipped_votes":       result.SkippedVotes,
		"moved_aliases":       result.MovedAliases,
		"alias_created":       result.AliasCreated,
		"carried_links":       carriedLinks,
		"discarded_links":     discarded,
		"moved_follows":       people.movedFollows,
		"skipped_follows":     people.skippedFollows,
		"updated_filters":     people.updatedFilters,
		// A list, empty when there is none: these filters are not named anywhere
		// else, and the source's id in them no longer resolves to a tag.
		"unresolved_filter_ids": append([]uint{}, people.unresolvedFilterIDs...),
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		slog.Default().Error("failed to marshal merge audit metadata", "error", err)
		return
	}

	raw := json.RawMessage(metadataJSON)
	var actor *uint
	if actorID > 0 {
		actor = &actorID
	}

	auditLog := adminm.AuditLog{
		ActorID:    actor,
		Action:     AuditActionMergeTags,
		EntityType: "tag",
		EntityID:   targetID,
		Metadata:   &raw,
		CreatedAt:  time.Now().UTC(),
	}

	if err := s.db.Create(&auditLog).Error; err != nil {
		slog.Default().Error("failed to write merge audit log", "error", err)
	}
}

// moveAliases re-points aliases from source to target. Aliases whose name
// already exists on target (case-insensitive) are dropped — target's alias wins.
// So is one that spells the target's own name.
func moveAliases(db *gorm.DB, sourceID, targetID uint) (int64, error) {
	del := db.Exec(`
		DELETE FROM tag_aliases
		WHERE tag_id = ?
		  AND (EXISTS (
			SELECT 1 FROM tag_aliases ta2
			WHERE ta2.tag_id = ?
			  AND LOWER(ta2.alias) = LOWER(tag_aliases.alias)
		  ) OR EXISTS (
			SELECT 1 FROM tags t
			WHERE t.id = ?
			  AND LOWER(t.name) = LOWER(tag_aliases.alias)
		  ))
	`, sourceID, targetID, targetID)
	if del.Error != nil {
		return 0, fmt.Errorf("failed to drop conflicting aliases: %w", del.Error)
	}

	upd := db.Model(&catalogm.TagAlias{}).Where("tag_id = ?", sourceID).Update("tag_id", targetID)
	if upd.Error != nil {
		return 0, fmt.Errorf("failed to move aliases: %w", upd.Error)
	}
	return upd.RowsAffected, nil
}
