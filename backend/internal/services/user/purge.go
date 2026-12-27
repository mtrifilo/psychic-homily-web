package user

import (
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	engagementm "psychic-homily-backend/internal/models/engagement"
	catalogsvc "psychic-homily-backend/internal/services/catalog"
	communitysvc "psychic-homily-backend/internal/services/community"
	engagementsvc "psychic-homily-backend/internal/services/engagement"
)

// PermanentlyDeleteUser hard-deletes an account. It is only for accounts past
// the recovery grace period: nothing it removes can be brought back.
//
// What happens to each row that names the account is decided by the ON DELETE
// action of that column's foreign key, so it holds for every way a users row
// can be deleted: contributions stay with the person's column emptied (SET
// NULL), and what belongs to the person alone goes with them (CASCADE). This
// function does only what a foreign key cannot, which is recount the totals
// stored beside the deleted votes.
func (s *UserService) PermanentlyDeleteUser(userID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	// Outside the transaction below, so the days are gone even if it rolls
	// back: the privacy policy says the days go with the account.
	if err := forgetActiveDays(s.db, userID); err != nil {
		return fmt.Errorf("failed to delete active days: %w", err)
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := withdrawVotes(tx, userID); err != nil {
			return err
		}
		if err := tx.Unscoped().Delete(&authm.User{}, userID).Error; err != nil {
			return fmt.Errorf("failed to permanently delete user: %w", err)
		}
		return nil
	})
}

// withdrawVotes deletes userID's votes on the three things that store a total
// beside their votes (comments, requests and hand-made artist relationships)
// and recounts each total. Tag votes, collection likes and venue confirmations
// are counted when they are read, so their CASCADE is enough.
//
// Vote rows are locked before the row that holds the total, the order a live
// vote takes them in.
func withdrawVotes(tx *gorm.DB, userID uint) error {
	var commentVotes []engagementm.CommentVote
	if err := deleteVotes(tx, userID, &commentVotes); err != nil {
		return fmt.Errorf("failed to delete comment votes: %w", err)
	}
	for _, v := range commentVotes {
		if err := engagementsvc.RecountCommentVotes(tx, v.CommentID); err != nil {
			return fmt.Errorf("failed to recount votes on comment %d: %w", v.CommentID, err)
		}
	}

	var requestVotes []communitym.RequestVote
	if err := deleteVotes(tx, userID, &requestVotes); err != nil {
		return fmt.Errorf("failed to delete request votes: %w", err)
	}
	for _, v := range requestVotes {
		if err := communitysvc.RecountRequestVotes(tx, v.RequestID); err != nil {
			return fmt.Errorf("failed to recount votes on request %d: %w", v.RequestID, err)
		}
	}

	var relationshipVotes []catalogm.ArtistRelationshipVote
	if err := deleteVotes(tx, userID, &relationshipVotes); err != nil {
		return fmt.Errorf("failed to delete artist relationship votes: %w", err)
	}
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
