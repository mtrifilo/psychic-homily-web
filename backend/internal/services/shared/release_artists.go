package shared

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// BatchResolveReleaseArtists returns, per release, the artists it is "by", in
// one query for all of them. The rule matches the release page's
// creditedReleaseArtists (frontend/features/releases/releaseSearchFacts.ts):
// the main credits in credit position order, or the first credited artist when
// there is no main credit; blank names are skipped. Keep the two in step.
//
// Credit position order is artist_releases.position, as the release detail
// payload sorts it. That payload leaves ties in position unordered; here they
// break by artist id so the result is stable. A main credit is unique per
// artist (the key is artist, release, role), so the main list cannot repeat an
// artist.
func BatchResolveReleaseArtists(db *gorm.DB, releaseIDs []uint) (map[uint][]contracts.ReleaseListArtist, error) {
	result := make(map[uint][]contracts.ReleaseListArtist, len(releaseIDs))
	if len(releaseIDs) == 0 {
		return result, nil
	}

	type creditRow struct {
		ReleaseID uint
		ArtistID  uint
		Name      string
		Slug      *string
		Role      string
	}
	var rows []creditRow
	err := db.Table("artist_releases").
		Select("artist_releases.release_id, artist_releases.artist_id, artists.name, artists.slug, artist_releases.role").
		Joins("JOIN artists ON artists.id = artist_releases.artist_id").
		Where("artist_releases.release_id IN ?", releaseIDs).
		Order("artist_releases.release_id, artist_releases.position, artist_releases.artist_id, artist_releases.role").
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to get release artists: %w", err)
	}

	firstCredit := make(map[uint]contracts.ReleaseListArtist, len(releaseIDs))
	for _, row := range rows {
		if strings.TrimSpace(row.Name) == "" {
			continue
		}
		artist := contracts.ReleaseListArtist{ID: row.ArtistID, Name: row.Name}
		if row.Slug != nil {
			artist.Slug = *row.Slug
		}
		if _, seen := firstCredit[row.ReleaseID]; !seen {
			firstCredit[row.ReleaseID] = artist
		}
		if row.Role == string(catalogm.ArtistReleaseRoleMain) {
			result[row.ReleaseID] = append(result[row.ReleaseID], artist)
		}
	}
	for releaseID, artist := range firstCredit {
		if _, hasMain := result[releaseID]; !hasMain {
			result[releaseID] = []contracts.ReleaseListArtist{artist}
		}
	}

	return result, nil
}
