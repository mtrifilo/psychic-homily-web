package engagement

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/services/signupsteps"
)

// SavedShowService handles saved show business logic
// Backed by the generic user_bookmarks table via BookmarkService
type SavedShowService struct {
	db          *gorm.DB
	bookmark    *BookmarkService
	signupSteps *signupsteps.Recorder
}

// NewSavedShowService creates a new saved show service
func NewSavedShowService(database *gorm.DB) *SavedShowService {
	if database == nil {
		database = db.GetDB()
	}
	return &SavedShowService{
		db:       database,
		bookmark: NewBookmarkService(database),
	}
}

// SetSignupSteps has every SaveShow counted as a possible first mark. Without it,
// none is.
func (s *SavedShowService) SetSignupSteps(recorder *signupsteps.Recorder) { s.signupSteps = recorder }

// SaveShow saves a show to a user's list. A show the user may not see is refused
// as one that does not exist, so a submitter can save their own unpublished show
// and nobody else but an admin can.
func (s *SavedShowService) SaveShow(userID, showID uint) error {
	if err := s.saveShow(userID, showID); err != nil {
		return err
	}
	s.signupSteps.CountFirstMark(userID)
	return nil
}

// SaveSubmittedShow saves a show for its submitter without counting a first
// mark (contracts.SavedShowServiceInterface).
func (s *SavedShowService) SaveSubmittedShow(userID, showID uint) error {
	return s.saveShow(userID, showID)
}

func (s *SavedShowService) saveShow(userID, showID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	viewer, err := shared.ShowViewerByUserID(s.db, userID)
	if err != nil {
		return err
	}
	visible, err := shared.VisibleShowIDs(s.db, []uint{showID}, viewer)
	if err != nil {
		return fmt.Errorf("failed to verify show: %w", err)
	}
	if !visible[showID] {
		return apperrors.ErrShowNotFound(showID)
	}

	if err := s.bookmark.CreateBookmark(userID, engagementm.BookmarkEntityShow, showID, engagementm.BookmarkActionSave); err != nil {
		return fmt.Errorf("failed to save show: %w", err)
	}
	return nil
}

// UnsaveShow removes a show from a user's list, also one the user may no longer
// see: the answer says only what they saved themselves.
func (s *SavedShowService) UnsaveShow(userID, showID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	err := s.bookmark.DeleteBookmark(userID, engagementm.BookmarkEntityShow, showID, engagementm.BookmarkActionSave)
	if err != nil {
		if err.Error() == "bookmark not found" {
			return fmt.Errorf("show was not saved")
		}
		return fmt.Errorf("failed to unsave show: %w", err)
	}

	return nil
}

// savedShowRef pairs a saved show's ID with when the user saved it. The slice
// order is the response order, so each list path (saved-at vs event-date) picks
// its ordering once, up front, and hydration stays order-agnostic.
type savedShowRef struct {
	ShowID  uint
	SavedAt time.Time
}

// GetUserSavedShows retrieves the shows a user saved and may see
// (shared.VisibleSavedShows). The total counts the same rows the pages hold.
//
// timeFilter selects the partition and ordering:
//   - "" — every saved show, most recently saved first (the original
//     behavior; the iOS app and the iCal calendar feed rely on it).
//   - "upcoming" — shows whose venue-local event date is today or later,
//     soonest first.
//   - "past" — shows whose venue-local event date has passed, most recent
//     first.
func (s *SavedShowService) GetUserSavedShows(userID uint, limit, offset int, timeFilter string) ([]*contracts.SavedShowResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	viewer, err := shared.ShowViewerByUserID(s.db, userID)
	if err != nil {
		return nil, 0, err
	}
	refs, total, err := s.savedShowPage(viewer, limit, offset, timeFilter)
	if err != nil {
		return nil, 0, err
	}
	return s.hydrateSavedShows(refs, total)
}

// savedShowPage selects one page of a user's saved shows and counts them all,
// ordered as GetUserSavedShows says.
func (s *SavedShowService) savedShowPage(viewer contracts.ShowViewer, limit, offset int, timeFilter string) ([]savedShowRef, int64, error) {
	// The venue-local boundary itself is shared.VenueLocalDateCondition, so this
	// list, the artist page and the venue page cannot disagree about whether a
	// given show is still upcoming.
	var dateCondition, order string
	switch timeFilter {
	case "":
		order = "user_bookmarks.created_at DESC, user_bookmarks.id DESC"
	case "upcoming":
		dateCondition = shared.VenueLocalDateCondition(timeFilter)
		order = "shows.event_date ASC, shows.id ASC"
	case "past":
		dateCondition = shared.VenueLocalDateCondition(timeFilter)
		order = "shows.event_date DESC, shows.id DESC"
	default:
		return nil, 0, fmt.Errorf("invalid time filter: %q", timeFilter)
	}

	// Fresh builder per query: GORM builders accumulate clauses, so Count and
	// Find must not share one.
	baseQuery := func() *gorm.DB {
		q := shared.VisibleSavedShows(s.db, viewer)
		if dateCondition != "" {
			q = q.Joins(shared.VenueTZJoin).Where(dateCondition)
		}
		return q
	}

	var total int64
	if err := baseQuery().Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count saved shows: %w", err)
	}

	var refs []savedShowRef
	err := baseQuery().
		Select("user_bookmarks.entity_id AS show_id, user_bookmarks.created_at AS saved_at").
		Order(order).
		Limit(limit).
		Offset(offset).
		Find(&refs).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to get saved shows: %w", err)
	}

	return refs, total, nil
}

// hydrateSavedShows fetches full show data (venues, artists) for the given
// refs and builds responses preserving the refs' order.
func (s *SavedShowService) hydrateSavedShows(refs []savedShowRef, total int64) ([]*contracts.SavedShowResponse, int64, error) {
	showIDs := make([]uint, len(refs))
	for i, r := range refs {
		showIDs[i] = r.ShowID
	}

	if len(showIDs) == 0 {
		return []*contracts.SavedShowResponse{}, total, nil
	}

	// No status filter: the refs are already the shows the user may see.
	var shows []catalogm.Show
	err := s.db.Preload("Venues").
		Where("id IN ?", showIDs).
		Find(&shows).Error

	if err != nil {
		return nil, 0, fmt.Errorf("failed to fetch shows: %w", err)
	}

	// Create a map for O(1) lookup
	showMap := make(map[uint]*catalogm.Show)
	for i := range shows {
		showMap[shows[i].ID] = &shows[i]
	}

	// Batch-load all ShowArtist records for all shows
	var allShowArtists []catalogm.ShowArtist
	if len(showIDs) > 0 {
		s.db.Where("show_id IN ?", showIDs).Order("position ASC").Find(&allShowArtists)
	}

	// Collect all unique artist IDs
	var allArtistIDs []uint
	for _, sa := range allShowArtists {
		allArtistIDs = append(allArtistIDs, sa.ArtistID)
	}

	// Batch-fetch all artists in one query
	artistMap := make(map[uint]*catalogm.Artist)
	if len(allArtistIDs) > 0 {
		var allArtists []catalogm.Artist
		s.db.Where("id IN ?", allArtistIDs).Find(&allArtists)
		for i := range allArtists {
			artistMap[allArtists[i].ID] = &allArtists[i]
		}
	}

	// Build per-show artist response slices
	artistsByShow := make(map[uint][]contracts.ArtistResponse)
	for _, sa := range allShowArtists {
		artist, ok := artistMap[sa.ArtistID]
		if !ok {
			continue
		}
		socials := contracts.ShowArtistSocials{
			Instagram:  artist.Social.Instagram,
			Facebook:   artist.Social.Facebook,
			Twitter:    artist.Social.Twitter,
			YouTube:    artist.Social.YouTube,
			Spotify:    artist.Social.Spotify,
			SoundCloud: artist.Social.SoundCloud,
			Bandcamp:   artist.Social.Bandcamp,
			Website:    artist.Social.Website,
		}
		isHeadliner := sa.SetType == "headliner"
		isNewArtist := false
		var slug string
		if artist.Slug != nil {
			slug = *artist.Slug
		}
		artistsByShow[sa.ShowID] = append(artistsByShow[sa.ShowID], contracts.ArtistResponse{
			ID:               artist.ID,
			Slug:             slug,
			Name:             artist.Name,
			State:            artist.State,
			City:             artist.City,
			Country:          artist.Country,
			IsHeadliner:      &isHeadliner,
			SetType:          sa.SetType,
			Position:         sa.Position,
			IsNewArtist:      &isNewArtist,
			BandcampEmbedURL: artist.BandcampEmbedURL,
			Socials:          socials,
		})
	}

	textActsByShow, err := shared.BatchLoadShowTextActs(s.db, showIDs)
	if err != nil {
		return nil, 0, err
	}

	submitterIDs := make([]uint, len(shows))
	for i := range shows {
		submitterIDs[i] = shared.UserIDOrZero(shows[i].SubmittedBy)
	}
	publicIDs := shared.BatchPublicUserIDs(s.db, submitterIDs)

	// Build responses in the refs' order
	responses := make([]*contracts.SavedShowResponse, 0, len(shows))
	for _, r := range refs {
		if show, ok := showMap[r.ShowID]; ok {
			showResp := s.buildShowResponse(show, artistsByShow, textActsByShow[show.ID], publicIDs)
			responses = append(responses, &contracts.SavedShowResponse{
				ShowResponse: *showResp,
				SavedAt:      r.SavedAt,
			})
		}
	}

	return responses, total, nil
}

// buildShowResponse builds a ShowResponse from a catalogm.Show
// artistsByShow contains pre-loaded artist responses keyed by show ID, and
// publicIDs is shared.BatchPublicUserIDs over the submitters.
func (s *SavedShowService) buildShowResponse(show *catalogm.Show, artistsByShow map[uint][]contracts.ArtistResponse, textActs []catalogm.ShowTextAct, publicIDs map[uint]*uint) *contracts.ShowResponse {
	// Build venue responses
	venues := make([]contracts.VenueResponse, len(show.Venues))
	for i := range show.Venues {
		venue := &show.Venues[i]
		var venueSlug string
		if venue.Slug != nil {
			venueSlug = *venue.Slug
		}
		venues[i] = contracts.VenueResponse{
			ID:   venue.ID,
			Slug: venueSlug,
			Name: venue.Name,
			// Street address only for VERIFIED venues, same gate the venue and
			// show read paths apply. This builder is not just the saved-shows
			// list: the personal ICS feed (calendar.go GenerateICSFeed) reads
			// its shows through here, and that feed is served from a bearer
			// token URL with no login, so an unredacted address here lands in
			// a public calendar file and then on the subscriber's device.
			Address:   venue.PublicAddress(),
			City:      venue.City,
			State:     venue.State,
			Timezone:  venue.Timezone,
			Capacity:  venue.Capacity,
			AgePolicy: venue.AgePolicy,
			Verified:  venue.Verified,
		}
	}

	artists := artistsByShow[show.ID]
	if artists == nil {
		artists = []contracts.ArtistResponse{}
	}

	showSlug := ""
	if show.Slug != nil {
		showSlug = *show.Slug
	}
	return &contracts.ShowResponse{
		ID:                show.ID,
		Slug:              showSlug,
		Title:             show.Title,
		EventDate:         show.EventDate,
		DoorsAt:           show.DoorsAt,
		MusicAt:           show.MusicAt,
		City:              show.City,
		State:             show.State,
		Price:             show.Price,
		DoorPrice:         show.DoorPrice,
		AgeRequirement:    show.AgeRequirement,
		Description:       show.Description,
		TicketURL:         show.TicketURL,
		ShowTicketLink:    show.ShowsTicketLink(),
		Status:            string(show.Status),
		SubmittedBy:       publicIDs[shared.UserIDOrZero(show.SubmittedBy)],
		RejectionReason:   show.RejectionReason,
		Venues:            venues,
		Artists:           artists,
		TextActs:          shared.ShowTextActResponses(textActs, len(artists)),
		NightKind:         show.NightKind,
		IsPartyNight:      show.IsPartyNight,
		CreatedAt:         show.CreatedAt,
		UpdatedAt:         show.UpdatedAt,
		IsSoldOut:         show.IsSoldOut,
		IsCancelled:       show.IsCancelled,
		Source:            string(show.Source),
		SourceVenue:       show.SourceVenue,
		ScrapedAt:         show.ScrapedAt,
		DuplicateOfShowID: show.DuplicateOfShowID,
	}
}

// IsShowSaved checks if a show is saved by a user. A show the user may not see
// answers false, as one that does not exist does.
func (s *SavedShowService) IsShowSaved(userID, showID uint) (bool, error) {
	if s.db == nil {
		return false, fmt.Errorf("database not initialized")
	}

	saved, err := s.GetSavedShowIDs(userID, []uint{showID})
	if err != nil {
		return false, err
	}
	return saved[showID], nil
}

// GetSavedShowIDs returns which of showIDs a user has saved and may see, as a
// set. Useful for batch checking (e.g., mark which shows in a list are saved).
func (s *SavedShowService) GetSavedShowIDs(userID uint, showIDs []uint) (map[uint]bool, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	saved := make(map[uint]bool)
	if len(showIDs) == 0 {
		return saved, nil
	}
	viewer, err := shared.ShowViewerByUserID(s.db, userID)
	if err != nil {
		return nil, err
	}
	var ids []uint
	if err := shared.VisibleSavedShows(s.db, viewer).
		Where("user_bookmarks.entity_id IN ?", showIDs).
		Pluck("user_bookmarks.entity_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("failed to get saved show IDs: %w", err)
	}
	for _, id := range ids {
		saved[id] = true
	}
	return saved, nil
}

// GetSaveCount returns the public save count for a show. Delegates to
// GetBatchSaveCounts, which is the single source of truth for save-count
// privacy posture (see PSY-1396).
func (s *SavedShowService) GetSaveCount(showID uint) (int, error) {
	counts, err := s.GetBatchSaveCounts([]uint{showID})
	if err != nil {
		return 0, err
	}
	return counts[showID], nil
}

// GetBatchSaveCounts returns public save counts for multiple shows in a single
// query. Single source of truth for show save-count privacy posture; GetSaveCount
// delegates here.
//
// Posture (PSY-1396): public save counts are accepted as a buzz signal. A save
// on an approved public show is not treated as sensitive enough to suppress or
// bucket — exact counts, including 1 and 2, are returned as-is.
//
// Residual risk: an observer who already knows (out-of-band) that a specific user
// saved a specific approved show could infer new saves by watching the count tick
// on low-traffic listings. We accept that trade-off; no low-count floor.
//
// Mitigations in place:
//   - Only APPROVED shows contribute a non-zero count (see below).
//   - POST /shows/saves/batch shares the public-read rate-limit budget.
//
// Only APPROVED shows contribute a count. A pending, rejected or private show can
// hold saves, made by its submitter or before it was hidden, and
// GET /shows/{id} already 404s those for anyone but the submitter and admins.
// Without the status filter the public count would be a side channel revealing
// that a hidden show exists and has engagement — enumerable across the whole
// sequential ID space via the batch endpoint.
//
// Hidden shows are reported as 0 rather than omitted or 404'd, which is what
// makes this safe: an unlisted show is indistinguishable from an approved show
// nobody has saved, so there is no existence oracle. Every requested ID is
// present in the map, zero-filled, so callers can still distinguish "requested"
// from "not requested".
func (s *SavedShowService) GetBatchSaveCounts(showIDs []uint) (map[uint]int, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	result := make(map[uint]int, len(showIDs))
	if len(showIDs) == 0 {
		return result, nil
	}
	for _, id := range showIDs {
		result[id] = 0
	}

	type countRow struct {
		EntityID uint
		Count    int
	}
	var rows []countRow

	err := s.db.Model(&engagementm.UserBookmark{}).
		Select("user_bookmarks.entity_id, COUNT(*) as count").
		Joins("JOIN shows ON shows.id = user_bookmarks.entity_id").
		Where("user_bookmarks.entity_type = ? AND user_bookmarks.entity_id IN ? AND user_bookmarks.action = ?",
			engagementm.BookmarkEntityShow, showIDs, engagementm.BookmarkActionSave,
		).
		Where(shared.PublicShowPredicateSQL("shows")).
		Group("user_bookmarks.entity_id").
		Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to get batch save counts: %w", err)
	}

	for _, row := range rows {
		if _, requested := result[row.EntityID]; requested {
			result[row.EntityID] = row.Count
		}
	}

	return result, nil
}
