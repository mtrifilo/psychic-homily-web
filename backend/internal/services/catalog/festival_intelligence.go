package catalog

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// FestivalIntelligenceService computes lineup overlap, breakout tracking,
// and series comparison from existing festival data.
type FestivalIntelligenceService struct {
	db *gorm.DB
}

// NewFestivalIntelligenceService creates a new festival intelligence service.
func NewFestivalIntelligenceService(database *gorm.DB) *FestivalIntelligenceService {
	if database == nil {
		database = db.GetDB()
	}
	return &FestivalIntelligenceService{db: database}
}

// tierWeight is a shared act's weight in similar-festival scoring. Only a
// headliner is a stated rank, so it is the only premium: a shared headliner
// counts 5, and a shared act with no stated level counts 1, the same as plain
// overlap, because not_stated says the act was on the bill and nothing more.
// A stated DJ or host is a supporting role, not a band on the bill, so it
// counts less than an act with no stated level. Unknown values count as
// not_stated.
func tierWeight(tier string) float64 {
	switch catalogm.BillingTier(tier) {
	case catalogm.BillingTierHeadliner:
		return 5.0
	case catalogm.BillingTierDJ:
		return 0.5
	case catalogm.BillingTierHost:
		return 0.25
	default:
		return 1.0
	}
}

// tierRank orders billing tiers for display (lower = shown first): headliner,
// then not_stated, then the supporting roles dj and host. Unknown values rank
// last. rankToTier inverts it.
func tierRank(tier string) int {
	switch catalogm.BillingTier(tier) {
	case catalogm.BillingTierHeadliner:
		return 1
	case catalogm.BillingTierNotStated:
		return 2
	case catalogm.BillingTierDJ:
		return 3
	case catalogm.BillingTierHost:
		return 4
	default:
		return 5
	}
}

// rankToTier converts a tierRank back to a tier string; the unknown rank (and
// anything else) is "unknown".
func rankToTier(rank int) string {
	switch rank {
	case 1:
		return string(catalogm.BillingTierHeadliner)
	case 2:
		return string(catalogm.BillingTierNotStated)
	case 3:
		return string(catalogm.BillingTierDJ)
	case 4:
		return string(catalogm.BillingTierHost)
	default:
		return "unknown"
	}
}

// keepHighestTier records tier under id unless a tier with a better tierRank is
// already there. An act has one lineup row per day played, so one act at one
// festival can carry several tiers; every read that counts the festival once
// uses the highest.
func keepHighestTier(tiers map[uint]string, id uint, tier string) {
	if held, ok := tiers[id]; !ok || tierRank(tier) < tierRank(held) {
		tiers[id] = tier
	}
}

// festivalArtistRow is one lineup row for query scanning. An artist who played
// several days of a festival has several. Cancelled appearances are never among
// them: overlap, series and newcomer figures are about who played.
type festivalArtistRow struct {
	FestivalID  uint
	ArtistID    uint
	BillingTier string
}

// artistLineupRows is the base query for festivalArtistRow. Text-only acts are
// left out: they are no artist, so they count toward no overlap, series or
// newcomer figure, and their NULL artist_id would scan as artist 0.
func (s *FestivalIntelligenceService) artistLineupRows() *gorm.DB {
	return s.db.Table("festival_artists_not_cancelled").
		Select("festival_id, artist_id, billing_tier").
		Where("artist_id IS NOT NULL")
}

// artistInfo holds artist lookup data.
type artistInfo struct {
	ID   uint
	Name string
	Slug string
}

// festivalInfo holds festival lookup data.
type festivalInfo struct {
	ID          uint
	Name        string
	Slug        string
	SeriesSlug  string
	EditionYear int
	City        *string
	State       *string
	StartDate   string
}

// ──────────────────────────────────────────────
// GetSimilarFestivals
// ──────────────────────────────────────────────

// GetSimilarFestivals computes Jaccard and tier-weighted similarity for a festival.
func (s *FestivalIntelligenceService) GetSimilarFestivals(festivalID uint, limit int) ([]contracts.SimilarFestival, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if limit <= 0 {
		limit = 10
	}

	// Verify festival exists
	var festival catalogm.Festival
	if err := s.db.First(&festival, festivalID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFestivalIntelNotFound("festival not found")
		}
		return nil, fmt.Errorf("failed to get festival: %w", err)
	}

	// Get all festival_artists for the source festival
	var sourceArtists []festivalArtistRow
	if err := s.artistLineupRows().
		Where("festival_id = ?", festivalID).
		Scan(&sourceArtists).Error; err != nil {
		return nil, fmt.Errorf("failed to get source artists: %w", err)
	}

	if len(sourceArtists) == 0 {
		return []contracts.SimilarFestival{}, nil
	}

	sourceArtistIDs := make(map[uint]string) // artistID -> tier
	for _, sa := range sourceArtists {
		keepHighestTier(sourceArtistIDs, sa.ArtistID, sa.BillingTier)
	}

	// Get all festival_artists for other festivals that share at least one artist
	artistIDs := make([]uint, 0, len(sourceArtistIDs))
	for id := range sourceArtistIDs {
		artistIDs = append(artistIDs, id)
	}

	var otherArtists []festivalArtistRow
	if err := s.artistLineupRows().
		Where("festival_id != ? AND artist_id IN ?", festivalID, artistIDs).
		Scan(&otherArtists).Error; err != nil {
		return nil, fmt.Errorf("failed to get other festival artists: %w", err)
	}

	if len(otherArtists) == 0 {
		return []contracts.SimilarFestival{}, nil
	}

	// Group by festival: compute shared artists, tiers
	type festivalOverlap struct {
		sharedArtists map[uint]string // artistID -> tier at target
		totalArtists  int
	}

	festivalOverlaps := make(map[uint]*festivalOverlap)
	for _, oa := range otherArtists {
		fo, ok := festivalOverlaps[oa.FestivalID]
		if !ok {
			fo = &festivalOverlap{sharedArtists: make(map[uint]string)}
			festivalOverlaps[oa.FestivalID] = fo
		}
		keepHighestTier(fo.sharedArtists, oa.ArtistID, oa.BillingTier)
	}

	// Get total artist counts for each candidate festival
	candidateFestivalIDs := make([]uint, 0, len(festivalOverlaps))
	for fid := range festivalOverlaps {
		candidateFestivalIDs = append(candidateFestivalIDs, fid)
	}

	type countResult struct {
		FestivalID uint
		Count      int
	}
	var totalCounts []countResult
	if err := s.db.Table("festival_artists_not_cancelled").
		Select("festival_id, COUNT(DISTINCT artist_id) as count").
		Where("festival_id IN ?", candidateFestivalIDs).
		Group("festival_id").
		Scan(&totalCounts).Error; err != nil {
		return nil, fmt.Errorf("failed to count artists: %w", err)
	}

	for _, tc := range totalCounts {
		if fo, ok := festivalOverlaps[tc.FestivalID]; ok {
			fo.totalArtists = tc.Count
		}
	}

	// Compute similarity scores and filter by minimum threshold (3+ shared)
	type scoredFestival struct {
		festivalID    uint
		sharedCount   int
		jaccard       float64
		weightedScore float64
		sharedMap     map[uint]string
	}

	var scored []scoredFestival
	sourceCount := len(sourceArtistIDs)

	for fid, fo := range festivalOverlaps {
		sharedCount := len(fo.sharedArtists)
		if sharedCount < 3 {
			continue
		}

		unionCount := sourceCount + fo.totalArtists - sharedCount
		jaccard := 0.0
		if unionCount > 0 {
			jaccard = float64(sharedCount) / float64(unionCount)
		}

		// Compute weighted score using max(source tier, target tier) weight
		var weightedScore float64
		for artistID, targetTier := range fo.sharedArtists {
			sourceTier := sourceArtistIDs[artistID]
			sw := tierWeight(sourceTier)
			tw := tierWeight(targetTier)
			if tw > sw {
				weightedScore += tw
			} else {
				weightedScore += sw
			}
		}

		scored = append(scored, scoredFestival{
			festivalID:    fid,
			sharedCount:   sharedCount,
			jaccard:       math.Round(jaccard*10000) / 10000,
			weightedScore: math.Round(weightedScore*100) / 100,
			sharedMap:     fo.sharedArtists,
		})
	}

	if len(scored) == 0 {
		return []contracts.SimilarFestival{}, nil
	}

	// Sort by weighted score DESC, then Jaccard DESC
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].weightedScore != scored[j].weightedScore {
			return scored[i].weightedScore > scored[j].weightedScore
		}
		return scored[i].jaccard > scored[j].jaccard
	})

	// Limit results
	if len(scored) > limit {
		scored = scored[:limit]
	}

	// Load festival details
	resultFestivalIDs := make([]uint, len(scored))
	for i, sf := range scored {
		resultFestivalIDs[i] = sf.festivalID
	}

	festivalMap := s.loadFestivalInfoMap(resultFestivalIDs)

	// Load artist details for shared artists
	allSharedArtistIDs := make(map[uint]bool)
	for _, sf := range scored {
		for aid := range sf.sharedMap {
			allSharedArtistIDs[aid] = true
		}
	}
	sharedArtistIDsList := make([]uint, 0, len(allSharedArtistIDs))
	for aid := range allSharedArtistIDs {
		sharedArtistIDsList = append(sharedArtistIDsList, aid)
	}
	artistMap := s.loadArtistInfoMap(sharedArtistIDsList)

	// Build responses
	results := make([]contracts.SimilarFestival, len(scored))
	for i, sf := range scored {
		fi := festivalMap[sf.festivalID]

		// Build top shared artists (up to 5), ordered by tier weight
		type sharedWithWeight struct {
			artistID uint
			weight   float64
		}
		var sharedList []sharedWithWeight
		for aid, targetTier := range sf.sharedMap {
			sourceTier := sourceArtistIDs[aid]
			w := tierWeight(sourceTier)
			tw := tierWeight(targetTier)
			if tw > w {
				w = tw
			}
			sharedList = append(sharedList, sharedWithWeight{artistID: aid, weight: w})
		}
		// Most shared acts carry the same not_stated weight, so the name
		// tiebreak keeps the top five stable across requests (the map above
		// iterates in random order).
		sort.Slice(sharedList, func(a, b int) bool {
			if sharedList[a].weight != sharedList[b].weight {
				return sharedList[a].weight > sharedList[b].weight
			}
			nameA, nameB := artistMap[sharedList[a].artistID].Name, artistMap[sharedList[b].artistID].Name
			if nameA != nameB {
				return nameA < nameB
			}
			return sharedList[a].artistID < sharedList[b].artistID
		})

		topCount := 5
		if len(sharedList) < topCount {
			topCount = len(sharedList)
		}
		topShared := make([]contracts.SharedArtist, topCount)
		for j := 0; j < topCount; j++ {
			aid := sharedList[j].artistID
			ai := artistMap[aid]
			topShared[j] = contracts.SharedArtist{
				ArtistID:     aid,
				Name:         ai.Name,
				Slug:         ai.Slug,
				TierAtSource: sourceArtistIDs[aid],
				TierAtTarget: sf.sharedMap[aid],
			}
		}

		results[i] = contracts.SimilarFestival{
			Festival: contracts.FestivalSummary{
				ID:          fi.ID,
				Name:        fi.Name,
				Slug:        fi.Slug,
				SeriesSlug:  fi.SeriesSlug,
				EditionYear: fi.EditionYear,
				City:        fi.City,
				State:       fi.State,
			},
			SharedArtistCount: sf.sharedCount,
			Jaccard:           sf.jaccard,
			WeightedScore:     sf.weightedScore,
			TopShared:         topShared,
		}
	}

	return results, nil
}

// ──────────────────────────────────────────────
// GetFestivalOverlap
// ──────────────────────────────────────────────

// GetFestivalOverlap returns the detailed artist overlap between two festivals.
func (s *FestivalIntelligenceService) GetFestivalOverlap(festivalAID, festivalBID uint) (*contracts.FestivalOverlap, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify both festivals exist
	var festA, festB catalogm.Festival
	if err := s.db.First(&festA, festivalAID).Error; err != nil {
		return nil, apperrors.ErrFestivalIntelNotFound("festival A not found")
	}
	if err := s.db.First(&festB, festivalBID).Error; err != nil {
		return nil, apperrors.ErrFestivalIntelNotFound("festival B not found")
	}

	// Get artists for both festivals
	var artistsA, artistsB []festivalArtistRow
	s.artistLineupRows().
		Where("festival_id = ?", festivalAID).
		Scan(&artistsA)
	s.artistLineupRows().
		Where("festival_id = ?", festivalBID).
		Scan(&artistsB)

	setA := make(map[uint]string)
	for _, a := range artistsA {
		keepHighestTier(setA, a.ArtistID, a.BillingTier)
	}
	setB := make(map[uint]string)
	for _, b := range artistsB {
		keepHighestTier(setB, b.ArtistID, b.BillingTier)
	}

	// Compute shared artists
	var sharedIDs []uint
	for id := range setA {
		if _, ok := setB[id]; ok {
			sharedIDs = append(sharedIDs, id)
		}
	}

	// Compute Jaccard
	unionCount := len(setA) + len(setB) - len(sharedIDs)
	jaccard := 0.0
	if unionCount > 0 {
		jaccard = float64(len(sharedIDs)) / float64(unionCount)
	}

	// Compute weighted score
	var weightedScore float64
	for _, aid := range sharedIDs {
		sw := tierWeight(setA[aid])
		tw := tierWeight(setB[aid])
		if tw > sw {
			weightedScore += tw
		} else {
			weightedScore += sw
		}
	}

	// Load artist info
	artistMap := s.loadArtistInfoMap(sharedIDs)

	// Build shared artist list ordered by tier rank at A
	sort.Slice(sharedIDs, func(i, j int) bool {
		ri := tierRank(setA[sharedIDs[i]])
		rj := tierRank(setA[sharedIDs[j]])
		if ri != rj {
			return ri < rj
		}
		return artistMap[sharedIDs[i]].Name < artistMap[sharedIDs[j]].Name
	})

	sharedArtists := make([]contracts.SharedArtist, len(sharedIDs))
	for i, aid := range sharedIDs {
		ai := artistMap[aid]
		sharedArtists[i] = contracts.SharedArtist{
			ArtistID:     aid,
			Name:         ai.Name,
			Slug:         ai.Slug,
			TierAtSource: setA[aid],
			TierAtTarget: setB[aid],
		}
	}

	aOnlyCount := len(setA) - len(sharedIDs)
	bOnlyCount := len(setB) - len(sharedIDs)

	return &contracts.FestivalOverlap{
		FestivalA: contracts.FestivalSummary{
			ID: festA.ID, Name: festA.Name, Slug: festA.Slug,
			SeriesSlug: festA.SeriesSlug, EditionYear: festA.EditionYear,
			City: festA.City, State: festA.State,
		},
		FestivalB: contracts.FestivalSummary{
			ID: festB.ID, Name: festB.Name, Slug: festB.Slug,
			SeriesSlug: festB.SeriesSlug, EditionYear: festB.EditionYear,
			City: festB.City, State: festB.State,
		},
		SharedArtists: sharedArtists,
		Jaccard:       math.Round(jaccard*10000) / 10000,
		WeightedScore: math.Round(weightedScore*100) / 100,
		AOnlyCount:    aOnlyCount,
		BOnlyCount:    bOnlyCount,
	}, nil
}

// ──────────────────────────────────────────────
// GetArtistFestivalTrajectory
// ──────────────────────────────────────────────

// GetArtistFestivalTrajectory returns the complete billing tier history
// for an artist across all their festival appearances. A festival is one
// appearance however many days the artist played, at the highest tier stated on
// any of them.
//
// A festival where every one of the artist's days was cancelled is listed and
// marked, and counts toward neither the total nor the best tier. Where only some
// days were, the cancelled ones are ignored.
func (s *FestivalIntelligenceService) GetArtistFestivalTrajectory(artistID uint) (*contracts.ArtistTrajectory, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Verify artist exists
	var artist catalogm.Artist
	if err := s.db.First(&artist, artistID).Error; err != nil {
		return nil, apperrors.ErrFestivalIntelNotFound("artist not found")
	}

	artistSlug := ""
	if artist.Slug != nil {
		artistSlug = *artist.Slug
	}

	// Get all festival appearances
	type historyRow struct {
		FestivalID  uint
		BillingTier string
		EditionYear int
		Name        string
		Slug        string
		Cancelled   bool
	}

	var rows []historyRow
	s.db.Table("festival_artists fa").
		Select("fa.festival_id, fa.billing_tier, f.edition_year, f.name, f.slug, nc.id IS NULL AS cancelled").
		Joins("JOIN festivals f ON f.id = fa.festival_id").
		Joins("LEFT JOIN festival_artists_not_cancelled nc ON nc.id = fa.id").
		Where("fa.artist_id = ?", artistID).
		Order("f.start_date ASC, f.id ASC, cancelled ASC").
		Scan(&rows)

	// A festival's days that were not cancelled come first, so its first row
	// says whether any was.
	tiers := make(map[uint]string, len(rows))
	history := make([]historyRow, 0, len(rows))
	for _, r := range rows {
		if _, seen := tiers[r.FestivalID]; !seen {
			history = append(history, r)
		} else if r.Cancelled && !history[len(history)-1].Cancelled {
			continue
		}
		keepHighestTier(tiers, r.FestivalID, r.BillingTier)
	}

	if len(history) == 0 {
		return &contracts.ArtistTrajectory{
			Artist:           contracts.ArtistSummary{ID: artist.ID, Name: artist.Name, Slug: artistSlug},
			Appearances:      []contracts.TrajectoryEntry{},
			BestTier:         "",
			TotalAppearances: 0,
		}, nil
	}

	appearances := make([]contracts.TrajectoryEntry, len(history))
	bestRank := 99
	cancelledCount := 0
	for i, h := range history {
		tier := tiers[h.FestivalID]
		appearances[i] = contracts.TrajectoryEntry{
			FestivalName: h.Name,
			FestivalSlug: h.Slug,
			Year:         h.EditionYear,
			Tier:         tier,
			Cancelled:    h.Cancelled,
		}
		if h.Cancelled {
			cancelledCount++
			continue
		}
		r := tierRank(tier)
		if r < bestRank {
			bestRank = r
		}
	}

	bestTier := ""
	if cancelledCount < len(history) {
		bestTier = rankToTier(bestRank)
	}

	return &contracts.ArtistTrajectory{
		Artist:           contracts.ArtistSummary{ID: artist.ID, Name: artist.Name, Slug: artistSlug},
		Appearances:      appearances,
		BestTier:         bestTier,
		TotalAppearances: len(history) - cancelledCount,
		CancelledCount:   cancelledCount,
	}, nil
}

// ──────────────────────────────────────────────
// GetSeriesComparison
// ──────────────────────────────────────────────

// GetSeriesComparison compares editions of a recurring festival series,
// showing returning artists, newcomers, and retention metrics. Cancelled
// editions are listed and marked, and compared with nothing. The figures are
// about ComparedYear, the latest year not cancelled: newcomers are its artists
// from no earlier year, retention and growth set it against the year before it
// that was not cancelled either.
func (s *FestivalIntelligenceService) GetSeriesComparison(seriesSlug string, years []int) (*contracts.SeriesComparison, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if len(years) < 2 {
		return nil, apperrors.ErrFestivalIntelInsufficientYears()
	}

	// Sort years ascending
	sort.Ints(years)

	// Get festivals in this series for the requested years
	var festivals []catalogm.Festival
	if err := s.db.Where("series_slug = ? AND edition_year IN ?", seriesSlug, years).
		Order("edition_year ASC").
		Find(&festivals).Error; err != nil {
		return nil, fmt.Errorf("failed to get festivals: %w", err)
	}

	if len(festivals) == 0 {
		return nil, apperrors.ErrFestivalIntelNoFestivals(seriesSlug)
	}

	// Get festival IDs and build editions
	festivalIDs := make([]uint, len(festivals))
	festivalYearMap := make(map[int]uint) // year -> festivalID
	for i, f := range festivals {
		festivalIDs[i] = f.ID
		festivalYearMap[f.EditionYear] = f.ID
	}

	// Get artist counts per festival
	type countResult struct {
		FestivalID uint
		Count      int
	}
	var artistCounts []countResult
	s.db.Table("festival_artists").
		Select("festival_id, COUNT(DISTINCT artist_id) as count").
		Where("festival_id IN ?", festivalIDs).
		Group("festival_id").
		Scan(&artistCounts)

	countMap := make(map[uint]int)
	for _, ac := range artistCounts {
		countMap[ac.FestivalID] = ac.Count
	}

	editions := make([]contracts.SeriesEdition, len(festivals))
	for i, f := range festivals {
		editions[i] = contracts.SeriesEdition{
			FestivalID:  f.ID,
			Name:        f.Name,
			Slug:        f.Slug,
			Year:        f.EditionYear,
			ArtistCount: countMap[f.ID],
			Cancelled:   f.Status == catalogm.FestivalStatusCancelled,
		}
	}
	comparedYears := make([]int, 0, len(years))
	for _, year := range years {
		cancelled := slices.ContainsFunc(editions, func(e contracts.SeriesEdition) bool {
			return e.Year == year && e.Cancelled
		})
		if !cancelled {
			comparedYears = append(comparedYears, year)
		}
	}

	// Get all festival_artist rows for these festivals
	var allArtists []festivalArtistRow
	s.artistLineupRows().
		Where("festival_id IN ?", festivalIDs).
		Scan(&allArtists)

	// Build per-edition artist sets — year -> artistID -> tier
	editionSets := make(map[int]map[uint]string)
	for _, f := range festivals {
		editionSets[f.EditionYear] = make(map[uint]string)
	}
	festivalIDToYear := make(map[uint]int)
	for _, f := range festivals {
		festivalIDToYear[f.ID] = f.EditionYear
	}
	for _, fa := range allArtists {
		year := festivalIDToYear[fa.FestivalID]
		keepHighestTier(editionSets[year], fa.ArtistID, fa.BillingTier)
	}

	// Find returning artists (appear in 2+ editions)
	artistYears := make(map[uint]map[int]string) // artistID -> year -> tier
	for year, artists := range editionSets {
		for aid, tier := range artists {
			if artistYears[aid] == nil {
				artistYears[aid] = make(map[int]string)
			}
			artistYears[aid][year] = tier
		}
	}

	var returningArtistIDs []uint
	for aid, yearMap := range artistYears {
		if len(yearMap) >= 2 {
			returningArtistIDs = append(returningArtistIDs, aid)
		}
	}

	// Load artist info for returning artists
	artistMap := s.loadArtistInfoMap(returningArtistIDs)

	returningArtists := make([]contracts.ReturningArtist, 0, len(returningArtistIDs))
	for _, aid := range returningArtistIDs {
		ai := artistMap[aid]
		yearMap := artistYears[aid]

		var artistYearList []int
		tiers := make(map[string]string)
		for y, t := range yearMap {
			artistYearList = append(artistYearList, y)
			tiers[fmt.Sprintf("%d", y)] = t
		}
		sort.Ints(artistYearList)

		returningArtists = append(returningArtists, contracts.ReturningArtist{
			Artist: contracts.ArtistSummary{ID: ai.ID, Name: ai.Name, Slug: ai.Slug},
			Years:  artistYearList,
			Tiers:  tiers,
		})
	}

	// Sort returning artists by number of appearances DESC, then name ASC
	sort.Slice(returningArtists, func(i, j int) bool {
		if len(returningArtists[i].Years) != len(returningArtists[j].Years) {
			return len(returningArtists[i].Years) > len(returningArtists[j].Years)
		}
		return returningArtists[i].Artist.Name < returningArtists[j].Artist.Name
	})

	// Find newcomers (artists in latest year but no previous year)
	var latestSet, previousSet map[uint]string
	previousArtists := make(map[uint]bool)
	var comparedYear *int
	var earlierYears []int
	if n := len(comparedYears); n >= 2 {
		comparedYear, earlierYears = &comparedYears[n-1], comparedYears[:n-1]
		latestSet = editionSets[*comparedYear]
		previousSet = editionSets[comparedYears[n-2]]
	}
	for _, y := range earlierYears {
		for aid := range editionSets[y] {
			previousArtists[aid] = true
		}
	}

	var newcomerIDs []uint
	newcomerTiers := make(map[uint]string)
	for aid, tier := range latestSet {
		if !previousArtists[aid] {
			newcomerIDs = append(newcomerIDs, aid)
			newcomerTiers[aid] = tier
		}
	}

	newcomerArtistMap := s.loadArtistInfoMap(newcomerIDs)
	newcomers := make([]contracts.SeriesNewcomer, 0, len(newcomerIDs))
	for _, aid := range newcomerIDs {
		ai := newcomerArtistMap[aid]
		newcomers = append(newcomers, contracts.SeriesNewcomer{
			Artist: contracts.ArtistSummary{ID: ai.ID, Name: ai.Name, Slug: ai.Slug},
			Tier:   newcomerTiers[aid],
		})
	}

	// Sort newcomers by tier rank
	sort.Slice(newcomers, func(i, j int) bool {
		ri := tierRank(newcomers[i].Tier)
		rj := tierRank(newcomers[j].Tier)
		if ri != rj {
			return ri < rj
		}
		return newcomers[i].Artist.Name < newcomers[j].Artist.Name
	})

	// Compute retention rate (fraction of previous year's artists who return in latest)
	returningFromPrevious := 0
	for aid := range previousSet {
		if _, ok := latestSet[aid]; ok {
			returningFromPrevious++
		}
	}

	retentionRate := 0.0
	if len(previousSet) > 0 {
		retentionRate = math.Round(float64(returningFromPrevious)/float64(len(previousSet))*100) / 100
	}

	// Compute lineup growth (year-over-year change in artist count)
	lineupGrowth := 0.0
	if len(previousSet) > 0 {
		lineupGrowth = math.Round(float64(len(latestSet)-len(previousSet))/float64(len(previousSet))*100) / 100
	}

	return &contracts.SeriesComparison{
		SeriesSlug:       seriesSlug,
		Editions:         editions,
		ComparedYear:     comparedYear,
		ReturningArtists: returningArtists,
		Newcomers:        newcomers,
		RetentionRate:    retentionRate,
		LineupGrowth:     lineupGrowth,
	}, nil
}

// ──────────────────────────────────────────────
// Helper functions
// ──────────────────────────────────────────────

// loadArtistInfoMap loads basic artist info for a list of IDs.
func (s *FestivalIntelligenceService) loadArtistInfoMap(artistIDs []uint) map[uint]artistInfo {
	result := make(map[uint]artistInfo)
	if len(artistIDs) == 0 {
		return result
	}

	var artists []catalogm.Artist
	s.db.Where("id IN ?", artistIDs).Find(&artists)

	for _, a := range artists {
		slug := ""
		if a.Slug != nil {
			slug = *a.Slug
		}
		result[a.ID] = artistInfo{ID: a.ID, Name: a.Name, Slug: slug}
	}
	return result
}

// loadFestivalInfoMap loads basic festival info for a list of IDs.
func (s *FestivalIntelligenceService) loadFestivalInfoMap(festivalIDs []uint) map[uint]festivalInfo {
	result := make(map[uint]festivalInfo)
	if len(festivalIDs) == 0 {
		return result
	}

	var festivals []catalogm.Festival
	s.db.Where("id IN ?", festivalIDs).Find(&festivals)

	for _, f := range festivals {
		result[f.ID] = festivalInfo{
			ID:          f.ID,
			Name:        f.Name,
			Slug:        f.Slug,
			SeriesSlug:  f.SeriesSlug,
			EditionYear: f.EditionYear,
			City:        f.City,
			State:       f.State,
			StartDate:   f.StartDate,
		}
	}
	return result
}
