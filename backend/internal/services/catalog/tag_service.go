package catalog

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// TagService handles tag business logic.
type TagService struct {
	db *gorm.DB
	md *utils.MarkdownRenderer
}

// NewTagService creates a new tag service.
func NewTagService(database *gorm.DB) *TagService {
	if database == nil {
		database = db.GetDB()
	}
	return &TagService{
		db: database,
		md: utils.NewMarkdownRenderer(),
	}
}

// ──────────────────────────────────────────────
// CRUD
// ──────────────────────────────────────────────

// CreateTag creates a new tag. If userID is non-nil, it records who created the tag.
//
// links carries the outbound-link columns; the caller has already run them
// through the shared social-URL gate, which is the only place that rule lives.
func (s *TagService) CreateTag(name string, description *string, parentID *uint, category string, isOfficial bool, userID *uint, links catalogm.TagLinks) (*catalogm.Tag, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if !catalogm.IsValidTagCategory(category) {
		return nil, fmt.Errorf("invalid tag category: %s", category)
	}

	// Check for duplicate name (case-insensitive)
	var existing catalogm.Tag
	if err := s.db.Where("LOWER(name) = LOWER(?)", name).First(&existing).Error; err == nil {
		return nil, apperrors.ErrTagExists(name)
	}

	// Generate slug
	baseSlug := utils.GenerateSlug(name)
	slug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
		var count int64
		s.db.Model(&catalogm.Tag{}).Where("slug = ?", candidate).Count(&count)
		return count > 0
	})

	tag := &catalogm.Tag{
		Name:            name,
		Slug:            slug,
		Description:     description,
		ParentID:        parentID,
		Category:        category,
		IsOfficial:      isOfficial,
		CreatedByUserID: userID,
	}
	links.Apply(tag)

	if err := s.db.Create(tag).Error; err != nil {
		// A duplicate key here means a row the lookups above could not see was
		// inserted between them and this write, or matches on a fold the lookups
		// do not apply; re-resolve on the stored key rather than surface a 500.
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			if err2 := s.db.Where("LOWER(name) = LOWER(?)", name).Order("id ASC").First(&existing).Error; err2 == nil {
				return &existing, nil
			}
		}
		return nil, fmt.Errorf("failed to create tag: %w", err)
	}

	// Reload with relationships (CreatedBy, Parent, Children, Aliases) for response
	return s.GetTag(tag.ID)
}

// applyVisibleUsageCounts replaces each tag's UsageCount with the count of
// entity_tags rows a public reader may see, and does the same for any preloaded
// Parent and Children.
//
// Applied on the read paths that feed a response body, so no handler has to
// remember: what a caller reads off a tag is the visible count.
// services/shared/tag_usage.go is the single home for what the number means and
// for the enumeration of the places that still read the raw column; this comment
// deliberately does not restate that list.
//
// A tag with no visible rows counts zero, which is a missing key in the map.
func (s *TagService) applyVisibleUsageCounts(tags []*catalogm.Tag) error {
	ids := make([]uint, 0, len(tags)*2)
	for _, t := range tags {
		if t == nil {
			continue
		}
		ids = append(ids, t.ID)
		if t.Parent != nil {
			ids = append(ids, t.Parent.ID)
		}
		for i := range t.Children {
			ids = append(ids, t.Children[i].ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	counts, err := shared.ListedTagUsageCounts(s.db, ids)
	if err != nil {
		return err
	}
	for _, t := range tags {
		if t == nil {
			continue
		}
		t.UsageCount = counts[t.ID]
		if t.Parent != nil {
			t.Parent.UsageCount = counts[t.Parent.ID]
		}
		for i := range t.Children {
			t.Children[i].UsageCount = counts[t.Children[i].ID]
		}
	}
	return nil
}

// applyVisibleUsageCountsToSummaries is applyVisibleUsageCounts for the
// already-projected summary shape.
func (s *TagService) applyVisibleUsageCountsToSummaries(summaries []contracts.TagSummary) error {
	if len(summaries) == 0 {
		return nil
	}
	ids := make([]uint, len(summaries))
	for i := range summaries {
		ids[i] = summaries[i].ID
	}
	counts, err := shared.ListedTagUsageCounts(s.db, ids)
	if err != nil {
		return err
	}
	for i := range summaries {
		summaries[i].UsageCount = counts[summaries[i].ID]
	}
	return nil
}

// GetTag retrieves a tag by ID with relationships.
func (s *TagService) GetTag(tagID uint) (*catalogm.Tag, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var tag catalogm.Tag
	err := s.db.Preload("Parent").Preload("Children").Preload("Aliases").Preload("CreatedBy").First(&tag, tagID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get tag: %w", err)
	}

	if err := s.applyVisibleUsageCounts([]*catalogm.Tag{&tag}); err != nil {
		return nil, err
	}

	return &tag, nil
}

// GetTagBySlug retrieves a tag by slug with relationships.
func (s *TagService) GetTagBySlug(slug string) (*catalogm.Tag, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var tag catalogm.Tag
	err := s.db.Preload("Parent").Preload("Children").Preload("Aliases").Preload("CreatedBy").
		Where("slug = ?", slug).First(&tag).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get tag by slug: %w", err)
	}

	if err := s.applyVisibleUsageCounts([]*catalogm.Tag{&tag}); err != nil {
		return nil, err
	}

	return &tag, nil
}

// ListTags retrieves tags with optional filtering and sorting. search matches
// names and aliases on SearchTags' terms.
//
// When entityType is non-empty, the returned tags' UsageCount is replaced with
// the count of entity_tags rows for that specific entity type (per PSY-484).
// The persisted tag.usage_count column on the tags table is NOT mutated — it
// remains the global "applied across all entity types" count used by /tags
// browse. Sort by "usage" honours the per-entity-type count when entityType
// is set so the facet on each browse page lists the most-applicable tags
// first. entityType is validated against TagEntityTypes; an unknown value
// returns an error.
//
// entityType=="show" counts UPCOMING shows only, the set /shows lists for that
// one tag with no month or day window. The count knows nothing of a window or of
// other chosen tags, so a list narrowed by either can hold fewer.
//
// cities scopes the per-tag count to a set of (city, state) pairs. It is
// honoured only for entityType=="show", where it is the /shows page's active
// city filter. cities is ignored for every other
// entity type (no city-scoped facet exists for them today).
func (s *TagService) ListTags(category string, search string, parentID *uint, sort string, limit, offset int, entityType string, cities []contracts.CityStateFilter) ([]catalogm.Tag, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}
	if entityType != "" && !catalogm.IsValidTagEntityType(entityType) {
		return nil, 0, fmt.Errorf("invalid entity type: %s", entityType)
	}

	query := s.db.Model(&catalogm.Tag{})

	if category != "" {
		query = query.Where("category = ?", category)
	}
	if search != "" {
		query = query.Where(tagSearchMatchSQL, newTagSearch(search).binds())
	}
	if parentID != nil {
		query = query.Where("parent_id = ?", *parentID)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count tags: %w", err)
	}

	// The closest matches lead whichever sort was asked for.
	if search != "" {
		query = query.Select(tagSearchSelectSQL, newTagSearch(search).binds()).Order(tagSearchOrderSQL)
	} else {
		query = query.Select("tags.*")
	}

	switch sort {
	case "name":
		query = query.Order("name ASC")
	case "created":
		query = query.Order("created_at DESC")
	default: // "usage" or empty
		// ORDERED BY THE COUNT THIS PAGE WILL PRINT. The selection and the
		// rendered number come from one aggregate, so among tags matching a
		// search equally closely (all of them, without a search) the listing
		// cannot show a lower count above a higher one, which is what a reader
		// would otherwise read as a lower bound on the withheld rows.
		// See tag_counts.go.
		counts := s.visibleTagUsageCountQuery(entityType, cities)
		join, joinArgs := counts.leftJoin("tags.id")
		query = query.Joins(join, joinArgs...).Order(tagUsageCountOrderBySQL())
	}

	if limit <= 0 {
		limit = 50
	}
	query = query.Limit(limit).Offset(offset)

	var tags []catalogm.Tag
	if err := query.Find(&tags).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list tags: %w", err)
	}

	if entityType != "" && len(tags) > 0 {
		ids := make([]uint, len(tags))
		for i, t := range tags {
			ids[i] = t.ID
		}
		countByID, err := s.computeEntityTypeTagCounts(entityType, ids, cities)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to compute per-entity-type tag counts: %w", err)
		}
		for i := range tags {
			tags[i].UsageCount = int(countByID[tags[i].ID])
		}
		// NOT RE-SORTED. The ORDER BY above already ranked on this same
		// aggregate, so equally close tags arrive in the order these numbers describe;
		// re-sorting it would order a page by a key it was not selected with.
		return tags, total, nil
	}

	// The GLOBAL count, from the aggregate the ORDER BY above ranked on, so the
	// number printed beside a tag is the number that put it on this page.
	if err := s.applyVisibleUsageCounts(tagPointers(tags)); err != nil {
		return nil, 0, fmt.Errorf("failed to compute visible tag usage counts: %w", err)
	}

	return tags, total, nil
}

// tagPointers addresses each element of tags so a helper can write back into the
// slice rather than into a copy.
func tagPointers(tags []catalogm.Tag) []*catalogm.Tag {
	out := make([]*catalogm.Tag, len(tags))
	for i := range tags {
		out[i] = &tags[i]
	}
	return out
}

// computeEntityTypeTagCounts returns a map of tag_id → usage count scoped to
// the given entity type, for the provided tag IDs.
//
// For most entity types this is the direct count of `entity_tags` rows where
// `entity_type = ? AND tag_id IN (?)`. For `show` and `festival` the count
// is computed *transitively* through the lineup (PSY-499): a show matches a
// tag when any billed artist has it, even though no show is directly tagged
// with genre/locale tags. This keeps the facet count honest ("shoegaze: 3
// shows" instead of the misleading "0" when 3 shows have shoegaze-tagged
// artists on the bill). The show count covers upcoming shows only.
//
// cities further narrows the show count to the active city filter.
// It applies only to entityType=="show"; it is ignored for every other type.
//
// Tags absent from the relevant tables get 0 (missing from the returned map).
func (s *TagService) computeEntityTypeTagCounts(entityType string, tagIDs []uint, cities []contracts.CityStateFilter) (map[uint]int64, error) {
	// One aggregate per scope, shared with the listing's ORDER BY so the number
	// rendered here is the number that chose this page. See tag_counts.go.
	return s.visibleTagUsageCountQuery(entityType, cities).countsFor(s.db, tagIDs)
}

// UpdateTag updates a tag's fields.
//
// A new name keeps the old one as an alias (see keepFormerTagName), in the same
// transaction as the rename.
//
// links carries the outbound-link columns; a nil member leaves its column
// alone, so a caller that does not offer the fields cannot clear them. The
// caller has already run any supplied value through the shared social-URL gate.
func (s *TagService) UpdateTag(tagID uint, name *string, description *string, parentID *uint, category *string, isOfficial *bool, links catalogm.TagLinks) (*catalogm.Tag, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Locked, so the name read here is the one this update replaces: a
		// concurrent rename or merge finishes first or waits.
		var tag catalogm.Tag
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&tag, tagID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrTagNotFound(tagID)
			}
			return fmt.Errorf("failed to get tag: %w", err)
		}
		formerName := tag.Name

		updates := map[string]interface{}{}
		if name != nil {
			updates["name"] = *name
			// Regenerate slug
			baseSlug := utils.GenerateSlug(*name)
			slug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
				var count int64
				tx.Model(&catalogm.Tag{}).Where("slug = ? AND id != ?", candidate, tagID).Count(&count)
				return count > 0
			})
			updates["slug"] = slug
		}
		if description != nil {
			updates["description"] = *description
		}
		if parentID != nil {
			// Hierarchy edits go through the same cycle + category guard that
			// SetTagParent uses. Keep the check here so any caller
			// that sets parent_id via generic update can't bypass validation.
			if tag.Category != catalogm.TagCategoryGenre {
				return apperrors.ErrTagHierarchyNotGenre(tag.Name, tag.Category)
			}
			if err := validateTagParent(tx, &tag, parentID); err != nil {
				return err
			}
			updates["parent_id"] = *parentID
		}
		if category != nil {
			if !catalogm.IsValidTagCategory(*category) {
				return fmt.Errorf("invalid tag category: %s", *category)
			}
			updates["category"] = *category
		}
		if isOfficial != nil {
			updates["is_official"] = *isOfficial
		}
		maps.Copy(updates, links.Columns())

		if len(updates) == 0 {
			return nil
		}
		if err := tx.Model(&tag).Updates(updates).Error; err != nil {
			return fmt.Errorf("failed to update tag: %w", err)
		}
		if name != nil && *name != formerName {
			return keepFormerTagName(tx, tagID, formerName, *name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return s.GetTag(tagID)
}

// keepFormerTagName makes a renamed tag's former name an alias of it, so typing
// that name still finds the tag. It runs in the rename's transaction.
//
// The new name stops being an alias of the same tag, so a tag is never its own
// alias; that is also what lets a tag be renamed back. A change of case alone
// leaves no alias. A former name that is already an alias, of this tag or of
// another, stays where it is: an alias names one tag, and a rename does not take
// it from the tag that has it.
func keepFormerTagName(tx *gorm.DB, tagID uint, formerName, newName string) error {
	if err := tx.Exec("DELETE FROM tag_aliases WHERE tag_id = ? AND LOWER(alias) = LOWER(?)",
		tagID, newName).Error; err != nil {
		return fmt.Errorf("failed to drop the alias the tag is now named: %w", err)
	}
	if err := tx.Exec(`
		INSERT INTO tag_aliases (tag_id, alias)
		SELECT CAST(? AS bigint), CAST(? AS varchar)
		 WHERE LOWER(?) <> LOWER(?)
		ON CONFLICT (LOWER(alias)) DO NOTHING
	`, tagID, formerName, formerName, newName).Error; err != nil {
		return fmt.Errorf("failed to keep the former tag name as an alias: %w", err)
	}
	return nil
}

// DeleteTag deletes a tag, its former slugs, and all associated data (cascaded
// by FK).
func (s *TagService) DeleteTag(tagID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Delete(&catalogm.Tag{}, tagID)
		if result.Error != nil {
			return fmt.Errorf("failed to delete tag: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return apperrors.ErrTagNotFound(tagID)
		}
		return dropFormerSlugs(tx, entityTypeTag, tagID)
	})
}

// ──────────────────────────────────────────────
// Entity tagging
// ──────────────────────────────────────────────

// AddTagToEntity applies a tag to an entity. Supports tag ID or name (with alias resolution).
// If tagName is provided and no existing tag or alias matches, creates the tag inline
// for contributor+ users. The category parameter is used when creating new tags (defaults to "other").
//
// PSY-354: collections enforce a per-entity cap (MaxCollectionTags = 10). The
// cap is checked HERE (before tag resolution / inline creation) so the same
// limit applies whether the request comes through the dedicated
// /collections/{slug}/tags endpoint or the polymorphic
// /entities/collection/{id}/tags endpoint. Other entity types are uncapped
// today; the if-statement keeps the bounded knowledge to the one entity that
// has a cap rather than threading a per-entity-type limit map through.
//
// Collections are also the one entity type with an edit rule
// (requireCollectionTaggableBy). It precedes the cap and the tag lookup, so a
// refused caller learns nothing about either and mints no tag.
func (s *TagService) AddTagToEntity(tagID uint, tagName string, entityType string, entityID uint, userID uint, category string) (*catalogm.EntityTag, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if !catalogm.IsValidTagEntityType(entityType) {
		return nil, fmt.Errorf("invalid entity type: %s", entityType)
	}

	if entityType == catalogm.TagEntityCollection {
		if err := s.requireCollectionTaggableBy(entityID, tagID, userID); err != nil {
			return nil, err
		}

		var existingCount int64
		if err := s.db.Model(&catalogm.EntityTag{}).
			Where("entity_type = ? AND entity_id = ?", entityType, entityID).
			Count(&existingCount).Error; err != nil {
			return nil, fmt.Errorf("failed to count collection tags: %w", err)
		}
		if int(existingCount) >= contracts.MaxCollectionTags {
			return nil, apperrors.ErrCollectionTagLimitExceeded(int(existingCount), contracts.MaxCollectionTags)
		}
	}

	// Resolve tag by ID or name
	var tag *catalogm.Tag
	var createdInline bool
	// Loaded at most once, by the paths that need the caller's standing.
	var caller *authm.User
	if tagID > 0 {
		var t catalogm.Tag
		if err := s.db.First(&t, tagID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrTagNotFound(tagID)
			}
			return nil, fmt.Errorf("failed to get tag: %w", err)
		}
		tag = &t
	} else if tagName != "" {
		// Before any creation gate: applying a tag that exists is not creating
		// one, whatever the caller typed for it.
		existing, err := s.findTagByTypedName(tagName, category)
		if err != nil {
			return nil, err
		}
		tag = existing
		if tag == nil {
			loaded, loadErr := s.loadCallerTier(userID)
			if loadErr != nil {
				return nil, loadErr
			}
			caller = loaded
			created, createErr := s.createTagInline(tagName, category, caller)
			if createErr != nil {
				return nil, createErr
			}
			tag = created
			createdInline = true
		}
	} else {
		return nil, fmt.Errorf("tag_id or tag_name is required")
	}

	// The RESOLVED tag's STORED category governs, not the category on the
	// request: the request's category is a hint for inline creation, and a
	// caller naming an existing tag may send any category or none. This gate is
	// the one that governs every application.
	//
	// The caller's row is read only when the category can refuse, so an
	// ungated application stays the write it was.
	if catalogm.IsTierGatedTagCategory(tag.Category) {
		if caller == nil {
			loaded, loadErr := s.loadCallerTier(userID)
			if loadErr != nil {
				return nil, loadErr
			}
			caller = loaded
		}
		if err := requireMembershipTier(caller, tag.Category); err != nil {
			return nil, err
		}
	}

	// Check for existing application
	var existing catalogm.EntityTag
	err := s.db.Where("tag_id = ? AND entity_type = ? AND entity_id = ?", tag.ID, entityType, entityID).
		First(&existing).Error
	if err == nil {
		return nil, apperrors.ErrEntityTagExists(tag.ID, entityType, entityID)
	}

	entityTag := &catalogm.EntityTag{
		TagID:         tag.ID,
		EntityType:    entityType,
		EntityID:      entityID,
		AddedByUserID: userID,
	}

	if err := s.db.Create(entityTag).Error; err != nil {
		return nil, fmt.Errorf("failed to add tag to entity: %w", err)
	}

	// Increment usage count atomically
	s.db.Model(&catalogm.Tag{}).Where("id = ?", tag.ID).
		Update("usage_count", gorm.Expr("usage_count + 1"))

	// Auto-upvote for the creator when tag was created inline
	if createdInline {
		autoVote := catalogm.TagVote{
			TagID:      tag.ID,
			EntityType: entityType,
			EntityID:   entityID,
			UserID:     userID,
			Vote:       1,
		}
		// Fire-and-forget: don't fail the parent operation
		s.db.Create(&autoVote)
	}

	return entityTag, nil
}

// requireCollectionTaggableBy refuses a caller who may not add tags to a
// collection: Collection.TagsEditableBy, or an admin on a public collection.
//
// A collection that is missing, or private to somebody else, gets the answer
// the polymorphic tag routes give for an entity the caller may not see, admins
// included. tagID is only echoed in it.
func (s *TagService) requireCollectionTaggableBy(collectionID, tagID, userID uint) error {
	var collection communitym.Collection
	err := s.db.Select("id", "slug", "creator_id", "is_public", "collaborative").
		First(&collection, collectionID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperrors.ErrEntityTagNotFound(tagID, catalogm.TagEntityCollection, collectionID)
	}
	if err != nil {
		return fmt.Errorf("failed to look up collection: %w", err)
	}
	if collection.TagsEditableBy(userID) {
		return nil
	}
	if !collection.IsPublic {
		return apperrors.ErrEntityTagNotFound(tagID, catalogm.TagEntityCollection, collectionID)
	}
	caller, err := s.loadCallerTier(userID)
	if err != nil {
		return err
	}
	if !caller.IsAdmin {
		return apperrors.ErrCollectionForbidden(collection.Slug)
	}
	return nil
}

// requireMembershipTier is the membership rule, spelled once. category is the
// tag's own category and appears in the refusal, so the caller is told which
// rule it hit.
func requireMembershipTier(caller *authm.User, category string) error {
	if !catalogm.IsTierGatedTagCategory(category) {
		return nil
	}
	if !caller.HasTrustedTier() {
		return apperrors.ErrTagCategoryTierOnly(category)
	}
	return nil
}

// loadCallerTier reads the columns the tag write gates decide on, and nothing
// else: the row also carries a password hash and a profile.
func (s *TagService) loadCallerTier(userID uint) (*authm.User, error) {
	var user authm.User
	if err := s.db.Select("id", "user_tier", "is_admin").First(&user, userID).Error; err != nil {
		return nil, fmt.Errorf("failed to look up user: %w", err)
	}
	return &user, nil
}

// findTagByTypedName returns the existing tag a typed name means, or nil.
//
// Keys are tried in priority order. The exact stored name wins, then an exact
// alias: a tag may be created under a name another tag was renamed from, and
// that name then means the tag that bears it. Next is the normalized form (rows
// stored slug-shaped before names were kept as typed). None of those is scoped by category. The rest match only within the REQUESTED
// category, or within the descriptive ones when the request names none: the
// derived slug, then the name and the aliases with spacing and punctuation
// ignored. They are loose enough that, unscoped, a crew tag would answer a genre
// request, and the endpoint returns no body to say so.
func (s *TagService) findTagByTypedName(typed, category string) (*catalogm.Tag, error) {
	name := strings.TrimSpace(typed)
	firstOf := func(lookup *gorm.DB) (*catalogm.Tag, error) {
		var found []catalogm.Tag
		if err := lookup.Order("id ASC").Limit(1).Find(&found).Error; err != nil {
			return nil, fmt.Errorf("failed to find tag by name: %w", err)
		}
		if len(found) == 0 {
			return nil, nil
		}
		return &found[0], nil
	}

	if tag, err := firstOf(s.db.Where("LOWER(name) = LOWER(?)", name)); err != nil || tag != nil {
		return tag, err
	}
	if tag, err := s.ResolveAlias(name); err != nil || tag != nil {
		return tag, err
	}

	var lookups []*gorm.DB
	if normalized := NormalizeTagName(name); len(normalized) >= minNormalizedTagNameLength {
		binds := newTagSearch(name).binds()
		inCategory := func() *gorm.DB {
			if category == "" {
				return s.db.Where(descriptiveTagCategorySQL("tags"))
			}
			return s.db.Where("category = ?", category)
		}
		lookups = append(lookups,
			s.db.Where("LOWER(name) = LOWER(?)", normalized),
			inCategory().Where("slug = ?", utils.GenerateSlug(normalized)),
			inCategory().Where(tagTextIsQueryFoldedSQL("tags.name"), binds),
			inCategory().Where(tagAliasExistsSQL(tagTextIsQueryFoldedSQL("alias")), binds),
		)
	}
	for _, lookup := range lookups {
		if tag, err := firstOf(lookup); err != nil || tag != nil {
			return tag, err
		}
	}
	return nil, nil
}

// minNormalizedTagNameLength is the shortest normalized name that may be
// created or matched loosely.
const minNormalizedTagNameLength = 2

// createTagInline creates a new tag as part of the AddTagToEntity flow,
// recording user as its creator. The caller has already established, through
// findTagByTypedName, that the name means no existing tag.
func (s *TagService) createTagInline(tagName string, category string, user *authm.User) (*catalogm.Tag, error) {
	// Gate on trust tier: new_user cannot create tags
	if user.UserTier == "new_user" && !user.IsAdmin {
		return nil, apperrors.ErrTagCreationForbidden()
	}

	// The NAME is stored as typed, trimmed; the SLUG is derived from it. Same
	// split as CreateTag, so a tag reads the same whichever path minted it. The
	// normalized form is not stored, but it still bounds the name.
	name := strings.TrimSpace(tagName)
	normalized := NormalizeTagName(name)
	if len(normalized) < minNormalizedTagNameLength {
		return nil, apperrors.ErrTagNameInvalid("must be at least 2 characters after normalization")
	}
	if len(normalized) > 50 {
		return nil, apperrors.ErrTagNameInvalid("must be 50 characters or fewer after normalization")
	}
	// The stored value is the typed one, and normalization can only shorten, so
	// the bound above does not reach it: a name that is mostly punctuation
	// normalizes short and would still overflow the column.
	if len(name) > catalogm.MaxTagNameLength {
		return nil, apperrors.ErrTagNameInvalid(fmt.Sprintf("must be %d characters or fewer", catalogm.MaxTagNameLength))
	}

	if category == "" {
		category = catalogm.TagCategoryOther
	}
	if !catalogm.IsValidTagCategory(category) {
		return nil, fmt.Errorf("invalid tag category: %s", category)
	}

	// The membership gate precedes the mint gate because the mint refusal tells
	// the caller to apply an existing tag of the category instead, and a caller
	// who may not apply one must not be sent there.
	if err := requireMembershipTier(user, category); err != nil {
		return nil, err
	}

	// Admin-mint gate. It refuses only an actual CREATE: a caller naming a crew
	// tag that already exists never reaches here, and is subject to the
	// membership gate that governs every application.
	if catalogm.IsAdminMintOnlyTagCategory(category) && !user.IsAdmin {
		return nil, apperrors.ErrTagCategoryAdminOnly(category)
	}

	// Slugs are unique across categories while the duplicate lookup's slug key is
	// scoped to one, so a tag of another category may hold the base slug.
	slug := utils.GenerateUniqueSlug(utils.GenerateSlug(normalized), func(candidate string) bool {
		var count int64
		s.db.Model(&catalogm.Tag{}).Where("slug = ?", candidate).Count(&count)
		return count > 0
	})

	tag := &catalogm.Tag{
		Name:            name,
		Slug:            slug,
		Category:        category,
		IsOfficial:      false,
		CreatedByUserID: &user.ID,
	}

	if err := s.db.Create(tag).Error; err != nil {
		return nil, fmt.Errorf("failed to create tag: %w", err)
	}

	return tag, nil
}

// NormalizeTagName normalizes a tag name for consistent storage.
// Lowercases, replaces whitespace with hyphens, strips non-alphanumeric
// except hyphens, collapses multiple hyphens, and trims.
func NormalizeTagName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	// Replace whitespace with hyphens
	name = regexp.MustCompile(`\s+`).ReplaceAllString(name, "-")
	// Strip non-alphanumeric except hyphens
	name = regexp.MustCompile(`[^a-z0-9-]`).ReplaceAllString(name, "")
	// Collapse multiple hyphens
	name = regexp.MustCompile(`-+`).ReplaceAllString(name, "-")
	// Trim hyphens from edges
	name = strings.Trim(name, "-")
	return name
}

// RemoveTagFromEntity removes a tag from an entity, with its votes. userID is
// the caller. A tier-gated category answers to requireMembershipTier, whoever
// applied the tag; every other category answers to requireRemovableBy.
func (s *TagService) RemoveTagFromEntity(tagID uint, entityType string, entityID uint, userID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	// The membership gate in the other direction: stripping the booker that did
	// put on a show is the same claim about a named party as attaching one that
	// did not. It precedes the lookup of the application, so a caller below the
	// tier gets one answer whether or not the tag is applied.
	//
	// A tag id matching no row has no category, so it falls through to that
	// lookup, which answers "not applied".
	var tag catalogm.Tag
	err := s.db.Select("id", "category").First(&tag, tagID).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("failed to get tag: %w", err)
	}
	tierGated := catalogm.IsTierGatedTagCategory(tag.Category)
	if tierGated {
		caller, loadErr := s.loadCallerTier(userID)
		if loadErr != nil {
			return loadErr
		}
		if gateErr := requireMembershipTier(caller, tag.Category); gateErr != nil {
			return gateErr
		}
	}

	var application catalogm.EntityTag
	err = s.db.Where("tag_id = ? AND entity_type = ? AND entity_id = ?", tagID, entityType, entityID).
		First(&application).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return apperrors.ErrEntityTagNotFound(tagID, entityType, entityID)
	}
	if err != nil {
		return fmt.Errorf("failed to get entity tag: %w", err)
	}
	if !tierGated {
		if ownerErr := s.requireRemovableBy(&application, userID); ownerErr != nil {
			return ownerErr
		}
	}

	return s.deleteTagApplication(&application)
}

// requireRemovableBy is the ownership rule for removing a tag application: the
// user who applied the tag, the creator of the collection it is on, or an admin.
// A collection is the only entity whose creator has this right.
//
// It assumes the caller may see the entity: its refusal confirms that the tag
// is applied.
func (s *TagService) requireRemovableBy(application *catalogm.EntityTag, userID uint) error {
	if application.AddedByUserID == userID {
		return nil
	}
	if application.EntityType == catalogm.TagEntityCollection {
		var owned int64
		if err := s.db.Model(&communitym.Collection{}).
			Where("id = ? AND creator_id = ?", application.EntityID, userID).
			Count(&owned).Error; err != nil {
			return fmt.Errorf("failed to look up collection creator: %w", err)
		}
		if owned > 0 {
			return nil
		}
	}
	caller, err := s.loadCallerTier(userID)
	if err != nil {
		return err
	}
	if !caller.IsAdmin {
		return apperrors.ErrEntityTagRemoveForbidden(application.EntityType == catalogm.TagEntityCollection)
	}
	return nil
}

// deleteTagApplication deletes the application it is given, its votes and its
// share of usage_count, or nothing at all.
//
// The delete matches the row's id AND its tag and entity. The id keeps it off a
// later application of the same tag by somebody else, which the caller was
// never authorized against; the rest keeps it off a row that a merge has moved
// to another tag or entity since it was read.
//
// Rows are locked in the order tags, entity_tags, tag_votes, the same as entity
// deletion (deleteEntityRefs) and MergeTags. Any other order here can deadlock
// with them.
func (s *TagService) deleteTagApplication(application *catalogm.EntityTag) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		// Floored at 0: the counter is known to drift.
		if err := tx.Model(&catalogm.Tag{}).Where("id = ?", application.TagID).
			Update("usage_count", gorm.Expr("GREATEST(usage_count - 1, 0)")).Error; err != nil {
			return fmt.Errorf("failed to release tag usage count: %w", err)
		}

		result := tx.Where("id = ? AND tag_id = ? AND entity_type = ? AND entity_id = ?",
			application.ID, application.TagID, application.EntityType, application.EntityID).
			Delete(&catalogm.EntityTag{})
		if result.Error != nil {
			return fmt.Errorf("failed to remove tag from entity: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return apperrors.ErrEntityTagNotFound(application.TagID, application.EntityType, application.EntityID)
		}

		if err := tx.Where("tag_id = ? AND entity_type = ? AND entity_id = ?",
			application.TagID, application.EntityType, application.EntityID).
			Delete(&catalogm.TagVote{}).Error; err != nil {
			return fmt.Errorf("failed to remove tag votes: %w", err)
		}
		return nil
	})
}

// entityTagVotes is the votes on one tag of one entity. UserVote is the
// caller's own, nil when there is none.
type entityTagVotes struct {
	TagID     uint
	Upvotes   int
	Downvotes int
	UserVote  *int
}

// entityTagVotesByTag reads the votes on every tag of an entity, keyed by tag.
// A tag with no votes is absent.
func (s *TagService) entityTagVotesByTag(entityType string, entityID, userID uint) (map[uint]entityTagVotes, error) {
	var rows []entityTagVotes
	err := s.db.Model(&catalogm.TagVote{}).
		Select(`tag_id,
			COUNT(*) FILTER (WHERE vote = 1) AS upvotes,
			COUNT(*) FILTER (WHERE vote = -1) AS downvotes,
			MAX(vote) FILTER (WHERE user_id = ?) AS user_vote`, userID).
		Where("entity_type = ? AND entity_id = ?", entityType, entityID).
		Group("tag_id").
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to count entity tag votes: %w", err)
	}
	byTag := make(map[uint]entityTagVotes, len(rows))
	for _, row := range rows {
		byTag[row.TagID] = row
	}
	return byTag, nil
}

// sortEntityTags is the order an entity's tags are drawn in, which decides the
// ones a collapsed list shows: tags with more downvotes than upvotes last, then
// by vote confidence, then by how widely the tag is used, then by name.
//
// usage is the VISIBLE count: ordering by the stored one would publish withheld
// rows as a rank.
func sortEntityTags(tags []contracts.EntityTagResponse, usage map[uint]int) {
	netNegative := func(t contracts.EntityTagResponse) int {
		if t.Downvotes > t.Upvotes {
			return 1
		}
		return 0
	}
	slices.SortFunc(tags, func(a, b contracts.EntityTagResponse) int {
		return cmp.Or(
			cmp.Compare(netNegative(a), netNegative(b)),
			cmp.Compare(b.WilsonScore, a.WilsonScore),
			cmp.Compare(usage[b.TagID], usage[a.TagID]),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.TagID, b.TagID),
		)
	})
}

// ListEntityTags lists all tags on an entity with vote counts, in
// sortEntityTags' order. Pass userID=0 for unauthenticated requests.
func (s *TagService) ListEntityTags(entityType string, entityID uint, userID uint) ([]contracts.EntityTagResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Get entity tags with tag info and added-by user
	var entityTags []catalogm.EntityTag
	err := s.db.Preload("Tag").Preload("AddedBy").
		Where("entity_type = ? AND entity_id = ?", entityType, entityID).
		Find(&entityTags).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list entity tags: %w", err)
	}

	votes, err := s.entityTagVotesByTag(entityType, entityID, userID)
	if err != nil {
		return nil, err
	}
	tagIDs := make([]uint, len(entityTags))
	for i, et := range entityTags {
		tagIDs[i] = et.TagID
	}
	usage, err := shared.ListedTagUsageCounts(s.db, tagIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to count tag usage: %w", err)
	}

	responses := make([]contracts.EntityTagResponse, len(entityTags))
	for i, et := range entityTags {
		tally := votes[et.TagID]
		resp := contracts.EntityTagResponse{
			TagID:       et.TagID,
			Name:        et.Tag.Name,
			Slug:        et.Tag.Slug,
			Category:    et.Tag.Category,
			IsOfficial:  et.Tag.IsOfficial,
			Upvotes:     tally.Upvotes,
			Downvotes:   tally.Downvotes,
			WilsonScore: wilsonScore(tally.Upvotes, tally.Downvotes),
			UserVote:    tally.UserVote,
		}

		// Attribution (PSY-479): always surface the FK + timestamp so the
		// frontend can render a provenance line on the hover card. AddedBy
		// is preloaded above; copy the loaded fields by value so the response
		// owns its memory and the loop variable can be reused. Username is a
		// pointer because some legacy/seed users have username=null — let the
		// frontend distinguish that ("Source: system seed") from a real user.
		addedByID := et.AddedByUserID
		resp.AddedByUserID = &addedByID
		addedAt := et.CreatedAt
		resp.AddedAt = &addedAt
		if et.AddedBy.Username != nil && *et.AddedBy.Username != "" {
			username := *et.AddedBy.Username
			resp.AddedByUsername = &username
		}

		responses[i] = resp
	}
	sortEntityTags(responses, usage)

	return responses, nil
}

// ──────────────────────────────────────────────
// Voting
// ──────────────────────────────────────────────

// VoteOnTag adds or updates a vote on a tag-entity pair.
func (s *TagService) VoteOnTag(tagID uint, entityType string, entityID uint, userID uint, isUpvote bool) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	// Verify the tag is actually applied to this entity
	var entityTag catalogm.EntityTag
	err := s.db.Where("tag_id = ? AND entity_type = ? AND entity_id = ?", tagID, entityType, entityID).
		First(&entityTag).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrEntityTagNotFound(tagID, entityType, entityID)
		}
		return fmt.Errorf("failed to verify entity tag: %w", err)
	}

	voteValue := -1
	if isUpvote {
		voteValue = 1
	}

	// Upsert vote
	var existing catalogm.TagVote
	err = s.db.Where("tag_id = ? AND entity_type = ? AND entity_id = ? AND user_id = ?",
		tagID, entityType, entityID, userID).First(&existing).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		vote := catalogm.TagVote{
			TagID:      tagID,
			EntityType: entityType,
			EntityID:   entityID,
			UserID:     userID,
			Vote:       voteValue,
		}
		if err := s.db.Create(&vote).Error; err != nil {
			return fmt.Errorf("failed to create vote: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("failed to check existing vote: %w", err)
	} else {
		if err := s.db.Model(&existing).Update("vote", voteValue).Error; err != nil {
			return fmt.Errorf("failed to update vote: %w", err)
		}
	}

	return nil
}

// RemoveTagVote removes a user's vote on a tag-entity pair.
func (s *TagService) RemoveTagVote(tagID uint, entityType string, entityID uint, userID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	result := s.db.Where("tag_id = ? AND entity_type = ? AND entity_id = ? AND user_id = ?",
		tagID, entityType, entityID, userID).Delete(&catalogm.TagVote{})
	if result.Error != nil {
		return fmt.Errorf("failed to remove vote: %w", result.Error)
	}

	return nil
}

// ──────────────────────────────────────────────
// Aliases
// ──────────────────────────────────────────────

// CreateAlias creates a new alias for a tag.
func (s *TagService) CreateAlias(tagID uint, alias string) (*catalogm.TagAlias, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify tag exists
	var tag catalogm.Tag
	if err := s.db.First(&tag, tagID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrTagNotFound(tagID)
		}
		return nil, fmt.Errorf("failed to get tag: %w", err)
	}

	// Check for duplicate alias (case-insensitive)
	var existing catalogm.TagAlias
	if err := s.db.Where("LOWER(alias) = LOWER(?)", alias).First(&existing).Error; err == nil {
		return nil, apperrors.ErrTagAliasExists(alias)
	}

	// Also check if alias matches an existing tag name
	var existingTag catalogm.Tag
	if err := s.db.Where("LOWER(name) = LOWER(?)", alias).First(&existingTag).Error; err == nil {
		return nil, apperrors.ErrTagAliasExists(alias)
	}

	tagAlias := &catalogm.TagAlias{
		TagID: tagID,
		Alias: alias,
	}

	if err := s.db.Create(tagAlias).Error; err != nil {
		return nil, fmt.Errorf("failed to create alias: %w", err)
	}

	return tagAlias, nil
}

// DeleteAlias removes a tag alias.
func (s *TagService) DeleteAlias(aliasID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	result := s.db.Delete(&catalogm.TagAlias{}, aliasID)
	if result.Error != nil {
		return fmt.Errorf("failed to delete alias: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("alias not found")
	}

	return nil
}

// ListAliases lists all aliases for a tag.
func (s *TagService) ListAliases(tagID uint) ([]catalogm.TagAlias, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var aliases []catalogm.TagAlias
	if err := s.db.Where("tag_id = ?", tagID).Order("alias ASC").Find(&aliases).Error; err != nil {
		return nil, fmt.Errorf("failed to list aliases: %w", err)
	}

	return aliases, nil
}

// ListAllAliases returns aliases across all tags paired with their canonical
// tag info. Supports a case-insensitive substring search against either the
// alias text or the canonical tag name. Default limit 50, max 500.
func (s *TagService) ListAllAliases(search string, limit, offset int) ([]contracts.TagAliasListing, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}

	query := s.db.
		Table("tag_aliases AS ta").
		Joins("JOIN tags AS t ON t.id = ta.tag_id")

	if search != "" {
		pattern := shared.LikePattern(strings.ToLower(search))
		query = query.Where("LOWER(ta.alias) LIKE ? OR LOWER(t.name) LIKE ?", pattern, pattern)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count aliases: %w", err)
	}

	var items []contracts.TagAliasListing
	err := query.
		Select(`ta.id AS id,
			ta.alias AS alias,
			ta.tag_id AS tag_id,
			t.name AS tag_name,
			t.slug AS tag_slug,
			t.category AS tag_category,
			t.is_official AS tag_is_official,
			ta.created_at AS created_at`).
		Order("ta.alias ASC").
		Limit(limit).
		Offset(offset).
		Scan(&items).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list aliases: %w", err)
	}

	if items == nil {
		items = []contracts.TagAliasListing{}
	}
	return items, total, nil
}

// BulkImportAliases imports a list of `{alias, canonical}` pairs in one call.
// `canonical` is resolved by slug or exact name (case-insensitive). Rows with
// unknown canonicals, empty fields, or aliases that collide with existing
// aliases/tag-names are skipped and reported so the admin can see what went
// wrong. Within the same batch, earlier rows take precedence over later rows
// that would collide with them.
func (s *TagService) BulkImportAliases(items []contracts.BulkAliasImportItem) (*contracts.BulkAliasImportResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	result := &contracts.BulkAliasImportResult{Skipped: []contracts.BulkAliasImportSkipped{}}
	seenInBatch := map[string]struct{}{}

	for i, item := range items {
		row := i + 1
		alias := strings.TrimSpace(item.Alias)
		canonical := strings.TrimSpace(item.Canonical)

		if alias == "" || canonical == "" {
			result.Skipped = append(result.Skipped, contracts.BulkAliasImportSkipped{
				Row:       row,
				Alias:     alias,
				Canonical: canonical,
				Reason:    "alias and canonical are required",
			})
			continue
		}

		aliasLower := strings.ToLower(alias)
		if _, dup := seenInBatch[aliasLower]; dup {
			result.Skipped = append(result.Skipped, contracts.BulkAliasImportSkipped{
				Row:       row,
				Alias:     alias,
				Canonical: canonical,
				Reason:    "duplicate alias in batch",
			})
			continue
		}

		var tag catalogm.Tag
		err := s.db.Where("LOWER(slug) = LOWER(?) OR LOWER(name) = LOWER(?)", canonical, canonical).
			First(&tag).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				result.Skipped = append(result.Skipped, contracts.BulkAliasImportSkipped{
					Row:       row,
					Alias:     alias,
					Canonical: canonical,
					Reason:    fmt.Sprintf("canonical tag '%s' not found", canonical),
				})
				continue
			}
			return nil, fmt.Errorf("failed to resolve canonical tag: %w", err)
		}

		var existingAlias catalogm.TagAlias
		if err := s.db.Where("LOWER(alias) = LOWER(?)", alias).First(&existingAlias).Error; err == nil {
			reason := fmt.Sprintf("alias already maps to tag ID %d", existingAlias.TagID)
			if existingAlias.TagID == tag.ID {
				reason = "alias already exists for this tag"
			}
			result.Skipped = append(result.Skipped, contracts.BulkAliasImportSkipped{
				Row:       row,
				Alias:     alias,
				Canonical: canonical,
				Reason:    reason,
			})
			continue
		}

		var nameConflict catalogm.Tag
		if err := s.db.Where("LOWER(name) = LOWER(?)", alias).First(&nameConflict).Error; err == nil {
			result.Skipped = append(result.Skipped, contracts.BulkAliasImportSkipped{
				Row:       row,
				Alias:     alias,
				Canonical: canonical,
				Reason:    "alias collides with existing tag name",
			})
			continue
		}

		if err := s.db.Create(&catalogm.TagAlias{TagID: tag.ID, Alias: alias}).Error; err != nil {
			result.Skipped = append(result.Skipped, contracts.BulkAliasImportSkipped{
				Row:       row,
				Alias:     alias,
				Canonical: canonical,
				Reason:    fmt.Sprintf("create failed: %v", err),
			})
			continue
		}

		seenInBatch[aliasLower] = struct{}{}
		result.Imported++
	}

	return result, nil
}

// ResolveAlias resolves an alias to its canonical tag.
func (s *TagService) ResolveAlias(alias string) (*catalogm.Tag, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var tagAlias catalogm.TagAlias
	err := s.db.Where("LOWER(alias) = LOWER(?)", alias).First(&tagAlias).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to resolve alias: %w", err)
	}

	var tag catalogm.Tag
	if err := s.db.First(&tag, tagAlias.TagID).Error; err != nil {
		return nil, fmt.Errorf("failed to get canonical tag: %w", err)
	}

	return &tag, nil
}

// ──────────────────────────────────────────────
// Utility
// ──────────────────────────────────────────────

// SearchTags searches tag names and aliases, ignoring case, spacing and
// punctuation, closest matches first (see tagSearch). If category is non-empty,
// results are filtered to that category.
//
// For each returned tag, MatchedAlias is populated with the specific alias
// that matched the query when the match came through `tag_aliases` rather
// than `tags.name`. This lets the autocomplete UI show the canonical form
// alongside the typed alias for transparency ("matched `punk-rock`"). If
// the tag's name matches directly, MatchedAlias is left empty even when
// an alias also happens to match — the canonical form is the signal.
func (s *TagService) SearchTags(query string, limit int, category string) ([]contracts.TagSearchResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if limit <= 0 {
		limit = 10
	}

	search := newTagSearch(query)
	db := s.db.Where(tagSearchMatchSQL, search.binds())

	if category != "" {
		db = db.Where("category = ?", category)
	}

	// The closest matches lead. Equally close ones are
	// ORDERED BY THE COUNT THIS RESPONSE WILL PRINT, on ListTags' terms: the raw
	// column both SELECTED the rows (the limit is applied to that order) and
	// ranked them, while the number rendered beside each is the visible count, so
	// a tag applied only to gated entities could outrank one with public rows and
	// its position would state a lower bound on what its 0 withholds. Global
	// scope, because this route has no entity_type facet. See tag_counts.go.
	counts := s.visibleTagUsageCountQuery("", nil)
	join, joinArgs := counts.leftJoin("tags.id")

	var tags []catalogm.Tag
	err := db.Model(&catalogm.Tag{}).
		Select(tagSearchSelectSQL, search.binds()).
		Joins(join, joinArgs...).
		Order(tagSearchOrderSQL).
		Order(tagUsageCountOrderBySQL()).
		Limit(limit).
		Find(&tags).Error
	if err != nil {
		return nil, fmt.Errorf("failed to search tags: %w", err)
	}

	if err := s.applyVisibleUsageCounts(tagPointers(tags)); err != nil {
		return nil, fmt.Errorf("failed to compute visible tag usage counts: %w", err)
	}

	results := make([]contracts.TagSearchResult, len(tags))
	tagIDs := make([]uint, len(tags))
	for i, tag := range tags {
		results[i] = contracts.TagSearchResult{Tag: tag}
		tagIDs[i] = tag.ID
	}
	if len(tagIDs) > 0 {
		// Alphabetical, so the credited alias is the same on every read when a
		// tag has several matching ones.
		var aliases []catalogm.TagAlias
		if err := s.db.Where("tag_id IN ?", tagIDs).Order("alias ASC").Find(&aliases).Error; err != nil {
			return nil, fmt.Errorf("failed to load aliases: %w", err)
		}
		if err := search.creditAliases(results, aliases); err != nil {
			return nil, err
		}
	}

	return results, nil
}

// GetTrendingTags returns the most used tags, optionally filtered by category.
func (s *TagService) GetTrendingTags(limit int, category string) ([]catalogm.Tag, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if limit <= 0 {
		limit = 20
	}

	query := s.db.Model(&catalogm.Tag{}).Where("usage_count > 0")
	if category != "" {
		query = query.Where("category = ?", category)
	}

	var tags []catalogm.Tag
	if err := query.Order("usage_count DESC").Limit(limit).Find(&tags).Error; err != nil {
		return nil, fmt.Errorf("failed to get trending tags: %w", err)
	}

	// The count a caller reads is the visible one, as on every other tag read.
	// The ORDER BY above still ranks on the raw column.
	if err := s.applyVisibleUsageCounts(tagPointers(tags)); err != nil {
		return nil, fmt.Errorf("failed to compute visible tag usage counts: %w", err)
	}

	return tags, nil
}

// PruneDownvotedTags removes entity_tags where the community has voted them irrelevant.
// A tag application is pruned when: downvotes > upvotes AND total votes >= 2.
// Official tags are immune from pruning.
func (s *TagService) PruneDownvotedTags() (int64, error) {
	if s.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}

	// Find entity_tags that should be pruned
	// Subquery: tag-entity pairs with more downvotes than upvotes and at least 2 total votes
	//
	// Tier-gated categories are exempt for the reason CleanupService's prune
	// states: votes may not remove a claim about a named party.
	type pruneCandidate struct {
		TagID      uint
		EntityType string
		EntityID   uint
	}

	var candidates []pruneCandidate
	err := s.db.Raw(`
		SELECT tv.tag_id, tv.entity_type, tv.entity_id
		FROM tag_votes tv
		JOIN tags t ON t.id = tv.tag_id
		WHERE t.is_official = false
		  AND ` + descriptiveTagCategorySQL("t") + `
		GROUP BY tv.tag_id, tv.entity_type, tv.entity_id
		HAVING COUNT(*) >= 2
		   AND SUM(CASE WHEN tv.vote = -1 THEN 1 ELSE 0 END) > SUM(CASE WHEN tv.vote = 1 THEN 1 ELSE 0 END)
	`).Scan(&candidates).Error
	if err != nil {
		return 0, fmt.Errorf("failed to find prune candidates: %w", err)
	}

	if len(candidates) == 0 {
		return 0, nil
	}

	var totalPruned int64
	for _, c := range candidates {
		result := s.db.Where("tag_id = ? AND entity_type = ? AND entity_id = ?",
			c.TagID, c.EntityType, c.EntityID).Delete(&catalogm.EntityTag{})
		if result.Error == nil {
			totalPruned += result.RowsAffected
			// Decrement usage count
			if result.RowsAffected > 0 {
				s.db.Model(&catalogm.Tag{}).Where("id = ? AND usage_count > 0", c.TagID).
					Update("usage_count", gorm.Expr("usage_count - 1"))
			}
		}
		// Also clean up the votes
		s.db.Where("tag_id = ? AND entity_type = ? AND entity_id = ?",
			c.TagID, c.EntityType, c.EntityID).Delete(&catalogm.TagVote{})
	}

	return totalPruned, nil
}

// ──────────────────────────────────────────────
// Tag entities
// ──────────────────────────────────────────────

// entityTableMap maps entity type strings to their DB table name and name column.
var entityTableMap = map[string]struct {
	table   string
	nameCol string
}{
	"artist":   {table: "artists", nameCol: "name"},
	"venue":    {table: "venues", nameCol: "name"},
	"label":    {table: "labels", nameCol: "name"},
	"show":     {table: "shows", nameCol: "title"},
	"release":  {table: "releases", nameCol: "title"},
	"festival": {table: "festivals", nameCol: "name"},
}

// GetTagEntities returns entities tagged with a given tag, optionally filtered by entity type.
//
// PSY-485: in addition to (entity_type, entity_id, name, slug), this populates
// per-type fields (city/state, verified, upcoming_show_count, edition_year,
// release_type, etc.) so the tag detail page can render proper entity cards
// instead of bare links. Each entity type has its own enrichment query;
// failures fall back to bare info so we never lose the link.
func (s *TagService) GetTagEntities(tagID uint, entityType string, limit, offset int) ([]contracts.TaggedEntityItem, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	query := s.db.Model(&catalogm.EntityTag{}).Where("tag_id = ?", tagID)
	if entityType != "" {
		if !catalogm.IsValidTagEntityType(entityType) {
			return nil, 0, fmt.Errorf("invalid entity type: %s", entityType)
		}
		query = query.Where("entity_type = ?", entityType)
	}

	// Gated entities leave this listing in the QUERY, not in the assembly loop
	// below, so the total, the page and the offset all describe the same rows.
	// Dropping them later would answer a short page beside a total that counts
	// them, which is the withheld count published as arithmetic and is exactly
	// what a gate on this listing exists to prevent.
	//
	// PUBLIC tier: this route is anonymous, and a tag's membership is a shared
	// listing whose contents must not vary by credential. The condition is the
	// one every count on the tag's pages takes (shared.ListedEntityTagsSQL), so
	// the listing and the counts beside it cannot disagree; a tagged collection
	// is listed on the public-tier listing rule, which enrichCollections applies
	// below as well.
	query = query.Where(shared.ListedEntityTagsSQL("entity_tags"))

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count tagged entities: %w", err)
	}

	if total == 0 {
		return []contracts.TaggedEntityItem{}, 0, nil
	}

	// Fetch entity_tag rows
	if limit <= 0 {
		limit = 50
	}

	var entityTags []catalogm.EntityTag
	if err := query.Order("created_at DESC").Limit(limit).Offset(offset).Find(&entityTags).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list tagged entities: %w", err)
	}

	// Group entity IDs by type for batch resolution
	byType := make(map[string][]uint)
	for _, et := range entityTags {
		byType[et.EntityType] = append(byType[et.EntityType], et.EntityID)
	}

	// Per-type enrichment: builds an index keyed by entityID with all the
	// optional card fields populated. Each branch swallows query errors and
	// falls back to bare info so the response is robust if a downstream
	// table is missing or a JOIN fails.
	enrichedByType := make(map[string]map[uint]contracts.TaggedEntityItem)
	for eType, ids := range byType {
		switch eType {
		case "artist":
			enrichedByType[eType] = s.enrichArtists(ids)
		case "venue":
			enrichedByType[eType] = s.enrichVenues(ids)
		case "festival":
			enrichedByType[eType] = s.enrichFestivals(ids)
		case "label":
			enrichedByType[eType] = s.enrichLabels(ids)
		case "release":
			enrichedByType[eType] = s.enrichReleases(ids)
		case "show":
			enrichedByType[eType] = s.enrichShows(ids)
		case "collection":
			enrichedByType[eType] = s.enrichCollections(ids)
		default:
			enrichedByType[eType] = s.enrichBare(eType, ids)
		}
	}

	// Build response in the same order as entityTags (preserves created_at DESC).
	items := make([]contracts.TaggedEntityItem, 0, len(entityTags))
	for _, et := range entityTags {
		item := contracts.TaggedEntityItem{
			EntityType: et.EntityType,
			EntityID:   et.EntityID,
		}
		if m, ok := enrichedByType[et.EntityType]; ok {
			if enriched, ok := m[et.EntityID]; ok {
				// Carry enriched fields, but preserve canonical EntityType / EntityID
				// from the entity_tags row.
				enriched.EntityType = et.EntityType
				enriched.EntityID = et.EntityID
				item = enriched
			} else if et.EntityType == catalogm.TagEntityCollection || et.EntityType == catalogm.TagEntityShow {
				// DEFENCE IN DEPTH, not the gate. Neither type reaches this
				// branch: the query above excludes gated shows, private
				// collections and rows whose entity no longer exists, which is
				// what keeps the total describing the same rows as the page. The
				// arm stays so that an edit loosening the query cannot emit a
				// nameless card asserting the entity is there.
				continue
			}
		}
		items = append(items, item)
	}

	return items, total, nil
}

// enrichBare is a fallback for entity types we don't have a richer query for.
// It only resolves the name and slug, leaving all other optional fields zero.
func (s *TagService) enrichBare(entityType string, ids []uint) map[uint]contracts.TaggedEntityItem {
	out := make(map[uint]contracts.TaggedEntityItem, len(ids))
	meta, ok := entityTableMap[entityType]
	if !ok {
		return out
	}
	type row struct {
		ID   uint
		Name string
		Slug string
	}
	// The shows table carries a read-time visibility gate, so the bare spelling
	// of a show row carries it too: enrichShows falls back here when its own
	// query fails, and that path may not publish a gated show's title either.
	// Public tier for every caller, for the reason enrichShows gives (PSY-1939).
	where := "id IN ?"
	args := []interface{}{ids}
	if meta.table == "shows" {
		visible, visibleArgs := shared.VisibleShowPredicateSQL("shows", contracts.ShowViewer{})
		where += " AND " + visible
		args = append(args, visibleArgs...)
	}

	var rows []row
	if err := s.db.Raw(
		fmt.Sprintf("SELECT id, %s AS name, COALESCE(slug, '') AS slug FROM %s WHERE %s", meta.nameCol, meta.table, where),
		args...,
	).Scan(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ID] = contracts.TaggedEntityItem{Name: r.Name, Slug: r.Slug}
	}
	return out
}

// venueLocalUpcomingCountSQL renders "approved upcoming shows per entity" as a
// derived table projecting (<entityFK>, cnt), partitioned on each show's OWN
// venue-local calendar day via shared.VenueTZJoin + VenueLocalDateCondition.
//
// junction is the show⇄entity join table ("show_artists", "show_venues") and
// entityFK the column on it naming the entity ("artist_id", "venue_id"). Both
// must be compile-time literals, NEVER runtime input — they are interpolated,
// not bound, exactly like the fragments in services/shared this builds on.
//
// ONE renderer, because a tag page prints this number on an entity card AND
// sorts the cards by it AND links through to the /shows list it summarizes.
// Those three read from here and from shared.VenueLocalDateCondition, so they
// cannot answer "is this show upcoming" three different ways — which is what
// the page did before PSY-1760 (start-of-today UTC for the entity gate,
// event_date >= NOW() with no status filter for the card counts, venue-local
// for the list).
//
// entityRestriction is an optional extra predicate on the junction row, and is
// the difference between aggregating the whole catalogue and aggregating the
// handful of entities a caller is about to render. Measured on a
// production-shaped fixture (670 upcoming shows, 240 venues, 3000 artists), the
// enrichment count runs 17.5ms unrestricted and 0.4ms with `j.artist_id IN ?`
// pushed down, because the restriction plans INSIDE the aggregate: the junction
// scan becomes an index probe on the requested ids, and the venue lateral then
// evaluates over their shows instead of every upcoming show in the catalogue.
// Callers that render a bounded id set MUST pass it. It may carry `?` placeholders, which bind BEFORE
// any in the enclosing statement — the fragment is spliced into the FROM clause.
// Pass "" for none, which keeps the fragment parameter-free.
//
// `shows` is deliberately UNALIASED: shared.VenueTZJoin's lateral correlates on
// `shows.id`, so aliasing the table would leave the correlation dangling.
//
// The visibility predicate is the shared rule's PUBLIC tier in its inlined form,
// so the status literal is interpolated from the Go constant rather than bound
// and the fragment stays composable into GORM's Joins and Raw alike. Safe by
// construction (a `const ShowStatus = "approved"`), pinned by
// TestShowStatusApproved_IsSafeToInterpolate.
func venueLocalUpcomingCountSQL(junction, entityFK, entityRestriction string) string {
	if entityRestriction != "" {
		entityRestriction = "\n\t      AND " + entityRestriction
	}
	return `(
	    SELECT j.` + entityFK + `, COUNT(DISTINCT shows.id) AS cnt
	    FROM ` + junction + ` j
	    JOIN shows ON shows.id = j.show_id
	    ` + shared.VenueTZJoin + `
	    WHERE ` + shared.PublicShowPredicateSQL("shows") + `
	      AND ` + shared.VenueLocalDateCondition("upcoming") + entityRestriction + `
	    GROUP BY j.` + entityFK + `
	)`
}

// enrichArtists adds city/state and an upcoming-show count to each artist row.
// Upcoming = approved shows on their own venue-local calendar day
// (venueLocalUpcomingCountSQL), joined via show_artists.
func (s *TagService) enrichArtists(ids []uint) map[uint]contracts.TaggedEntityItem {
	out := make(map[uint]contracts.TaggedEntityItem, len(ids))
	type row struct {
		ID                uint
		Name              string
		Slug              string
		City              string
		State             string
		UpcomingShowCount int
	}
	var rows []row
	err := s.db.Raw(`
		SELECT a.id,
		       a.name,
		       COALESCE(a.slug, '') AS slug,
		       COALESCE(a.city, '') AS city,
		       COALESCE(a.state, '') AS state,
		       COALESCE(c.cnt, 0)::int AS upcoming_show_count
		FROM artists a
		LEFT JOIN `+venueLocalUpcomingCountSQL("show_artists", "artist_id", "j.artist_id IN ?")+` c
		       ON c.artist_id = a.id
		WHERE a.id IN ?
	`, ids, ids).Scan(&rows).Error
	if err != nil {
		// Fallback: at least name + slug so the link still works.
		return s.enrichBare("artist", ids)
	}
	for _, r := range rows {
		count := r.UpcomingShowCount
		out[r.ID] = contracts.TaggedEntityItem{
			Name:              r.Name,
			Slug:              r.Slug,
			City:              r.City,
			State:             r.State,
			UpcomingShowCount: &count,
		}
	}
	return out
}

// enrichVenues adds city/state, the verified flag, and an upcoming-show count
// drawn from the same venue-local partition as enrichArtists'.
func (s *TagService) enrichVenues(ids []uint) map[uint]contracts.TaggedEntityItem {
	out := make(map[uint]contracts.TaggedEntityItem, len(ids))
	type row struct {
		ID                uint
		Name              string
		Slug              string
		City              string
		State             string
		Verified          bool
		UpcomingShowCount int
	}
	var rows []row
	err := s.db.Raw(`
		SELECT v.id,
		       v.name,
		       COALESCE(v.slug, '') AS slug,
		       COALESCE(v.city, '') AS city,
		       COALESCE(v.state, '') AS state,
		       v.verified,
		       COALESCE(c.cnt, 0)::int AS upcoming_show_count
		FROM venues v
		LEFT JOIN `+venueLocalUpcomingCountSQL("show_venues", "venue_id", "j.venue_id IN ?")+` c
		       ON c.venue_id = v.id
		WHERE v.id IN ?
	`, ids, ids).Scan(&rows).Error
	if err != nil {
		return s.enrichBare("venue", ids)
	}
	for _, r := range rows {
		verified := r.Verified
		count := r.UpcomingShowCount
		out[r.ID] = contracts.TaggedEntityItem{
			Name:              r.Name,
			Slug:              r.Slug,
			City:              r.City,
			State:             r.State,
			Verified:          &verified,
			UpcomingShowCount: &count,
		}
	}
	return out
}

// enrichFestivals adds edition year, location, status, dates, and counts.
func (s *TagService) enrichFestivals(ids []uint) map[uint]contracts.TaggedEntityItem {
	out := make(map[uint]contracts.TaggedEntityItem, len(ids))
	type row struct {
		ID          uint
		Name        string
		Slug        string
		EditionYear int
		City        string
		State       string
		Status      string
		StartDate   time.Time
		EndDate     time.Time
		ArtistCount int
		VenueCount  int
	}
	var rows []row
	err := s.db.Raw(`
		SELECT f.id,
		       f.name,
		       COALESCE(f.slug, '') AS slug,
		       f.edition_year,
		       COALESCE(f.city, '') AS city,
		       COALESCE(f.state, '') AS state,
		       f.status,
		       f.start_date,
		       f.end_date,
		       COALESCE(ac.cnt, 0)::int AS artist_count,
		       COALESCE(vc.cnt, 0)::int AS venue_count
		FROM festivals f
		LEFT JOIN (
		    SELECT festival_id, COUNT(DISTINCT artist_id) AS cnt FROM festival_artists GROUP BY festival_id
		) ac ON ac.festival_id = f.id
		LEFT JOIN (
		    SELECT festival_id, COUNT(*) AS cnt FROM festival_venues GROUP BY festival_id
		) vc ON vc.festival_id = f.id
		WHERE f.id IN ?
	`, ids).Scan(&rows).Error
	if err != nil {
		return s.enrichBare("festival", ids)
	}
	for _, r := range rows {
		year := r.EditionYear
		ac := r.ArtistCount
		vc := r.VenueCount
		out[r.ID] = contracts.TaggedEntityItem{
			Name:        r.Name,
			Slug:        r.Slug,
			EditionYear: &year,
			City:        r.City,
			State:       r.State,
			Status:      r.Status,
			StartDate:   r.StartDate.Format("2006-01-02"),
			EndDate:     r.EndDate.Format("2006-01-02"),
			ArtistCount: &ac,
			VenueCount:  &vc,
		}
	}
	return out
}

// enrichLabels adds location, status, and roster/catalog counts.
func (s *TagService) enrichLabels(ids []uint) map[uint]contracts.TaggedEntityItem {
	out := make(map[uint]contracts.TaggedEntityItem, len(ids))
	type row struct {
		ID           uint
		Name         string
		Slug         string
		City         string
		State        string
		Status       string
		ArtistCount  int
		ReleaseCount int
	}
	var rows []row
	err := s.db.Raw(`
		SELECT l.id,
		       l.name,
		       COALESCE(l.slug, '') AS slug,
		       COALESCE(l.city, '') AS city,
		       COALESCE(l.state, '') AS state,
		       l.status,
		       COALESCE(ac.cnt, 0)::int AS artist_count,
		       COALESCE(rc.cnt, 0)::int AS release_count
		FROM labels l
		LEFT JOIN (
		    SELECT label_id, COUNT(*) AS cnt FROM artist_labels GROUP BY label_id
		) ac ON ac.label_id = l.id
		LEFT JOIN (
		    SELECT label_id, COUNT(*) AS cnt FROM release_labels GROUP BY label_id
		) rc ON rc.label_id = l.id
		WHERE l.id IN ?
	`, ids).Scan(&rows).Error
	if err != nil {
		return s.enrichBare("label", ids)
	}
	for _, r := range rows {
		ac := r.ArtistCount
		rc := r.ReleaseCount
		out[r.ID] = contracts.TaggedEntityItem{
			Name:         r.Name,
			Slug:         r.Slug,
			City:         r.City,
			State:        r.State,
			Status:       r.Status,
			ArtistCount:  &ac,
			ReleaseCount: &rc,
		}
	}
	return out
}

// enrichReleases adds release type, year, and cover art URL.
func (s *TagService) enrichReleases(ids []uint) map[uint]contracts.TaggedEntityItem {
	out := make(map[uint]contracts.TaggedEntityItem, len(ids))
	type row struct {
		ID          uint
		Title       string
		Slug        string
		ReleaseType string
		ReleaseYear *int
		CoverArtURL *string
	}
	var rows []row
	err := s.db.Raw(`
		SELECT id,
		       title,
		       COALESCE(slug, '') AS slug,
		       release_type,
		       release_year,
		       cover_art_url
		FROM releases
		WHERE id IN ?
	`, ids).Scan(&rows).Error
	if err != nil {
		return s.enrichBare("release", ids)
	}
	for _, r := range rows {
		item := contracts.TaggedEntityItem{
			Name:        r.Title,
			Slug:        r.Slug,
			ReleaseType: r.ReleaseType,
		}
		if r.ReleaseYear != nil {
			y := *r.ReleaseYear
			item.ReleaseYear = &y
		}
		if r.CoverArtURL != nil {
			item.CoverArtURL = *r.CoverArtURL
		}
		out[r.ID] = item
	}
	return out
}

// enrichShows adds event_date, the primary venue, and the headliner artist.
// This RESOLVES the one act to name for a show, so it always returns a row and
// is deliberately not catalog/headline_slot.go's classification rule, which
// may find no headline slot at all on a curated bill.
//
// The ordering is rank, then position, then a stable id. Do not shorten the
// rank to `(sa.set_type = 'headliner') DESC` and do not drop the trailing
// artist_id; headline_slot.go explains why each part is required and lists the
// other sites that resolve this same slot.
func (s *TagService) enrichShows(ids []uint) map[uint]contracts.TaggedEntityItem {
	out := make(map[uint]contracts.TaggedEntityItem, len(ids))
	type row struct {
		ID            uint
		Title         string
		Slug          string
		EventDate     time.Time
		City          string
		State         string
		VenueName     string
		VenueSlug     string
		HeadlinerName string
		HeadlinerSlug string
	}
	// A show whose status is not approved is not published by this listing, and
	// the tier is PUBLIC for every caller, admins included: /tags/{tag_id}/entities
	// is an anonymous, shareable, cacheable listing whose contents must not vary
	// by credential. Its siblings answer the same way (tag_intersection.go,
	// entity_existence.go, engagement's venue field-note rollup), and
	// venueLocalUpcomingCountSQL above spells this same rule for its own count.
	// The predicate comes from services/shared so there stays ONE definition of
	// it (PSY-1939).
	visible, visibleArgs := shared.VisibleShowPredicateSQL("s", contracts.ShowViewer{})
	args := append([]interface{}{ids}, visibleArgs...)

	var rows []row
	err := s.db.Raw(`
		SELECT s.id,
		       COALESCE(s.title, '') AS title,
		       COALESCE(s.slug, '') AS slug,
		       s.event_date,
		       COALESCE(s.city, '') AS city,
		       COALESCE(s.state, '') AS state,
		       COALESCE(v.name, '') AS venue_name,
		       COALESCE(v.slug, '') AS venue_slug,
		       COALESCE(a.name, '') AS headliner_name,
		       COALESCE(a.slug, '') AS headliner_slug
		FROM shows s
		LEFT JOIN LATERAL (
		    SELECT vv.id, vv.name, vv.slug
		    FROM show_venues sv
		    JOIN venues vv ON vv.id = sv.venue_id
		    WHERE sv.show_id = s.id
		    LIMIT 1
		) v ON true
		LEFT JOIN LATERAL (
		    SELECT aa.id, aa.name, aa.slug
		    FROM show_artists sa
		    JOIN artists aa ON aa.id = sa.artist_id
		    WHERE sa.show_id = s.id
		    ORDER BY CASE WHEN sa.set_type = 'headliner' THEN 0 ELSE 1 END, sa.position ASC, sa.artist_id ASC
		    LIMIT 1
		) a ON true
		WHERE s.id IN ? AND `+visible+`
	`, args...).Scan(&rows).Error
	if err != nil {
		return s.enrichBare("show", ids)
	}
	for _, r := range rows {
		out[r.ID] = contracts.TaggedEntityItem{
			Name:          r.Title,
			Slug:          r.Slug,
			EventDate:     r.EventDate.Format(time.RFC3339),
			City:          r.City,
			State:         r.State,
			VenueName:     r.VenueName,
			VenueSlug:     r.VenueSlug,
			HeadlinerName: r.HeadlinerName,
			HeadlinerSlug: r.HeadlinerSlug,
		}
	}
	return out
}

// enrichCollections resolves tagged collections to (title → name, slug).
//
// Tag detail is public, so it names only the collections a public-tier listing
// may carry (shared.PublicListedCollectionSQL): public, with a live creator
// whose profile is public. The filter is load-bearing. Excluded collections
// (private, a closed or private-profile creator's, or deleted) are dropped from
// the response in the build loop above via the matching collection-type
// continue branch. On query error we return an empty map (drop all) rather
// than fall back to `enrichBare` because `entityTableMap` has no collection
// entry and a fallthrough would surface every tagged collection's id with
// an empty name.
func (s *TagService) enrichCollections(ids []uint) map[uint]contracts.TaggedEntityItem {
	out := make(map[uint]contracts.TaggedEntityItem, len(ids))
	type row struct {
		ID    uint
		Title string
		Slug  string
	}
	var rows []row
	if err := s.db.Raw(`
		SELECT id,
		       title,
		       COALESCE(slug, '') AS slug
		FROM collections
		WHERE id IN ?
		  AND `+shared.PublicListedCollectionSQL("collections")+`
	`, ids).Scan(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ID] = contracts.TaggedEntityItem{
			Name: r.Title,
			Slug: r.Slug,
		}
	}
	return out
}

// ──────────────────────────────────────────────
// Tag detail enrichment
// ──────────────────────────────────────────────

// GetTagDetail returns the enriched tag detail response: description (+ rendered HTML),
// parent, direct children, usage breakdown by entity type, top contributors,
// creator attribution, and related tags computed via naive co-occurrence.
// Returns (nil, nil) if the tag does not exist.
func (s *TagService) GetTagDetail(tagID uint) (*contracts.TagDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Load the tag with its base relationships (parent, children, aliases, creator).
	tag, err := s.GetTag(tagID)
	if err != nil {
		return nil, err
	}
	if tag == nil {
		return nil, nil
	}

	resp := &contracts.TagDetailResponse{
		TagResponse:     contracts.NewTagResponse(tag),
		Children:        []contracts.TagSummary{},
		UsageBreakdown:  map[string]int64{},
		TopContributors: []contracts.TagContributor{},
		RelatedTags:     []contracts.TagSummary{},
	}

	// Parent summary
	if tag.Parent != nil {
		resp.ParentName = tag.Parent.Name
		resp.Parent = &contracts.TagSummary{
			ID:         tag.Parent.ID,
			Name:       tag.Parent.Name,
			Slug:       tag.Parent.Slug,
			Category:   tag.Parent.Category,
			IsOfficial: tag.Parent.IsOfficial,
			UsageCount: tag.Parent.UsageCount,
		}
	}

	// Children summaries
	if len(tag.Children) > 0 {
		resp.Children = make([]contracts.TagSummary, 0, len(tag.Children))
		for _, c := range tag.Children {
			resp.Children = append(resp.Children, contracts.TagSummary{
				ID:         c.ID,
				Name:       c.Name,
				Slug:       c.Slug,
				Category:   c.Category,
				IsOfficial: c.IsOfficial,
				UsageCount: c.UsageCount,
			})
		}
	}

	// Aliases
	if len(tag.Aliases) > 0 {
		resp.Aliases = make([]string, len(tag.Aliases))
		for i, a := range tag.Aliases {
			resp.Aliases[i] = a.Alias
		}
	}

	resp.CreatedByUserID = nil
	if creator := shared.PublicTagCreator(tag); creator != nil {
		ref := &contracts.TagUserRef{ID: creator.ID}
		if creator.Username != nil {
			ref.Username = *creator.Username
			resp.CreatedByUsername = creator.Username
		}
		resp.CreatedBy = ref
		resp.CreatedByUserID = &creator.ID
	}

	// Description HTML (markdown rendered + sanitized). Skip if no description.
	if tag.Description != nil && *tag.Description != "" {
		resp.DescriptionHTML = s.md.Render(*tag.Description)
	}

	// Usage breakdown: count entity_tags per valid entity type. Initialize every
	// valid entity type so the map always has a complete keyset (zero-counts
	// included); the frontend decides whether to show or hide them.
	for _, et := range catalogm.TagEntityTypes {
		resp.UsageBreakdown[et] = 0
	}
	type breakdownRow struct {
		EntityType string
		Count      int64
	}
	// GATED THE SAME WAY GetTagEntities IS, and for the same reason. This count
	// and that listing's total are rendered on one page, so a breakdown that
	// counted rows the listing withholds would report how many gated shows and
	// private collections carry this tag: the withheld rows published as
	// arithmetic. Public tier for both, because the tag page is anonymous.
	//
	// One predicate, from the registry, rather than an arm per gated type written
	// out here: the same condition decides the usage count on every other tag
	// surface, so a type that gains a rule reaches this query in the same edit.
	breakdownVisible := shared.ListedEntityTagsSQL("entity_tags")
	var rows []breakdownRow
	if err := s.db.Model(&catalogm.EntityTag{}).
		Select("entity_type, COUNT(*) AS count").
		Where("tag_id = ?", tagID).
		Where(breakdownVisible).
		Group("entity_type").
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to compute usage breakdown: %w", err)
	}
	var visibleUsage int64
	for _, r := range rows {
		if _, ok := resp.UsageBreakdown[r.EntityType]; ok {
			resp.UsageBreakdown[r.EntityType] = r.Count
			visibleUsage += r.Count
		}
	}
	// The count is the SUM OF THE BREAKDOWN IT IS RENDERED WITH, taken from the
	// same rows rather than from a second query, so the pair cannot disagree.
	// Every other surface that publishes this tag's count reaches the same number
	// through shared.ListedTagUsageCounts, which applies the same predicate
	// grouped by tag instead of by entity type.
	resp.UsageCount = int(visibleUsage)

	// Top contributors: top 5 users by tag application count.
	type contribRow struct {
		UserID   uint
		Username *string
		Count    int64
	}
	// GATED ON THE SAME TERMS as the breakdown above. A contributor's count is
	// per-user, so an unfenced one attributes the withheld rows to a NAMED
	// person: "alice applied this tag five times, two are visible" says alice has
	// three gated shows or private collections carrying it.
	contribVisible := shared.ListedEntityTagsSQL("et")
	var contribRows []contribRow
	if err := s.db.Table("entity_tags AS et").
		Select("et.added_by_user_id AS user_id, u.username AS username, COUNT(*) AS count").
		Joins("LEFT JOIN users u ON u.id = et.added_by_user_id").
		Where("et.tag_id = ?", tagID).
		Where(contribVisible).
		Group("et.added_by_user_id, u.username").
		Order("count DESC, et.added_by_user_id ASC").
		Limit(5).
		Scan(&contribRows).Error; err != nil {
		return nil, fmt.Errorf("failed to compute top contributors: %w", err)
	}
	for _, r := range contribRows {
		ref := contracts.TagUserRef{ID: r.UserID}
		if r.Username != nil {
			ref.Username = *r.Username
		}
		resp.TopContributors = append(resp.TopContributors, contracts.TagContributor{
			User:  ref,
			Count: r.Count,
		})
	}

	// Related tags: other tags that co-occur on the same (entity_type, entity_id)
	// as this tag. Naive single-query implementation — fine for v1, optimize via
	// materialized view if profiling shows hotspots.
	type relatedRow struct {
		ID         uint
		Name       string
		Slug       string
		Category   string
		IsOfficial bool
		UsageCount int
	}
	// BOTH SIDES OF THE SELF-JOIN ARE GATED. Co-occurrence is computed over the
	// entities carrying the two tags, so an ungated join reports which tags share
	// a private collection with this one: the collection's contents restated as a
	// relationship. The self side and the other side name the same entity, so
	// judging one would be enough, and both carry the condition because the join
	// is on a pair of columns that a later edit could loosen.
	//
	// Both gates bind nothing, so the only arguments are the two tag ids.
	selfVisible := shared.ListedEntityTagsSQL("et_self")
	otherVisible := shared.ListedEntityTagsSQL("et_other")
	relatedArgs := []interface{}{tagID, tagID}
	var relatedRows []relatedRow
	err = s.db.Raw(`
		SELECT t.id, t.name, t.slug, t.category, t.is_official, t.usage_count
		FROM entity_tags et_other
		JOIN entity_tags et_self
		  ON et_self.entity_type = et_other.entity_type
		 AND et_self.entity_id   = et_other.entity_id
		JOIN tags t ON t.id = et_other.tag_id
			AND `+descriptiveTagCategorySQL("t")+`
		WHERE `+selfVisible+`
		  AND `+otherVisible+`
		  AND et_self.tag_id = ?
		  AND et_other.tag_id <> ?
		GROUP BY t.id, t.name, t.slug, t.category, t.is_official, t.usage_count
		ORDER BY COUNT(*) DESC, t.usage_count DESC, t.name ASC
		LIMIT 5
	`, relatedArgs...).Scan(&relatedRows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to compute related tags: %w", err)
	}
	for _, r := range relatedRows {
		resp.RelatedTags = append(resp.RelatedTags, contracts.TagSummary{
			ID:         r.ID,
			Name:       r.Name,
			Slug:       r.Slug,
			Category:   r.Category,
			IsOfficial: r.IsOfficial,
			UsageCount: r.UsageCount,
		})
	}
	// The related tags' own counts, on the same terms as every other published
	// count. The ORDER BY above still ranks on the raw column.
	if err := s.applyVisibleUsageCountsToSummaries(resp.RelatedTags); err != nil {
		return nil, fmt.Errorf("failed to compute visible tag usage counts: %w", err)
	}

	return resp, nil
}

// wilsonScore computes the Wilson score lower bound for a binomial proportion.
// This is the same algorithm used for request voting.
func wilsonScore(upvotes, downvotes int) float64 {
	n := float64(upvotes + downvotes)
	if n == 0 {
		return 0
	}
	p := float64(upvotes) / n
	z := 1.96 // 95% confidence
	denominator := 1 + z*z/n
	centre := p + z*z/(2*n)
	spread := z * math.Sqrt(p*(1-p)/n+z*z/(4*n*n))
	return (centre - spread) / denominator
}
