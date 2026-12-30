package engagement

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/scoring"
	"psychic-homily-backend/internal/services/shared"
)

// CommentVoteService handles comment voting operations.
type CommentVoteService struct {
	db *gorm.DB
}

// NewCommentVoteService creates a new comment vote service.
func NewCommentVoteService(database *gorm.DB) *CommentVoteService {
	if database == nil {
		database = db.GetDB()
	}
	return &CommentVoteService{
		db: database,
	}
}

// Vote casts or updates a vote on a comment.
// direction must be 1 (upvote) or -1 (downvote).
func (s *CommentVoteService) Vote(userID uint, commentID uint, direction int) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	if direction != 1 && direction != -1 {
		return apperrors.ErrCommentVoteInvalidDirection()
	}

	// Verify comment exists
	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrCommentVoteCommentNotFound()
		}
		return fmt.Errorf("failed to get comment: %w", err)
	}

	// PSY-593: authors cannot vote on their own comments (HN/Lobsters
	// convention). The frontend hides the buttons; this guard is defensive
	// insurance against a stale UI or a direct API call.
	if shared.IsSameUser(comment.UserID, userID) {
		return apperrors.ErrCommentVoteSelfVote()
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		// Upsert the vote
		var existingVote engagementm.CommentVote
		err := tx.Where("comment_id = ? AND user_id = ?", commentID, userID).First(&existingVote).Error

		if errors.Is(err, gorm.ErrRecordNotFound) {
			// New vote
			vote := engagementm.CommentVote{
				CommentID: commentID,
				UserID:    userID,
				Direction: int16(direction),
				CreatedAt: time.Now().UTC(),
			}
			if err := tx.Create(&vote).Error; err != nil {
				return fmt.Errorf("failed to create vote: %w", err)
			}
		} else if err != nil {
			return fmt.Errorf("failed to check existing vote: %w", err)
		} else {
			// Update existing vote
			if err := tx.Model(&existingVote).Update("direction", int16(direction)).Error; err != nil {
				return fmt.Errorf("failed to update vote: %w", err)
			}
		}

		// Recompute aggregates
		return RecountCommentVotes(tx, commentID)
	})
}

// Unvote removes a user's vote on a comment.
func (s *CommentVoteService) Unvote(userID uint, commentID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	// Verify comment exists
	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrCommentVoteCommentNotFound()
		}
		return fmt.Errorf("failed to get comment: %w", err)
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Where("comment_id = ? AND user_id = ?", commentID, userID).Delete(&engagementm.CommentVote{})
		if result.Error != nil {
			return fmt.Errorf("failed to remove vote: %w", result.Error)
		}

		// Recompute aggregates
		return RecountCommentVotes(tx, commentID)
	})
}

// GetUserVote returns the user's vote direction (1 or -1) or nil if not voted.
func (s *CommentVoteService) GetUserVote(userID uint, commentID uint) (*int, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var vote engagementm.CommentVote
	err := s.db.Where("comment_id = ? AND user_id = ?", commentID, userID).First(&vote).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get user vote: %w", err)
	}

	dir := int(vote.Direction)
	return &dir, nil
}

// GetUserVotesForComments returns a map of commentID→direction for batch lookups.
func (s *CommentVoteService) GetUserVotesForComments(userID uint, commentIDs []uint) (map[uint]int, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if len(commentIDs) == 0 {
		return make(map[uint]int), nil
	}

	var votes []engagementm.CommentVote
	err := s.db.Where("user_id = ? AND comment_id IN ?", userID, commentIDs).Find(&votes).Error
	if err != nil {
		return nil, fmt.Errorf("failed to get user votes: %w", err)
	}

	result := make(map[uint]int, len(votes))
	for _, v := range votes {
		result[v.CommentID] = int(v.Direction)
	}

	return result, nil
}

// GetCommentVoteCounts returns the current ups, downs, and Wilson score for a comment.
func (s *CommentVoteService) GetCommentVoteCounts(commentID uint) (int, int, float64, error) {
	if s.db == nil {
		return 0, 0, 0, fmt.Errorf("database not initialized")
	}

	var comment engagementm.Comment
	err := s.db.Select("ups", "downs", "score").First(&comment, commentID).Error
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to get comment: %w", err)
	}
	return comment.Ups, comment.Downs, comment.Score, nil
}

// RecountCommentVotes counts ups and downs from comment_votes and updates
// the denormalized ups, downs, and score on the comments table. A comment that
// no longer exists has no totals, so nothing is written for one.
//
// tx must be a transaction that has already written its vote rows. The comment
// row is locked before the count (shared.LockForRecount), so a concurrent
// recount waits and then counts this transaction's votes too.
func RecountCommentVotes(tx *gorm.DB, commentID uint) error {
	found, err := shared.LockForRecount(tx.Model(&engagementm.Comment{}).Where("id = ?", commentID))
	if err != nil {
		return fmt.Errorf("failed to lock comment: %w", err)
	}
	if !found {
		return nil
	}

	var ups, downs int64
	if err := tx.Model(&engagementm.CommentVote{}).
		Where("comment_id = ? AND direction = 1", commentID).
		Count(&ups).Error; err != nil {
		return fmt.Errorf("failed to count upvotes: %w", err)
	}
	if err := tx.Model(&engagementm.CommentVote{}).
		Where("comment_id = ? AND direction = -1", commentID).
		Count(&downs).Error; err != nil {
		return fmt.Errorf("failed to count downvotes: %w", err)
	}

	score := scoring.WilsonScore(int(ups), int(downs))

	return tx.Model(&engagementm.Comment{}).
		Where("id = ?", commentID).
		Updates(map[string]interface{}{
			"ups":   int(ups),
			"downs": int(downs),
			"score": score,
		}).Error
}
