package user

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	engagementm "psychic-homily-backend/internal/models/engagement"
	catalogsvc "psychic-homily-backend/internal/services/catalog"
	communitysvc "psychic-homily-backend/internal/services/community"
	engagementsvc "psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/shared"
)

// PermanentlyDeleteUser hard-deletes an account that is due for purge and
// reports whether it did. An account that is not due (dueForPurge), such as one
// recovered since the caller listed it, is left alone and reported false with
// no error. Nothing a purge removes can be brought back.
//
// What happens to each row that names the account is decided by the ON DELETE
// action of that column's foreign key, so it holds for every way a users row
// can be deleted: contributions stay with the person's column emptied (SET
// NULL), and what belongs to the person alone goes with them (CASCADE). This
// function does only what a foreign key cannot: it recounts the totals stored
// beside the deleted votes, drops the tags of the person's collections, and
// clears the person out of audit metadata.
//
// The users row stays locked from the check to the commit, so a recovery either
// commits first and is seen here or waits and finds no account.
func (s *UserService) PermanentlyDeleteUser(userID uint) (bool, error) {
	if s.db == nil {
		return false, fmt.Errorf("database not initialized")
	}

	var due bool
	var purgeErr error
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var account authm.User
		err := tx.Scopes(dueForPurge).Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").Where("id = ?", userID).Take(&account).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to lock account: %w", err)
		}
		due = true

		// Outside the nested transaction below, so the days are gone even if it
		// rolls back: the privacy policy says the days go with the account.
		if err := forgetActiveDays(tx, userID); err != nil {
			return fmt.Errorf("failed to delete active days: %w", err)
		}
		purgeErr = tx.Transaction(func(tx *gorm.DB) error { return purgeAccount(tx, userID) })
		return nil
	})
	if err = errors.Join(err, purgeErr); err != nil {
		return false, err
	}
	return due, nil
}

// dueForPurge selects the closed accounts whose recovery grace period is over.
func dueForPurge(db *gorm.DB) *gorm.DB {
	cutoff := time.Now().Add(-shared.AccountRecoveryGracePeriod)
	return db.Where("is_active = ? AND deleted_at IS NOT NULL AND deleted_at < ?", false, cutoff)
}

// purgeAccount deletes the users row and everything its foreign keys do not
// take care of. The tag rows come last because they are shared by the whole
// site and stay locked until the commit.
func purgeAccount(tx *gorm.DB, userID uint) error {
	if err := withdrawVotes(tx, userID); err != nil {
		return err
	}
	if err := scrubAuditMetadata(tx, userID); err != nil {
		return fmt.Errorf("failed to clear audit metadata: %w", err)
	}

	// The CASCADE that removes the person's collections leaves their tags.
	var collectionIDs []uint
	if err := tx.Model(&communitym.Collection{}).Where("creator_id = ?", userID).
		Pluck("id", &collectionIDs).Error; err != nil {
		return fmt.Errorf("failed to list collections: %w", err)
	}
	if err := catalogsvc.DropCollectionTags(tx, collectionIDs); err != nil {
		return err
	}

	// The users delete empties or removes these items in whatever order it scans
	// them. Locking them first, in ascending id, is the order ReorderItems takes
	// them in, so the two cannot deadlock.
	var itemIDs []uint
	if err := tx.Model(&communitym.CollectionItem{}).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("added_by_user_id = ? OR collection_id IN (SELECT id FROM collections WHERE creator_id = ?)", userID, userID).
		Order("id").Pluck("id", &itemIDs).Error; err != nil {
		return fmt.Errorf("failed to lock collection items: %w", err)
	}

	if err := tx.Unscoped().Delete(&authm.User{}, userID).Error; err != nil {
		return fmt.Errorf("failed to permanently delete user: %w", err)
	}
	return nil
}

// auditAccountIDKeys are the audit metadata keys whose value is an account id.
// A writer that adds one must add it here: metadata has no foreign key.
var auditAccountIDKeys = []string{"submitted_by", "requester_id", "fulfiller_id"}

// scrubAuditMetadata takes userID out of the metadata of every audit row, and
// the username out of the rows about the account itself. The rows stay: they
// record what an admin or the system did.
func scrubAuditMetadata(tx *gorm.DB, userID uint) error {
	for _, table := range []string{"audit_logs", "entity_edit_audit_logs"} {
		if err := tx.Exec(`
			UPDATE `+table+` a
			   SET metadata = a.metadata - ARRAY(
			           SELECT k FROM unnest(CAST(@keys AS text[])) AS k WHERE a.metadata->>k = @id)
			 WHERE EXISTS (SELECT 1 FROM unnest(CAST(@keys AS text[])) AS k WHERE a.metadata->>k = @id)`,
			sql.Named("keys", "{"+strings.Join(auditAccountIDKeys, ",")+"}"), sql.Named("id", strconv.FormatUint(uint64(userID), 10)),
		).Error; err != nil {
			return err
		}
	}
	return tx.Exec(`UPDATE audit_logs SET metadata = metadata - 'username'
		WHERE entity_type = 'user' AND entity_id = ? AND metadata->>'username' IS NOT NULL`, userID).Error
}

// withdrawVotes deletes userID's votes on the three things that store a total
// beside their votes (comments, requests and hand-made artist relationships)
// and recounts each total. Tag votes, collection likes and venue confirmations
// are counted when they are read, so their CASCADE is enough.
//
// Within each kind, the vote rows are locked before the rows that hold the
// totals, and those in ascending key order: the order shared.LockForRecount
// requires.
func withdrawVotes(tx *gorm.DB, userID uint) error {
	var commentVotes []engagementm.CommentVote
	if err := deleteVotes(tx, userID, &commentVotes); err != nil {
		return fmt.Errorf("failed to delete comment votes: %w", err)
	}
	slices.SortFunc(commentVotes, func(a, b engagementm.CommentVote) int {
		return cmp.Compare(a.CommentID, b.CommentID)
	})
	for _, v := range commentVotes {
		if err := engagementsvc.RecountCommentVotes(tx, v.CommentID); err != nil {
			return fmt.Errorf("failed to recount votes on comment %d: %w", v.CommentID, err)
		}
	}

	var requestVotes []communitym.RequestVote
	if err := deleteVotes(tx, userID, &requestVotes); err != nil {
		return fmt.Errorf("failed to delete request votes: %w", err)
	}
	slices.SortFunc(requestVotes, func(a, b communitym.RequestVote) int {
		return cmp.Compare(a.RequestID, b.RequestID)
	})
	for _, v := range requestVotes {
		if err := communitysvc.RecountRequestVotes(tx, v.RequestID); err != nil {
			return fmt.Errorf("failed to recount votes on request %d: %w", v.RequestID, err)
		}
	}

	var relationshipVotes []catalogm.ArtistRelationshipVote
	if err := deleteVotes(tx, userID, &relationshipVotes); err != nil {
		return fmt.Errorf("failed to delete artist relationship votes: %w", err)
	}
	slices.SortFunc(relationshipVotes, func(a, b catalogm.ArtistRelationshipVote) int {
		return cmp.Or(
			cmp.Compare(a.SourceArtistID, b.SourceArtistID),
			cmp.Compare(a.TargetArtistID, b.TargetArtistID),
			cmp.Compare(a.RelationshipType, b.RelationshipType),
		)
	})
	for _, v := range relationshipVotes {
		if err := catalogsvc.RecountRelationshipScoreIfHandMade(
			tx, v.SourceArtistID, v.TargetArtistID, v.RelationshipType); err != nil {
			return fmt.Errorf("failed to recount votes on relationship %d-%d (%s): %w",
				v.SourceArtistID, v.TargetArtistID, v.RelationshipType, err)
		}
	}
	return nil
}

// deleteVotes deletes userID's rows from the vote table of T and returns them.
func deleteVotes[T any](tx *gorm.DB, userID uint, deleted *[]T) error {
	return tx.Clauses(clause.Returning{}).Where("user_id = ?", userID).Delete(deleted).Error
}
