package community

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	catalogsvc "psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// PSY-358: rank-gated collection creation limits.
//
// collectionTierLimits maps each user_tier to the maximum number of OWNED
// (non-forked) collections that user can have at once. Drafts and private
// collections count toward the cap (prevents draft hoarding). Forks have
// their OWN cap (CollectionForkSoftCap) and are excluded from this count.
// Admins (User.IsAdmin) bypass the check entirely — no cap.
//
// Tier names mirror backend/internal/services/admin/auto_promotion.go.
// Local-ambassador users are unlimited; CollectionUnlimitedTier is the
// sentinel for that (the alternative — 0 — would be ambiguous with "0
// collections allowed"). Mirrored in frontend/lib/tiers.ts so the in-app
// counter stays in sync; update both when limits change.
const (
	CollectionUnlimitedTier = -1
	CollectionForkSoftCap   = 20
	defaultCollectionTier   = "new_user"
)

var collectionTierLimits = map[string]int{
	"new_user":            2,
	"contributor":         5,
	"trusted_contributor": 10,
	"local_ambassador":    CollectionUnlimitedTier,
}

// CollectionService handles collection-related business logic.
// md is the shared utils.MarkdownRenderer (goldmark + bluemonday) used to
// render Description and per-item Notes on read. Sanitization is applied on
// every response so existing plain-text rows are also rendered safely — the
// sanitizer is the source of truth for XSS safety, not the input pipeline.
//
// tagService is the polymorphic tag system (PSY-354). Optional — nil when
// the service is built bare (e.g. from older test paths). The
// AddTagToCollection / RemoveTagFromCollection methods require it; tag
// rendering on Get/List is gracefully no-op when nil so that older callers
// keep working.
type CollectionService struct {
	db         *gorm.DB
	md         *utils.MarkdownRenderer
	tagService contracts.TagServiceInterface
}

// NewCollectionService creates a new collection service
func NewCollectionService(database *gorm.DB) *CollectionService {
	if database == nil {
		database = db.GetDB()
	}
	return &CollectionService{
		db: database,
		md: utils.NewMarkdownRenderer(),
	}
}

// SetTagService injects the polymorphic tag service (PSY-354). Called by the
// service container after both services are constructed (avoids the
// constructor-ordering tangle that would otherwise force a TagService import
// from the services root package). Idempotent — safe to call again in tests.
func (s *CollectionService) SetTagService(tagService contracts.TagServiceInterface) {
	s.tagService = tagService
}

// renderMarkdown returns sanitized HTML for the given markdown source. Returns
// "" for empty input. Falls back to a freshly-constructed renderer when the
// service was built with the bare struct literal (older test paths).
func (s *CollectionService) renderMarkdown(src string) string {
	if src == "" {
		return ""
	}
	if s.md == nil {
		s.md = utils.NewMarkdownRenderer()
	}
	return s.md.Render(src)
}

// renderNotes is a *string-aware wrapper around renderMarkdown for the
// nullable Notes column. Returns "" when the pointer is nil or empty.
func (s *CollectionService) renderNotes(notes *string) string {
	if notes == nil {
		return ""
	}
	return s.renderMarkdown(*notes)
}

// loadUserRoleAndTier loads (User.IsAdmin, User.UserTier) for the given
// userID. Returns (nil, nil) when the user is not found, which every caller
// treats as "not admin, default tier": a limit check still runs, since letting
// orphan creator IDs through would defeat the cap, and a show is seen as a
// stranger sees it. Any other DB error is wrapped and returned. PSY-358.
//
// We deliberately re-query rather than relying on a cached User pulled from
// JWT claims so a tier upgrade applied between login and Create takes effect
// immediately (one of the AC's for PSY-358).
func (s *CollectionService) loadUserRoleAndTier(userID uint) (*authm.User, error) {
	if userID == 0 {
		return nil, nil
	}
	var u authm.User
	err := s.db.Select("id, is_admin, user_tier").
		Where("id = ?", userID).
		First(&u).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to load user role and tier: %w", err)
	}
	return &u, nil
}

// userTierOrDefault returns the user's tier, falling back to
// defaultCollectionTier (the strictest cap) when the user is missing or
// has an empty tier. Centralizes the fallback so error messages and
// limit lookups can't drift apart.
func userTierOrDefault(user *authm.User) string {
	if user == nil || user.UserTier == "" {
		return defaultCollectionTier
	}
	return user.UserTier
}

// countOwnedByForkStatus returns the number of collections the user
// CREATED, partitioned by fork status — pass forked=false for OWNED
// (forked_from_collection_id IS NULL) and forked=true for FORKS (NOT
// NULL). Drafts and private collections are included on the owned side
// so users can't dodge the cap by hoarding drafts. PSY-358.
func (s *CollectionService) countOwnedByForkStatus(userID uint, forked bool) (int, error) {
	clause := "creator_id = ? AND forked_from_collection_id IS NULL"
	if forked {
		clause = "creator_id = ? AND forked_from_collection_id IS NOT NULL"
	}
	var count int64
	if err := s.db.Model(&communitym.Collection{}).
		Where(clause, userID).
		Count(&count).Error; err != nil {
		return 0, fmt.Errorf("failed to count user collections: %w", err)
	}
	return int(count), nil
}

// enforceOwnedCollectionLimit denies CreateCollection when the caller is
// over their tier's cap. Admins always pass. Unknown tiers fall back to
// the most restrictive (new_user) cap so a future tier addition can never
// silently widen the gate. Returns nil when the user is allowed to create
// another collection. PSY-358.
func (s *CollectionService) enforceOwnedCollectionLimit(userID uint) error {
	user, err := s.loadUserRoleAndTier(userID)
	if err != nil {
		return err
	}
	if user != nil && user.IsAdmin {
		return nil
	}

	tier := userTierOrDefault(user)
	limit, ok := collectionTierLimits[tier]
	if !ok {
		// Unknown tier: fall back to the strictest cap. Surface the user's
		// real tier in the error so the curator UI can still link to
		// /help/tiers cleanly even when the constants drift apart.
		limit = collectionTierLimits[defaultCollectionTier]
	}
	if limit == CollectionUnlimitedTier {
		return nil
	}

	used, err := s.countOwnedByForkStatus(userID, false)
	if err != nil {
		return err
	}
	if used >= limit {
		return apperrors.ErrCollectionLimitExceeded(
			tier, used, limit, apperrors.CollectionLimitKindOwned,
		)
	}
	return nil
}

// enforceForkLimit denies CloneCollection when the caller is over the
// fork soft cap. Forks have their own bucket — they do NOT count toward
// the per-tier owned cap. Admins bypass. PSY-358.
func (s *CollectionService) enforceForkLimit(userID uint) error {
	user, err := s.loadUserRoleAndTier(userID)
	if err != nil {
		return err
	}
	if user != nil && user.IsAdmin {
		return nil
	}

	used, err := s.countOwnedByForkStatus(userID, true)
	if err != nil {
		return err
	}
	if used >= CollectionForkSoftCap {
		return apperrors.ErrCollectionLimitExceeded(
			userTierOrDefault(user), used, CollectionForkSoftCap, apperrors.CollectionLimitKindFork,
		)
	}
	return nil
}

// CreateCollection creates a new collection and auto-subscribes the creator
func (s *CollectionService) CreateCollection(creatorID uint, req *contracts.CreateCollectionRequest) (*contracts.CollectionDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// PSY-358: rank-gated cap. Read the user fresh from the DB so a tier
	// upgrade takes effect immediately (no in-flight cache to invalidate).
	// Admins bypass entirely.
	if err := s.enforceOwnedCollectionLimit(creatorID); err != nil {
		return nil, err
	}

	// Generate unique slug from title
	baseSlug := utils.GenerateArtistSlug(req.Title)
	slug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
		var count int64
		s.db.Model(&communitym.Collection{}).Where("slug = ?", candidate).Count(&count)
		return count > 0
	})

	description := ""
	if req.Description != nil {
		description = *req.Description
	}
	if len(description) > contracts.MaxCollectionDescriptionLength {
		return nil, fmt.Errorf("description exceeds maximum length of %d characters", contracts.MaxCollectionDescriptionLength)
	}

	displayMode := communitym.CollectionDisplayModeUnranked
	if req.DisplayMode != nil && *req.DisplayMode != "" {
		if !communitym.IsValidCollectionDisplayMode(*req.DisplayMode) {
			return nil, apperrors.ErrCollectionInvalidRequest(
				fmt.Sprintf("display_mode must be 'ranked' or 'unranked', got %q", *req.DisplayMode),
			)
		}
		displayMode = *req.DisplayMode
	}

	collection := &communitym.Collection{
		Title:         req.Title,
		Slug:          slug,
		Description:   description,
		CreatorID:     creatorID,
		Collaborative: true, // Create with true defaults to avoid GORM zero-value skip
		CoverImageURL: req.CoverImageURL,
		IsPublic:      true,
		IsFeatured:    false,
		DisplayMode:   displayMode,
	}

	if err := s.db.Create(collection).Error; err != nil {
		return nil, fmt.Errorf("failed to create collection: %w", err)
	}

	// GORM bool gotcha: false is zero-value, GORM skips it on Create → DB default wins.
	// Fix: create with true, then update to false for any bool fields that should be false.
	boolUpdates := map[string]interface{}{}
	if !req.Collaborative {
		boolUpdates["collaborative"] = false
	}
	if !req.IsPublic {
		boolUpdates["is_public"] = false
	}
	if len(boolUpdates) > 0 {
		if err := s.db.Model(collection).Updates(boolUpdates).Error; err != nil {
			return nil, fmt.Errorf("failed to update collection bools: %w", err)
		}
	}

	// Auto-subscribe creator
	now := time.Now()
	subscriber := &communitym.CollectionSubscriber{
		CollectionID:  collection.ID,
		UserID:        creatorID,
		LastVisitedAt: &now,
	}
	if err := s.db.Create(subscriber).Error; err != nil {
		// Non-fatal: collection was created successfully
		_ = err
	}

	return s.GetBySlug(slug, creatorID)
}

// CloneCollection creates a new collection owned by callerID by copying
// title (suffixed with " (fork)"), description, and the items the source's page
// shows (including per-item notes and positions). Sets
// `forked_from_collection_id` to the source ID. PSY-351.
//
// Visibility: matches GetBySlug. Source must be public OR owned by the caller,
// and a source the caller may not see is refused as MISSING, not as forbidden,
// so this route answers a private collection and an unused slug alike. Anyone
// authenticated can clone any public collection — no trust-tier gate.
//
// Notes:
//   - The clone is created as a new public, collaborative=true collection
//     by default, mirroring CreateCollection's defaults. The cloner can
//     edit visibility/collaboration after the fact.
//   - The whole copy runs in a transaction so we never end up with a
//     half-populated fork on partial failure.
func (s *CollectionService) CloneCollection(srcSlug string, callerID uint) (*contracts.CollectionDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if callerID == 0 {
		// Defense-in-depth: handler already enforces auth, but the service
		// must not silently accept anonymous callers.
		return nil, apperrors.ErrCollectionForbidden(srcSlug)
	}

	// Load source. A closed creator's collection answers as an unused slug and
	// is never copied: the copy would carry its title, description and item
	// notes into a live account.
	src, err := s.loadLiveCreatorCollectionBySlug(srcSlug)
	if err != nil {
		return nil, err
	}

	// Visibility: match GetBySlug — public OR owned by caller, and invisible
	// answers as missing so a private source and an unused slug are one answer.
	if !src.IsPublic && src.CreatorID != callerID {
		return nil, apperrors.ErrCollectionNotFound(srcSlug)
	}

	// PSY-358: separate fork soft cap. Forks have their own bucket so they
	// don't burn the user's owned-collection cap. Admins bypass.
	if err := s.enforceForkLimit(callerID); err != nil {
		return nil, err
	}

	// Generate a unique slug from "<title> (fork)".
	forkTitle := src.Title + " (fork)"
	baseSlug := utils.GenerateArtistSlug(forkTitle)
	newSlug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
		var count int64
		s.db.Model(&communitym.Collection{}).Where("slug = ?", candidate).Count(&count)
		return count > 0
	})

	srcID := src.ID
	clone := &communitym.Collection{
		Title:                  forkTitle,
		Slug:                   newSlug,
		Description:            src.Description,
		CreatorID:              callerID,
		Collaborative:          true, // GORM bool gotcha: create with true defaults; reset below if needed.
		CoverImageURL:          src.CoverImageURL,
		IsPublic:               true, // public default — caller can flip to private after clone.
		IsFeatured:             false,
		ForkedFromCollectionID: &srcID,
	}

	now := time.Now()

	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(clone).Error; err != nil {
			return fmt.Errorf("failed to create clone: %w", err)
		}

		// Copy items. We re-query the items rather than relying on a
		// preloaded slice so we can order them deterministically and
		// tolerate concurrent edits to the source.
		//
		// An item the page leaves out is not copied: the copy would hand its
		// show id and note to whoever made it.
		var srcItems []communitym.CollectionItem
		if err := s.scopeToVisibleItems(tx).Where("collection_id = ?", srcID).
			Order("position ASC, created_at ASC").
			Find(&srcItems).Error; err != nil {
			return fmt.Errorf("failed to load source items: %w", err)
		}

		if len(srcItems) > 0 {
			cloned := make([]communitym.CollectionItem, 0, len(srcItems))
			for _, item := range srcItems {
				cloned = append(cloned, communitym.CollectionItem{
					CollectionID:  clone.ID,
					EntityType:    item.EntityType,
					EntityID:      item.EntityID,
					Position:      item.Position,
					AddedByUserID: &callerID, // attributed to the cloner.
					Notes:         item.Notes,
				})
			}
			if err := tx.Create(&cloned).Error; err != nil {
				return fmt.Errorf("failed to copy items: %w", err)
			}
		}

		// Auto-subscribe the cloner — mirrors CreateCollection.
		sub := &communitym.CollectionSubscriber{
			CollectionID:  clone.ID,
			UserID:        callerID,
			LastVisitedAt: &now,
		}
		if err := tx.Create(sub).Error; err != nil {
			// Non-fatal: clone exists. Log but don't fail the transaction.
			_ = err
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return s.GetBySlug(newSlug, callerID)
}

// GetByID retrieves a collection by numeric ID with full detail.
//
// Resolves the slug first and delegates to GetBySlug so the access-control
// and detail-building logic lives in exactly one place. Added so
// GET /collections/{slug} can accept ID-or-slug like the other entity GET
// endpoints (PSY-940 — enables ID→slug lookups for ISR revalidation).
func (s *CollectionService) GetByID(id uint, viewerID uint) (*contracts.CollectionDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// A closed creator's collection answers as an unused id does. It is decided
	// in this lookup rather than by the delegation below, for the reason the
	// gate after it gives.
	var collection communitym.Collection
	err := s.db.Select("id, slug, is_public, creator_id").Where("id = ?", id).
		Where(shared.CollectionCreatorIsLiveSQL("collections")).First(&collection).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCollectionNotFound(strconv.FormatUint(uint64(id), 10))
		}
		return nil, fmt.Errorf("failed to get collection: %w", err)
	}

	// GATED HERE, not by the delegation below. The refusal message names the
	// identifier the CALLER supplied, and this route is addressed by a dense
	// integer id, so handing back the resolved slug would publish the title of
	// every private collection to whoever counts upward. A gated collection and
	// an id nobody has used answer alike.
	if !collection.IsPublic && collection.CreatorID != viewerID {
		return nil, apperrors.ErrCollectionNotFound(strconv.FormatUint(uint64(id), 10))
	}

	return s.GetBySlug(collection.Slug, viewerID)
}

// loadLiveCreatorCollectionBySlug loads the collection a route addressed by
// slug may act on: one whose creator is a live account
// (shared.CollectionCreatorIsLiveSQL). A closed creator's collection answers
// the not-found error a slug nobody has used gets. The caller still applies the
// is_public rule.
//
// Every slug-addressed route a viewer reaches loads through here, reads and
// writes alike, and writes nothing to a collection it refuses. A route that
// loads without it, or writes the caller's own row before it, says so at its
// definition.
func (s *CollectionService) loadLiveCreatorCollectionBySlug(slug string) (*communitym.Collection, error) {
	return s.loadCollectionBySlug(s.db.Where(shared.CollectionCreatorIsLiveSQL("collections")), slug)
}

// loadAnyCollectionBySlug loads the collection a slug names whatever its
// creator's state. Only an ADMIN caller of the moderation remedies loads
// through it; every other caller gets loadLiveCreatorCollectionBySlug.
func (s *CollectionService) loadAnyCollectionBySlug(slug string) (*communitym.Collection, error) {
	return s.loadCollectionBySlug(s.db, slug)
}

// loadCollectionBySlug loads the collection slug names within q, answering a
// slug q does not reach with the not-found error an unused slug gets.
func (s *CollectionService) loadCollectionBySlug(q *gorm.DB, slug string) (*communitym.Collection, error) {
	var collection communitym.Collection
	if err := q.Where("slug = ?", slug).First(&collection).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCollectionNotFound(slug)
		}
		return nil, fmt.Errorf("failed to get collection: %w", err)
	}
	return &collection, nil
}

// GetBySlug retrieves a collection by slug with full detail.
//
// A collection whose creator is closed answers as a slug nobody has used
// (loadLiveCreatorCollectionBySlug). Its people counts (subscribers,
// contributors, likes) count live accounts only; its item count counts the
// items it returns.
func (s *CollectionService) GetBySlug(slug string, viewerID uint) (*contracts.CollectionDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return nil, err
	}

	// Check access: private collections are only visible to the creator.
	//
	// NOT FOUND, not forbidden. A slug is derived from the title, so "you may not
	// see X" over a guessable name is a disclosure in itself, and the pair
	// 403-for-private / 404-for-missing sorts real collections from invented
	// ones. One answer for both. The message echoes the caller's own slug.
	if !collection.IsPublic && collection.CreatorID != viewerID {
		return nil, apperrors.ErrCollectionNotFound(slug)
	}

	// Load creator name
	creatorName := s.resolveUserName(collection.CreatorID)
	creatorUsername := s.resolveUserUsername(collection.CreatorID)

	// Load items
	var items []communitym.CollectionItem
	s.db.Where("collection_id = ?", collection.ID).Order("position ASC, created_at ASC").Find(&items)

	// Resolve entity names for items
	itemResponses := s.buildItemResponses(items)

	collectionIDs := []uint{collection.ID}
	subscriberCount := s.batchCountSubscribers(collectionIDs)[collection.ID]
	contributorCount := s.batchCountContributors(collectionIDs)[collection.ID]
	likeCount := s.batchCountLikes(collectionIDs)[collection.ID]

	// Count forks (public social signal — PSY-351). Live COUNT mirrors
	// the existing collection counter pattern and is cheap thanks to the
	// partial index added in migration 20260427173004.
	//
	// PUBLIC TIER, and no viewer term. A fork is a collection of its own, so a
	// count that included private ones would report how many people cloned this
	// collection and hid the result. It is a public signal and it counts the
	// forks the public is served (public, with a live creator), so a closed
	// cloner's fork leaves it as a deleted one does; batchCountForks answers the
	// same way for the listings.
	forkVisibility, forkVisibilityArgs := shared.ServedCollectionPredicateSQL(
		"collections", contracts.ShowViewer{})
	var forksCount int64
	s.db.Model(&communitym.Collection{}).
		Where("forked_from_collection_id = ?", collection.ID).
		Where(forkVisibility, forkVisibilityArgs...).
		Count(&forksCount)

	// Resolve "forked from" attribution if applicable. PSY-351.
	// PSY-351: When the source was deleted, the FK was reset to NULL by
	// `ON DELETE SET NULL`. We never snapshot the source title at fork time
	// (per product decision); the frontend renders fallback copy in that
	// case.
	// A FENCED SOURCE ANSWERS LIKE A DELETED ONE, so the raw FK goes with the
	// snapshot: `ON DELETE SET NULL` leaves a deleted source's FK null, and
	// keeping a gated source's id would restore the pair as "this id exists and
	// you may not see it". The listing builders carry the same rule through
	// batchVisibleForkSources, so no collection response publishes an id this one
	// drops.
	forkedFrom := s.resolveForkedFromInfo(collection.ForkedFromCollectionID, viewerID)
	forkedFromID := collection.ForkedFromCollectionID
	if forkedFrom == nil {
		forkedFromID = nil
	}

	// Check if viewer is subscribed
	isSubscribed := false
	if viewerID > 0 {
		var subCount int64
		s.db.Model(&communitym.CollectionSubscriber{}).
			Where("collection_id = ? AND user_id = ?", collection.ID, viewerID).
			Count(&subCount)
		isSubscribed = subCount > 0
	}

	// The caller's like state (the count is loaded above). UserLikesThis
	// is always false for anonymous viewers (viewerID == 0).
	userLikesThis := false
	if viewerID > 0 {
		var ulCount int64
		s.db.Model(&communitym.CollectionLike{}).
			Where("collection_id = ? AND user_id = ?", collection.ID, viewerID).
			Count(&ulCount)
		userLikesThis = ulCount > 0
	}

	// PSY-350: bump last_visited_at for authenticated subscribers so the
	// library tab's "N new since last visit" badge clears. Fire-and-forget —
	// a write failure here must NOT fail the read. We do this in a goroutine
	// to avoid contention with the read path; the staleness window is one
	// page-load and that's acceptable.
	//
	// Hook point: the detail endpoint (GET /collections/{slug}) is the
	// natural "user looked at the collection" signal. Card-only views and
	// list endpoints intentionally do NOT bump the cursor.
	if isSubscribed {
		collectionID := collection.ID
		uid := viewerID
		dbHandle := s.db
		shared.GoSafe(context.Background(), "collection_mark_visited", func() {
			if err := dbHandle.Model(&communitym.CollectionSubscriber{}).
				Where("collection_id = ? AND user_id = ?", collectionID, uid).
				Update("last_visited_at", time.Now()).Error; err != nil {
				log.Printf("warning: failed to bump last_visited_at for user %d collection %d: %v", uid, collectionID, err)
			}
		})
	}

	// PSY-354: tag chips on the detail response. Empty slice (not nil) when
	// the collection has no tags or the tag service isn't wired (older
	// test paths) — keeps the JSON shape stable and unblocks the frontend.
	tags := s.listCollectionTags(collection.ID, viewerID)

	return &contracts.CollectionDetailResponse{
		ID:                     collection.ID,
		Title:                  collection.Title,
		Slug:                   collection.Slug,
		Description:            collection.Description,
		DescriptionHTML:        s.renderMarkdown(collection.Description),
		CreatorID:              collection.CreatorID,
		CreatorName:            creatorName,
		CreatorUsername:        creatorUsername,
		Collaborative:          collection.Collaborative,
		CoverImageURL:          collection.CoverImageURL,
		IsPublic:               collection.IsPublic,
		IsFeatured:             collection.IsFeatured,
		DisplayMode:            collection.DisplayMode,
		ItemCount:              len(itemResponses),
		SubscriberCount:        subscriberCount,
		ContributorCount:       contributorCount,
		ForksCount:             int(forksCount),
		ForkedFromCollectionID: forkedFromID,
		ForkedFrom:             forkedFrom,
		Items:                  itemResponses,
		IsSubscribed:           isSubscribed,
		LikeCount:              likeCount,
		UserLikesThis:          userLikesThis,
		Tags:                   tags,
		CreatedAt:              collection.CreatedAt,
		UpdatedAt:              collection.UpdatedAt,
	}, nil
}

// resolveForkedFromInfo loads the minimal source-collection snapshot for
// inline attribution. Returns nil when:
//   - This collection wasn't forked (FK is nil), OR
//   - The source was deleted (FK was set to NULL by ON DELETE SET NULL), OR
//   - The source is one viewerID may not see, OR
//   - The source's creator is closed (shared.CollectionCreatorIsLiveSQL).
//
// The frontend renders fallback copy ("Forked from a deleted collection")
// based on whether the FK is set but the snapshot is nil.
//
// THE FENCE IS NOT OPTIONAL HERE. A fork is public independently of its source,
// and CloneCollection creates the clone public whatever the source was, so this
// lookup resolves the title, slug and curator of a collection the caller may
// have no right to read. A source that went private answers the same as a
// deleted one, which is the answer the fallback copy already renders.
func (s *CollectionService) resolveForkedFromInfo(forkedFromID *uint, viewerID uint) *contracts.ForkedFromInfo {
	if forkedFromID == nil || *forkedFromID == 0 {
		return nil
	}
	served, servedArgs := shared.ServedCollectionPredicateSQL("collections", contracts.ShowViewer{UserID: viewerID})
	var source communitym.Collection
	err := s.db.Select("id, title, slug, creator_id").
		Where("id = ?", *forkedFromID).
		Where(served, servedArgs...).
		First(&source).Error
	if err != nil {
		// Source missing, gated, or its creator closed: one answer for all.
		return nil
	}
	return &contracts.ForkedFromInfo{
		ID:          source.ID,
		Title:       source.Title,
		Slug:        source.Slug,
		CreatorID:   source.CreatorID,
		CreatorName: s.resolveUserName(source.CreatorID),
	}
}

// ListCollections retrieves collections with optional filtering
func (s *CollectionService) ListCollections(filters contracts.CollectionFilters, limit, offset int) ([]*contracts.CollectionListResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	// The listing carries no collection of a closed creator, nor one of a
	// private-profile creator unless the viewer is that creator, in the rows and
	// in the total alike.
	creatorListed, creatorListedArgs := shared.CollectionCreatorIsListedSQL(
		"collections", contracts.ShowViewer{UserID: filters.ViewerID})
	query := s.db.Model(&communitym.Collection{}).Where(creatorListed, creatorListedArgs...)

	if filters.PublicOnly {
		query = query.Where("is_public = ?", true)
	}
	if filters.CreatorID > 0 {
		query = query.Where("creator_id = ?", filters.CreatorID)
	}
	if filters.Featured {
		query = query.Where("is_featured = ?", true)
	}
	// PSY-355: expand search beyond title-only. We OR across four tiers:
	//   1. collections.title           (exact field on the row)
	//   2. collections.description     (raw markdown source on the row)
	//   3. any visible item's notes    (correlated EXISTS over collection_items)
	//   4. any applied tag name/alias  (correlated EXISTS over entity_tags +
	//                                  tags + tag_aliases for the polymorphic
	//                                  collection entity)
	// Whitespace-only queries are short-circuited at the handler boundary
	// (mirrors PSY-520 SearchShows). Any ILIKE pattern that is "" → "%" — also
	// handled at the handler. For safety this code still trims the value here
	// and skips the predicate when the trimmed string is empty, so direct
	// service callers (e.g. tests) don't accidentally widen the result set.
	//
	// No new indexes are added for the MVP — current corpus is small. If the
	// description / notes / tag-name predicates become hot, consider GIN
	// trigram indexes (`pg_trgm`) on `collections.description`,
	// `collection_items.notes`, `tags.name`, and `tag_aliases.alias`.
	searchTerm := strings.TrimSpace(filters.Search)
	if searchTerm != "" {
		query = applyCollectionSearchWhere(query, searchTerm)
	}
	if filters.EntityType != "" {
		query = query.Where("id IN (?)",
			s.scopeToVisibleItems(s.db.Model(&communitym.CollectionItem{})).
				Select("DISTINCT collection_id").
				Where("entity_type = ?", filters.EntityType),
		)
	}
	// PSY-354: filter by a single tag slug when requested. Subquery joins
	// entity_tags → tags so callers can use the user-facing slug rather than
	// numeric tag IDs in the URL. No-op when no collection has the tag.
	if filters.Tag != "" {
		query = query.Where("collections.id IN (?)",
			s.db.Table("entity_tags").
				Select("entity_tags.entity_id").
				Joins("JOIN tags ON tags.id = entity_tags.tag_id").
				Where("entity_tags.entity_type = ? AND tags.slug = ?", catalogm.TagEntityCollection, filters.Tag),
		)
	}

	// Count total before pagination
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count collections: %w", err)
	}

	// Apply pagination and ordering
	if limit <= 0 {
		limit = 20
	}
	// PSY-355: when search is active AND the caller hasn't asked for an
	// explicit sort (e.g. ?sort=popular), lead with a tier rank that prefers
	// title matches, then description, then item notes, then tag matches.
	// `applyCollectionSort` always appends `updated_at DESC` as a fallback
	// tiebreaker. An explicit `sort=popular` wins over relevance — that's
	// the user's deliberate choice and mirrors how most browse UIs treat
	// "sort + filter" combinations.
	if searchTerm != "" && filters.Sort == contracts.CollectionSortDefault {
		query = applySearchRelevanceOrder(query, shared.LikePattern(searchTerm)).Limit(limit).Offset(offset)
	} else {
		query = applyCollectionSort(query, filters.Sort).Limit(limit).Offset(offset)
	}

	var collections []communitym.Collection
	if err := query.Find(&collections).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list collections: %w", err)
	}

	if len(collections) == 0 {
		return []*contracts.CollectionListResponse{}, total, nil
	}

	// Batch-load counts and creator names
	collectionIDs := make([]uint, len(collections))
	creatorIDs := make([]uint, 0)
	creatorIDSet := make(map[uint]bool)
	for i, c := range collections {
		collectionIDs[i] = c.ID
		if !creatorIDSet[c.CreatorID] {
			creatorIDs = append(creatorIDs, c.CreatorID)
			creatorIDSet[c.CreatorID] = true
		}
	}

	// Batch-load item counts
	itemCounts := s.batchCountItems(collectionIDs)

	// Batch-load subscriber counts
	subscriberCounts := s.batchCountSubscribers(collectionIDs)

	// Batch-load contributor counts
	contributorCounts := s.batchCountContributors(collectionIDs)

	// Batch-load fork counts (PSY-351)
	forkCounts := s.batchCountForks(collectionIDs)

	// Batch-load like counts and viewer's own like state (PSY-352)
	likeCounts := s.batchCountLikes(collectionIDs)
	userLikes := s.batchCheckUserLikes(filters.ViewerID, collectionIDs)

	// Batch-load entity type counts
	entityTypeCounts := s.batchEntityTypeCounts(collectionIDs)

	// Batch-load tag chips (PSY-354). Returns map[collection_id][]TagSummary;
	// missing keys decode as nil — we coerce to empty slice in the per-row
	// build below so the JSON shape is always `tags: []`.
	tagsByCollection := s.batchListCollectionTagSummaries(collectionIDs)

	// Batch-load creator names
	creatorNames := s.batchResolveUserNames(creatorIDs)
	creatorUsernames := s.batchResolveUserUsernames(creatorIDs)

	// PSY-1500: batch-load the open feature run per collection so the admin
	// CollectionManagement list can render "featured since {date}" (PSY-1504)
	// from this single payload rather than a per-row second fetch. Only
	// currently-featured rows have an open run; the map is absent otherwise.
	openRuns := s.batchOpenFeatureRuns(collectionIDs)

	// The fork source, fenced against the caller. See batchVisibleForkSources.
	forkSources := s.batchVisibleForkSources(collections, contracts.ShowViewer{UserID: filters.ViewerID})

	// Build responses
	responses := make([]*contracts.CollectionListResponse, len(collections))
	for i, c := range collections {
		tags := tagsByCollection[c.ID]
		if tags == nil {
			tags = []contracts.TagSummary{}
		}
		var featuredAt *time.Time
		var featuredAtEstimated *bool
		if run, ok := openRuns[c.ID]; ok {
			at := run.FeaturedAt
			est := run.FeaturedAtEstimated
			featuredAt = &at
			featuredAtEstimated = &est
		}
		responses[i] = &contracts.CollectionListResponse{
			ID:                     c.ID,
			Title:                  c.Title,
			Slug:                   c.Slug,
			Description:            c.Description,
			DescriptionHTML:        s.renderMarkdown(c.Description),
			CreatorID:              c.CreatorID,
			CreatorName:            creatorNames[c.CreatorID],
			CreatorUsername:        creatorUsernames[c.CreatorID],
			Collaborative:          c.Collaborative,
			CoverImageURL:          c.CoverImageURL,
			IsPublic:               c.IsPublic,
			IsFeatured:             c.IsFeatured,
			DisplayMode:            c.DisplayMode,
			ItemCount:              itemCounts[c.ID],
			SubscriberCount:        subscriberCounts[c.ID],
			ContributorCount:       contributorCounts[c.ID],
			ForksCount:             forkCounts[c.ID],
			ForkedFromCollectionID: forkSources[c.ID],
			EntityTypeCounts:       entityTypeCounts[c.ID],
			LikeCount:              likeCounts[c.ID],
			UserLikesThis:          userLikes[c.ID],
			Tags:                   tags,
			FeaturedAt:             featuredAt,
			FeaturedAtEstimated:    featuredAtEstimated,
			CreatedAt:              c.CreatedAt,
			UpdatedAt:              c.UpdatedAt,
		}
	}

	return responses, total, nil
}

// batchOpenFeatureRuns returns the currently-open feature run for each of the
// given collections, keyed by collection ID (PSY-1500). Collections with no
// open run are simply absent from the map. The partial unique index
// (collection_feature_runs_one_open) guarantees at most one open run per
// collection, so a plain map keyed by collection ID is unambiguous. Returns a
// non-nil map on error so callers can index without a nil-check guard — a DB
// error degrades to "no featured_at surfaced," never a crash.
func (s *CollectionService) batchOpenFeatureRuns(collectionIDs []uint) map[uint]communitym.CollectionFeatureRun {
	result := make(map[uint]communitym.CollectionFeatureRun)
	if len(collectionIDs) == 0 {
		return result
	}
	var runs []communitym.CollectionFeatureRun
	if err := s.db.
		Where("collection_id IN ? AND unfeatured_at IS NULL", collectionIDs).
		Find(&runs).Error; err != nil {
		return result
	}
	for i := range runs {
		result[runs[i].CollectionID] = runs[i]
	}
	return result
}

// applyCollectionSort applies the requested ordering to the list query.
// Default ("") is updated_at DESC. "popular" is HN gravity:
//
//	(like count) / POWER(age_in_hours + 2, 1.8) DESC, with updated_at DESC
//	as a tiebreaker for collections at equal gravity (rare but real).
//
// "recent" is created_at DESC. Every order ends on the id, so pages of one
// list do not repeat or drop collections that tie on the keys before it.
//
// Unknown sort values fall back to the default — the handler validates
// recognized values and rejects unknowns before reaching this point.
// PSY-352.
//
// Note: when ?search is active and ?sort is unset, ListCollections calls
// applySearchRelevanceOrder instead — relevance ranks title > description >
// notes > tag matches. An explicit ?sort still wins over relevance.
func applyCollectionSort(query *gorm.DB, sort string) *gorm.DB {
	if sort == contracts.CollectionSortPopular {
		return query.Order(`(
			SELECT COUNT(*) FROM collection_likes cl
			WHERE cl.collection_id = collections.id
		)::float / POWER(
			EXTRACT(EPOCH FROM (NOW() - collections.created_at))/3600 + 2, 1.8
		) DESC`).Order("collections.updated_at DESC, collections.id DESC")
	}
	if sort == contracts.CollectionSortRecent {
		return query.Order("collections.created_at DESC, collections.id DESC")
	}
	return query.Order("collections.updated_at DESC, collections.id DESC")
}

// collectionSearchBinds returns what the four search tiers share between the
// WHERE and the ORDER BY below: the visibility condition for the note tier,
// over the alias ci, and the bind arguments of all four in statement order.
func collectionSearchBinds(pattern string) (string, []interface{}) {
	itemVisible, itemVisibleArgs := shared.VisibleCollectionItemSQL("ci")
	args := append([]interface{}{pattern, pattern, pattern}, itemVisibleArgs...)
	return itemVisible, append(args, catalogm.TagEntityCollection, pattern, pattern)
}

// applyCollectionSearchWhere appends the PSY-355 expanded-search OR clause
// to the query, matching across:
//
//  1. collections.title           (exact field on the row)
//  2. collections.description     (raw markdown source on the row)
//  3. any visible item's notes    (correlated EXISTS over collection_items)
//  4. any applied tag name/alias  (correlated EXISTS over entity_tags +
//     tags + tag_aliases for the polymorphic
//     collection entity)
//
// Caller is responsible for trimming whitespace and short-circuiting the
// empty case BEFORE invoking this helper — passing an empty searchTerm
// here would widen the result set with `%%`. Both ListCollections (public
// browse) and GetUserCollections (Yours tab — PSY-580) share this clause
// so the per-tab endpoint separation doesn't drift into two SQL
// implementations. Pair this with applySearchRelevanceOrder for the
// matching tier rank ORDER BY.
func applyCollectionSearchWhere(query *gorm.DB, searchTerm string) *gorm.DB {
	pattern := shared.LikePattern(searchTerm)
	itemVisible, args := collectionSearchBinds(pattern)
	return query.Where(`
		collections.title ILIKE ?
		OR collections.description ILIKE ?
		OR EXISTS (
			SELECT 1 FROM collection_items ci
			WHERE ci.collection_id = collections.id
			  AND ci.notes ILIKE ?
			  AND `+itemVisible+`
		)
		OR EXISTS (
			SELECT 1 FROM entity_tags et
			JOIN tags t ON t.id = et.tag_id
			LEFT JOIN tag_aliases ta ON ta.tag_id = t.id
			WHERE et.entity_type = ?
			  AND et.entity_id = collections.id
			  AND (t.name ILIKE ? OR ta.alias ILIKE ?)
		)
	`, args...)
}

// applySearchRelevanceOrder is the search-rank ORDER BY clause used when
// `filters.Search` is set and no explicit sort was requested. Tiers:
//
//	1 — title matches the query
//	2 — description matches
//	3 — any visible item's notes match
//	4 — any applied tag name (or alias) matches
//
// Tiebreaker is updated_at DESC so the most-recently-edited collection in
// each tier surfaces first. The same `pattern` value (already wrapped with
// %s by the caller) is reused across all four CASE branches so it lines up
// with the WHERE clause in ListCollections — adjusting one without the
// other would silently mis-rank rows. PSY-355.
func applySearchRelevanceOrder(query *gorm.DB, pattern string) *gorm.DB {
	itemVisible, args := collectionSearchBinds(pattern)
	return query.Order(gorm.Expr(`
		CASE
			WHEN collections.title ILIKE ? THEN 1
			WHEN collections.description ILIKE ? THEN 2
			WHEN EXISTS (
				SELECT 1 FROM collection_items ci
				WHERE ci.collection_id = collections.id
				  AND ci.notes ILIKE ?
				  AND `+itemVisible+`
			) THEN 3
			WHEN EXISTS (
				SELECT 1 FROM entity_tags et
				JOIN tags t ON t.id = et.tag_id
				LEFT JOIN tag_aliases ta ON ta.tag_id = t.id
				WHERE et.entity_type = ?
				  AND et.entity_id = collections.id
				  AND (t.name ILIKE ? OR ta.alias ILIKE ?)
			) THEN 4
			ELSE 5
		END ASC
	`, args...)).
		Order("collections.updated_at DESC, collections.id DESC")
}

// UpdateCollection updates an existing collection.
//
// ADMINS REACH A PRIVATE COLLECTION HERE, and this is one of the two routes
// where they do. Flipping is_public is the moderation remedy for a reported
// collection, and the entity-report queue serves an admin reports naming private
// collections, so an admin refused this route could see the report and do
// nothing about it. Every other collection write refuses them.
//
// AN ADMIN LOADS WITHOUT THE CREATOR'S STATE, so the remedy also reaches a
// closed creator's collection; every other caller gets the live-creator load,
// so a stranger is answered as for an unused slug rather than forbidden. The
// read-back below refuses such a collection to everyone, so the admin's update
// is reported as committed with nothing to show and publishes nothing.
func (s *CollectionService) UpdateCollection(slug string, userID uint, isAdmin bool, req *contracts.UpdateCollectionRequest) (*contracts.CollectionDetailResponse, uint, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	load := s.loadLiveCreatorCollectionBySlug
	if isAdmin {
		load = s.loadAnyCollectionBySlug
	}
	collection, err := load(slug)
	if err != nil {
		return nil, 0, err
	}

	// Invisible answers as missing, BEFORE ownership, so a caller who may not
	// see the collection cannot tell a private slug from an unused one.
	if !collection.IsPublic && collection.CreatorID != userID && !isAdmin {
		return nil, 0, apperrors.ErrCollectionNotFound(slug)
	}

	// Check ownership
	if collection.CreatorID != userID && !isAdmin {
		return nil, 0, apperrors.ErrCollectionForbidden(slug)
	}

	updates := map[string]interface{}{}

	if req.Title != nil {
		updates["title"] = *req.Title
		// Regenerate slug when title changes
		baseSlug := utils.GenerateArtistSlug(*req.Title)
		newSlug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
			var count int64
			s.db.Model(&communitym.Collection{}).Where("slug = ? AND id != ?", candidate, collection.ID).Count(&count)
			return count > 0
		})
		updates["slug"] = newSlug
	}
	if req.Description != nil {
		if len(*req.Description) > contracts.MaxCollectionDescriptionLength {
			return nil, 0, fmt.Errorf("description exceeds maximum length of %d characters", contracts.MaxCollectionDescriptionLength)
		}
		updates["description"] = *req.Description
	}
	if req.Collaborative != nil {
		updates["collaborative"] = *req.Collaborative
	}
	if req.CoverImageURL != nil {
		updates["cover_image_url"] = *req.CoverImageURL
	}
	if req.IsPublic != nil {
		updates["is_public"] = *req.IsPublic
	}
	if req.DisplayMode != nil {
		if !communitym.IsValidCollectionDisplayMode(*req.DisplayMode) {
			return nil, 0, apperrors.ErrCollectionInvalidRequest(
				fmt.Sprintf("display_mode must be 'ranked' or 'unranked', got %q", *req.DisplayMode),
			)
		}
		updates["display_mode"] = *req.DisplayMode
	}

	// WHETHER A WRITE LANDED is what the refused read-back is allowed to be
	// reported as, below. A request that names no updatable field writes nothing,
	// so there is no success to report and the read's refusal stands.
	wrote := len(updates) > 0
	if wrote {
		err = s.db.Model(&communitym.Collection{}).Where("id = ?", collection.ID).Updates(updates).Error
		if err != nil {
			return nil, 0, fmt.Errorf("failed to update collection: %w", err)
		}
	}

	// Determine the slug to use for retrieval (may have changed)
	retrieveSlug := slug
	if newSlug, ok := updates["slug"].(string); ok {
		retrieveSlug = newSlug
	}

	// READ BACK AS THE CALLER, which is what makes the admin exception a WRITE
	// power and not a read one. An admin who edits a private collection without
	// publishing it cannot read it back, because GetBySlug refuses them exactly
	// as it does everywhere else. The is_public flip DOES return a body, because
	// the flip is what makes the collection readable, and that is the remedy the
	// report queue needs.
	//
	// A REFUSED READ-BACK IS NOT A FAILED WRITE, and this is where the two stop
	// being reported as one thing. The refusal is swallowed here and answered as
	// a nil detail with a nil error, so the caller can say "committed, nothing to
	// show" rather than returning the read's 404 for an update that landed.
	//
	// THE CONDITION IS THE WRITE, NOT THE CALLER. Nothing below reads isAdmin or
	// the collection's visibility: an admin whose update leaves the collection
	// private is the case this route exists to serve, and a creator whose
	// collection is renamed or removed underneath them between the write and the
	// read reaches it too. Both wrote successfully and neither can read the
	// result, which is one answer, not two.
	//
	// ONLY WHERE A WRITE ACTUALLY LANDED. A request that updates nothing gets the
	// refusal, unchanged: reporting success for it would answer differently for
	// an existing private collection than for a slug nobody has used, on a
	// request with no side effect, which is an existence oracle over
	// title-derived slugs rather than a write power. The exception this route
	// carries is a power to CHANGE a reported collection, and a no-op change is
	// not an exercise of it.
	//
	// Only the not-found refusal is swallowed: any other error from the read-back
	// is a real failure and is returned.
	detail, err := s.GetBySlug(retrieveSlug, userID)
	if err != nil {
		if wrote && apperrors.IsCollectionNotFound(err) {
			return nil, collection.ID, nil
		}
		return nil, collection.ID, err
	}
	return detail, collection.ID, nil
}

// DeleteCollection deletes a collection.
//
// ADMINS REACH A PRIVATE COLLECTION HERE, on UpdateCollection's reason: removal
// is the other moderation remedy for a reported collection, and a queue that
// shows an admin the report while every remedy refuses them is a queue they
// cannot act on. It publishes nothing — the response is empty either way.
//
// An admin loads without the creator's state, on UpdateCollection's reason:
// removing a closed creator's collection is an admin remedy and publishes
// nothing. Every other caller gets the live-creator load.
func (s *CollectionService) DeleteCollection(slug string, userID uint, isAdmin bool) (uint, error) {
	if s.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}

	load := s.loadLiveCreatorCollectionBySlug
	if isAdmin {
		load = s.loadAnyCollectionBySlug
	}
	collection, err := load(slug)
	if err != nil {
		return 0, err
	}

	// Invisible answers as missing, BEFORE ownership.
	if !collection.IsPublic && collection.CreatorID != userID && !isAdmin {
		return 0, apperrors.ErrCollectionNotFound(slug)
	}

	// Check ownership
	if collection.CreatorID != userID && !isAdmin {
		return 0, apperrors.ErrCollectionForbidden(slug)
	}

	// FK cascades handle items and subscribers; tags have no FK to a collection.
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := catalogsvc.DropCollectionTags(tx, []uint{collection.ID}); err != nil {
			return err
		}
		return tx.Delete(collection).Error
	}); err != nil {
		return 0, fmt.Errorf("failed to delete collection: %w", err)
	}

	// The id OUTLIVES the row, which is the whole reason it travels back: the
	// audit writer stamps it after this returns and the collection is gone.
	return collection.ID, nil
}

// collectionShowNotFound refuses a show id, with one text for a show that does
// not exist and one the caller may not see. The words are the detail route's;
// here they travel as an invalid request, or as a row error of a bulk add.
const collectionShowNotFound = "Show not found"

// callerViewer is userID as a viewer of shows, for a method that is not handed
// the caller's role. Answers to one caller about a show they named take the REAL
// viewer, unlike scopeToVisibleShows, which decides the contents of a shared
// listing.
func (s *CollectionService) callerViewer(userID uint) (contracts.ShowViewer, error) {
	user, err := s.loadUserRoleAndTier(userID)
	if err != nil {
		return contracts.ShowViewer{}, err
	}
	return contracts.ShowViewer{UserID: userID, IsAdmin: user != nil && user.IsAdmin}, nil
}

// entityHiddenFrom reports whether an entity is a show that does not exist or
// that viewer may not see. Every other entity type answers false.
func (s *CollectionService) entityHiddenFrom(viewer contracts.ShowViewer, entityType string, entityID uint) (bool, error) {
	if entityType != communitym.CollectionEntityShow {
		return false, nil
	}
	visible, err := shared.VisibleShowIDs(s.db, []uint{entityID}, viewer)
	if err != nil {
		return false, err
	}
	return !visible[entityID], nil
}

// AddItem adds an entity to a collection.
//
// A show that does not exist, or that the caller may not see, is refused before
// the duplicate check, so the answer does not say whether the collection holds
// it.
func (s *CollectionService) AddItem(slug string, userID uint, req *contracts.AddCollectionItemRequest) (*contracts.CollectionItemResponse, uint, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return nil, 0, err
	}

	// Check permission: creator or (collaborative and authenticated)
	// A COLLECTION THE CALLER CANNOT READ IS NOT ONE THEY MAY WRITE TO, whatever
	// `collaborative` says, and `collaborative` is the model default. Without
	// this, a bulk add reports a per-row duplicate for every entity already in a
	// private collection, which enumerates its contents 200 at a time.
	if !collection.IsPublic && collection.CreatorID != userID {
		return nil, 0, apperrors.ErrCollectionNotFound(slug)
	}

	if collection.CreatorID != userID && !collection.Collaborative {
		return nil, 0, apperrors.ErrCollectionForbidden(slug)
	}

	// PSY-823: validate entity_type before insert. The polymorphic
	// collection_items.entity_type column has no FK, so a typo like
	// "artistt" would otherwise insert a dead row that resolves to
	// "Unknown" on every read. BulkAddItems already validates this — the
	// gate here keeps the two write paths contract-aligned.
	if !communitym.IsValidCollectionEntityType(req.EntityType) {
		return nil, 0, apperrors.ErrCollectionInvalidRequest(
			fmt.Sprintf("Unsupported entity_type %q", req.EntityType),
		)
	}

	// Validate notes length on save (mirrors comment body limit).
	if req.Notes != nil && len(*req.Notes) > contracts.MaxCollectionItemNotesLength {
		return nil, 0, fmt.Errorf("notes exceed maximum length of %d characters", contracts.MaxCollectionItemNotesLength)
	}

	viewer, err := s.callerViewer(userID)
	if err != nil {
		return nil, 0, err
	}
	hidden, err := s.entityHiddenFrom(viewer, req.EntityType, req.EntityID)
	if err != nil {
		return nil, 0, err
	}
	if hidden {
		return nil, 0, apperrors.ErrCollectionInvalidRequest(collectionShowNotFound)
	}

	// Check for duplicate
	var existingCount int64
	s.db.Model(&communitym.CollectionItem{}).
		Where("collection_id = ? AND entity_type = ? AND entity_id = ?", collection.ID, req.EntityType, req.EntityID).
		Count(&existingCount)
	if existingCount > 0 {
		return nil, 0, apperrors.ErrCollectionItemExists(collection.ID, req.EntityType, req.EntityID)
	}

	// Get max position
	var maxPosition int
	row := s.db.Model(&communitym.CollectionItem{}).
		Where("collection_id = ?", collection.ID).
		Select("COALESCE(MAX(position), -1)").
		Row()
	if row != nil {
		_ = row.Scan(&maxPosition)
	}

	item := &communitym.CollectionItem{
		CollectionID:  collection.ID,
		EntityType:    req.EntityType,
		EntityID:      req.EntityID,
		Position:      maxPosition + 1,
		AddedByUserID: &userID,
		Notes:         req.Notes,
	}

	if err := s.db.Create(item).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to add item to collection: %w", err)
	}

	// PSY-350: collection-subscription digest notifications are emitted by
	// the lazy CollectionDigestService ticker, NOT fanned out here. The
	// ticker queries collection_items.created_at against each subscriber's
	// per-row cursor, so no synchronous notification work happens during
	// AddItem. This means AddItem cannot fail or slow due to a notification
	// path — the requirement is satisfied by construction.

	// Resolve entity name and slug
	entityName, entitySlug := s.resolveEntityNameAndSlug(req.EntityType, req.EntityID)
	addedByName := s.resolveUserName(userID)
	addedByIDs := shared.BatchPublicUserIDs(s.db, []uint{userID})

	return &contracts.CollectionItemResponse{
		ID:            item.ID,
		EntityType:    item.EntityType,
		EntityID:      item.EntityID,
		EntityName:    entityName,
		EntitySlug:    entitySlug,
		Position:      item.Position,
		AddedByUserID: addedByIDs[userID],
		AddedByName:   addedByName,
		Notes:         item.Notes,
		NotesHTML:     s.renderNotes(item.Notes),
		CreatedAt:     item.CreatedAt,
	}, collection.ID, nil
}

// BulkAddItems adds a batch of items to a collection in a single transaction
// with partial-success semantics. Valid rows commit together; per-row
// validation / duplicate failures are returned in Errors and do not roll
// back the successful inserts. PSY-823. A show AddItem would refuse is a
// validation failure, decided before the duplicate check for the same reason.
//
// The handler is responsible for emitting the one audit-log entry per
// bulk-add invocation — the service intentionally does NOT fan out per-row
// audit events so the activity feed stays readable at N=200.
func (s *CollectionService) BulkAddItems(slug string, userID uint, req *contracts.BulkAddCollectionItemsRequest) (*contracts.BulkAddCollectionItemsResponse, uint, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}
	if req == nil || len(req.Items) == 0 {
		return nil, 0, apperrors.ErrCollectionInvalidRequest("Items list cannot be empty")
	}
	if len(req.Items) > contracts.MaxBulkAddCollectionItems {
		return nil, 0, apperrors.ErrCollectionInvalidRequest(
			fmt.Sprintf("Cannot add more than %d items in a single request", contracts.MaxBulkAddCollectionItems),
		)
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return nil, 0, err
	}
	// A COLLECTION THE CALLER CANNOT READ IS NOT ONE THEY MAY WRITE TO, whatever
	// `collaborative` says, and `collaborative` is the model default. Without
	// this, a bulk add reports a per-row duplicate for every entity already in a
	// private collection, which enumerates its contents 200 at a time.
	if !collection.IsPublic && collection.CreatorID != userID {
		return nil, 0, apperrors.ErrCollectionNotFound(slug)
	}

	if collection.CreatorID != userID && !collection.Collaborative {
		return nil, 0, apperrors.ErrCollectionForbidden(slug)
	}

	response := &contracts.BulkAddCollectionItemsResponse{
		Added:  []contracts.CollectionItemResponse{},
		Errors: []contracts.BulkAddCollectionItemError{},
	}

	// One round-trip dedup lookup vs N per-row queries — matters at the
	// 200-item upper end of curator-list submits.
	var existing []communitym.CollectionItem
	if err := s.db.Select("entity_type, entity_id").
		Where("collection_id = ?", collection.ID).
		Find(&existing).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to load existing items: %w", err)
	}
	existingKeys := make(map[string]bool, len(existing))
	for _, it := range existing {
		existingKeys[fmt.Sprintf("%s:%d", it.EntityType, it.EntityID)] = true
	}

	var showIDs []uint
	for _, in := range req.Items {
		if in.EntityType == communitym.CollectionEntityShow {
			showIDs = append(showIDs, in.EntityID)
		}
	}
	viewer, err := s.callerViewer(userID)
	if err != nil {
		return nil, 0, err
	}
	visibleShows, err := shared.VisibleShowIDs(s.db, showIDs, viewer)
	if err != nil {
		return nil, 0, err
	}

	var maxPosition int
	posRow := s.db.Model(&communitym.CollectionItem{}).
		Where("collection_id = ?", collection.ID).
		Select("COALESCE(MAX(position), -1)").Row()
	if posRow != nil {
		_ = posRow.Scan(&maxPosition)
	}
	nextPosition := maxPosition + 1

	seenInBatch := make(map[string]bool, len(req.Items))
	type pendingRow struct {
		rowIndex int
		model    *communitym.CollectionItem
	}
	pending := make([]pendingRow, 0, len(req.Items))

	for i, in := range req.Items {
		if in.EntityType == "" || in.EntityID == 0 {
			response.Errors = append(response.Errors, contracts.BulkAddCollectionItemError{
				RowIndex:  i,
				ErrorCode: contracts.BulkAddItemErrorValidation,
				Message:   "Missing entity_type or entity_id",
			})
			continue
		}
		if !communitym.IsValidCollectionEntityType(in.EntityType) {
			response.Errors = append(response.Errors, contracts.BulkAddCollectionItemError{
				RowIndex:  i,
				ErrorCode: contracts.BulkAddItemErrorValidation,
				Message:   fmt.Sprintf("Unsupported entity_type %q", in.EntityType),
			})
			continue
		}
		if in.Notes != nil && len(*in.Notes) > contracts.MaxCollectionItemNotesLength {
			response.Errors = append(response.Errors, contracts.BulkAddCollectionItemError{
				RowIndex:  i,
				ErrorCode: contracts.BulkAddItemErrorValidation,
				Message:   fmt.Sprintf("Notes exceed maximum length of %d characters", contracts.MaxCollectionItemNotesLength),
			})
			continue
		}

		if in.EntityType == communitym.CollectionEntityShow && !visibleShows[in.EntityID] {
			response.Errors = append(response.Errors, contracts.BulkAddCollectionItemError{
				RowIndex:  i,
				ErrorCode: contracts.BulkAddItemErrorValidation,
				Message:   collectionShowNotFound,
			})
			continue
		}

		key := fmt.Sprintf("%s:%d", in.EntityType, in.EntityID)
		if seenInBatch[key] || existingKeys[key] {
			response.Errors = append(response.Errors, contracts.BulkAddCollectionItemError{
				RowIndex:  i,
				ErrorCode: contracts.BulkAddItemErrorDuplicate,
				Message:   "Already in collection",
			})
			continue
		}
		seenInBatch[key] = true

		model := &communitym.CollectionItem{
			CollectionID:  collection.ID,
			EntityType:    in.EntityType,
			EntityID:      in.EntityID,
			Position:      nextPosition,
			AddedByUserID: &userID,
			Notes:         in.Notes,
		}
		nextPosition++
		pending = append(pending, pendingRow{rowIndex: i, model: model})
	}

	if len(pending) == 0 {
		return response, collection.ID, nil
	}

	txErr := s.db.Transaction(func(tx *gorm.DB) error {
		for _, p := range pending {
			if err := tx.Create(p.model).Error; err != nil {
				return fmt.Errorf("insert row %d: %w", p.rowIndex, err)
			}
		}
		return nil
	})
	if txErr != nil {
		return nil, 0, fmt.Errorf("failed to bulk-add items: %w", txErr)
	}

	models := make([]communitym.CollectionItem, len(pending))
	for i, p := range pending {
		models[i] = *p.model
	}
	response.Added = s.buildItemResponses(models)

	return response, collection.ID, nil
}

// ResolveCollectionItems batches (entity_type, slug) lookups for the
// Paste-URLs live preview in the AddItemsPicker (PSY-823). Returns
// Resolved / Unresolved partitions of the input; never errors for unknown
// slugs so the frontend can render unmatched rows as red badges without
// branching on two error shapes. The shape mirrors EntitySearchResult on
// the frontend (name + subtitle + image_url) so the preview row reuses the
// same component as a search result.
func (s *CollectionService) ResolveCollectionItems(req *contracts.ResolveCollectionItemsRequest) (*contracts.ResolveCollectionItemsResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	response := &contracts.ResolveCollectionItemsResponse{
		Resolved:   []contracts.ResolvedCollectionItem{},
		Unresolved: []contracts.ResolveCollectionItemEntry{},
	}
	if req == nil || len(req.Entries) == 0 {
		return response, nil
	}
	if len(req.Entries) > contracts.MaxBulkAddCollectionItems {
		return nil, apperrors.ErrCollectionInvalidRequest(
			fmt.Sprintf("Cannot resolve more than %d entries in a single request", contracts.MaxBulkAddCollectionItems),
		)
	}

	slugsByType := make(map[string][]string, 6)
	for _, e := range req.Entries {
		if !communitym.IsValidCollectionEntityType(e.EntityType) || e.Slug == "" {
			continue
		}
		slugsByType[e.EntityType] = append(slugsByType[e.EntityType], e.Slug)
	}

	resolved := make(map[string]contracts.ResolvedCollectionItem)
	for entityType, slugs := range slugsByType {
		s.fillResolvedBySlug(entityType, slugs, resolved)
	}

	// Walk the original input so each entry lands in exactly one partition
	// and input order is preserved across the response.
	for _, e := range req.Entries {
		if !communitym.IsValidCollectionEntityType(e.EntityType) || e.Slug == "" {
			response.Unresolved = append(response.Unresolved, e)
			continue
		}
		key := fmt.Sprintf("%s:%s", e.EntityType, e.Slug)
		if r, ok := resolved[key]; ok {
			response.Resolved = append(response.Resolved, r)
		} else {
			response.Unresolved = append(response.Unresolved, e)
		}
	}

	return response, nil
}

// scopeToVisibleShows narrows a query over the shows table to the shows a
// collection surface may publish. This file spells that rule here, for a query
// over shows, and in shared.VisibleCollectionItemSQL, for one over
// collection_items; the two must keep the same tier, or the counts stop
// matching the page.
//
// The tier is PUBLIC for every caller, admins included. A collection is a
// shared, linkable, cacheable listing that merely CONTAINS shows: what it names
// must not vary by who is reading it, and every sibling listing in this
// codebase already answers that way (catalog/tag_intersection.go,
// catalog/entity_existence.go, engagement's venue field-note rollup). Threading
// a viewer through these resolver signatures would buy no product behaviour.
//
// A gated show therefore leaves every caller by the SAME door a nonexistent
// show leaves by: absent from the map, absent from the row set, "Unknown" from
// the single-row resolver. There is no distinguishable answer to find.
//
// alias is the shows-table alias the query uses, a literal in calling code:
// "shows" when the table is unaliased.
func (s *CollectionService) scopeToVisibleShows(q *gorm.DB, alias string) *gorm.DB {
	cond, args := shared.VisibleShowPredicateSQL(alias, contracts.ShowViewer{})
	return q.Where(cond, args...)
}

// scopeToVisibleItems applies shared.VisibleCollectionItemSQL to a query over an
// unaliased collection_items.
func (s *CollectionService) scopeToVisibleItems(q *gorm.DB) *gorm.DB {
	cond, args := shared.VisibleCollectionItemSQL("collection_items")
	return q.Where(cond, args...)
}

// fillResolvedBySlug runs the per-entity-type slug-IN query and builds each
// resolved row's metadata. Subtitle + image_url mirror the frontend search
// mapper shape so the preview chip can render identically to a search-result
// row in the AddItemsPicker. Shows skip the subtitle (would need joins
// against headliner + venue + date) — the row still renders with title +
// matched badge, just without a sub-label.
//
// Per-type Find errors are logged and degrade silently: that entity_type's
// slugs land in Unresolved on the caller. Without the log, a transient DB
// failure would surface as "every slug is wrong" copy on the frontend — the
// same failure mode the PSY-725 search-error banner was added to prevent
// for the search path.
func (s *CollectionService) fillResolvedBySlug(entityType string, slugs []string, out map[string]contracts.ResolvedCollectionItem) {
	switch entityType {
	case communitym.CollectionEntityArtist:
		var rows []catalogm.Artist
		if err := s.db.Select("id, name, slug, city, state, image_url").
			Where("slug IN ?", slugs).Find(&rows).Error; err != nil {
			log.Printf("warning: resolve artists by slug failed: %v", err)
			return
		}
		for _, r := range rows {
			if r.Slug == nil {
				continue
			}
			out[fmt.Sprintf("%s:%s", entityType, *r.Slug)] = contracts.ResolvedCollectionItem{
				EntityType: entityType,
				Slug:       *r.Slug,
				EntityID:   r.ID,
				Name:       r.Name,
				Subtitle:   locationSubtitle(derefStr(r.City), derefStr(r.State)),
				ImageURL:   nonEmptyImageURL(r.ImageURL),
			}
		}
	case communitym.CollectionEntityVenue:
		var rows []catalogm.Venue
		if err := s.db.Select("id, name, slug, city, state, image_url").
			Where("slug IN ?", slugs).Find(&rows).Error; err != nil {
			log.Printf("warning: resolve venues by slug failed: %v", err)
			return
		}
		for _, r := range rows {
			if r.Slug == nil {
				continue
			}
			out[fmt.Sprintf("%s:%s", entityType, *r.Slug)] = contracts.ResolvedCollectionItem{
				EntityType: entityType,
				Slug:       *r.Slug,
				EntityID:   r.ID,
				Name:       r.Name,
				Subtitle:   locationSubtitle(r.City, r.State),
				ImageURL:   nonEmptyImageURL(r.ImageURL),
			}
		}
	case communitym.CollectionEntityShow:
		var rows []catalogm.Show
		// A guessed slug does not become a confirmed show here: a gated one
		// falls into the caller's Unresolved partition, exactly where a slug
		// matching no show falls.
		if err := s.scopeToVisibleShows(s.db.Select("id, title, slug, image_url"), "shows").
			Where("slug IN ?", slugs).Find(&rows).Error; err != nil {
			log.Printf("warning: resolve shows by slug failed: %v", err)
			return
		}
		for _, r := range rows {
			if r.Slug == nil {
				continue
			}
			out[fmt.Sprintf("%s:%s", entityType, *r.Slug)] = contracts.ResolvedCollectionItem{
				EntityType: entityType,
				Slug:       *r.Slug,
				EntityID:   r.ID,
				Name:       r.Title,
				ImageURL:   nonEmptyImageURL(r.ImageURL),
			}
		}
	case communitym.CollectionEntityRelease:
		var rows []catalogm.Release
		if err := s.db.Select("id, title, slug, release_type, release_year, cover_art_url").
			Where("slug IN ?", slugs).Find(&rows).Error; err != nil {
			log.Printf("warning: resolve releases by slug failed: %v", err)
			return
		}
		for _, r := range rows {
			if r.Slug == nil {
				continue
			}
			out[fmt.Sprintf("%s:%s", entityType, *r.Slug)] = contracts.ResolvedCollectionItem{
				EntityType: entityType,
				Slug:       *r.Slug,
				EntityID:   r.ID,
				Name:       r.Title,
				Subtitle:   releaseSubtitle(string(r.ReleaseType), r.ReleaseYear),
				ImageURL:   nonEmptyImageURL(r.CoverArtURL),
			}
		}
	case communitym.CollectionEntityLabel:
		var rows []catalogm.Label
		if err := s.db.Select("id, name, slug, city, state, image_url").
			Where("slug IN ?", slugs).Find(&rows).Error; err != nil {
			log.Printf("warning: resolve labels by slug failed: %v", err)
			return
		}
		for _, r := range rows {
			if r.Slug == nil {
				continue
			}
			out[fmt.Sprintf("%s:%s", entityType, *r.Slug)] = contracts.ResolvedCollectionItem{
				EntityType: entityType,
				Slug:       *r.Slug,
				EntityID:   r.ID,
				Name:       r.Name,
				Subtitle:   locationSubtitle(derefStr(r.City), derefStr(r.State)),
				ImageURL:   nonEmptyImageURL(r.ImageURL),
			}
		}
	case communitym.CollectionEntityFestival:
		var rows []catalogm.Festival
		if err := s.db.Select("id, name, slug, city, state, edition_year, flyer_url").
			Where("slug IN ?", slugs).Find(&rows).Error; err != nil {
			log.Printf("warning: resolve festivals by slug failed: %v", err)
			return
		}
		for _, r := range rows {
			out[fmt.Sprintf("%s:%s", entityType, r.Slug)] = contracts.ResolvedCollectionItem{
				EntityType: entityType,
				Slug:       r.Slug,
				EntityID:   r.ID,
				Name:       r.Name,
				Subtitle:   festivalSubtitle(derefStr(r.City), derefStr(r.State), r.EditionYear),
				ImageURL:   nonEmptyImageURL(r.FlyerURL),
			}
		}
	}
}

// locationSubtitle joins city + state into the "Compton, CA" shape that
// EntitySearchResult.subtitle uses on the frontend. Returns nil so the row
// renders without a sub-label when both columns are empty. Takes plain
// strings (not pointers) because catalog models differ: venue.City/State are
// NOT NULL strings, while artist/label/festival use nullable *string —
// callers dereference safely.
func locationSubtitle(city, state string) *string {
	parts := []string{}
	if city != "" {
		parts = append(parts, city)
	}
	if state != "" {
		parts = append(parts, state)
	}
	if len(parts) == 0 {
		return nil
	}
	joined := strings.Join(parts, ", ")
	return &joined
}

// derefStr returns *s when non-nil, else "". Tiny helper so the
// locationSubtitle callers can stay one-liners across the *string columns.
func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// releaseSubtitle mirrors mapRelease in useEntitySearch.ts ("Album · 2015").
// releaseType is the catalog enum stringified; releaseYear may be nil for
// unknown-year rows.
func releaseSubtitle(releaseType string, releaseYear *int) *string {
	parts := []string{}
	if releaseType != "" {
		parts = append(parts, releaseType)
	}
	if releaseYear != nil && *releaseYear != 0 {
		parts = append(parts, strconv.Itoa(*releaseYear))
	}
	if len(parts) == 0 {
		return nil
	}
	joined := strings.Join(parts, " · ")
	return &joined
}

// festivalSubtitle mirrors mapFestival in useEntitySearch.ts
// ("Phoenix, AZ · 2026"). edition_year is non-pointer in the model — 0 means
// "unset" by convention.
func festivalSubtitle(city, state string, editionYear int) *string {
	parts := []string{}
	if city != "" && state != "" {
		parts = append(parts, fmt.Sprintf("%s, %s", city, state))
	}
	if editionYear != 0 {
		parts = append(parts, strconv.Itoa(editionYear))
	}
	if len(parts) == 0 {
		return nil
	}
	joined := strings.Join(parts, " · ")
	return &joined
}

// UpdateItem updates an item's notes in a collection.
//
// The visibility test runs BEFORE the item is loaded and takes no isAdmin term.
// Before the item, because item ids are a global sequence and an item lookup that
// ran first would answer item-not-found for an id in another collection and
// forbidden for one in this collection, which is membership. Without isAdmin,
// because an item response carries the item's entity name, slug and the display
// name of whoever added it, and no collection READ grants an admin any of that.
//
// An item whose show the caller may not see answers as an item that does not
// exist, before the permission check: the response carries its show id and note.
func (s *CollectionService) UpdateItem(slug string, itemID uint, userID uint, isAdmin bool, req *contracts.UpdateCollectionItemRequest) (*contracts.CollectionItemResponse, uint, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return nil, 0, err
	}

	if !collection.IsPublic && collection.CreatorID != userID {
		return nil, 0, apperrors.ErrCollectionNotFound(slug)
	}

	var item communitym.CollectionItem
	err = s.db.Where("id = ? AND collection_id = ?", itemID, collection.ID).First(&item).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, 0, apperrors.ErrCollectionItemNotFound(itemID)
		}
		return nil, 0, fmt.Errorf("failed to get collection item: %w", err)
	}

	hidden, err := s.entityHiddenFrom(contracts.ShowViewer{UserID: userID, IsAdmin: isAdmin}, item.EntityType, item.EntityID)
	if err != nil {
		return nil, 0, err
	}
	if hidden {
		return nil, 0, apperrors.ErrCollectionItemNotFound(itemID)
	}

	// Check permission: collection creator, item adder, or admin
	if collection.CreatorID != userID && !shared.IsSameUser(item.AddedByUserID, userID) && !isAdmin {
		return nil, 0, apperrors.ErrCollectionForbidden(slug)
	}

	// Validate notes length on save (mirrors comment body limit).
	if req.Notes != nil && len(*req.Notes) > contracts.MaxCollectionItemNotesLength {
		return nil, 0, fmt.Errorf("notes exceed maximum length of %d characters", contracts.MaxCollectionItemNotesLength)
	}

	// Update notes
	if req.Notes != nil {
		item.Notes = req.Notes
	}

	if err := s.db.Save(&item).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to update collection item: %w", err)
	}

	// Resolve entity name and slug
	entityName, entitySlug := s.resolveEntityNameAndSlug(item.EntityType, item.EntityID)
	adderID := shared.UserIDOrZero(item.AddedByUserID)
	addedByName := s.batchResolveUserNames([]uint{adderID})[adderID]
	addedByIDs := shared.BatchPublicUserIDs(s.db, []uint{adderID})

	return &contracts.CollectionItemResponse{
		ID:            item.ID,
		EntityType:    item.EntityType,
		EntityID:      item.EntityID,
		EntityName:    entityName,
		EntitySlug:    entitySlug,
		Position:      item.Position,
		AddedByUserID: addedByIDs[adderID],
		AddedByName:   addedByName,
		Notes:         item.Notes,
		NotesHTML:     s.renderNotes(item.Notes),
		CreatedAt:     item.CreatedAt,
	}, collection.ID, nil
}

// RemoveItem removes an item from a collection.
//
// Gated on UpdateItem's terms: before the item lookup, and with no isAdmin term.
// Whoever may remove an item may remove one whose show is hidden from them, since
// the answer carries nothing about it. That needs an item id they already hold:
// neither the collection's page nor GetUserCollectionsContainingEntity gives it
// out while the show is hidden. Everyone else is told the item does not exist.
func (s *CollectionService) RemoveItem(slug string, itemID uint, userID uint, isAdmin bool) (uint, error) {
	if s.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return 0, err
	}

	if !collection.IsPublic && collection.CreatorID != userID {
		return 0, apperrors.ErrCollectionNotFound(slug)
	}

	var item communitym.CollectionItem
	err = s.db.Where("id = ? AND collection_id = ?", itemID, collection.ID).First(&item).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, apperrors.ErrCollectionItemNotFound(itemID)
		}
		return 0, fmt.Errorf("failed to get collection item: %w", err)
	}

	// Check permission: collection creator, item adder, or admin
	if collection.CreatorID != userID && !shared.IsSameUser(item.AddedByUserID, userID) && !isAdmin {
		hidden, err := s.entityHiddenFrom(contracts.ShowViewer{UserID: userID, IsAdmin: isAdmin}, item.EntityType, item.EntityID)
		if err != nil {
			return 0, err
		}
		if hidden {
			return 0, apperrors.ErrCollectionItemNotFound(itemID)
		}
		return 0, apperrors.ErrCollectionForbidden(slug)
	}

	if err := s.db.Delete(&item).Error; err != nil {
		return 0, fmt.Errorf("failed to remove item from collection: %w", err)
	}

	return collection.ID, nil
}

// ReorderItems reorders items in a collection
func (s *CollectionService) ReorderItems(slug string, userID uint, req *contracts.ReorderCollectionItemsRequest) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return err
	}

	// Invisible answers as missing, before the creator test.
	if !collection.IsPublic && collection.CreatorID != userID {
		return apperrors.ErrCollectionNotFound(slug)
	}

	// Only creator can reorder
	if collection.CreatorID != userID {
		return apperrors.ErrCollectionForbidden(slug)
	}

	// Rows are locked in ascending item id, the order the account purge locks
	// them in, so the two cannot deadlock. The sort is stable because an item
	// listed twice takes its last position.
	items := slices.Clone(req.Items)
	slices.SortStableFunc(items, func(a, b contracts.ReorderItem) int {
		return cmp.Compare(a.ItemID, b.ItemID)
	})

	// Update positions in a transaction
	return s.db.Transaction(func(tx *gorm.DB) error {
		for _, item := range items {
			err := tx.Model(&communitym.CollectionItem{}).
				Where("id = ? AND collection_id = ?", item.ItemID, collection.ID).
				Update("position", item.Position).Error
			if err != nil {
				return fmt.Errorf("failed to update item position: %w", err)
			}
		}
		return nil
	})
}

// Subscribe subscribes a user to a collection
func (s *CollectionService) Subscribe(slug string, userID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return err
	}

	// Invisible answers as missing, on the terms GetBySlug states.
	if !collection.IsPublic && collection.CreatorID != userID {
		return apperrors.ErrCollectionNotFound(slug)
	}

	now := time.Now()
	subscriber := &communitym.CollectionSubscriber{
		CollectionID:  collection.ID,
		UserID:        userID,
		LastVisitedAt: &now,
	}

	// ON CONFLICT DO NOTHING — idempotent under concurrent subscribes. A plain
	// FirstOrCreate (SELECT-then-INSERT) lets two simultaneous calls both miss
	// the row and trip the collection_subscribers(collection_id, user_id)
	// primary key. As with the prior FirstOrCreate, an existing subscription's
	// last_visited_at is left untouched on conflict.
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(subscriber).Error; err != nil {
		return fmt.Errorf("failed to subscribe to collection: %w", err)
	}

	return nil
}

// Unsubscribe removes a user's subscription from a collection.
//
// IT ANSWERS SUCCESS WHATEVER THE SLUG NAMES, and deletes by subquery rather
// than resolving the slug first. Resolving it would make this route report
// whether a slug is taken: a slug is derived from the title, so a 404 for an
// unused string beside a success for a private collection's guessable name is an
// existence oracle over exactly the collections the rest of this file hides. The
// polymorphic twin (DELETE /entities/{type}/{id}/subscribe) never resolves the
// entity either, and the two must answer alike.
//
// Quitting is always allowed, so there is nothing a caller learns from the
// success itself: it is the same answer whether a row was there or not. That
// holds for a closed creator's collection too: the caller leaves it, and the
// answer is the one every slug gets.
func (s *CollectionService) Unsubscribe(slug string, userID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	result := s.db.Where(
		"collection_id IN (SELECT id FROM collections WHERE slug = ?) AND user_id = ?",
		slug, userID,
	).Delete(&communitym.CollectionSubscriber{})
	if result.Error != nil {
		return fmt.Errorf("failed to unsubscribe from collection: %w", result.Error)
	}

	return nil
}

// Like records a user's like on the collection. Idempotent — likes are
// composite-PK rows so an INSERT ... ON CONFLICT DO NOTHING is sufficient.
// Returns the post-mutation aggregate count and the caller's like state
// so the handler can return them without a follow-up query.
//
// Visibility: anyone authenticated can like any public collection (or
// their own private collection). Liking a private collection you don't
// own is rejected (404 / 403 mapped at the handler layer). PSY-352.
func (s *CollectionService) Like(slug string, userID uint) (*contracts.CollectionLikeResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return nil, err
	}

	if !collection.IsPublic && collection.CreatorID != userID {
		// Invisible answers as missing, on the terms GetBySlug states.
		return nil, apperrors.ErrCollectionNotFound(slug)
	}

	// Idempotent insert. ON CONFLICT DO NOTHING is the canonical pattern
	// for composite-PK toggles — no transaction needed and no error on
	// re-like.
	if err := s.db.Exec(
		"INSERT INTO collection_likes (user_id, collection_id) VALUES (?, ?) ON CONFLICT DO NOTHING",
		userID, collection.ID,
	).Error; err != nil {
		return nil, fmt.Errorf("failed to like collection: %w", err)
	}

	return s.buildLikeResponse(collection.ID, userID)
}

// Unlike removes a user's like on the collection. Idempotent — DELETE on
// a row that doesn't exist is a no-op.
//
// IT ANSWERS SUCCESS WHATEVER THE SLUG NAMES, on Unsubscribe's terms: it removes
// the caller's OWN like by a slug subquery before it resolves anything, because
// taking back one's own like is always allowed. The answer carries the
// collection's like aggregate only for a collection the caller may be served;
// for any other slug (unused, another user's private collection, a closed
// creator's) it is the empty answer, zero likes and not liked, so those slugs
// answer alike and do the same work.
func (s *CollectionService) Unlike(slug string, userID uint) (*contracts.CollectionLikeResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if err := s.db.Where(
		"user_id = ? AND collection_id IN (SELECT id FROM collections WHERE slug = ?)",
		userID, slug,
	).Delete(&communitym.CollectionLike{}).Error; err != nil {
		return nil, fmt.Errorf("failed to unlike collection: %w", err)
	}

	notServed := &contracts.CollectionLikeResponse{LikeCount: 0, UserLikesThis: false}
	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		if apperrors.IsCollectionNotFound(err) {
			return notServed, nil
		}
		return nil, err
	}
	if !collection.IsPublic && collection.CreatorID != userID {
		return notServed, nil
	}

	return s.buildLikeResponse(collection.ID, userID)
}

// buildLikeResponse loads the post-mutation aggregate count and the caller's
// like state for the given collection. The count counts live accounts, as the
// detail and the listings do.
func (s *CollectionService) buildLikeResponse(collectionID uint, userID uint) (*contracts.CollectionLikeResponse, error) {
	var likeCount int64
	if err := s.db.Model(&communitym.CollectionLike{}).
		Where("collection_id = ?", collectionID).
		Where(authm.LiveAccountExistsSQL("collection_likes.user_id")).
		Count(&likeCount).Error; err != nil {
		return nil, fmt.Errorf("failed to count likes: %w", err)
	}

	userLikes := false
	if userID > 0 {
		var ulCount int64
		s.db.Model(&communitym.CollectionLike{}).
			Where("collection_id = ? AND user_id = ?", collectionID, userID).
			Count(&ulCount)
		userLikes = ulCount > 0
	}

	return &contracts.CollectionLikeResponse{
		LikeCount:     int(likeCount),
		UserLikesThis: userLikes,
	}, nil
}

// MarkVisited updates the last_visited_at timestamp for a subscriber.
//
// IT ANSWERS THE SAME WHATEVER THE SLUG NAMES, on Unsubscribe's reasoning and by
// the same subquery: it writes only to the caller's OWN subscription row, so
// resolving the slug first would buy nothing and would report whether a
// guessable slug is taken. A closed creator's collection is no exception: the
// write reaches only the caller's own row and the answer is every slug's.
func (s *CollectionService) MarkVisited(slug string, userID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	now := time.Now()
	result := s.db.Model(&communitym.CollectionSubscriber{}).
		Where("collection_id IN (SELECT id FROM collections WHERE slug = ?) AND user_id = ?", slug, userID).
		Update("last_visited_at", now)
	if result.Error != nil {
		return fmt.Errorf("failed to mark collection visited: %w", result.Error)
	}

	return nil
}

// GetStats retrieves statistics for a collection, as viewerID may see it.
//
// The counts ARE the collection's activity: how many items it holds, how many
// people watch it, how many have contributed. A private collection answers the
// not-found error a slug nobody has used gets, so the pair is one response, and
// so does a collection whose creator is closed. The people counts count live
// accounts only; the item counts count the items the page shows.
func (s *CollectionService) GetStats(slug string, viewerID uint) (*contracts.CollectionStatsResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return nil, err
	}

	if !shared.CollectionVisibleTo(s.db, collection.ID, contracts.ShowViewer{UserID: viewerID}) {
		return nil, apperrors.ErrCollectionNotFound(slug)
	}

	collectionIDs := []uint{collection.ID}
	entityTypeCounts := s.batchEntityTypeCounts(collectionIDs)[collection.ID]
	if entityTypeCounts == nil {
		entityTypeCounts = map[string]int{}
	}

	return &contracts.CollectionStatsResponse{
		ItemCount:        s.batchCountItems(collectionIDs)[collection.ID],
		SubscriberCount:  s.batchCountSubscribers(collectionIDs)[collection.ID],
		ContributorCount: s.batchCountContributors(collectionIDs)[collection.ID],
		EntityTypeCounts: entityTypeCounts,
	}, nil
}

// GetUserCollections retrieves collections created by or subscribed to by a user
func (s *CollectionService) GetUserCollections(userID uint, search string, limit, offset int) ([]*contracts.CollectionListResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	if limit <= 0 {
		limit = 20
	}

	// Get collection IDs the user created or is subscribed to
	subQuery := s.db.Model(&communitym.CollectionSubscriber{}).
		Select("collection_id").
		Where("user_id = ?", userID)

	// A SUBSCRIPTION IS NOT A GRANT. Subscribing is allowed while a collection
	// is public and the row survives the creator turning it private, so the
	// subscribed branch has to carry the detail route's rule or this listing
	// serves the title, description, cover, counts and per-viewer activity of a
	// collection GET /collections/{slug} refuses the same caller.
	//
	// ANDed as a separate condition rather than folded into the OR above: the
	// creator branch of the visibility predicate already re-admits the caller's
	// own private collections, so scope and visibility stay two readable terms
	// instead of one expression that has to be parenthesised correctly.
	//
	// The same holds for a subscribed collection whose creator is closed: the
	// detail route refuses it, so the library does not carry it.
	served, servedArgs := shared.ServedCollectionPredicateSQL("collections", contracts.ShowViewer{UserID: userID})
	query := s.db.Model(&communitym.Collection{}).
		Where("creator_id = ? OR id IN (?)", userID, subQuery).
		Where(served, servedArgs...)

	// PSY-580: Yours tab now honours the search box. Reuse the public-browse
	// field expansion (title / description / item notes / tag name+aliases —
	// PSY-355) so the search behaviour is identical regardless of which tab
	// the user is on. Whitespace-only queries short-circuit at the handler
	// boundary; the trim here is defensive for direct service callers.
	searchTerm := strings.TrimSpace(search)
	if searchTerm != "" {
		query = applyCollectionSearchWhere(query, searchTerm)
	}

	// Count total
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count user collections: %w", err)
	}

	// PSY-580: when search is active, lead with the same tier rank used by
	// the public browse path (title > description > notes > tag, then
	// updated_at DESC). No-search path keeps the long-standing
	// updated_at DESC ordering that the library tab expects.
	var collections []communitym.Collection
	if searchTerm != "" {
		query = applySearchRelevanceOrder(query, shared.LikePattern(searchTerm)).Limit(limit).Offset(offset)
	} else {
		query = query.Order("updated_at DESC").Limit(limit).Offset(offset)
	}
	if err := query.Find(&collections).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to get user collections: %w", err)
	}

	if len(collections) == 0 {
		return []*contracts.CollectionListResponse{}, total, nil
	}

	// Batch-load counts and creator names
	collectionIDs := make([]uint, len(collections))
	creatorIDs := make([]uint, 0)
	creatorIDSet := make(map[uint]bool)
	for i, c := range collections {
		collectionIDs[i] = c.ID
		if !creatorIDSet[c.CreatorID] {
			creatorIDs = append(creatorIDs, c.CreatorID)
			creatorIDSet[c.CreatorID] = true
		}
	}

	itemCounts := s.batchCountItems(collectionIDs)
	subscriberCounts := s.batchCountSubscribers(collectionIDs)
	contributorCounts := s.batchCountContributors(collectionIDs)
	forkCounts := s.batchCountForks(collectionIDs)
	entityTypeCounts := s.batchEntityTypeCounts(collectionIDs)
	creatorNames := s.batchResolveUserNames(creatorIDs)
	creatorUsernames := s.batchResolveUserUsernames(creatorIDs)
	// PSY-350: per-(user, collection) "new since last visit" counts so the
	// library tab can render a "N new" badge per subscribed collection.
	newCounts := s.batchCountNewSinceLastVisit(userID, collectionIDs)
	// PSY-352: like aggregates and viewer's own like state.
	likeCounts := s.batchCountLikes(collectionIDs)
	userLikes := s.batchCheckUserLikes(userID, collectionIDs)
	// PSY-354: tag chips on library cards.
	tagsByCollection := s.batchListCollectionTagSummaries(collectionIDs)
	// The fork source, fenced against the caller. userID IS the viewer on this
	// self-scoped listing. See batchVisibleForkSources.
	forkSources := s.batchVisibleForkSources(collections, contracts.ShowViewer{UserID: userID})

	responses := make([]*contracts.CollectionListResponse, len(collections))
	for i, c := range collections {
		tags := tagsByCollection[c.ID]
		if tags == nil {
			tags = []contracts.TagSummary{}
		}
		responses[i] = &contracts.CollectionListResponse{
			ID:                     c.ID,
			Title:                  c.Title,
			Slug:                   c.Slug,
			Description:            c.Description,
			DescriptionHTML:        s.renderMarkdown(c.Description),
			CreatorID:              c.CreatorID,
			CreatorName:            creatorNames[c.CreatorID],
			CreatorUsername:        creatorUsernames[c.CreatorID],
			Collaborative:          c.Collaborative,
			CoverImageURL:          c.CoverImageURL,
			IsPublic:               c.IsPublic,
			IsFeatured:             c.IsFeatured,
			DisplayMode:            c.DisplayMode,
			ItemCount:              itemCounts[c.ID],
			SubscriberCount:        subscriberCounts[c.ID],
			ContributorCount:       contributorCounts[c.ID],
			ForksCount:             forkCounts[c.ID],
			ForkedFromCollectionID: forkSources[c.ID],
			// The fork STATUS of the caller's own collections, which the fenced
			// id above cannot answer: it is absent both for an original and for a
			// fork of a source the caller may not see. The per-tier create cap
			// partitions on exactly this, so a client counting originals off the
			// id counts the second case as the first. Rows the caller did not
			// create leave it false: see the contract field.
			IsFork:            c.CreatorID == userID && c.ForkedFromCollectionID != nil,
			EntityTypeCounts:  entityTypeCounts[c.ID],
			NewSinceLastVisit: newCounts[c.ID],
			LikeCount:         likeCounts[c.ID],
			UserLikesThis:     userLikes[c.ID],
			Tags:              tags,
			CreatedAt:         c.CreatedAt,
			UpdatedAt:         c.UpdatedAt,
		}
	}

	return responses, total, nil
}

// GetUserCollectionsContainingEntity returns the user's editable collections
// (creator OR collaborative-and-subscribed) that already contain the supplied
// entity, each paired with the collection_item id. PSY-359 — backs the
// multi-select Add-to-Collection popover's pre-check; PSY-829 added the item
// id so the popover's uncheck→remove affordance can DELETE by item id without
// a second round-trip.
//
// One indexed lookup for the memberships. The UNIQUE(collection_id,
// entity_type, entity_id) constraint guarantees one row per collection, so no
// Distinct is needed. Caller scopes the result to the candidate collections
// shown in the popover by intersecting with the user's own collection list
// (already cached). Returns an empty slice for an unauthenticated caller
// (userID == 0) — not an error.
func (s *CollectionService) GetUserCollectionsContainingEntity(userID uint, entityType string, entityID uint) ([]contracts.ContainingCollectionItem, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if userID == 0 {
		return []contracts.ContainingCollectionItem{}, nil
	}

	// A show the caller may not see is in no collection, the answer a show that
	// does not exist gets. The caller's subscriptions are in scope here, so an
	// item may be somebody else's. The cost is that an owner cannot find such an
	// item in their own collection until the show is visible to them again.
	viewer, err := s.callerViewer(userID)
	if err != nil {
		return nil, err
	}
	hidden, err := s.entityHiddenFrom(viewer, entityType, entityID)
	if err != nil {
		return nil, err
	}
	if hidden {
		return []contracts.ContainingCollectionItem{}, nil
	}

	// Mirror GetUserCollections's scope: collections the user CREATED or
	// is SUBSCRIBED to, and the same visibility rule on top. The subscribed
	// branch reaches a collection the caller did not create, so without the rule
	// this confirms the membership of a private collection somebody subscribed to
	// while it was public.
	subQuery := s.db.Model(&communitym.CollectionSubscriber{}).
		Select("collection_id").
		Where("user_id = ?", userID)

	served, servedArgs := shared.ServedCollectionPredicateSQL("collections", contracts.ShowViewer{UserID: userID})
	items := []contracts.ContainingCollectionItem{}
	err = s.db.Model(&communitym.CollectionItem{}).
		Select("collection_items.collection_id AS collection_id, collection_items.id AS item_id").
		Joins("JOIN collections ON collections.id = collection_items.collection_id").
		Where("collection_items.entity_type = ? AND collection_items.entity_id = ?", entityType, entityID).
		Where("collections.creator_id = ? OR collections.id IN (?)", userID, subQuery).
		Where(served, servedArgs...).
		Scan(&items).Error
	if err != nil {
		return nil, fmt.Errorf("failed to look up containing collections: %w", err)
	}
	// Guarantee a non-nil slice so the handler serializes `[]`, not `null`
	// (the frontend tolerates both, but the contract is "empty slice"). Kept
	// explicit rather than relying on GORM's zero-row Scan behavior.
	if items == nil {
		items = []contracts.ContainingCollectionItem{}
	}
	return items, nil
}

// GetEntityCollections returns collections that contain the given entity.
// Privacy filter: public collections are visible to everyone; private
// collections are surfaced only when the viewer is the creator (the owner
// already has full visibility into their own private content). Pass
// viewerID == 0 for anonymous callers — only public collections will
// match. PSY-583.
//
// The creator's account decides it too (shared.CollectionCreatorIsListedSQL):
// no collection of a closed creator is listed, and none of a private-profile
// creator unless the viewer is that creator.
func (s *CollectionService) GetEntityCollections(entityType string, entityID uint, viewerID uint, limit int) ([]*contracts.CollectionListResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if limit <= 0 {
		limit = 10
	}

	// Find collection IDs that contain this entity, on the shared spelling of the
	// detail route's rule rather than a hand-written copy of it: public to
	// everyone, plus the viewer's own when viewerID > 0.
	viewer := contracts.ShowViewer{UserID: viewerID}
	visibility, visibilityArgs := shared.VisibleCollectionPredicateSQL("collections", viewer)
	creatorListed, creatorListedArgs := shared.CollectionCreatorIsListedSQL("collections", viewer)

	var collectionIDs []uint
	err := s.db.Model(&communitym.CollectionItem{}).
		Select("DISTINCT collection_items.collection_id").
		Joins("JOIN collections ON collections.id = collection_items.collection_id").
		Where("collection_items.entity_type = ? AND collection_items.entity_id = ?", entityType, entityID).
		Where(visibility, visibilityArgs...).
		Where(creatorListed, creatorListedArgs...).
		Limit(limit).
		Pluck("collection_items.collection_id", &collectionIDs).Error
	if err != nil {
		return nil, fmt.Errorf("failed to find entity collections: %w", err)
	}

	if len(collectionIDs) == 0 {
		return []*contracts.CollectionListResponse{}, nil
	}

	var collections []communitym.Collection
	if err := s.db.Where("id IN ?", collectionIDs).Order("updated_at DESC").Find(&collections).Error; err != nil {
		return nil, fmt.Errorf("failed to load entity collections: %w", err)
	}

	// Batch-load counts and creator names
	creatorIDs := make([]uint, 0)
	creatorIDSet := make(map[uint]bool)
	for _, c := range collections {
		if !creatorIDSet[c.CreatorID] {
			creatorIDs = append(creatorIDs, c.CreatorID)
			creatorIDSet[c.CreatorID] = true
		}
	}

	itemCounts := s.batchCountItems(collectionIDs)
	subscriberCounts := s.batchCountSubscribers(collectionIDs)
	contributorCounts := s.batchCountContributors(collectionIDs)
	forkCounts := s.batchCountForks(collectionIDs)
	entityTypeCounts := s.batchEntityTypeCounts(collectionIDs)
	creatorNames := s.batchResolveUserNames(creatorIDs)
	creatorUsernames := s.batchResolveUserUsernames(creatorIDs)
	// PSY-352: like aggregate. UserLikesThis is intentionally left false
	// on this surface — the entity-backlinks card doesn't render a like
	// state, so we skip the per-viewer batchCheckUserLikes round-trip.
	// Clients that need it should use the detail endpoint.
	likeCounts := s.batchCountLikes(collectionIDs)
	// PSY-354: tag chips on entity-collection cards.
	tagsByCollection := s.batchListCollectionTagSummaries(collectionIDs)
	// The fork source, fenced against the caller. See batchVisibleForkSources.
	forkSources := s.batchVisibleForkSources(collections, contracts.ShowViewer{UserID: viewerID})

	responses := make([]*contracts.CollectionListResponse, len(collections))
	for i, c := range collections {
		tags := tagsByCollection[c.ID]
		if tags == nil {
			tags = []contracts.TagSummary{}
		}
		responses[i] = &contracts.CollectionListResponse{
			ID:                     c.ID,
			Title:                  c.Title,
			Slug:                   c.Slug,
			Description:            c.Description,
			DescriptionHTML:        s.renderMarkdown(c.Description),
			CreatorID:              c.CreatorID,
			CreatorName:            creatorNames[c.CreatorID],
			CreatorUsername:        creatorUsernames[c.CreatorID],
			Collaborative:          c.Collaborative,
			CoverImageURL:          c.CoverImageURL,
			IsPublic:               c.IsPublic,
			IsFeatured:             c.IsFeatured,
			DisplayMode:            c.DisplayMode,
			ItemCount:              itemCounts[c.ID],
			SubscriberCount:        subscriberCounts[c.ID],
			ContributorCount:       contributorCounts[c.ID],
			ForksCount:             forkCounts[c.ID],
			ForkedFromCollectionID: forkSources[c.ID],
			EntityTypeCounts:       entityTypeCounts[c.ID],
			LikeCount:              likeCounts[c.ID],
			Tags:                   tags,
			CreatedAt:              c.CreatedAt,
			UpdatedAt:              c.UpdatedAt,
		}
	}

	return responses, nil
}

// GetUserPublicCollections returns public collections created by a specific
// user. It applies no profile-visibility gate: a caller serving a per-user list
// to a viewer applies the private-profile gate first, as
// GetUserPublicCollectionsByUsername does.
func (s *CollectionService) GetUserPublicCollections(userID uint, limit, offset int) ([]*contracts.CollectionListResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	if limit <= 0 {
		limit = 20
	}

	query := s.db.Model(&communitym.Collection{}).
		Where("creator_id = ? AND is_public = ?", userID, true)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count user public collections: %w", err)
	}

	var collections []communitym.Collection
	if err := query.Order("updated_at DESC").Limit(limit).Offset(offset).Find(&collections).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to get user public collections: %w", err)
	}

	if len(collections) == 0 {
		return []*contracts.CollectionListResponse{}, total, nil
	}

	collectionIDs := make([]uint, len(collections))
	creatorIDs := make([]uint, 0)
	creatorIDSet := make(map[uint]bool)
	for i, c := range collections {
		collectionIDs[i] = c.ID
		if !creatorIDSet[c.CreatorID] {
			creatorIDs = append(creatorIDs, c.CreatorID)
			creatorIDSet[c.CreatorID] = true
		}
	}

	itemCounts := s.batchCountItems(collectionIDs)
	subscriberCounts := s.batchCountSubscribers(collectionIDs)
	contributorCounts := s.batchCountContributors(collectionIDs)
	forkCounts := s.batchCountForks(collectionIDs)
	entityTypeCounts := s.batchEntityTypeCounts(collectionIDs)
	creatorNames := s.batchResolveUserNames(creatorIDs)
	creatorUsernames := s.batchResolveUserUsernames(creatorIDs)
	// PSY-352: like aggregate; viewer ID is not threaded through this call,
	// so UserLikesThis is left false here.
	likeCounts := s.batchCountLikes(collectionIDs)
	// PSY-354: tag chips on profile-page cards.
	tagsByCollection := s.batchListCollectionTagSummaries(collectionIDs)
	// The fork source, fenced at the PUBLIC TIER, because no viewer is threaded
	// through this call, the same reason UserLikesThis is left false above. The
	// profile page therefore drops a fork source that is private EVEN FOR its own
	// creator reading their own profile, which is the safe direction of that
	// limitation: it withholds an id somebody already has rather than publishing
	// one they do not.
	forkSources := s.batchVisibleForkSources(collections, contracts.ShowViewer{})

	responses := make([]*contracts.CollectionListResponse, len(collections))
	for i, c := range collections {
		tags := tagsByCollection[c.ID]
		if tags == nil {
			tags = []contracts.TagSummary{}
		}
		responses[i] = &contracts.CollectionListResponse{
			ID:                     c.ID,
			Title:                  c.Title,
			Slug:                   c.Slug,
			Description:            c.Description,
			DescriptionHTML:        s.renderMarkdown(c.Description),
			CreatorID:              c.CreatorID,
			CreatorName:            creatorNames[c.CreatorID],
			CreatorUsername:        creatorUsernames[c.CreatorID],
			Collaborative:          c.Collaborative,
			CoverImageURL:          c.CoverImageURL,
			IsPublic:               c.IsPublic,
			IsFeatured:             c.IsFeatured,
			DisplayMode:            c.DisplayMode,
			ItemCount:              itemCounts[c.ID],
			SubscriberCount:        subscriberCounts[c.ID],
			ContributorCount:       contributorCounts[c.ID],
			ForksCount:             forkCounts[c.ID],
			ForkedFromCollectionID: forkSources[c.ID],
			EntityTypeCounts:       entityTypeCounts[c.ID],
			LikeCount:              likeCounts[c.ID],
			Tags:                   tags,
			CreatedAt:              c.CreatedAt,
			UpdatedAt:              c.UpdatedAt,
		}
	}

	return responses, total, nil
}

// GetUserPublicCollectionsByUsername returns public collections by username
// lookup. A username shared.LiveUserByUsername does not find returns an empty
// page, so this method answers a deactivated or soft-deleted account exactly as
// it answers an unknown username. A private profile answers that same empty
// page to every viewer but its owner, the gate GetPublicProfile applies; the
// collections stay reachable by their own slugs. A failed lookup returns its
// error, so a database failure is never served as an empty page.
func (s *CollectionService) GetUserPublicCollectionsByUsername(username string, viewer contracts.ShowViewer, limit, offset int) ([]*contracts.CollectionListResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	user, err := shared.LiveUserByUsername(s.db, username)
	if err != nil {
		return nil, 0, fmt.Errorf("look up user by username: %w", err)
	}
	if user == nil {
		return []*contracts.CollectionListResponse{}, 0, nil
	}

	if user.ProfileHiddenFrom(viewer.UserID) {
		return []*contracts.CollectionListResponse{}, 0, nil
	}

	return s.GetUserPublicCollections(user.ID, limit, offset)
}

// SetFeatured sets or unsets the featured flag on a collection (PSY-1500).
//
// The write is transactional so the denormalised collections.is_featured
// boolean and the collection_feature_runs journal can never drift: featuring
// flips the boolean true AND opens a run; unfeaturing flips it false AND closes
// the open run. Both directions are idempotent — featuring an
// already-featured collection is a no-op (the partial unique index forbids a
// second open run), and unfeaturing an unfeatured one closes nothing.
// Re-featuring a previously-featured collection opens a NEW run, so each stint
// is retained as its own row and the archive keeps full history.
//
// actorID is the admin performing the action, recorded as featured_by /
// unfeatured_by; pass 0 for an unknown/system actor (stored as NULL).
func (s *CollectionService) SetFeatured(slug string, featured bool, actorID uint) (uint, error) {
	if s.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}

	// FEATURING takes the live-creator load, so a closed creator's collection
	// answers as an unused slug and no run is opened. UN-FEATURING loads without
	// it, so an admin can still close the open run of a collection whose
	// creator closed after it was featured; it publishes nothing.
	var collection *communitym.Collection
	var err error
	if featured {
		collection, err = s.loadLiveCreatorCollectionBySlug(slug)
	} else {
		collection, err = s.loadAnyCollectionBySlug(slug)
	}
	if err != nil {
		return 0, err
	}

	// NO VISIBILITY TEST, and this is the third admin write that reaches a private
	// collection. It publishes nothing: the response is empty, and both
	// charts_featured_collection.go surfaces carry only what a public-tier
	// listing may (shared.PublicListedCollectionSQL), so a featured private
	// collection appears nowhere until its creator publishes it.
	// What an admin gets is a 200 where an unused slug gets a 404, which is a
	// slug-existence oracle bounded to the admin group. Recorded here and in
	// services/shared/collection_visibility.go rather than closed, because
	// whether an admin may pre-feature an unpublished collection is a product
	// question and the suite currently encodes that they may.
	var actor *uint
	if actorID != 0 {
		actor = &actorID
	}

	if err := s.db.Transaction(func(tx *gorm.DB) error {
		// Explicit single-column update — GORM's skip-zero-value-on-Create
		// bool gotcha does not apply to a named Update, so `false` persists.
		if err := tx.Model(collection).Update("is_featured", featured).Error; err != nil {
			return fmt.Errorf("failed to update featured status: %w", err)
		}

		if featured {
			// Idempotent: only open a run when there is no open one already.
			var openCount int64
			if err := tx.Model(&communitym.CollectionFeatureRun{}).
				Where("collection_id = ? AND unfeatured_at IS NULL", collection.ID).
				Count(&openCount).Error; err != nil {
				return fmt.Errorf("failed to count open feature runs: %w", err)
			}
			if openCount > 0 {
				return nil
			}
			run := &communitym.CollectionFeatureRun{
				CollectionID: collection.ID,
				FeaturedAt:   time.Now().UTC(),
				FeaturedBy:   actor,
			}
			if err := tx.Create(run).Error; err != nil {
				return fmt.Errorf("failed to open feature run: %w", err)
			}
			return nil
		}

		// Unfeature: close the open run (if any). Named-column Updates avoid
		// the bool/zero-value gotcha and touch only the open row.
		if err := tx.Model(&communitym.CollectionFeatureRun{}).
			Where("collection_id = ? AND unfeatured_at IS NULL", collection.ID).
			Updates(map[string]interface{}{
				"unfeatured_at": time.Now().UTC(),
				"unfeatured_by": actor,
			}).Error; err != nil {
			return fmt.Errorf("failed to close feature run: %w", err)
		}
		return nil
	}); err != nil {
		return 0, err
	}

	return collection.ID, nil
}

// ============================================================================
// Helper methods
// ============================================================================

// resolveUserUsername loads a user by ID and delegates to
// shared.ResolveUserUsername. Returns nil when the lookup fails so the
// caller can render the byline unlinked.
func (s *CollectionService) resolveUserUsername(userID uint) *string {
	var user authm.User
	if err := s.db.Select("id, username, is_active, deleted_at").First(&user, userID).Error; err != nil {
		return nil
	}
	return shared.ResolveUserUsername(&user)
}

// batchResolveUserUsernames resolves usernames for multiple user IDs in a
// single query. Returns an empty (non-nil) map on DB error so callers can
// index without a nil-check guard.
func (s *CollectionService) batchResolveUserUsernames(userIDs []uint) map[uint]*string {
	result, err := shared.BatchResolveUserUsernames(s.db, userIDs)
	if err != nil {
		return make(map[uint]*string)
	}
	return result
}

// resolveUserName loads a user by ID and delegates to the PUBLIC resolution
// chain. Falls back to "Anonymous" when the lookup fails.
//
// Public, not canonical (PSY-1940): a collection's curator byline and its
// per-item "added by" credit are served to anonymous callers on every public
// collection, and the canonical chain's last-resort tier would publish the
// local part of the curator's email address. "Anonymous" is the terminal here
// rather than an omission because these slots are structural — a collection
// card has a curator line whether or not we can name the person.
//
// The Select drops `email` to match: the tier is disabled by policy above, and
// not loading the column means an address cannot reach a response even if that
// policy were later loosened. Every OTHER chain column must stay listed, and so
// must is_active and deleted_at, which decide whether the account is closed.
func (s *CollectionService) resolveUserName(userID uint) string {
	var user authm.User
	if err := s.db.Select("id, username, display_name, first_name, last_name, is_active, deleted_at").First(&user, userID).Error; err != nil {
		return "Anonymous"
	}
	return shared.ResolvePublicUserName(&user)
}

// batchResolveUserNames resolves display names for multiple user IDs in a
// single query, under the same public rule as resolveUserName. Returns an empty
// (non-nil) map on DB error so callers can index without a nil-check guard.
func (s *CollectionService) batchResolveUserNames(userIDs []uint) map[uint]string {
	result, err := shared.BatchResolvePublicUserNames(s.db, userIDs)
	if err != nil {
		return make(map[uint]string)
	}
	return result
}

// resolveEntityNameAndSlug resolves the name and slug for a single entity
func (s *CollectionService) resolveEntityNameAndSlug(entityType string, entityID uint) (string, string) {
	switch entityType {
	case communitym.CollectionEntityArtist:
		var artist catalogm.Artist
		if err := s.db.Select("id, name, slug").First(&artist, entityID).Error; err == nil {
			slug := ""
			if artist.Slug != nil {
				slug = *artist.Slug
			}
			return artist.Name, slug
		}
	case communitym.CollectionEntityVenue:
		var venue catalogm.Venue
		if err := s.db.Select("id, name, slug").First(&venue, entityID).Error; err == nil {
			slug := ""
			if venue.Slug != nil {
				slug = *venue.Slug
			}
			return venue.Name, slug
		}
	case communitym.CollectionEntityShow:
		var show catalogm.Show
		// A gated show misses here and falls through to the trailing
		// ("Unknown", "") every other unresolvable entity id returns.
		if err := s.scopeToVisibleShows(s.db.Select("id, title, slug"), "shows").
			First(&show, entityID).Error; err == nil {
			slug := ""
			if show.Slug != nil {
				slug = *show.Slug
			} else {
				slug = strconv.FormatUint(uint64(show.ID), 10)
			}
			return show.Title, slug
		}
	case communitym.CollectionEntityRelease:
		var release catalogm.Release
		if err := s.db.Select("id, title, slug").First(&release, entityID).Error; err == nil {
			slug := ""
			if release.Slug != nil {
				slug = *release.Slug
			}
			return release.Title, slug
		}
	case communitym.CollectionEntityLabel:
		var label catalogm.Label
		if err := s.db.Select("id, name, slug").First(&label, entityID).Error; err == nil {
			slug := ""
			if label.Slug != nil {
				slug = *label.Slug
			}
			return label.Name, slug
		}
	case communitym.CollectionEntityFestival:
		var festival catalogm.Festival
		if err := s.db.Select("id, name, slug").First(&festival, entityID).Error; err == nil {
			return festival.Name, festival.Slug
		}
	}
	return "Unknown", ""
}

// buildItemResponses converts model items to response items with resolved entity names
func (s *CollectionService) buildItemResponses(items []communitym.CollectionItem) []contracts.CollectionItemResponse {
	if len(items) == 0 {
		return []contracts.CollectionItemResponse{}
	}

	// Group entity IDs by type for batch resolution
	entityIDsByType := make(map[string][]uint)
	userIDs := make([]uint, 0)
	userIDSet := make(map[uint]bool)

	for _, item := range items {
		entityIDsByType[item.EntityType] = append(entityIDsByType[item.EntityType], item.EntityID)
		if adderID := shared.UserIDOrZero(item.AddedByUserID); !userIDSet[adderID] {
			userIDs = append(userIDs, adderID)
			userIDSet[adderID] = true
		}
	}

	// Batch-resolve entity names, slugs, and images. Images are returned as a
	// separate map (rather than folded into the names/slugs tuple) because
	// only release + festival populate it today, and a separate map keeps the
	// nil-vs-empty distinction clean per row (PSY-360).
	entityNames, entitySlugs, entityImages := s.batchResolveEntityNames(entityIDsByType)

	// Batch-resolve user names
	userNames := s.batchResolveUserNames(userIDs)
	publicUserIDs := shared.BatchPublicUserIDs(s.db, userIDs)

	// Build responses.
	//
	// A SHOW the resolver did not name is dropped, not emitted nameless
	// (PSY-1939). batchResolveEntityNames omits a gated show for the same reason
	// it omits one that no longer exists, and emitting the row anyway would
	// publish the id — which is the whole of what an enumeration oracle needs —
	// and mark it, because a blank name beside a real id says "a show is here and
	// you may not see it". A dropped row says nothing, which is what a
	// nonexistent show says too.
	//
	// Only shows are dropped. The other entity types have no read-time
	// visibility rule, so an unresolved one is a genuinely missing row and the
	// existing nameless-card behaviour for them is unchanged.
	responses := make([]contracts.CollectionItemResponse, 0, len(items))
	for _, item := range items {
		key := fmt.Sprintf("%s:%d", item.EntityType, item.EntityID)
		if item.EntityType == communitym.CollectionEntityShow {
			if _, named := entityNames[key]; !named {
				continue
			}
		}
		responses = append(responses, contracts.CollectionItemResponse{
			ID:            item.ID,
			EntityType:    item.EntityType,
			EntityID:      item.EntityID,
			EntityName:    entityNames[key],
			EntitySlug:    entitySlugs[key],
			ImageURL:      entityImages[key],
			Position:      item.Position,
			AddedByUserID: publicUserIDs[shared.UserIDOrZero(item.AddedByUserID)],
			AddedByName:   userNames[shared.UserIDOrZero(item.AddedByUserID)],
			Notes:         item.Notes,
			NotesHTML:     s.renderNotes(item.Notes),
			CreatedAt:     item.CreatedAt,
		})
	}

	return responses
}

// batchResolveEntityNames resolves names, slugs, and image URLs for groups of
// entities by type. Each entity table stores its image in a column whose name
// matches the entity's domain language: release.cover_art_url, festival.flyer_url,
// and artist/venue/show/label.image_url (PSY-521). The batch resolver
// normalizes them all into the same `images` map for the collection grid.
func (s *CollectionService) batchResolveEntityNames(entityIDsByType map[string][]uint) (map[string]string, map[string]string, map[string]*string) {
	names := make(map[string]string)
	slugs := make(map[string]string)
	images := make(map[string]*string)

	for entityType, ids := range entityIDsByType {
		if len(ids) == 0 {
			continue
		}

		switch entityType {
		case communitym.CollectionEntityArtist:
			var artists []catalogm.Artist
			s.db.Select("id, name, slug, image_url").Where("id IN ?", ids).Find(&artists)
			for _, a := range artists {
				key := fmt.Sprintf("%s:%d", entityType, a.ID)
				names[key] = a.Name
				if a.Slug != nil {
					slugs[key] = *a.Slug
				}
				images[key] = nonEmptyImageURL(a.ImageURL)
			}

		case communitym.CollectionEntityVenue:
			var venues []catalogm.Venue
			s.db.Select("id, name, slug, image_url").Where("id IN ?", ids).Find(&venues)
			for _, v := range venues {
				key := fmt.Sprintf("%s:%d", entityType, v.ID)
				names[key] = v.Name
				if v.Slug != nil {
					slugs[key] = *v.Slug
				}
				images[key] = nonEmptyImageURL(v.ImageURL)
			}

		case communitym.CollectionEntityShow:
			var shows []catalogm.Show
			// A collection that contains a gated show does not publish its
			// title or slug: the key is simply absent from the maps, the same
			// as for an id no show row carries.
			s.scopeToVisibleShows(s.db.Select("id, title, slug, image_url"), "shows").
				Where("id IN ?", ids).Find(&shows)
			for _, sh := range shows {
				key := fmt.Sprintf("%s:%d", entityType, sh.ID)
				names[key] = sh.Title
				if sh.Slug != nil {
					slugs[key] = *sh.Slug
				} else {
					slugs[key] = strconv.FormatUint(uint64(sh.ID), 10)
				}
				images[key] = nonEmptyImageURL(sh.ImageURL)
			}

		case communitym.CollectionEntityRelease:
			var releases []catalogm.Release
			s.db.Select("id, title, slug, cover_art_url").Where("id IN ?", ids).Find(&releases)
			for _, r := range releases {
				key := fmt.Sprintf("%s:%d", entityType, r.ID)
				names[key] = r.Title
				if r.Slug != nil {
					slugs[key] = *r.Slug
				}
				images[key] = nonEmptyImageURL(r.CoverArtURL)
			}

		case communitym.CollectionEntityLabel:
			var labels []catalogm.Label
			s.db.Select("id, name, slug, image_url").Where("id IN ?", ids).Find(&labels)
			for _, l := range labels {
				key := fmt.Sprintf("%s:%d", entityType, l.ID)
				names[key] = l.Name
				if l.Slug != nil {
					slugs[key] = *l.Slug
				}
				images[key] = nonEmptyImageURL(l.ImageURL)
			}

		case communitym.CollectionEntityFestival:
			var festivals []catalogm.Festival
			s.db.Select("id, name, slug, flyer_url").Where("id IN ?", ids).Find(&festivals)
			for _, f := range festivals {
				key := fmt.Sprintf("%s:%d", entityType, f.ID)
				names[key] = f.Name
				slugs[key] = f.Slug
				images[key] = nonEmptyImageURL(f.FlyerURL)
			}
		}
	}

	return names, slugs, images
}

// nonEmptyImageURL normalizes an entity's nullable image column. Returns nil
// when the source is nil OR when the stored value is whitespace-only — both
// cases mean "no image" to the frontend grid (PSY-360). Without this, an
// empty string would render an `<img src="">` tag in the browser, which most
// browsers turn into a broken-image icon.
func nonEmptyImageURL(src *string) *string {
	if src == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*src)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// batchCountItems returns counts of the visible items per collection ID
func (s *CollectionService) batchCountItems(collectionIDs []uint) map[uint]int {
	counts := make(map[uint]int)
	if len(collectionIDs) == 0 {
		return counts
	}

	type CountResult struct {
		CollectionID uint
		Count        int
	}
	var results []CountResult
	s.scopeToVisibleItems(s.db.Model(&communitym.CollectionItem{})).
		Select("collection_id, COUNT(*) as count").
		Where("collection_id IN ?", collectionIDs).
		Group("collection_id").
		Find(&results)

	for _, r := range results {
		counts[r.CollectionID] = r.Count
	}
	return counts
}

// batchEntityTypeCounts returns a breakdown of visible item counts by entity type per collection ID.
// Used to surface entity type badges on collection cards.
func (s *CollectionService) batchEntityTypeCounts(collectionIDs []uint) map[uint]map[string]int {
	result := make(map[uint]map[string]int)
	if len(collectionIDs) == 0 {
		return result
	}

	type Row struct {
		CollectionID uint
		EntityType   string
		Count        int
	}
	var rows []Row
	s.scopeToVisibleItems(s.db.Model(&communitym.CollectionItem{})).
		Select("collection_id, entity_type, COUNT(*) as count").
		Where("collection_id IN ?", collectionIDs).
		Group("collection_id, entity_type").
		Find(&rows)

	for _, r := range rows {
		if _, ok := result[r.CollectionID]; !ok {
			result[r.CollectionID] = make(map[string]int)
		}
		result[r.CollectionID][r.EntityType] = r.Count
	}
	return result
}

// COUNTS OF PEOPLE count live accounts only (authm.LiveAccountExistsSQL), so a
// closed account leaves a count exactly as it leaves the lists: subscribers
// (batchCountSubscribers), contributors (batchCountContributors) and likes
// (batchCountLikes, buildLikeResponse). The detail and stats readers call the
// batch helpers with one id rather than keeping copies. Counts of THINGS
// (items, the per-type breakdown, new-since-visit) count the rows the page shows
// (shared.VisibleCollectionItemSQL), and a contributor is somebody who added one of
// those. Forks are collections, so the fork count counts the forks the public is
// served (batchCountForks).

// batchCountSubscribers returns live-account subscriber counts per collection ID
func (s *CollectionService) batchCountSubscribers(collectionIDs []uint) map[uint]int {
	counts := make(map[uint]int)
	if len(collectionIDs) == 0 {
		return counts
	}

	type CountResult struct {
		CollectionID uint
		Count        int
	}
	var results []CountResult
	s.db.Model(&communitym.CollectionSubscriber{}).
		Select("collection_id, COUNT(*) as count").
		Where("collection_id IN ?", collectionIDs).
		Where(authm.LiveAccountExistsSQL("collection_subscribers.user_id")).
		Group("collection_id").
		Find(&results)

	for _, r := range results {
		counts[r.CollectionID] = r.Count
	}
	return counts
}

// batchCountNewSinceLastVisit returns, per collection in `collectionIDs`, the
// number of visible items added after the user's `last_visited_at` cursor on the
// subscription. PSY-350.
//
// Only populated for collections the user is actually subscribed to —
// non-subscribed collection IDs simply don't appear in the result map (zero
// values when looked up). Collections never visited (last_visited_at IS
// NULL) fall back to "all items added by other users since subscribed".
func (s *CollectionService) batchCountNewSinceLastVisit(userID uint, collectionIDs []uint) map[uint]int {
	counts := make(map[uint]int)
	if len(collectionIDs) == 0 || userID == 0 {
		return counts
	}

	type CountResult struct {
		CollectionID uint
		Count        int
	}
	var results []CountResult

	// Items added by *other* users since the viewer last visited (or, when
	// the viewer has never visited, since they subscribed). We exclude
	// the viewer's own additions because seeing your own work as "new" is
	// noise. IS DISTINCT FROM: an item whose adder deleted their account has no
	// added_by_user_id and is somebody else's.
	itemVisible, itemVisibleArgs := shared.VisibleCollectionItemSQL("ci")
	args := append(itemVisibleArgs, userID, collectionIDs)
	err := s.db.Raw(`
		SELECT cs.collection_id, COUNT(*) AS count
		FROM collection_subscribers cs
		JOIN collection_items ci
			ON ci.collection_id = cs.collection_id
			AND ci.added_by_user_id IS DISTINCT FROM cs.user_id
			AND ci.created_at > COALESCE(cs.last_visited_at, cs.created_at)
			AND `+itemVisible+`
		WHERE cs.user_id = ?
			AND cs.collection_id IN ?
		GROUP BY cs.collection_id
	`, args...).Scan(&results).Error
	if err != nil {
		// Non-fatal — surface as zero counts in the response.
		return counts
	}

	for _, r := range results {
		counts[r.CollectionID] = r.Count
	}
	return counts
}

// batchCountContributors returns distinct live-account contributor counts per
// collection ID, over the visible items
func (s *CollectionService) batchCountContributors(collectionIDs []uint) map[uint]int {
	counts := make(map[uint]int)
	if len(collectionIDs) == 0 {
		return counts
	}

	type CountResult struct {
		CollectionID uint
		Count        int
	}
	var results []CountResult
	s.scopeToVisibleItems(s.db.Model(&communitym.CollectionItem{})).
		Select("collection_id, COUNT(DISTINCT added_by_user_id) as count").
		Where("collection_id IN ?", collectionIDs).
		Where(authm.LiveAccountExistsSQL("collection_items.added_by_user_id")).
		Group("collection_id").
		Find(&results)

	for _, r := range results {
		counts[r.CollectionID] = r.Count
	}
	return counts
}

// batchCountForks returns fork counts (number of cloned children) keyed by
// source collection ID. Live COUNT mirrors the existing collection counter
// pattern. PSY-351.
//
// PUBLIC TIER and served, on the reason GetBySlug's single-collection count
// gives: a private fork is a private collection, and counting it reports that
// somebody cloned this one and hid the result; a closed cloner's fork is served
// to nobody.
func (s *CollectionService) batchCountForks(collectionIDs []uint) map[uint]int {
	counts := make(map[uint]int)
	if len(collectionIDs) == 0 {
		return counts
	}

	visibility, visibilityArgs := shared.ServedCollectionPredicateSQL(
		"collections", contracts.ShowViewer{})

	type Row struct {
		ForkedFromCollectionID uint
		Count                  int
	}
	var rows []Row
	s.db.Model(&communitym.Collection{}).
		Select("forked_from_collection_id, COUNT(*) as count").
		Where("forked_from_collection_id IN ?", collectionIDs).
		Where(visibility, visibilityArgs...).
		Group("forked_from_collection_id").
		Find(&rows)

	for _, r := range rows {
		counts[r.ForkedFromCollectionID] = r.Count
	}
	return counts
}

// batchVisibleForkSources answers, per collection on a page, the
// forked_from_collection_id that page may PUBLISH to viewer: the recorded id
// when viewer may see the source and its creator is live, and nothing at all
// otherwise. A collection absent from the map has no publishable source, so
// callers index it directly
// into the response field and a missing key reads as null.
//
// THE LISTING'S SPELLING OF resolveForkedFromInfo'S RULE. The detail route drops
// the raw FK alongside the snapshot, so a gated source answers exactly like a
// deleted one, whose FK `ON DELETE SET NULL` has already nulled. A listing that
// kept the integer would restore the pair the detail route closed: an id that
// exists, with no title or slug beside it, on a row that says a private
// collection is what this one was forked from.
//
// One statement per page over the DISTINCT sources referenced, not one probe per
// row. A failed probe withholds every source on the page rather than falling
// back to the raw column, for ListedTagUsageCounts' reason: a fallback is the
// disclosure with an extra step.
func (s *CollectionService) batchVisibleForkSources(collections []communitym.Collection, viewer contracts.ShowViewer) map[uint]*uint {
	publishable := make(map[uint]*uint, len(collections))

	sourceIDs := make([]uint, 0, len(collections))
	seen := make(map[uint]struct{}, len(collections))
	for _, c := range collections {
		// A zero names no collection and passes no visibility arm, so it is
		// treated as absent rather than probed for.
		if c.ForkedFromCollectionID == nil || *c.ForkedFromCollectionID == 0 {
			continue
		}
		if _, dup := seen[*c.ForkedFromCollectionID]; dup {
			continue
		}
		seen[*c.ForkedFromCollectionID] = struct{}{}
		sourceIDs = append(sourceIDs, *c.ForkedFromCollectionID)
	}
	if len(sourceIDs) == 0 {
		return publishable
	}

	served, servedArgs := shared.ServedCollectionPredicateSQL("collections", viewer)
	var visibleIDs []uint
	err := s.db.Model(&communitym.Collection{}).
		Where("id IN ?", sourceIDs).
		Where(served, servedArgs...).
		Pluck("id", &visibleIDs).Error
	if err != nil {
		log.Printf("warning: failed to fence collection fork sources: %v", err)
		return publishable
	}

	visible := make(map[uint]struct{}, len(visibleIDs))
	for _, id := range visibleIDs {
		visible[id] = struct{}{}
	}
	for _, c := range collections {
		if c.ForkedFromCollectionID == nil {
			continue
		}
		if _, ok := visible[*c.ForkedFromCollectionID]; ok {
			publishable[c.ID] = c.ForkedFromCollectionID
		}
	}
	return publishable
}

// batchCountLikes returns live-account like counts keyed by collection ID, in
// one grouped COUNT like batchCountSubscribers.
func (s *CollectionService) batchCountLikes(collectionIDs []uint) map[uint]int {
	counts := make(map[uint]int)
	if len(collectionIDs) == 0 {
		return counts
	}

	type CountResult struct {
		CollectionID uint
		Count        int
	}
	var results []CountResult
	s.db.Model(&communitym.CollectionLike{}).
		Select("collection_id, COUNT(*) as count").
		Where("collection_id IN ?", collectionIDs).
		Where(authm.LiveAccountExistsSQL("collection_likes.user_id")).
		Group("collection_id").
		Find(&results)

	for _, r := range results {
		counts[r.CollectionID] = r.Count
	}
	return counts
}

// batchCheckUserLikes returns a set (as map) of collection IDs the user has
// liked, drawn from the supplied candidate IDs. Empty for unauthenticated
// viewers (userID == 0). PSY-352.
func (s *CollectionService) batchCheckUserLikes(userID uint, collectionIDs []uint) map[uint]bool {
	result := make(map[uint]bool)
	if userID == 0 || len(collectionIDs) == 0 {
		return result
	}

	var rows []communitym.CollectionLike
	s.db.Select("collection_id").
		Where("user_id = ? AND collection_id IN ?", userID, collectionIDs).
		Find(&rows)

	for _, r := range rows {
		result[r.CollectionID] = true
	}
	return result
}

// ============================================================================
// Collection tags (PSY-354)
// ============================================================================

// AddTagToCollection applies a tag to a collection (PSY-354). Reuses the
// polymorphic tag service for the tag/alias resolution + inline-creation
// path, then enforces:
//   - max-10 tags per collection (rejects 11th with 400),
//   - edit-access (Collection.TagsEditableBy, which an admin must pass too),
//   - default category "other" when creating a new tag inline.
//
// Returns the post-mutation tag list so the frontend can refresh the chip
// row from a single round-trip.
func (s *CollectionService) AddTagToCollection(slug string, userID uint, req *contracts.AddCollectionTagRequest) (*contracts.AddCollectionTagResponse, uint, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}
	if s.tagService == nil {
		return nil, 0, fmt.Errorf("tag service not initialized")
	}
	if req == nil {
		return nil, 0, apperrors.ErrCollectionInvalidRequest("request body is required")
	}
	if req.TagID == 0 && strings.TrimSpace(req.TagName) == "" {
		return nil, 0, apperrors.ErrCollectionInvalidRequest("tag_id or tag_name is required")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return nil, 0, err
	}

	if !collection.TagsEditableBy(userID) {
		if !collection.IsPublic && collection.CreatorID != userID {
			// Invisible answers as missing, on the terms GetBySlug states; the
			// forbidden case below is a PUBLIC collection the caller may see and
			// may not edit.
			return nil, 0, apperrors.ErrCollectionNotFound(slug)
		}
		return nil, 0, apperrors.ErrCollectionForbidden(slug)
	}

	// PSY-354: the per-collection cap (MaxCollectionTags) is now enforced
	// inside catalog.TagService.AddTagToEntity so the same limit applies
	// regardless of which endpoint the caller used. The tag service applies the
	// edit rule too, but lets admins past it; the check above is what holds an
	// admin to the rule on this route.

	category := req.Category
	if category == "" {
		// Collection meta-tags rarely fit "genre" or "locale"; default to
		// "other" so the autocomplete doesn't accidentally pollute the genre
		// taxonomy when the curator types a freeform term.
		category = catalogm.TagCategoryOther
	}

	if _, err := s.tagService.AddTagToEntity(req.TagID, req.TagName, catalogm.TagEntityCollection, collection.ID, userID, category); err != nil {
		return nil, 0, err
	}

	// Re-list and return the post-mutation set.
	tags, err := s.tagService.ListEntityTags(catalogm.TagEntityCollection, collection.ID, userID)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list collection tags: %w", err)
	}
	if tags == nil {
		tags = []contracts.EntityTagResponse{}
	}
	return &contracts.AddCollectionTagResponse{Tags: tags}, collection.ID, nil
}

// RemoveTagFromCollection removes a tag from a collection (PSY-354). Same
// edit-access rule as AddTagToCollection. The tag service then decides who may
// remove the application itself, and answers ErrEntityTagNotFound for one that
// does not exist.
func (s *CollectionService) RemoveTagFromCollection(slug string, tagID uint, userID uint) (uint, error) {
	if s.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}
	if s.tagService == nil {
		return 0, fmt.Errorf("tag service not initialized")
	}
	if tagID == 0 {
		return 0, apperrors.ErrCollectionInvalidRequest("tag_id is required")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return 0, err
	}

	if !collection.TagsEditableBy(userID) {
		if !collection.IsPublic && collection.CreatorID != userID {
			// Invisible answers as missing; see the add path.
			return 0, apperrors.ErrCollectionNotFound(slug)
		}
		return 0, apperrors.ErrCollectionForbidden(slug)
	}

	if err := s.tagService.RemoveTagFromEntity(tagID, catalogm.TagEntityCollection, collection.ID, userID); err != nil {
		return 0, err
	}

	return collection.ID, nil
}

// listCollectionTags returns the EntityTagResponse list for a single
// collection. Returns an empty slice (never nil) so the JSON shape is
// stable. Tag service unavailability is a no-op (older test paths build
// CollectionService bare); callers always get an empty array, never an
// error. Live errors from the tag service are logged and swallowed for
// the same reason — a list/get must not fail because the tag side-channel
// hiccupped.
func (s *CollectionService) listCollectionTags(collectionID uint, viewerID uint) []contracts.EntityTagResponse {
	if s.tagService == nil {
		return []contracts.EntityTagResponse{}
	}
	tags, err := s.tagService.ListEntityTags(catalogm.TagEntityCollection, collectionID, viewerID)
	if err != nil {
		log.Printf("warning: failed to list tags for collection %d: %v", collectionID, err)
		return []contracts.EntityTagResponse{}
	}
	if tags == nil {
		return []contracts.EntityTagResponse{}
	}
	return tags
}

// batchListCollectionTagSummaries fetches lightweight tag summaries for
// many collections in one query. Used by list endpoints (cards) where the
// per-tag vote/upvote/wilson_score detail isn't needed. Mirrors the
// batchCount* / batchCheck* helpers the rest of the service uses.
//
// SQL shape:
//
//	SELECT et.entity_id AS collection_id,
//	       t.id, t.name, t.slug, t.category, t.is_official, t.usage_count
//	FROM entity_tags et
//	JOIN tags t ON t.id = et.tag_id
//	WHERE et.entity_type = 'collection' AND et.entity_id IN (...)
//	ORDER BY t.is_official DESC, t.usage_count DESC, t.name ASC
//
// Ordering keeps the most-curated chips first on the card.
func (s *CollectionService) batchListCollectionTagSummaries(collectionIDs []uint) map[uint][]contracts.TagSummary {
	result := make(map[uint][]contracts.TagSummary)
	if len(collectionIDs) == 0 {
		return result
	}

	type Row struct {
		CollectionID uint
		ID           uint
		Name         string
		Slug         string
		Category     string
		IsOfficial   bool
		UsageCount   int
	}
	var rows []Row
	err := s.db.Table("entity_tags").
		Select(`entity_tags.entity_id AS collection_id,
		        tags.id, tags.name, tags.slug, tags.category,
		        tags.is_official, tags.usage_count`).
		Joins("JOIN tags ON tags.id = entity_tags.tag_id").
		Where("entity_tags.entity_type = ? AND entity_tags.entity_id IN ?", catalogm.TagEntityCollection, collectionIDs).
		Order("tags.is_official DESC, tags.usage_count DESC, tags.name ASC").
		Scan(&rows).Error
	if err != nil {
		log.Printf("warning: failed to batch list collection tags: %v", err)
		return result
	}

	// The count each chip carries is the VISIBLE one, the same number
	// GET /tags and the tag detail page publish. Left as the raw column it would
	// differ from those by exactly the gated shows and private collections
	// carrying the tag, and the difference is that count.
	tagIDs := make([]uint, 0, len(rows))
	for _, r := range rows {
		tagIDs = append(tagIDs, r.ID)
	}
	visibleCounts, err := shared.ListedTagUsageCounts(s.db, tagIDs)
	if err != nil {
		// Chips without counts rather than counts that publish the withheld
		// rows: this helper already degrades to an empty map on a failed load,
		// and a fallback to the raw column would be the disclosure with an extra
		// step.
		log.Printf("warning: failed to compute visible tag usage counts: %v", err)
		visibleCounts = map[uint]int{}
	}

	for _, r := range rows {
		result[r.CollectionID] = append(result[r.CollectionID], contracts.TagSummary{
			ID:         r.ID,
			Name:       r.Name,
			Slug:       r.Slug,
			Category:   r.Category,
			IsOfficial: r.IsOfficial,
			UsageCount: visibleCounts[r.ID],
		})
	}
	return result
}

// ──────────────────────────────────────────────
// PSY-366: Collection graph
// ──────────────────────────────────────────────

// allowedCollectionEdgeTypes whitelists relationship types the collection
// graph surfaces. Broader than scene graph's allowlist because collections
// are explicitly user-curated — every relationship signal is informative in
// the context of a deliberate set. Excludes festival_cobill (query-time-derived
// only for per-artist graphs, not stored in artist_relationships).
var allowedCollectionEdgeTypes = map[string]bool{
	"shared_bills":       true,
	"shared_label":       true,
	"member_of":          true,
	"side_project":       true,
	"similar":            true,
	"radio_cooccurrence": true,
}

// resolveCollectionEdgeTypes filters the caller's requested types against the
// collection-graph allowlist and returns a deterministic slice. Empty input
// means "all allowed types"; a non-empty input that resolves to nothing must
// short-circuit to zero edges (never silently fall back to "all types").
// Mirrors resolveSceneEdgeTypes in services/catalog/scene.go.
func resolveCollectionEdgeTypes(requested []string) []string {
	if len(requested) == 0 {
		out := make([]string, 0, len(allowedCollectionEdgeTypes))
		for t := range allowedCollectionEdgeTypes {
			out = append(out, t)
		}
		sortCollectionStringsAsc(out)
		return out
	}
	seen := make(map[string]bool, len(requested))
	out := make([]string, 0, len(requested))
	for _, t := range requested {
		if !allowedCollectionEdgeTypes[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	sortCollectionStringsAsc(out)
	return out
}

// sortCollectionStringsAsc is a tiny insertion sort. Local to avoid pulling
// `sort` for one call site (mirrors the same pattern in scene.go).
func sortCollectionStringsAsc(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// collectionRelationshipRow mirrors sceneRelationshipRow shape; kept private
// so divergent service evolution doesn't pull on a shared type.
type collectionRelationshipRow struct {
	SourceArtistID   uint            `gorm:"column:source_artist_id"`
	TargetArtistID   uint            `gorm:"column:target_artist_id"`
	RelationshipType string          `gorm:"column:relationship_type"`
	Score            float32         `gorm:"column:score"`
	Detail           json.RawMessage `gorm:"column:detail"`
}

// queryCollectionRelationships fetches all stored relationships where BOTH
// source and target artist IDs are in the collection's artist set, optionally
// filtered to the resolved type list. Mirrors querySceneRelationships.
func (s *CollectionService) queryCollectionRelationships(artistIDs []uint, types []string) ([]collectionRelationshipRow, error) {
	if len(artistIDs) < 2 {
		return nil, nil
	}
	var rows []collectionRelationshipRow
	q := s.db.Table("artist_relationships").
		Select("source_artist_id, target_artist_id, relationship_type, score, detail").
		Where("source_artist_id IN ? AND target_artist_id IN ?", artistIDs, artistIDs)
	if len(types) > 0 {
		q = q.Where("relationship_type IN ?", types)
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// batchUpcomingShowCountForArtists returns artist_id → count of upcoming
// shows a collection surface may publish. Mirrors
// SceneService.batchUpcomingShowCount.
func (s *CollectionService) batchUpcomingShowCountForArtists(artistIDs []uint) map[uint]int {
	out := make(map[uint]int, len(artistIDs))
	if len(artistIDs) == 0 {
		return out
	}
	type row struct {
		ArtistID  uint
		ShowCount int64
	}
	var rows []row
	s.scopeToVisibleShows(s.db.Table("show_artists"), "shows").
		Select("show_artists.artist_id, COUNT(DISTINCT shows.id) AS show_count").
		Joins("JOIN shows ON shows.id = show_artists.show_id").
		Where("show_artists.artist_id IN ? AND shows.event_date > NOW()", artistIDs).
		Group("show_artists.artist_id").
		Scan(&rows)
	for _, r := range rows {
		out[r.ArtistID] = int(r.ShowCount)
	}
	return out
}

// Derived edge types for the multi-type collection graph (PSY-555).
// These are NOT stored in artist_relationships — they're derived at query
// time from existing junction tables (show_artists, artist_releases, etc.).
const (
	CollectionEdgePlayedAt    = "played_at"   // artist ↔ venue (via shows the artist played at the venue)
	CollectionEdgeDiscography = "discography" // artist ↔ release (artist made the release)
	CollectionEdgeSignedTo    = "signed_to"   // artist ↔ label (artist signed to the label)
	CollectionEdgeLineup      = "lineup"      // artist ↔ festival (artist played the festival)
	CollectionEdgeShowLineup  = "show_lineup" // show ↔ artist (the show's billed acts)
	CollectionEdgeShowVenue   = "show_venue"  // show ↔ venue (the show's location)
)

// collectionGraphBuildMaxItems is the coarse pre-build ceiling on how many
// collection items feed node+link construction (PSY-1477). The post-build
// degree-ranked payload cap (collectionGraphMaxNodes) still needs the full
// link set of its input — degree ranking cannot run before links exist —
// so we cannot trim to 150 before building. Feeding unbounded items made
// queryCollectionRelationships (N-element INs, worst O(N²) rows) and the
// six derived-edge pair queries scale with collection size on a public
// optional-auth endpoint. 600 is large enough that a typical curated
// collection's connected core still fits before the 150 payload ranker
// runs, while bounding per-request DB/CPU cost independent of size.
// Items beyond the ceiling are omitted from the build in collection
// position order (same Order as the collection item list). NodeTotal
// still reports every visible item so NodesTruncated stays truthful.
const collectionGraphBuildMaxItems = 600

// collectionGraphMaxNodes is the hard ceiling on collection-graph nodes
// returned in the payload. This was the last uncapped graph surface on
// the frontend's synchronous warmup path — festivalGraphMaxNodes,
// stationGraphMaxNodeLimit, and venueBillMaxNodes are all 150 — and an
// unbounded payload makes the warmup pre-settle blow its ~100ms
// main-thread budget (measurements live with the WARMUP_TICKS comment in
// frontend/components/graph/ForceGraphView.tsx). When the cap bites,
// in-set degree decides who stays: the collection graph is heterogeneous
// (artist/venue/show/release/label/festival) with no cross-type metric
// like at-venue show count, so the edge count already carried by the
// payload is the ranking signal — the densely connected core the graph
// exists to show survives, and isolates are cut first. Ties keep the
// existing response order (entity-type order, then name), so the result
// is deterministic. NodeTotal + NodesTruncated on the response disclose
// the truncation ("not a silent cap" — scene-graph convention).
//
// Unlike capVenueBillArtists — which trims BEFORE its pairwise edge
// build — this payload cap must run AFTER node+link building, because
// the degree signal doesn't exist until the links do. Per-request
// DB/CPU cost is bounded separately by collectionGraphBuildMaxItems
// (PSY-1477), which feeds only the first N items into the build.
//
// Parallel edges inflate degree: a pair linked by several relationship
// types counts once per link, so edge-type multiplicity (not distinct
// neighbors) is part of the survival signal. That follows from
// "payload edge count" as the ranking metric, but it is a bias, not
// an accident.
const collectionGraphMaxNodes = 150

// capCollectionGraphNodes trims the node list to collectionGraphMaxNodes,
// keeping the highest-degree nodes (in-set link count, both endpoints).
// Links are kept only when BOTH endpoints survive — a dangling link would
// point at a node that isn't in the payload. A no-op at or under the cap.
// Callers re-derive isolate flags and per-type counts from the returned
// slices so a kept node whose only partner was dropped is correctly
// re-marked as an isolate.
func capCollectionGraphNodes(
	nodes []contracts.CollectionGraphNode,
	links []contracts.CollectionGraphLink,
) ([]contracts.CollectionGraphNode, []contracts.CollectionGraphLink) {
	if len(nodes) <= collectionGraphMaxNodes {
		return nodes, links
	}

	degree := make(map[uint]int, len(nodes))
	for _, l := range links {
		degree[l.SourceID]++
		degree[l.TargetID]++
	}

	// Stable sort of node indices by degree desc: ties preserve the
	// deterministic type-then-name response ordering built upstream.
	order := make([]int, len(nodes))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return degree[nodes[order[i]].ID] > degree[nodes[order[j]].ID]
	})

	kept := make(map[uint]struct{}, collectionGraphMaxNodes)
	for _, idx := range order[:collectionGraphMaxNodes] {
		kept[nodes[idx].ID] = struct{}{}
	}

	// Rebuild in original order so the capped response keeps the same
	// type-then-name ordering contract as the uncapped one.
	cappedNodes := make([]contracts.CollectionGraphNode, 0, collectionGraphMaxNodes)
	for _, n := range nodes {
		if _, ok := kept[n.ID]; ok {
			cappedNodes = append(cappedNodes, n)
		}
	}
	cappedLinks := make([]contracts.CollectionGraphLink, 0, len(links))
	for _, l := range links {
		if _, ok := kept[l.SourceID]; !ok {
			continue
		}
		if _, ok := kept[l.TargetID]; !ok {
			continue
		}
		cappedLinks = append(cappedLinks, l)
	}
	return cappedNodes, cappedLinks
}

// GetCollectionGraph returns the multi-type knowledge subgraph for the
// collection's items. PSY-366 (artist-only origin), PSY-555 (Option B —
// every collection item becomes a node).
//
// Visibility gate mirrors GetBySlug: a private collection answers NOT FOUND
// unless the viewer is the creator, on the terms that route states. Collections
// that exist but contain no items return a 200 response with empty nodes/links —
// the collection is valid, just non-graph-able.
//
// Edge derivation rules:
//   - artist ↔ artist  : stored artist_relationships rows (subject to type
//     filter via the original PSY-366 allowlist)
//   - artist ↔ venue   : artist played the venue (via show_artists ⋈ show_venues,
//     over the shows scopeToVisibleShows admits)
//   - artist ↔ release : artist made the release (via artist_releases)
//   - artist ↔ label   : artist signed to the label (via artist_labels)
//   - artist ↔ festival: artist played the festival (via festival_artists;
//     a cancelled appearance is no edge)
//   - show   ↔ artist  : show's lineup (via show_artists)
//   - show   ↔ venue   : show's location (via show_venues)
//
// Both endpoints must be in the collection — we never invent phantom nodes.
// Edges between non-artist nodes (venue↔festival etc.) are out of scope.
func (s *CollectionService) GetCollectionGraph(slug string, viewerID uint, types []string) (*contracts.CollectionGraphResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	collection, err := s.loadLiveCreatorCollectionBySlug(slug)
	if err != nil {
		return nil, err
	}

	if !collection.IsPublic && collection.CreatorID != viewerID {
		// Invisible answers as missing, on the terms GetBySlug states.
		return nil, apperrors.ErrCollectionNotFound(slug)
	}

	resolvedTypes := resolveCollectionEdgeTypes(types)
	// Type filter only applies to the stored artist_relationships allowlist.
	// noStoredEdges short-circuits artist↔artist edges when the caller passed
	// an explicit but all-rejected filter (mirrors PSY-366 behaviour).
	// Derived edge types (played_at etc.) are not part of the user-facing
	// type filter today — they're an "always-on" side of the graph.
	noStoredEdges := len(types) > 0 && len(resolvedTypes) == 0

	resp := &contracts.CollectionGraphResponse{
		Collection: contracts.CollectionGraphInfo{
			Slug:         collection.Slug,
			Name:         collection.Title,
			EntityCounts: map[string]int{},
		},
		Nodes: []contracts.CollectionGraphNode{},
		Links: []contracts.CollectionGraphLink{},
	}

	// Full visible item count for disclosure (NodeTotal). The build below only
	// loads the first collectionGraphBuildMaxItems by position so
	// detail/relationship work stays bounded (PSY-1477).
	var itemTotal int64
	if err := s.scopeToVisibleItems(s.db.Model(&communitym.CollectionItem{})).
		Where("collection_id = ?", collection.ID).
		Count(&itemTotal).Error; err != nil {
		return nil, fmt.Errorf("failed to count collection items: %w", err)
	}
	if itemTotal == 0 {
		return resp, nil
	}
	resp.Collection.NodeTotal = int(itemTotal)

	var items []communitym.CollectionItem
	if err := s.scopeToVisibleItems(s.db).
		Where("collection_id = ?", collection.ID).
		Order("position ASC, created_at ASC").
		Limit(collectionGraphBuildMaxItems).
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("failed to load collection items: %w", err)
	}

	// Bucket entity IDs by type so each detail-load query stays narrow.
	idsByType := bucketCollectionItemIDs(items)

	// Build nodes for each entity type. Returned in the order: artist,
	// venue, show, release, label, festival — stable per type, sorted by
	// name within type.
	nodes, nodeIDByEntity, err := s.buildCollectionGraphNodes(items, idsByType)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		// Items existed but every detail row was missing (deleted entity).
		resp.Collection.NodesTruncated = resp.Collection.NodeTotal > 0
		return resp, nil
	}

	// Build edges. nodeIDByEntity maps (entityType, entityID) → node ID
	// (currently the collection_item row id) so links can reference nodes
	// uniquely even when entity DB IDs collide across types.
	links, err := s.buildCollectionGraphLinks(idsByType, nodeIDByEntity, resolvedTypes, noStoredEdges)
	if err != nil {
		return nil, err
	}

	// Enforce the payload node ceiling so an oversized collection can't
	// blow the frontend's synchronous warmup budget (see
	// collectionGraphMaxNodes). Isolate flags and per-type counts below
	// are derived from the capped slices — a kept node whose only partner
	// was dropped becomes an isolate again. NodeTotal was set from the
	// visible item count above so pre-build + payload truncation both stay
	// disclosed.
	nodes, links = capCollectionGraphNodes(nodes, links)
	resp.Collection.NodesTruncated = resp.Collection.NodeTotal > len(nodes)

	// Mark isolates (no in-set edges, post type-filter, post cap).
	connected := make(map[uint]bool, len(nodes))
	for _, l := range links {
		connected[l.SourceID] = true
		connected[l.TargetID] = true
	}
	for i := range nodes {
		nodes[i].IsIsolate = !connected[nodes[i].ID]
		resp.Collection.EntityCounts[nodes[i].EntityType]++
	}

	resp.Nodes = nodes
	resp.Links = links
	resp.Collection.ArtistCount = resp.Collection.EntityCounts[communitym.CollectionEntityArtist]
	resp.Collection.EdgeCount = len(resp.Links)
	return resp, nil
}

// bucketCollectionItemIDs groups item entity IDs by type. Returns a map
// keyed by communitym.CollectionEntity* constants. Empty buckets are
// omitted (callers should range over the map directly).
func bucketCollectionItemIDs(items []communitym.CollectionItem) map[string][]uint {
	out := make(map[string][]uint, 6)
	for _, it := range items {
		out[it.EntityType] = append(out[it.EntityType], it.EntityID)
	}
	return out
}

// entityNodeKey is the lookup key for nodeIDByEntity. Two different entity
// types can share a numeric DB ID; the type qualifier disambiguates.
type entityNodeKey struct {
	EntityType string
	EntityID   uint
}

// buildCollectionGraphNodes loads detail rows for every entity type in the
// collection and emits one node per item. Returns nodes ordered by type
// (artist, venue, show, release, label, festival) then by name within
// type, plus a (entity_type, entity_id) → node ID map used for edge
// construction.
//
// Node ID == collection_item.id. This is naturally unique within the
// response (composite primary key (collection_id, entity_type, entity_id)
// ensures one item row per (entity_type, entity_id) in a collection) and
// avoids the cross-type DB-ID collision the artist-only design didn't have
// to worry about.
func (s *CollectionService) buildCollectionGraphNodes(
	items []communitym.CollectionItem,
	idsByType map[string][]uint,
) ([]contracts.CollectionGraphNode, map[entityNodeKey]uint, error) {
	// Index items by (entity_type, entity_id) so we can recover the
	// collection_item.id in node-emission order.
	itemByKey := make(map[entityNodeKey]communitym.CollectionItem, len(items))
	for _, it := range items {
		itemByKey[entityNodeKey{EntityType: it.EntityType, EntityID: it.EntityID}] = it
	}

	nodes := make([]contracts.CollectionGraphNode, 0, len(items))
	nodeIDByEntity := make(map[entityNodeKey]uint, len(items))

	// Iterate in a stable type order so the response ordering is deterministic.
	typeOrder := []string{
		communitym.CollectionEntityArtist,
		communitym.CollectionEntityVenue,
		communitym.CollectionEntityShow,
		communitym.CollectionEntityRelease,
		communitym.CollectionEntityLabel,
		communitym.CollectionEntityFestival,
	}

	upcomingByArtist := s.batchUpcomingShowCountForArtists(idsByType[communitym.CollectionEntityArtist])

	for _, et := range typeOrder {
		ids := idsByType[et]
		if len(ids) == 0 {
			continue
		}
		details, err := s.loadEntityDetailsForGraph(et, ids)
		if err != nil {
			return nil, nil, err
		}
		for _, d := range details {
			key := entityNodeKey{EntityType: et, EntityID: d.ID}
			item, ok := itemByKey[key]
			if !ok {
				// Detail row exists but the collection_item it came from
				// was deleted between queries. Skip.
				continue
			}
			node := contracts.CollectionGraphNode{
				ID:         item.ID,
				EntityType: et,
				Name:       d.Name,
				Slug:       d.Slug,
				City:       d.City,
				State:      d.State,
			}
			if et == communitym.CollectionEntityArtist {
				node.UpcomingShowCount = upcomingByArtist[d.ID]
			}
			nodes = append(nodes, node)
			nodeIDByEntity[key] = item.ID
		}
	}

	return nodes, nodeIDByEntity, nil
}

// graphEntityDetail is the per-type detail-row DTO used by node building.
// City/State are blank for entity types that don't have them (releases,
// labels can have city/state but we don't surface them on the node tooltip;
// shows store city/state directly on the row).
type graphEntityDetail struct {
	ID    uint
	Name  string
	Slug  string
	City  string
	State string
}

// loadEntityDetailsForGraph fetches the rows needed to render nodes for one
// entity type. Each branch below is a tight 5-column SELECT on the entity
// table — no joins. The intermediate `row` shape uses *string for slug,
// city, state because most entity tables have nullable columns; the loop
// at the bottom collapses nil → "".
func (s *CollectionService) loadEntityDetailsForGraph(entityType string, ids []uint) ([]graphEntityDetail, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	type row struct {
		ID    uint
		Name  string
		Slug  *string
		City  *string
		State *string
	}
	var raws []row

	switch entityType {
	case communitym.CollectionEntityArtist:
		if err := s.db.Table("artists").
			Select("id, name, slug, city, state").
			Where("id IN ?", ids).
			Order("name ASC").Scan(&raws).Error; err != nil {
			return nil, fmt.Errorf("failed to load artist details: %w", err)
		}
	case communitym.CollectionEntityVenue:
		if err := s.db.Table("venues").
			Select("id, name, slug, city, state").
			Where("id IN ?", ids).
			Order("name ASC").Scan(&raws).Error; err != nil {
			return nil, fmt.Errorf("failed to load venue details: %w", err)
		}
	case communitym.CollectionEntityShow:
		// A gated show contributes no node to the graph, the same as an id
		// with no show row. batchUpcomingShowCountForArtists above holds the
		// same line for its own counts.
		if err := s.scopeToVisibleShows(s.db.Table("shows"), "shows").
			Select("id, title AS name, slug, city, state").
			Where("id IN ?", ids).
			Order("title ASC").Scan(&raws).Error; err != nil {
			return nil, fmt.Errorf("failed to load show details: %w", err)
		}
	case communitym.CollectionEntityRelease:
		// Releases don't have city/state — `Select` gives the row blank
		// values so the shape stays uniform.
		if err := s.db.Table("releases").
			Select("id, title AS name, slug, NULL AS city, NULL AS state").
			Where("id IN ?", ids).
			Order("title ASC").Scan(&raws).Error; err != nil {
			return nil, fmt.Errorf("failed to load release details: %w", err)
		}
	case communitym.CollectionEntityLabel:
		if err := s.db.Table("labels").
			Select("id, name, slug, city, state").
			Where("id IN ?", ids).
			Order("name ASC").Scan(&raws).Error; err != nil {
			return nil, fmt.Errorf("failed to load label details: %w", err)
		}
	case communitym.CollectionEntityFestival:
		if err := s.db.Table("festivals").
			Select("id, name, slug, city, state").
			Where("id IN ?", ids).
			Order("name ASC").Scan(&raws).Error; err != nil {
			return nil, fmt.Errorf("failed to load festival details: %w", err)
		}
	default:
		// Unknown entity type — silently skip. No new types should appear
		// without updating CollectionEntity* and this switch.
		return nil, nil
	}

	out := make([]graphEntityDetail, 0, len(raws))
	for _, r := range raws {
		d := graphEntityDetail{ID: r.ID, Name: r.Name}
		if r.Slug != nil {
			d.Slug = *r.Slug
		}
		if r.City != nil {
			d.City = *r.City
		}
		if r.State != nil {
			d.State = *r.State
		}
		out = append(out, d)
	}
	return out, nil
}

// buildCollectionGraphLinks emits all in-set edges. Returns links with
// source_id/target_id pointing at NODE IDs (collection_item.id), not
// underlying entity IDs.
func (s *CollectionService) buildCollectionGraphLinks(
	idsByType map[string][]uint,
	nodeIDByEntity map[entityNodeKey]uint,
	resolvedArtistTypes []string,
	noStoredEdges bool,
) ([]contracts.CollectionGraphLink, error) {
	links := make([]contracts.CollectionGraphLink, 0)

	// 1. Stored artist↔artist edges (PSY-366 origin path).
	artistIDs := idsByType[communitym.CollectionEntityArtist]
	if !noStoredEdges && len(artistIDs) >= 2 {
		rels, err := s.queryCollectionRelationships(artistIDs, resolvedArtistTypes)
		if err != nil {
			return nil, fmt.Errorf("failed to query collection relationships: %w", err)
		}
		for _, r := range rels {
			srcNodeID, tgtNodeID, ok := lookupNodeIDs(nodeIDByEntity,
				communitym.CollectionEntityArtist, r.SourceArtistID,
				communitym.CollectionEntityArtist, r.TargetArtistID)
			if !ok {
				continue
			}
			var detail any
			if len(r.Detail) > 0 {
				_ = json.Unmarshal(r.Detail, &detail)
			}
			links = append(links, contracts.CollectionGraphLink{
				SourceID: srcNodeID,
				TargetID: tgtNodeID,
				Type:     r.RelationshipType,
				Score:    float64(r.Score),
				Detail:   detail,
			})
		}
	}

	// 2. Derived multi-type edges. Each spec declares the source/target
	// entity types it joins, the edge type emitted, and the pair-query
	// func. The unified loop below skips empty sides, runs the query, and
	// appends one link per resolved pair.
	derivedSpecs := []derivedEdgeSpec{
		{
			srcType: communitym.CollectionEntityArtist,
			tgtType: communitym.CollectionEntityVenue,
			edge:    CollectionEdgePlayedAt,
			query:   s.queryArtistVenuePairs,
		},
		{
			srcType: communitym.CollectionEntityArtist,
			tgtType: communitym.CollectionEntityRelease,
			edge:    CollectionEdgeDiscography,
			query:   s.queryArtistReleasePairs,
		},
		{
			srcType: communitym.CollectionEntityArtist,
			tgtType: communitym.CollectionEntityLabel,
			edge:    CollectionEdgeSignedTo,
			query:   s.queryArtistLabelPairs,
		},
		{
			srcType: communitym.CollectionEntityArtist,
			tgtType: communitym.CollectionEntityFestival,
			edge:    CollectionEdgeLineup,
			query:   s.queryArtistFestivalPairs,
		},
		{
			srcType: communitym.CollectionEntityShow,
			tgtType: communitym.CollectionEntityArtist,
			edge:    CollectionEdgeShowLineup,
			query:   s.queryShowArtistPairs,
		},
		{
			srcType: communitym.CollectionEntityShow,
			tgtType: communitym.CollectionEntityVenue,
			edge:    CollectionEdgeShowVenue,
			query:   s.queryShowVenuePairs,
		},
	}
	for _, spec := range derivedSpecs {
		srcIDs := idsByType[spec.srcType]
		tgtIDs := idsByType[spec.tgtType]
		if len(srcIDs) == 0 || len(tgtIDs) == 0 {
			continue
		}
		pairs, err := spec.query(srcIDs, tgtIDs)
		if err != nil {
			return nil, err
		}
		for _, p := range pairs {
			srcNodeID, tgtNodeID, ok := lookupNodeIDs(nodeIDByEntity,
				spec.srcType, p.SrcID, spec.tgtType, p.TgtID)
			if !ok {
				continue
			}
			links = append(links, contracts.CollectionGraphLink{
				SourceID: srcNodeID,
				TargetID: tgtNodeID,
				Type:     spec.edge,
			})
		}
	}

	return links, nil
}

// derivedEdgePair is the uniform return shape for every multi-type pair
// query. SrcID and TgtID align with derivedEdgeSpec.srcType / tgtType.
type derivedEdgePair struct {
	SrcID uint
	TgtID uint
}

// derivedEdgeSpec is one row in the derived-edge dispatch table. The
// query func returns pairs already filtered to (srcIDs ∩ tgtIDs); the
// loop appends one edge per pair after resolving node IDs.
type derivedEdgeSpec struct {
	srcType string
	tgtType string
	edge    string
	query   func(srcIDs, tgtIDs []uint) ([]derivedEdgePair, error)
}

// lookupNodeIDs is a tiny helper that resolves a (type, id) pair to its
// node IDs in one call. Returns ok=false when either side is missing —
// only happens when a row was deleted between queries.
func lookupNodeIDs(
	nodeIDByEntity map[entityNodeKey]uint,
	srcType string, srcID uint,
	tgtType string, tgtID uint,
) (uint, uint, bool) {
	srcNodeID, srcOK := nodeIDByEntity[entityNodeKey{EntityType: srcType, EntityID: srcID}]
	tgtNodeID, tgtOK := nodeIDByEntity[entityNodeKey{EntityType: tgtType, EntityID: tgtID}]
	if !srcOK || !tgtOK {
		return 0, 0, false
	}
	return srcNodeID, tgtNodeID, true
}

// ──────────────────────────────────────────────
// Multi-type relationship lookups (PSY-555)
// ──────────────────────────────────────────────
//
// Each query returns distinct (src, tgt) ID pairs that exist in the
// underlying junction table AND have both sides in the caller-supplied
// ID set. Returned shape is uniform (derivedEdgePair) so the dispatch
// table in buildCollectionGraphLinks can iterate generically.
//
// Most queries hit a single junction table directly; queryArtistVenuePairs
// is the only one that needs a join (artists are linked to venues via the
// shows they played).

func (s *CollectionService) queryArtistVenuePairs(artistIDs, venueIDs []uint) ([]derivedEdgePair, error) {
	var rows []derivedEdgePair
	if err := s.scopeToVisibleShows(s.db.Table("show_artists"), "shows").
		Select("DISTINCT show_artists.artist_id AS src_id, show_venues.venue_id AS tgt_id").
		Joins("JOIN show_venues ON show_venues.show_id = show_artists.show_id").
		Joins("JOIN shows ON shows.id = show_artists.show_id").
		Where("show_artists.artist_id IN ? AND show_venues.venue_id IN ?", artistIDs, venueIDs).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to query artist-venue pairs: %w", err)
	}
	return rows, nil
}

func (s *CollectionService) queryArtistReleasePairs(artistIDs, releaseIDs []uint) ([]derivedEdgePair, error) {
	return s.queryEdgePairs("artist_releases", "artist_id", "release_id",
		artistIDs, releaseIDs, "artist-release")
}

func (s *CollectionService) queryArtistLabelPairs(artistIDs, labelIDs []uint) ([]derivedEdgePair, error) {
	return s.queryEdgePairs("artist_labels", "artist_id", "label_id",
		artistIDs, labelIDs, "artist-label")
}

func (s *CollectionService) queryArtistFestivalPairs(artistIDs, festivalIDs []uint) ([]derivedEdgePair, error) {
	return s.queryEdgePairs("festival_artists_not_cancelled", "artist_id", "festival_id",
		artistIDs, festivalIDs, "artist-festival")
}

func (s *CollectionService) queryShowArtistPairs(showIDs, artistIDs []uint) ([]derivedEdgePair, error) {
	return s.queryEdgePairs("show_artists", "show_id", "artist_id",
		showIDs, artistIDs, "show-artist")
}

func (s *CollectionService) queryShowVenuePairs(showIDs, venueIDs []uint) ([]derivedEdgePair, error) {
	return s.queryEdgePairs("show_venues", "show_id", "venue_id",
		showIDs, venueIDs, "show-venue")
}

// queryEdgePairs is the single-junction-table variant: SELECT DISTINCT
// (srcCol, tgtCol) FROM table WHERE srcCol IN srcIDs AND tgtCol IN tgtIDs.
// label is used to namespace error messages.
func (s *CollectionService) queryEdgePairs(table, srcCol, tgtCol string, srcIDs, tgtIDs []uint, label string) ([]derivedEdgePair, error) {
	var rows []derivedEdgePair
	selectExpr := fmt.Sprintf("DISTINCT %s AS src_id, %s AS tgt_id", srcCol, tgtCol)
	whereExpr := fmt.Sprintf("%s IN ? AND %s IN ?", srcCol, tgtCol)
	if err := s.db.Table(table).
		Select(selectExpr).
		Where(whereExpr, srcIDs, tgtIDs).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to query %s pairs: %w", label, err)
	}
	return rows, nil
}
