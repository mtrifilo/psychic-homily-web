package catalog

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// FestivalService handles festival-related business logic
type FestivalService struct {
	db *gorm.DB
	// geocoder derives the denormalized metro (CBSA) key from a festival's
	// (city, state, country) on the write paths (PSY-1278) — the same offline
	// geocoder VenueService/SceneService hold. Stateless; geo.Default() is safe
	// to share.
	geocoder geo.Geocoder
}

// NewFestivalService creates a new festival service
func NewFestivalService(database *gorm.DB) *FestivalService {
	if database == nil {
		database = db.GetDB()
	}
	return &FestivalService{
		db:       database,
		geocoder: geo.Default(),
	}
}

// CreateFestival creates a new festival
func (s *FestivalService) CreateFestival(req *contracts.CreateFestivalRequest) (*contracts.FestivalDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Generate a unique display slug from the name first — it doubles as the
	// series_slug fallback below.
	baseSlug := utils.GenerateArtistSlug(req.Name)
	slug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
		var count int64
		s.db.Model(&catalogm.Festival{}).Where("slug = ?", candidate).Count(&count)
		return count > 0
	})

	// series_slug groups editions across years. Callers normally supply it (the
	// admin handler requires it; the entity_request fulfiller derives it from
	// the name). When it's empty — an unsluggable name (e.g. non-Latin) whose
	// GenerateSlug yields "" — fall back to the unique display slug so distinct
	// such festivals don't all collapse to series_slug="" and collide on the
	// (series_slug, edition_year) unique key.
	seriesSlug := req.SeriesSlug
	if seriesSlug == "" {
		seriesSlug = slug
	}

	// Reject a duplicate edition up front so callers get a typed
	// already-exists error (→ 409) instead of a raw DB unique-constraint
	// violation on (series_slug, edition_year) bubbling up as a 500. Mirrors
	// the pre-check in CreateArtist. Matters for the entity_request fulfill
	// path (PSY-998), where two approved festival requests for the same name +
	// year derive the same series_slug.
	var existing catalogm.Festival
	err := s.db.Where("series_slug = ? AND edition_year = ?", seriesSlug, req.EditionYear).First(&existing).Error
	if err == nil {
		return nil, apperrors.ErrFestivalExists(req.Name)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to check existing festival: %w", err)
	}

	// Determine status, default to "announced"
	status := catalogm.FestivalStatus(req.Status)
	if status == "" {
		status = catalogm.FestivalStatusAnnounced
	}

	lineupOrder := catalogm.FestivalLineupOrder(req.LineupOrder)
	if lineupOrder == "" {
		lineupOrder = catalogm.FestivalLineupOrderUnknown
	}
	if !lineupOrder.IsValid() {
		return nil, apperrors.ErrFestivalInvalidLineupOrder(req.LineupOrder)
	}

	if !status.IsValid() {
		return nil, apperrors.ErrFestivalInvalidStatus(req.Status)
	}
	newStatus := string(status)
	cancelledSource, _, err := editionCancellationUpdate(&catalogm.Festival{}, &contracts.UpdateFestivalRequest{
		Status: &newStatus, CancelledSourceURL: req.CancelledSourceURL,
	})
	if err != nil {
		return nil, err
	}

	festival := &catalogm.Festival{
		Name:         req.Name,
		Slug:         slug,
		SeriesSlug:   seriesSlug,
		EditionYear:  req.EditionYear,
		Description:  req.Description,
		LocationName: req.LocationName,
		City:         req.City,
		State:        req.State,
		Country:      req.Country,
		// metro is derived from the location at every write (PSY-1278) — the
		// reconcile backfill only backstops background writers.
		Metro:     shared.DeriveMetro(s.geocoder, shared.NullableLocation(req.City, req.State, req.Country)),
		StartDate: req.StartDate,
		EndDate:   req.EndDate,
		Website:   req.Website,
		TicketURL: req.TicketURL,
		FlyerURL:  req.FlyerURL,
		Status:    status,
		Social:    req.Social,

		LineupOrder: lineupOrder,

		CancelledSourceURL: cancelledSource,
	}

	if err := s.db.Create(festival).Error; err != nil {
		return nil, fmt.Errorf("failed to create festival: %w", err)
	}

	return s.GetFestival(festival.ID)
}

// GetFestival retrieves a festival by ID
func (s *FestivalService) GetFestival(festivalID uint) (*contracts.FestivalDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var festival catalogm.Festival
	err := s.db.First(&festival, festivalID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalNotFound(festivalID)
		}
		return nil, fmt.Errorf("failed to get festival: %w", err)
	}

	return s.buildDetailResponse(&festival)
}

// GetFestivalBySlug retrieves a festival by slug
func (s *FestivalService) GetFestivalBySlug(slug string) (*contracts.FestivalDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var festival catalogm.Festival
	err := s.db.Where("slug = ?", slug).First(&festival).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalNotFound(0)
		}
		return nil, fmt.Errorf("failed to get festival: %w", err)
	}

	return s.buildDetailResponse(&festival)
}

// ListFestivals returns the festivals matching filters, latest start date
// first, and how many match across every page. A limit of zero returns every
// row from offset on.
func (s *FestivalService) ListFestivals(filters map[string]interface{}, limit, offset int) ([]*contracts.FestivalListResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	query := s.db.Model(&catalogm.Festival{})

	// Apply filters
	if city, ok := filters["city"].(string); ok && city != "" {
		query = query.Where("city = ?", city)
	}
	if state, ok := filters["state"].(string); ok && state != "" {
		query = query.Where("state = ?", state)
	}
	if year, ok := filters["year"].(int); ok && year > 0 {
		query = query.Where("edition_year = ?", year)
	}
	if status, ok := filters["status"].(string); ok && status != "" {
		query = query.Where("status = ?", status)
	}
	if seriesSlug, ok := filters["series_slug"].(string); ok && seriesSlug != "" {
		query = query.Where("series_slug = ?", seriesSlug)
	}
	if tf, ok := filters["tag_filter"].(TagFilter); ok {
		// PSY-499: Festivals are not directly tagged with genre/locale tags —
		// they inherit meaning from the lineup artists. Filter festivals whose
		// lineup includes artists matching the tag filter. This is scoped to
		// tag-filter query building only; the default activity-gate filter
		// (PSY-495) is untouched.
		query = ApplyTransitiveArtistTagFilter(
			query, s.db,
			"festival_artists", "festival_id", "artist_id",
			"festivals.id", tf,
		)
	}

	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count festivals: %w", err)
	}

	// Two festivals can share a start date and a name: the id makes the order
	// total, so pages never overlap or skip a row.
	query = query.Order("start_date DESC, name ASC, id ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}

	var festivals []catalogm.Festival
	if err := query.Find(&festivals).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list festivals: %w", err)
	}

	// Batch-load artist counts and venue counts
	festivalIDs := make([]uint, len(festivals))
	for i, f := range festivals {
		festivalIDs[i] = f.ID
	}

	artistCounts := make(map[uint]int)
	venueCounts := make(map[uint]int)

	if len(festivalIDs) > 0 {
		type CountResult struct {
			FestivalID uint
			Count      int
		}

		// Artist counts
		var aCounts []CountResult
		s.db.Table("festival_artists").
			Select("festival_id, COUNT(DISTINCT artist_id) as count").
			Where("festival_id IN ?", festivalIDs).
			Group("festival_id").
			Find(&aCounts)
		for _, c := range aCounts {
			artistCounts[c.FestivalID] = c.Count
		}

		// Venue counts
		var vCounts []CountResult
		s.db.Table("festival_venues").
			Select("festival_id, COUNT(DISTINCT venue_id) as count").
			Where("festival_id IN ?", festivalIDs).
			Group("festival_id").
			Find(&vCounts)
		for _, c := range vCounts {
			venueCounts[c.FestivalID] = c.Count
		}
	}

	// Build responses
	responses := make([]*contracts.FestivalListResponse, len(festivals))
	for i, festival := range festivals {
		responses[i] = &contracts.FestivalListResponse{
			ID:          festival.ID,
			Name:        festival.Name,
			Slug:        festival.Slug,
			SeriesSlug:  festival.SeriesSlug,
			EditionYear: festival.EditionYear,
			City:        festival.City,
			State:       festival.State,
			StartDate:   formatDateString(festival.StartDate),
			EndDate:     formatDateString(festival.EndDate),
			Status:      string(festival.Status),
			ArtistCount: artistCounts[festival.ID],
			VenueCount:  venueCounts[festival.ID],
		}
	}

	return responses, total, nil
}

// SearchFestivals searches for festivals by name using ILIKE matching
func (s *FestivalService) SearchFestivals(query string) ([]*contracts.FestivalListResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Return empty results for empty query
	if query == "" {
		return []*contracts.FestivalListResponse{}, nil
	}

	var festivals []catalogm.Festival
	var err error

	if len(query) <= 2 {
		// For short queries: prefix match
		err = s.db.
			Where("LOWER(name) LIKE LOWER(?)", shared.LikePrefixPattern(query)).
			Order("name ASC").
			Limit(20).
			Find(&festivals).Error
	} else {
		// For longer queries: ILIKE substring match, ordered by name
		err = s.db.
			Where("name ILIKE ?", shared.LikePattern(query)).
			Order("name ASC").
			Limit(20).
			Find(&festivals).Error
	}

	if err != nil {
		return nil, fmt.Errorf("failed to search festivals: %w", err)
	}

	// Batch-load artist counts and venue counts
	festivalIDs := make([]uint, len(festivals))
	for i, f := range festivals {
		festivalIDs[i] = f.ID
	}

	artistCounts := make(map[uint]int)
	venueCounts := make(map[uint]int)

	if len(festivalIDs) > 0 {
		type CountResult struct {
			FestivalID uint
			Count      int
		}

		// Artist counts
		var aCounts []CountResult
		s.db.Table("festival_artists").
			Select("festival_id, COUNT(DISTINCT artist_id) as count").
			Where("festival_id IN ?", festivalIDs).
			Group("festival_id").
			Find(&aCounts)
		for _, c := range aCounts {
			artistCounts[c.FestivalID] = c.Count
		}

		// Venue counts
		var vCounts []CountResult
		s.db.Table("festival_venues").
			Select("festival_id, COUNT(DISTINCT venue_id) as count").
			Where("festival_id IN ?", festivalIDs).
			Group("festival_id").
			Find(&vCounts)
		for _, c := range vCounts {
			venueCounts[c.FestivalID] = c.Count
		}
	}

	// Build responses
	responses := make([]*contracts.FestivalListResponse, len(festivals))
	for i, festival := range festivals {
		responses[i] = &contracts.FestivalListResponse{
			ID:          festival.ID,
			Name:        festival.Name,
			Slug:        festival.Slug,
			SeriesSlug:  festival.SeriesSlug,
			EditionYear: festival.EditionYear,
			City:        festival.City,
			State:       festival.State,
			StartDate:   formatDateString(festival.StartDate),
			EndDate:     formatDateString(festival.EndDate),
			Status:      string(festival.Status),
			ArtistCount: artistCounts[festival.ID],
			VenueCount:  venueCounts[festival.ID],
		}
	}

	return responses, nil
}

// UpdateFestival updates an existing festival
func (s *FestivalService) UpdateFestival(festivalID uint, req *contracts.UpdateFestivalRequest) (*contracts.FestivalDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Check if festival exists
	var festival catalogm.Festival
	err := s.db.First(&festival, festivalID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalNotFound(festivalID)
		}
		return nil, fmt.Errorf("failed to get festival: %w", err)
	}

	updates := map[string]interface{}{}

	if req.Name != nil {
		updates["name"] = *req.Name
		// Regenerate slug when name changes
		baseSlug := utils.GenerateArtistSlug(*req.Name)
		slug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
			var count int64
			s.db.Model(&catalogm.Festival{}).Where("slug = ? AND id != ?", candidate, festivalID).Count(&count)
			return count > 0
		})
		updates["slug"] = slug
	}
	if req.SeriesSlug != nil {
		updates["series_slug"] = *req.SeriesSlug
	}
	if req.EditionYear != nil {
		updates["edition_year"] = *req.EditionYear
	}
	if req.Description != nil {
		updates["description"] = *req.Description
	}
	if req.LocationName != nil {
		updates["location_name"] = *req.LocationName
	}
	if req.City != nil {
		updates["city"] = *req.City
	}
	if req.State != nil {
		updates["state"] = *req.State
	}
	if req.Country != nil {
		updates["country"] = *req.Country
	}
	if shared.LocationTouched(updates) {
		// Location changed: recompute metro from the EFFECTIVE post-update
		// location (changed values overlaid on the stored ones) and forward it
		// into the partial-updates map — else a relocated festival keeps the OLD
		// metro's CBSA and mis-counts in the Atlas scene (PSY-1278, mirroring
		// UpdateVenue's PSY-1255 step-B treatment). A non-resolving location
		// writes SQL NULL, not the stale value.
		//
		// The overlay reads the updates map rather than req because the three
		// location keys are staged just above, one per non-nil req field — so the
		// map already IS the "what is this write changing?" answer, and the shared
		// helper is the same one every other write path overlays with (PSY-1747).
		loc := shared.EffectiveLocation(updates,
			shared.NullableLocation(festival.City, festival.State, festival.Country))
		updates["metro"] = shared.DeriveMetro(s.geocoder, loc)
	}
	if req.StartDate != nil {
		updates["start_date"] = *req.StartDate
	}
	if req.EndDate != nil {
		updates["end_date"] = *req.EndDate
	}
	if req.Website != nil {
		updates["website"] = *req.Website
	}
	if req.TicketURL != nil {
		updates["ticket_url"] = *req.TicketURL
	}
	if req.FlyerURL != nil {
		updates["flyer_url"] = *req.FlyerURL
	}
	start, end := formatDateString(festival.StartDate), formatDateString(festival.EndDate)
	datesChange := false
	if req.StartDate != nil && formatDateString(*req.StartDate) != start {
		start, datesChange = *req.StartDate, true
	}
	if req.EndDate != nil && formatDateString(*req.EndDate) != end {
		end, datesChange = *req.EndDate, true
	}
	// Dates sent back unchanged are not judged: a cancelled day a rollback left
	// outside them must not block an unrelated edit.
	if datesChange {
		days, err := festivalCancelledDays(s.db, festivalID)
		if err != nil {
			return nil, err
		}
		if err := checkCancelledDays(start, end, days); err != nil {
			return nil, err
		}
	}
	if req.Status != nil {
		// A stored value outside the vocabulary may be sent back unchanged.
		if status := catalogm.FestivalStatus(*req.Status); status != festival.Status && !status.IsValid() {
			return nil, apperrors.ErrFestivalInvalidStatus(*req.Status)
		}
		updates["status"] = *req.Status
	}
	if req.Social != nil {
		updates["social"] = *req.Social
	}
	if req.LineupOrder != nil {
		if !catalogm.FestivalLineupOrder(*req.LineupOrder).IsValid() {
			return nil, apperrors.ErrFestivalInvalidLineupOrder(*req.LineupOrder)
		}
		updates["lineup_order"] = *req.LineupOrder
	}

	cancelledSource, sourceChanges, err := editionCancellationUpdate(&festival, req)
	if err != nil {
		return nil, err
	}
	if sourceChanges {
		updates["cancelled_source_url"] = cancelledSource
	}

	if len(updates) > 0 {
		err = s.db.Model(&catalogm.Festival{}).Where("id = ?", festivalID).Updates(updates).Error
		if err != nil {
			return nil, fmt.Errorf("failed to update festival: %w", err)
		}
	}

	return s.GetFestival(festivalID)
}

// DeleteFestival deletes a festival and sweeps the polymorphic references that
// nothing else would clean up.
//
// Junction rows go by FK cascade; the polymorphic references have no FK to
// cascade. See entityRefDeleteDispositions for the per-table record.
func (s *FestivalService) DeleteFestival(festivalID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		var festival catalogm.Festival
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&festival, festivalID).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrFestivalNotFound(festivalID)
			}
			return fmt.Errorf("failed to get festival: %w", err)
		}

		if err := sweepEntityRefsForDelete(tx, entityTypeFestival, festivalID); err != nil {
			return err
		}

		// Delete the festival (cascades handle junction cleanup via FK)
		if err := tx.Delete(&festival).Error; err != nil {
			return fmt.Errorf("failed to delete festival: %w", err)
		}

		return nil
	})
}

// festivalLineupOrderSQL is the lineup order every lineup read shares, over
// festival_artists aliased fa joined to festivals aliased f and artists
// aliased a, which a read that lists text-only acts must LEFT JOIN: headliners first, then position, then A to Z. not_stated, dj and
// host rows interleave by position, because only a headliner is a stated rank.
// position counts for every lineup_order but "unknown": an "unknown" edition
// reads A to Z whatever its unchecked positions say. a.id, then the day and the
// row id, are the final tiebreaks, so equal names and an act's several days
// read the same way each time.
const festivalLineupOrderSQL = `
	CASE WHEN fa.billing_tier = 'headliner' THEN 0 ELSE 1 END ASC,
	CASE WHEN f.lineup_order = 'unknown' THEN 0 ELSE fa.position END ASC,
	` + festivalLineupTiebreakSQL

// festivalLineupTiebreakSQL orders lineup rows that share a position. Placing a
// new act reads the rows with it too, so ties are kept apart the way they read.
const festivalLineupTiebreakSQL = `COALESCE(a.name, fa.act_name) ASC, a.id ASC, fa.day_date ASC NULLS LAST, fa.id ASC`

// lineupEntryResponse builds the API's view of one lineup row. artist is the
// row's artist, nil for a text-only act. cancelled is whether the act, its day
// or its edition is.
func lineupEntryResponse(fa *catalogm.FestivalArtist, artist *catalogm.Artist, cancelled bool) *contracts.FestivalArtistResponse {
	resp := &contracts.FestivalArtistResponse{
		ID:          fa.ID,
		ArtistID:    fa.ArtistID,
		TextOnly:    fa.IsTextOnly(),
		ActKind:     fa.ActKind,
		BillingTier: string(fa.BillingTier),
		Position:    fa.Position,
		DayDate:     formatOptionalDateString(fa.DayDate),
		Stage:       fa.Stage,
		SetTime:     fa.SetTime,
		VenueID:     fa.VenueID,

		Cancelled:          cancelled,
		CancelledSourceURL: fa.CancelledSourceURL,
	}
	if fa.ActName != nil {
		resp.ArtistName = *fa.ActName
	}
	if artist != nil {
		resp.ArtistName = artist.Name
		if artist.Slug != nil {
			resp.ArtistSlug = *artist.Slug
		}
	}
	return resp
}

// GetFestivalArtists retrieves the lineup rows for a festival, artists and
// text-only acts in one order: an act that played several days appears once per
// day.
func (s *FestivalService) GetFestivalArtists(festivalID uint, dayDate *string) ([]*contracts.FestivalArtistResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify festival exists
	var festival catalogm.Festival
	if err := s.db.First(&festival, festivalID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalNotFound(festivalID)
		}
		return nil, fmt.Errorf("failed to get festival: %w", err)
	}

	query := s.db.Table("festival_artists AS fa").
		Select("fa.*").
		Joins("JOIN festivals f ON f.id = fa.festival_id").
		Joins("LEFT JOIN artists a ON a.id = fa.artist_id").
		Where("fa.festival_id = ?", festivalID)
	if dayDate != nil && *dayDate != "" {
		query = query.Where("fa.day_date = ?", *dayDate)
	}

	var festivalArtists []catalogm.FestivalArtist
	err := query.Order(festivalLineupOrderSQL).Find(&festivalArtists).Error
	if err != nil {
		return nil, fmt.Errorf("failed to get festival artists: %w", err)
	}

	if len(festivalArtists) == 0 {
		return []*contracts.FestivalArtistResponse{}, nil
	}

	notCancelled, err := notCancelledRows(s.db, "festival_id", festivalID)
	if err != nil {
		return nil, err
	}

	// Batch-load artist details
	artistIDs := make([]uint, 0, len(festivalArtists))
	for _, fa := range festivalArtists {
		if fa.ArtistID != nil {
			artistIDs = append(artistIDs, *fa.ArtistID)
		}
	}

	artistMap := make(map[uint]*catalogm.Artist)
	if len(artistIDs) > 0 {
		var artists []catalogm.Artist
		s.db.Where("id IN ?", artistIDs).Find(&artists)
		for i := range artists {
			artistMap[artists[i].ID] = &artists[i]
		}
	}

	// Build responses
	responses := make([]*contracts.FestivalArtistResponse, 0, len(festivalArtists))
	for i := range festivalArtists {
		fa := &festivalArtists[i]
		var artist *catalogm.Artist
		if fa.ArtistID != nil {
			var ok bool
			if artist, ok = artistMap[*fa.ArtistID]; !ok {
				continue
			}
		}
		responses = append(responses, lineupEntryResponse(fa, artist, !notCancelled[fa.ID]))
	}

	return responses, nil
}

// AddFestivalArtist adds an act to one day of a festival lineup (or to the
// lineup with no day, when the day is not known). A text-only act is stored on
// the row and never creates or matches an artist.
//
// The festival row is locked for the whole add, so adds to one festival run one
// after another: each reads the positions the one before it left.
func (s *FestivalService) AddFestivalArtist(festivalID uint, req *contracts.AddFestivalArtistRequest) (*contracts.FestivalArtistResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var added *contracts.FestivalArtistResponse
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var festival catalogm.Festival
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&festival, festivalID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrFestivalNotFound(festivalID)
			}
			return fmt.Errorf("failed to get festival: %w", err)
		}

		// Before the artist and the lineup are read, so both are as a merge that
		// was in progress left them.
		if err := lockLineupParents(tx, req.ArtistID, req.VenueID); err != nil {
			return err
		}
		act, artist, err := lineupActFor(tx, req)
		if err != nil {
			return err
		}

		// Reject a duplicate up front so callers get a typed 409 instead of a raw
		// unique violation, which would surface as a 500.
		if err := checkLineupDayFree(tx, festivalID, act, req.DayDate, 0); err != nil {
			return err
		}

		billingTier := catalogm.BillingTier(req.BillingTier)
		if billingTier == "" {
			billingTier = catalogm.BillingTierNotStated
		}
		if !billingTier.IsValid() {
			return apperrors.ErrFestivalInvalidBillingTier(req.BillingTier)
		}

		cancelledSource, err := optionalCancellationSource(req.CancelledSourceURL)
		if err != nil {
			return err
		}

		fa := &catalogm.FestivalArtist{
			FestivalID:  festivalID,
			ArtistID:    act.artistID,
			ActName:     act.name,
			ActKind:     act.kind,
			BillingTier: billingTier,
			DayDate:     req.DayDate,
			Stage:       req.Stage,
			SetTime:     req.SetTime,
			VenueID:     req.VenueID,

			CancelledSourceURL: cancelledSource,
		}
		if fa.Position, err = makeRoomForLineupRow(tx, &festival, fa, req.Position); err != nil {
			return err
		}

		if err := tx.Create(fa).Error; err != nil {
			// Race fallback: an edit takes neither the festival lock nor the
			// artist's, so it can claim the day between the pre-check and Create;
			// TranslateError maps the unique violation to ErrDuplicatedKey.
			if shared.IsDuplicateKey(err) {
				return apperrors.ErrFestivalArtistAlreadyInLineup()
			}
			return fmt.Errorf("failed to add artist to festival: %w", err)
		}
		notCancelled, err := notCancelledRows(tx, "id", fa.ID)
		if err != nil {
			return err
		}
		added = lineupEntryResponse(fa, artist, !notCancelled[fa.ID])
		return nil
	})
	if err != nil {
		return nil, err
	}
	return added, nil
}

// lineupAct is who a lineup row is for: an artist, or a text-only act by name.
// Exactly one of artistID and name is set; kind only ever goes with name.
type lineupAct struct {
	artistID *uint
	name     *string
	kind     *string
}

// lineupActFor reads the act a new lineup row is for, with its artist when it
// has one. Refuses a request that names both an artist and a text-only act, or
// neither, and an artist that does not exist.
func lineupActFor(db *gorm.DB, req *contracts.AddFestivalArtistRequest) (lineupAct, *catalogm.Artist, error) {
	name, kind := strings.TrimSpace(req.ActName), strings.TrimSpace(req.ActKind)
	if req.ArtistID == 0 {
		if name == "" {
			return lineupAct{}, nil, apperrors.ErrFestivalInvalidLineupAct("give artist_id, or act_name for a text-only act")
		}
		act := lineupAct{name: &name}
		if kind != "" {
			act.kind = &kind
		}
		return act, nil, nil
	}
	if name != "" || kind != "" {
		return lineupAct{}, nil, apperrors.ErrFestivalInvalidLineupAct("act_name and act_kind are for a text-only act, which has no artist_id")
	}

	var artist catalogm.Artist
	if err := db.First(&artist, req.ArtistID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return lineupAct{}, nil, apperrors.ErrFestivalArtistNotFound()
		}
		return lineupAct{}, nil, fmt.Errorf("failed to get artist: %w", err)
	}
	return lineupAct{artistID: &artist.ID}, &artist, nil
}

// checkLineupDayFree refuses a day that is not a date, and a lineup row that
// would repeat an act's day. A text-only act is the same act when its name is,
// whatever the case. A dated row beside one with no day is refused
// too: the row with no day may be the very day the other names, so the pair
// could list one appearance twice. exceptRowID is the row being updated, 0 when
// adding. The unique keys on festival_artists enforce the same-day and
// second-no-day cases against concurrent writers; the mixed case is checked
// only here, and an artist merge can still produce it (repointFestivalLineup).
func checkLineupDayFree(db *gorm.DB, festivalID uint, act lineupAct, dayDate *string, exceptRowID uint) error {
	if dayDate != nil {
		if _, err := time.Parse(time.DateOnly, *dayDate); err != nil {
			return apperrors.ErrFestivalInvalidDayDate(*dayDate)
		}
	}
	query := db.Where("festival_id = ? AND id <> ?", festivalID, exceptRowID)
	if act.artistID != nil {
		query = query.Where("artist_id = ?", *act.artistID)
	} else {
		query = query.Where("artist_id IS NULL AND LOWER(act_name) = LOWER(?)", act.name)
	}
	if dayDate != nil {
		query = query.Where("(day_date IS NULL OR day_date = ?)", *dayDate)
	}
	// Both rows match when a merge left a dated row beside one with no day: the
	// same day comes first, so a repeat is reported as a repeat.
	var taken []catalogm.FestivalArtist
	if err := query.Order("day_date ASC NULLS LAST").Limit(1).Find(&taken).Error; err != nil {
		return fmt.Errorf("failed to check existing festival artist: %w", err)
	}
	if len(taken) == 0 {
		return nil
	}
	if dayDate != nil && taken[0].DayDate == nil {
		return apperrors.ErrFestivalArtistDayNotSet()
	}
	return apperrors.ErrFestivalArtistAlreadyInLineup()
}

// UpdateLineupEntry updates one lineup row of a festival. entryID is the row's
// id, not the artist's: an act has one row per day played, and a text-only act has
// no artist. The row keeps its position unless the request gives one: changing
// the day or the set time does not move the act.
func (s *FestivalService) UpdateLineupEntry(festivalID, entryID uint, req *contracts.UpdateLineupEntryRequest) (*contracts.FestivalArtistResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var fa catalogm.FestivalArtist
	err := s.db.Where("festival_id = ? AND id = ?", festivalID, entryID).First(&fa).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalArtistNotInLineup()
		}
		return nil, fmt.Errorf("failed to get festival artist: %w", err)
	}

	updates := map[string]interface{}{}
	if req.BillingTier != nil {
		if !catalogm.BillingTier(*req.BillingTier).IsValid() {
			return nil, apperrors.ErrFestivalInvalidBillingTier(*req.BillingTier)
		}
		updates["billing_tier"] = *req.BillingTier
	}
	if req.Position != nil {
		updates["position"] = *req.Position
	}
	// A form resends the row's own day with every save; only a change is checked.
	if current := formatOptionalDateString(fa.DayDate); req.DayDate != nil && (current == nil || *current != *req.DayDate) {
		if err := checkLineupDayFree(s.db, festivalID, lineupAct{artistID: fa.ArtistID, name: fa.ActName}, req.DayDate, fa.ID); err != nil {
			return nil, err
		}
		updates["day_date"] = *req.DayDate
	}
	if req.Stage != nil {
		updates["stage"] = *req.Stage
	}
	if req.SetTime != nil {
		updates["set_time"] = *req.SetTime
	}
	if req.VenueID != nil {
		updates["venue_id"] = *req.VenueID
	}
	if req.CancelledSourceURL != nil {
		source, err := optionalCancellationSource(req.CancelledSourceURL)
		if err != nil {
			return nil, err
		}
		updates["cancelled_source_url"] = source
	}

	if len(updates) > 0 {
		err = s.db.Model(&catalogm.FestivalArtist{}).Where("id = ?", fa.ID).Updates(updates).Error
		if err != nil {
			// Race fallback: another writer can take the day after the check.
			if shared.IsDuplicateKey(err) {
				return nil, apperrors.ErrFestivalArtistAlreadyInLineup()
			}
			return nil, fmt.Errorf("failed to update festival artist: %w", err)
		}
	}

	// Reload the updated entry
	s.db.First(&fa, fa.ID)
	notCancelled, err := notCancelledRows(s.db, "id", fa.ID)
	if err != nil {
		return nil, err
	}

	if fa.IsTextOnly() {
		return lineupEntryResponse(&fa, nil, !notCancelled[fa.ID]), nil
	}
	var artist catalogm.Artist
	s.db.First(&artist, *fa.ArtistID)
	return lineupEntryResponse(&fa, &artist, !notCancelled[fa.ID]), nil
}

// RemoveLineupEntry removes one lineup row from a festival. The artist's rows
// for other days stay.
func (s *FestivalService) RemoveLineupEntry(festivalID, entryID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	result := s.db.Where("festival_id = ? AND id = ?", festivalID, entryID).Delete(&catalogm.FestivalArtist{})
	if result.Error != nil {
		return fmt.Errorf("failed to remove lineup entry from festival: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return apperrors.ErrFestivalArtistNotInLineup()
	}

	return nil
}

// GetFestivalVenues retrieves the venues for a festival
func (s *FestivalService) GetFestivalVenues(festivalID uint) ([]*contracts.FestivalVenueResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify festival exists
	var festival catalogm.Festival
	if err := s.db.First(&festival, festivalID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalNotFound(festivalID)
		}
		return nil, fmt.Errorf("failed to get festival: %w", err)
	}

	var festivalVenues []catalogm.FestivalVenue
	err := s.db.Where("festival_id = ?", festivalID).Order("is_primary DESC, id ASC").Find(&festivalVenues).Error
	if err != nil {
		return nil, fmt.Errorf("failed to get festival venues: %w", err)
	}

	if len(festivalVenues) == 0 {
		return []*contracts.FestivalVenueResponse{}, nil
	}

	// Batch-load venue details
	venueIDs := make([]uint, len(festivalVenues))
	for i, fv := range festivalVenues {
		venueIDs[i] = fv.VenueID
	}

	venueMap := make(map[uint]*catalogm.Venue)
	var venues []catalogm.Venue
	s.db.Where("id IN ?", venueIDs).Find(&venues)
	for i := range venues {
		venueMap[venues[i].ID] = &venues[i]
	}

	// Build responses
	responses := make([]*contracts.FestivalVenueResponse, 0, len(festivalVenues))
	for _, fv := range festivalVenues {
		venueModel, ok := venueMap[fv.VenueID]
		if !ok {
			continue
		}
		venueSlug := ""
		if venueModel.Slug != nil {
			venueSlug = *venueModel.Slug
		}
		responses = append(responses, &contracts.FestivalVenueResponse{
			ID:        fv.ID,
			VenueID:   fv.VenueID,
			VenueName: venueModel.Name,
			VenueSlug: venueSlug,
			City:      venueModel.City,
			State:     venueModel.State,
			IsPrimary: fv.IsPrimary,
		})
	}

	return responses, nil
}

// AddFestivalVenue adds a venue to a festival
func (s *FestivalService) AddFestivalVenue(festivalID uint, req *contracts.AddFestivalVenueRequest) (*contracts.FestivalVenueResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify festival exists
	var festival catalogm.Festival
	if err := s.db.First(&festival, festivalID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalNotFound(festivalID)
		}
		return nil, fmt.Errorf("failed to get festival: %w", err)
	}

	// Verify venue exists
	var venue catalogm.Venue
	if err := s.db.First(&venue, req.VenueID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalVenueNotFound()
		}
		return nil, fmt.Errorf("failed to get venue: %w", err)
	}

	// Reject a duplicate venue link up front so callers get a typed 409 instead
	// of a raw UNIQUE(festival_id, venue_id) violation → 500 (PSY-1571).
	var existingFV catalogm.FestivalVenue
	err := s.db.Where("festival_id = ? AND venue_id = ?", festivalID, req.VenueID).First(&existingFV).Error
	if err == nil {
		return nil, apperrors.ErrFestivalVenueAlreadyInFestival()
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to check existing festival venue: %w", err)
	}

	fv := &catalogm.FestivalVenue{
		FestivalID: festivalID,
		VenueID:    req.VenueID,
		IsPrimary:  req.IsPrimary,
	}

	if err := s.db.Create(fv).Error; err != nil {
		// Race fallback: another writer can insert between the pre-check and
		// Create; TranslateError maps the unique violation to ErrDuplicatedKey.
		if shared.IsDuplicateKey(err) {
			return nil, apperrors.ErrFestivalVenueAlreadyInFestival()
		}
		return nil, fmt.Errorf("failed to add venue to festival: %w", err)
	}

	venueSlug := ""
	if venue.Slug != nil {
		venueSlug = *venue.Slug
	}

	return &contracts.FestivalVenueResponse{
		ID:        fv.ID,
		VenueID:   fv.VenueID,
		VenueName: venue.Name,
		VenueSlug: venueSlug,
		City:      venue.City,
		State:     venue.State,
		IsPrimary: fv.IsPrimary,
	}, nil
}

// RemoveFestivalVenue removes a venue from a festival
func (s *FestivalService) RemoveFestivalVenue(festivalID, venueID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	result := s.db.Where("festival_id = ? AND venue_id = ?", festivalID, venueID).Delete(&catalogm.FestivalVenue{})
	if result.Error != nil {
		return fmt.Errorf("failed to remove venue from festival: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return apperrors.ErrFestivalVenueNotInFestival()
	}

	return nil
}

// GetFestivalsForArtist retrieves all festivals an artist was on the lineup of,
// each once however many days they were listed for, with the ones where every
// day was cancelled marked.
func (s *FestivalService) GetFestivalsForArtist(artistID uint) ([]*contracts.ArtistFestivalListResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify artist exists
	var artist catalogm.Artist
	if err := s.db.First(&artist, artistID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrArtistNotFound(artistID)
		}
		return nil, fmt.Errorf("failed to get artist: %w", err)
	}

	// First day first, so the first row met for a festival gives its day and stage.
	var festivalArtists []catalogm.FestivalArtist
	if err := s.db.Where("artist_id = ?", artistID).Order("day_date ASC NULLS LAST, id ASC").Find(&festivalArtists).Error; err != nil {
		return nil, fmt.Errorf("failed to get artist festivals: %w", err)
	}

	if len(festivalArtists) == 0 {
		return []*contracts.ArtistFestivalListResponse{}, nil
	}

	notCancelled, err := notCancelledRows(s.db, "artist_id", artistID)
	if err != nil {
		return nil, err
	}
	appeared := make(map[uint]bool)
	for _, fa := range festivalArtists {
		if notCancelled[fa.ID] {
			appeared[fa.FestivalID] = true
		}
	}

	// Build mapping: festivalID -> festival artist details
	festivalIDs := make([]uint, 0, len(festivalArtists))
	billingMap := make(map[uint]string)
	dayDateMap := make(map[uint]*string)
	stageMap := make(map[uint]*string)
	for _, fa := range festivalArtists {
		if appeared[fa.FestivalID] && !notCancelled[fa.ID] {
			continue
		}
		_, seen := billingMap[fa.FestivalID]
		keepHighestTier(billingMap, fa.FestivalID, string(fa.BillingTier))
		if seen {
			continue
		}
		festivalIDs = append(festivalIDs, fa.FestivalID)
		dayDateMap[fa.FestivalID] = fa.DayDate
		stageMap[fa.FestivalID] = fa.Stage
	}

	// Fetch festivals
	var festivals []catalogm.Festival
	if err := s.db.Where("id IN ?", festivalIDs).Order("start_date DESC, name ASC").Find(&festivals).Error; err != nil {
		return nil, fmt.Errorf("failed to get festivals: %w", err)
	}

	// Batch-load artist and venue counts
	artistCounts := make(map[uint]int)
	venueCounts := make(map[uint]int)

	if len(festivalIDs) > 0 {
		type CountResult struct {
			FestivalID uint
			Count      int
		}

		var aCounts []CountResult
		s.db.Table("festival_artists").
			Select("festival_id, COUNT(DISTINCT artist_id) as count").
			Where("festival_id IN ?", festivalIDs).
			Group("festival_id").
			Find(&aCounts)
		for _, c := range aCounts {
			artistCounts[c.FestivalID] = c.Count
		}

		var vCounts []CountResult
		s.db.Table("festival_venues").
			Select("festival_id, COUNT(DISTINCT venue_id) as count").
			Where("festival_id IN ?", festivalIDs).
			Group("festival_id").
			Find(&vCounts)
		for _, c := range vCounts {
			venueCounts[c.FestivalID] = c.Count
		}
	}

	// Build responses
	responses := make([]*contracts.ArtistFestivalListResponse, len(festivals))
	for i, festival := range festivals {
		responses[i] = &contracts.ArtistFestivalListResponse{
			FestivalListResponse: contracts.FestivalListResponse{
				ID:          festival.ID,
				Name:        festival.Name,
				Slug:        festival.Slug,
				SeriesSlug:  festival.SeriesSlug,
				EditionYear: festival.EditionYear,
				City:        festival.City,
				State:       festival.State,
				StartDate:   formatDateString(festival.StartDate),
				EndDate:     formatDateString(festival.EndDate),
				Status:      string(festival.Status),
				ArtistCount: artistCounts[festival.ID],
				VenueCount:  venueCounts[festival.ID],
			},
			BillingTier: billingMap[festival.ID],
			DayDate:     formatOptionalDateString(dayDateMap[festival.ID]),
			Stage:       stageMap[festival.ID],
			Cancelled:   !appeared[festival.ID],
		}
	}

	return responses, nil
}

// buildDetailResponse converts a Festival model to contracts.FestivalDetailResponse
func (s *FestivalService) buildDetailResponse(festival *catalogm.Festival) (*contracts.FestivalDetailResponse, error) {
	// Count artists
	var artistCount int64
	if err := s.db.Table("festival_artists").Where("festival_id = ?", festival.ID).Distinct("artist_id").Count(&artistCount).Error; err != nil {
		return nil, fmt.Errorf("failed to count the acts on the lineup: %w", err)
	}

	var notCancelledCount int64
	if err := s.db.Table("festival_artists_not_cancelled").Where("festival_id = ?", festival.ID).Distinct("artist_id").Count(&notCancelledCount).Error; err != nil {
		return nil, fmt.Errorf("failed to count the acts that were not cancelled: %w", err)
	}

	cancelledDays, err := festivalCancelledDays(s.db, festival.ID)
	if err != nil {
		return nil, err
	}

	// Count venues
	var venueCount int64
	s.db.Table("festival_venues").Where("festival_id = ?", festival.ID).Count(&venueCount)

	return &contracts.FestivalDetailResponse{
		ID:           festival.ID,
		Name:         festival.Name,
		Slug:         festival.Slug,
		SeriesSlug:   festival.SeriesSlug,
		EditionYear:  festival.EditionYear,
		Description:  festival.Description,
		LocationName: festival.LocationName,
		City:         festival.City,
		State:        festival.State,
		Country:      festival.Country,
		StartDate:    formatDateString(festival.StartDate),
		EndDate:      formatDateString(festival.EndDate),
		Website:      festival.Website,
		TicketURL:    festival.TicketURL,
		FlyerURL:     festival.FlyerURL,
		Status:       string(festival.Status),
		Social:       festival.Social,
		LineupOrder:  string(festival.LineupOrder),
		ArtistCount:  int(artistCount),
		VenueCount:   int(venueCount),

		CancelledSourceURL:   festival.CancelledSourceURL,
		CancelledDays:        cancelledDays,
		CancelledArtistCount: int(artistCount - notCancelledCount),

		CreatedAt: festival.CreatedAt,
		UpdatedAt: festival.UpdatedAt,
	}, nil
}

// formatDateString normalizes a date string that may include a timestamp suffix
// (e.g., "2026-03-06T00:00:00Z") back to just the date part ("2026-03-06").
func formatDateString(date string) string {
	if len(date) >= 10 {
		return date[:10]
	}
	return date
}

// formatOptionalDateString normalizes an optional date string pointer.
func formatOptionalDateString(date *string) *string {
	if date == nil {
		return nil
	}
	formatted := formatDateString(*date)
	return &formatted
}
