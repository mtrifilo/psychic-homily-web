package catalog

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// LabelService handles label-related business logic
type LabelService struct {
	db *gorm.DB
}

// NewLabelService creates a new label service
func NewLabelService(database *gorm.DB) *LabelService {
	if database == nil {
		database = db.GetDB()
	}
	return &LabelService{
		db: database,
	}
}

// CreateLabel creates a new label
func (s *LabelService) CreateLabel(req *contracts.CreateLabelRequest) (*contracts.LabelDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Generate unique slug
	baseSlug := utils.GenerateArtistSlug(req.Name)
	slug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
		var count int64
		s.db.Model(&catalogm.Label{}).Where("slug = ?", candidate).Count(&count)
		return count > 0
	})

	// Determine status, default to "active"
	status := catalogm.LabelStatus(req.Status)
	if status == "" {
		status = catalogm.LabelStatusActive
	}

	// Create the label
	label := &catalogm.Label{
		Name:        req.Name,
		Slug:        &slug,
		City:        req.City,
		State:       req.State,
		Country:     req.Country,
		FoundedYear: req.FoundedYear,
		Status:      status,
		Description: req.Description,
		ImageURL:    req.ImageURL,
		Social: catalogm.Social{
			Instagram:  req.Instagram,
			Facebook:   req.Facebook,
			Twitter:    req.Twitter,
			YouTube:    req.YouTube,
			Spotify:    req.Spotify,
			SoundCloud: req.SoundCloud,
			Bandcamp:   req.Bandcamp,
			Website:    req.Website,
		},
	}

	if err := s.db.Create(label).Error; err != nil {
		return nil, fmt.Errorf("failed to create label: %w", err)
	}

	shared.NotifyRadioLabelNameRematch(label.Name)

	return s.GetLabel(label.ID)
}

// GetLabel retrieves a label by ID
func (s *LabelService) GetLabel(labelID uint) (*contracts.LabelDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var label catalogm.Label
	err := s.db.First(&label, labelID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrLabelNotFound(labelID)
		}
		return nil, fmt.Errorf("failed to get label: %w", err)
	}

	return s.buildDetailResponse(&label)
}

// GetLabelBySlug retrieves a label by slug
func (s *LabelService) GetLabelBySlug(slug string) (*contracts.LabelDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var label catalogm.Label
	err := s.db.Where("slug = ?", slug).First(&label).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrLabelNotFound(0)
		}
		return nil, fmt.Errorf("failed to get label: %w", err)
	}

	return s.buildDetailResponse(&label)
}

// ListLabels retrieves labels with optional filtering
// buildLabelListResponse maps a label model to the list/search response shape.
// Shared by ListLabels and SearchLabels so the widened dedup field set
// (PSY-1179: the full social set + founded_year) stays in sync across both
// builders. The social fields are flattened from the embedded Social struct,
// matching the existing flat list-response convention.
func buildLabelListResponse(label *catalogm.Label, artistCount, releaseCount int) *contracts.LabelListResponse {
	slug := ""
	if label.Slug != nil {
		slug = *label.Slug
	}
	return &contracts.LabelListResponse{
		ID:           label.ID,
		Name:         label.Name,
		Slug:         slug,
		City:         label.City,
		State:        label.State,
		Country:      label.Country,
		FoundedYear:  label.FoundedYear,
		Website:      label.Social.Website,
		Bandcamp:     label.Social.Bandcamp,
		Instagram:    label.Social.Instagram,
		Facebook:     label.Social.Facebook,
		Twitter:      label.Social.Twitter,
		YouTube:      label.Social.YouTube,
		Spotify:      label.Social.Spotify,
		SoundCloud:   label.Social.SoundCloud,
		Description:  label.Description,
		Status:       string(label.Status),
		ArtistCount:  artistCount,
		ReleaseCount: releaseCount,
	}
}

func (s *LabelService) ListLabels(filters map[string]interface{}) ([]*contracts.LabelListResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	query := s.db.Model(&catalogm.Label{})

	// Apply filters
	if status, ok := filters["status"].(string); ok && status != "" {
		query = query.Where("status = ?", status)
	}
	if city, ok := filters["city"].(string); ok && city != "" {
		query = query.Where("city = ?", city)
	}
	if state, ok := filters["state"].(string); ok && state != "" {
		query = query.Where("state = ?", state)
	}
	if tf, ok := filters["tag_filter"].(TagFilter); ok {
		query = ApplyTagFilter(query, s.db, catalogm.TagEntityLabel, "labels.id", tf)
	}

	// Order by name ASC
	query = query.Order("name ASC")

	var labels []catalogm.Label
	err := query.Find(&labels).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list labels: %w", err)
	}

	// Batch-load artist counts and release counts
	labelIDs := make([]uint, len(labels))
	for i, l := range labels {
		labelIDs[i] = l.ID
	}

	artistCounts := make(map[uint]int)
	releaseCounts := make(map[uint]int)

	if len(labelIDs) > 0 {
		type CountResult struct {
			LabelID uint
			Count   int
		}

		// Artist counts
		var aCounts []CountResult
		s.db.Table("artist_labels").
			Select("label_id, COUNT(DISTINCT artist_id) as count").
			Where("label_id IN ?", labelIDs).
			Group("label_id").
			Find(&aCounts)
		for _, c := range aCounts {
			artistCounts[c.LabelID] = c.Count
		}

		// Release counts
		var rCounts []CountResult
		s.db.Table("release_labels").
			Select("label_id, COUNT(DISTINCT release_id) as count").
			Where("label_id IN ?", labelIDs).
			Group("label_id").
			Find(&rCounts)
		for _, c := range rCounts {
			releaseCounts[c.LabelID] = c.Count
		}
	}

	// Build responses
	responses := make([]*contracts.LabelListResponse, len(labels))
	for i := range labels {
		responses[i] = buildLabelListResponse(&labels[i], artistCounts[labels[i].ID], releaseCounts[labels[i].ID])
	}

	return responses, nil
}

// SearchLabels searches for labels by name using ILIKE matching
func (s *LabelService) SearchLabels(query string) ([]*contracts.LabelListResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Return empty results for empty query
	if query == "" {
		return []*contracts.LabelListResponse{}, nil
	}

	var labels []catalogm.Label
	var err error

	if len(query) <= 2 {
		// For short queries: prefix match
		err = s.db.
			Where("LOWER(name) LIKE LOWER(?)", shared.LikePrefixPattern(query)).
			Order("name ASC").
			Limit(20).
			Find(&labels).Error
	} else {
		// For longer queries: ILIKE substring match, ordered by name
		err = s.db.
			Where("name ILIKE ?", shared.LikePattern(query)).
			Order("name ASC").
			Limit(20).
			Find(&labels).Error
	}

	if err != nil {
		return nil, fmt.Errorf("failed to search labels: %w", err)
	}

	// Batch-load artist counts and release counts
	labelIDs := make([]uint, len(labels))
	for i, l := range labels {
		labelIDs[i] = l.ID
	}

	artistCounts := make(map[uint]int)
	releaseCounts := make(map[uint]int)

	if len(labelIDs) > 0 {
		type CountResult struct {
			LabelID uint
			Count   int
		}

		// Artist counts
		var aCounts []CountResult
		s.db.Table("artist_labels").
			Select("label_id, COUNT(DISTINCT artist_id) as count").
			Where("label_id IN ?", labelIDs).
			Group("label_id").
			Find(&aCounts)
		for _, c := range aCounts {
			artistCounts[c.LabelID] = c.Count
		}

		// Release counts
		var rCounts []CountResult
		s.db.Table("release_labels").
			Select("label_id, COUNT(DISTINCT release_id) as count").
			Where("label_id IN ?", labelIDs).
			Group("label_id").
			Find(&rCounts)
		for _, c := range rCounts {
			releaseCounts[c.LabelID] = c.Count
		}
	}

	// Build responses
	responses := make([]*contracts.LabelListResponse, len(labels))
	for i := range labels {
		responses[i] = buildLabelListResponse(&labels[i], artistCounts[labels[i].ID], releaseCounts[labels[i].ID])
	}

	return responses, nil
}

// UpdateLabel updates an existing label
func (s *LabelService) UpdateLabel(labelID uint, req *contracts.UpdateLabelRequest) (*contracts.LabelDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Check if label exists
	var label catalogm.Label
	err := s.db.First(&label, labelID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrLabelNotFound(labelID)
		}
		return nil, fmt.Errorf("failed to get label: %w", err)
	}

	updates := map[string]interface{}{}

	if req.Name != nil {
		updates["name"] = *req.Name
		// Regenerate slug when name changes
		baseSlug := utils.GenerateArtistSlug(*req.Name)
		slug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
			var count int64
			s.db.Model(&catalogm.Label{}).Where("slug = ? AND id != ?", candidate, labelID).Count(&count)
			return count > 0
		})
		updates["slug"] = slug
	}
	// Optional string columns are nullable in the schema, so an explicit
	// empty string from a caller (e.g. "clear my image_url") must land as
	// SQL NULL rather than the literal "". utils.NilIfEmpty performs that
	// normalization at the boundary; non-nullable columns (Status) and
	// non-string columns (FoundedYear) are written through as-is.
	if req.City != nil {
		updates["city"] = utils.NilIfEmpty(*req.City)
	}
	if req.State != nil {
		updates["state"] = utils.NilIfEmpty(*req.State)
	}
	if req.Country != nil {
		updates["country"] = utils.NilIfEmpty(*req.Country)
	}
	if req.FoundedYear != nil {
		updates["founded_year"] = *req.FoundedYear
	}
	if req.Status != nil {
		updates["status"] = *req.Status
	}
	if req.Description != nil {
		updates["description"] = utils.NilIfEmpty(*req.Description)
	}
	if req.ImageURL != nil {
		updates["image_url"] = utils.NilIfEmpty(*req.ImageURL)
	}
	if req.Instagram != nil {
		updates["instagram"] = utils.NilIfEmpty(*req.Instagram)
	}
	if req.Facebook != nil {
		updates["facebook"] = utils.NilIfEmpty(*req.Facebook)
	}
	if req.Twitter != nil {
		updates["twitter"] = utils.NilIfEmpty(*req.Twitter)
	}
	if req.YouTube != nil {
		updates["youtube"] = utils.NilIfEmpty(*req.YouTube)
	}
	if req.Spotify != nil {
		updates["spotify"] = utils.NilIfEmpty(*req.Spotify)
	}
	if req.SoundCloud != nil {
		updates["soundcloud"] = utils.NilIfEmpty(*req.SoundCloud)
	}
	if req.Bandcamp != nil {
		updates["bandcamp"] = utils.NilIfEmpty(*req.Bandcamp)
	}
	if req.Website != nil {
		updates["website"] = utils.NilIfEmpty(*req.Website)
	}

	if len(updates) > 0 {
		err = s.db.Model(&catalogm.Label{}).Where("id = ?", labelID).Updates(updates).Error
		if err != nil {
			return nil, fmt.Errorf("failed to update label: %w", err)
		}
	}

	return s.GetLabel(labelID)
}

// DeleteLabel deletes a label and sweeps the polymorphic references that
// nothing else would clean up.
//
// Junction rows go by FK cascade; the polymorphic references have no FK to
// cascade, which is what the sweep is for. Like venues, labels can hold a
// source_configs row, so this is the second delete path where a stale reference
// keeps a scraper running. See entityRefDeleteDispositions.
func (s *LabelService) DeleteLabel(labelID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		var label catalogm.Label
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&label, labelID).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrLabelNotFound(labelID)
			}
			return fmt.Errorf("failed to get label: %w", err)
		}

		if err := sweepEntityRefsForDelete(tx, entityTypeLabel, labelID); err != nil {
			return err
		}

		// Delete the label (cascades handle junction cleanup via FK)
		if err := tx.Delete(&label).Error; err != nil {
			return fmt.Errorf("failed to delete label: %w", err)
		}

		return nil
	})
}

// GetLabelRoster retrieves all artists on a label
func (s *LabelService) GetLabelRoster(labelID uint) ([]*contracts.LabelArtistResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify label exists
	var label catalogm.Label
	if err := s.db.First(&label, labelID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrLabelNotFound(labelID)
		}
		return nil, fmt.Errorf("failed to get label: %w", err)
	}

	// Get artist IDs from junction table
	var artistLabels []catalogm.ArtistLabel
	s.db.Where("label_id = ?", labelID).Find(&artistLabels)

	if len(artistLabels) == 0 {
		return []*contracts.LabelArtistResponse{}, nil
	}

	artistIDs := make([]uint, len(artistLabels))
	for i, al := range artistLabels {
		artistIDs[i] = al.ArtistID
	}

	var artists []catalogm.Artist
	s.db.Where("id IN ?", artistIDs).Order("name ASC").Find(&artists)

	responses := make([]*contracts.LabelArtistResponse, len(artists))
	for i, artist := range artists {
		slug := ""
		if artist.Slug != nil {
			slug = *artist.Slug
		}
		responses[i] = &contracts.LabelArtistResponse{
			ID:   artist.ID,
			Slug: slug,
			Name: artist.Name,
		}
	}

	return responses, nil
}

// GetLabelCatalog retrieves all releases on a label
func (s *LabelService) GetLabelCatalog(labelID uint) ([]*contracts.LabelReleaseResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify label exists
	var label catalogm.Label
	if err := s.db.First(&label, labelID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrLabelNotFound(labelID)
		}
		return nil, fmt.Errorf("failed to get label: %w", err)
	}

	// Get release IDs and catalog numbers from junction table
	var releaseLabels []catalogm.ReleaseLabel
	s.db.Where("label_id = ?", labelID).Find(&releaseLabels)

	if len(releaseLabels) == 0 {
		return []*contracts.LabelReleaseResponse{}, nil
	}

	releaseIDs := make([]uint, len(releaseLabels))
	catalogMap := make(map[uint]*string)
	for i, rl := range releaseLabels {
		releaseIDs[i] = rl.ReleaseID
		catalogMap[rl.ReleaseID] = rl.CatalogNumber
	}

	var releases []catalogm.Release
	s.db.Where("id IN ?", releaseIDs).Order("release_year DESC NULLS LAST, title ASC").Find(&releases)

	responses := make([]*contracts.LabelReleaseResponse, len(releases))
	for i, release := range releases {
		slug := ""
		if release.Slug != nil {
			slug = *release.Slug
		}
		responses[i] = &contracts.LabelReleaseResponse{
			ID:            release.ID,
			Title:         release.Title,
			Slug:          slug,
			ReleaseType:   string(release.ReleaseType),
			ReleaseYear:   release.ReleaseYear,
			CoverArtURL:   release.CoverArtURL,
			CatalogNumber: catalogMap[release.ID],
		}
	}

	return responses, nil
}

// AddArtistToLabel creates an artist-label association asserted by the person
// assertedByUserID (idempotent: no error if the link already exists). A new
// roster row records the editor source and that person; an existing row is
// left as it is, source included.
func (s *LabelService) AddArtistToLabel(labelID, artistID, assertedByUserID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}
	if assertedByUserID == 0 {
		return fmt.Errorf("a hand-made label link needs the person who asserts it")
	}

	// Verify label exists
	var label catalogm.Label
	if err := s.db.First(&label, labelID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrLabelNotFound(labelID)
		}
		return fmt.Errorf("failed to get label: %w", err)
	}

	// Verify artist exists
	var artist catalogm.Artist
	if err := s.db.First(&artist, artistID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("artist not found: %d", artistID)
		}
		return fmt.Errorf("failed to get artist: %w", err)
	}

	// Idempotent insert. ON CONFLICT DO NOTHING is safe under concurrent calls
	// where a SELECT-then-INSERT (FirstOrCreate) would let two callers both
	// miss the row and trip the artist_labels(artist_id, label_id) primary key.
	al := catalogm.ArtistLabel{
		ArtistID:         artistID,
		LabelID:          labelID,
		Source:           catalogm.ConnectionFactSourceEditor,
		AssertedByUserID: &assertedByUserID,
	}
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&al).Error; err != nil {
		return fmt.Errorf("failed to create artist-label link: %w", err)
	}

	return nil
}

// AddReleaseToLabel creates a release-label association (idempotent — no error if link already exists).
//
// catalog_number is write-once by default: an existing link's number is left
// untouched on conflict. Pass overwriteCatalogNumber=true to update the number
// of an existing link to a non-nil catalogNumber (the explicit-correction path,
// PSY-1194). overwriteCatalogNumber with a nil catalogNumber is a no-op on
// conflict — it never NULLs out an existing number.
//
// Every successful call records an editor assertion row for the album label,
// naming assertedByUserID, in the same transaction, whether the album label is
// new or already existed. An existing editor row is left as it is, and rows of
// other sources stay beside it.
func (s *LabelService) AddReleaseToLabel(labelID, releaseID uint, catalogNumber *string, overwriteCatalogNumber bool, assertedByUserID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}
	if assertedByUserID == 0 {
		return fmt.Errorf("a hand-made label link needs the person who asserts it")
	}

	// Verify label exists
	var label catalogm.Label
	if err := s.db.First(&label, labelID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrLabelNotFound(labelID)
		}
		return fmt.Errorf("failed to get label: %w", err)
	}

	// Verify release exists
	var release catalogm.Release
	if err := s.db.First(&release, releaseID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("release not found: %d", releaseID)
		}
		return fmt.Errorf("failed to get release: %w", err)
	}

	// Idempotent insert. ON CONFLICT on the release_labels(release_id, label_id)
	// primary key is safe under concurrent calls where a SELECT-then-INSERT
	// (FirstOrCreate) would let two callers both miss the row and trip the PK.
	//
	// By default the conflict is DO NOTHING, so an existing row's catalog_number
	// is left untouched (write-once). When the caller explicitly asks to
	// overwrite AND supplies a number, the conflict instead updates just the
	// catalog_number column (PSY-1194). A nil number with overwrite stays
	// DO NOTHING so we never clobber an existing number with NULL.
	onConflict := clause.OnConflict{DoNothing: true}
	if overwriteCatalogNumber && catalogNumber != nil {
		onConflict = clause.OnConflict{
			Columns: []clause.Column{{Name: "release_id"}, {Name: "label_id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"catalog_number": *catalogNumber,
			}),
		}
	}

	rl := catalogm.ReleaseLabel{
		ReleaseID:     releaseID,
		LabelID:       labelID,
		CatalogNumber: catalogNumber,
	}
	assertion := catalogm.ReleaseLabelAssertion{
		ReleaseID:        releaseID,
		LabelID:          labelID,
		Source:           catalogm.ConnectionFactSourceEditor,
		AssertedByUserID: &assertedByUserID,
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(onConflict).Create(&rl).Error; err != nil {
			return fmt.Errorf("failed to create release-label link: %w", err)
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&assertion).Error; err != nil {
			return fmt.Errorf("failed to record release-label source: %w", err)
		}
		return nil
	})
}

// buildDetailResponse converts a Label model to contracts.LabelDetailResponse
func (s *LabelService) buildDetailResponse(label *catalogm.Label) (*contracts.LabelDetailResponse, error) {
	slug := ""
	if label.Slug != nil {
		slug = *label.Slug
	}

	// Count artists
	var artistCount int64
	s.db.Table("artist_labels").Where("label_id = ?", label.ID).Count(&artistCount)

	// Count releases
	var releaseCount int64
	s.db.Table("release_labels").Where("label_id = ?", label.ID).Count(&releaseCount)

	return &contracts.LabelDetailResponse{
		ID:          label.ID,
		Name:        label.Name,
		Slug:        slug,
		City:        label.City,
		State:       label.State,
		Country:     label.Country,
		FoundedYear: label.FoundedYear,
		Status:      string(label.Status),
		Description: label.Description,
		ImageURL:    label.ImageURL,
		Social: contracts.SocialResponse{
			Instagram:  label.Social.Instagram,
			Facebook:   label.Social.Facebook,
			Twitter:    label.Social.Twitter,
			YouTube:    label.Social.YouTube,
			Spotify:    label.Social.Spotify,
			SoundCloud: label.Social.SoundCloud,
			Bandcamp:   label.Social.Bandcamp,
			Website:    label.Social.Website,
		},
		ArtistCount:  int(artistCount),
		ReleaseCount: int(releaseCount),
		CreatedAt:    label.CreatedAt,
		UpdatedAt:    label.UpdatedAt,
	}, nil
}
