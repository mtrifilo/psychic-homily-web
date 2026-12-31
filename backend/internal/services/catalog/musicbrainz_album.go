package catalog

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
)

// MusicBrainzAlbum is an album of a downloaded copy of MusicBrainz to create.
type MusicBrainzAlbum struct {
	// ReleaseID is the id to give it, reserved from the sequence of releases.
	ReleaseID      uint
	ReleaseGroupID string
	Title          string
	Type           catalogm.ReleaseType
	// ReleaseDate is a whole day, or nil when MusicBrainz knows only the month or
	// the year, or nothing.
	ReleaseDate *string
	ReleaseYear *int
	Artists     []contracts.CreateReleaseArtistEntry
	// LabelID is its label of ours, or nil.
	LabelID *uint
	// Announce puts it in the weekly roundup of the artists' followers.
	Announce bool
	// AnnounceToLabel puts it in the weekly roundup of the label's followers.
	AnnounceToLabel bool
}

// Announceable reports whether the album is news at now for the followers of its
// artists, which it never is with the release alerts switched off.
func (a MusicBrainzAlbum) Announceable(now time.Time) bool {
	return artistReleaseAlertsEnabled() && a.isNews(now)
}

// AnnounceableToLabel reports whether the album is news at now for the followers of
// its label, which it never is with the label roundup switched off.
func (a MusicBrainzAlbum) AnnounceableToLabel(now time.Time) bool {
	return a.LabelID != nil && labelReleaseAlertsEnabled() && a.isNews(now)
}

// isNews needs the album's day: by a year alone, ReleaseAnnounceable would call it
// new for all of that year.
func (a MusicBrainzAlbum) isNews(now time.Time) bool {
	if a.ReleaseDate == nil {
		return false
	}
	is, _ := catalogm.ReleaseAnnounceable(&catalogm.Release{ReleaseDate: a.ReleaseDate, ReleaseYear: a.ReleaseYear}, now)
	return is
}

// insertBatch is how many rows one statement inserts.
const insertBatch = 500

// CreateMusicBrainzAlbumsTx creates releases from a copy of MusicBrainz, with
// MusicBrainz as the source of each release and of its label. It takes a few
// statements however many they are. Finding out whether we have an album is the
// caller's: a second release with a release group id is refused by the unique
// index. The caller also keeps other writers from releases.
//
// Unlike createReleaseTx it queues no cover search, since a copy is read so that
// nothing is asked outside, and it leaves to the caller which albums to announce.
func CreateMusicBrainzAlbumsTx(tx *gorm.DB, albums []MusicBrainzAlbum) error {
	titles := make([]string, len(albums))
	for i, album := range albums {
		if err := album.validate(); err != nil {
			return fmt.Errorf("album %q, %q: %w", album.ReleaseGroupID, album.Title, err)
		}
		titles[i] = album.Title
	}
	slugs, err := uniqueReleaseSlugsTx(tx, titles)
	if err != nil {
		return err
	}
	var releases []*catalogm.Release
	var credits, news []catalogm.ArtistRelease
	var labels, labelNews []catalogm.ReleaseLabel
	var sources []catalogm.ReleaseLabelAssertion
	for i, album := range albums {
		release := newRelease(&contracts.CreateReleaseRequest{Title: album.Title, ReleaseType: string(album.Type), ReleaseYear: album.ReleaseYear, ReleaseDate: album.ReleaseDate},
			slugs[i], catalogm.ConnectionFactSourceMusicBrainz)
		release.ID, release.MusicBrainzReleaseGroupID = album.ReleaseID, &album.ReleaseGroupID
		releases = append(releases, release)
		by := newReleaseCredits(album.ReleaseID, album.Artists)
		credits = append(credits, by...)
		if album.Announce {
			news = append(news, by...)
		}
		if album.LabelID != nil {
			link := catalogm.ReleaseLabel{ReleaseID: album.ReleaseID, LabelID: *album.LabelID}
			labels = append(labels, link)
			if album.AnnounceToLabel {
				labelNews = append(labelNews, link)
			}
			sources = append(sources, catalogm.ReleaseLabelAssertion{ReleaseID: album.ReleaseID, LabelID: *album.LabelID, Source: catalogm.ConnectionFactSourceMusicBrainz})
		}
	}
	if err := tx.CreateInBatches(releases, insertBatch).Error; err != nil {
		return fmt.Errorf("failed to create releases: %w", err)
	}
	if err := tx.CreateInBatches(credits, insertBatch).Error; err != nil {
		return fmt.Errorf("failed to create artist-release links: %w", err)
	}
	if len(labels) > 0 {
		if err := tx.CreateInBatches(labels, insertBatch).Error; err != nil {
			return fmt.Errorf("failed to create release-label links: %w", err)
		}
		if err := tx.CreateInBatches(sources, insertBatch).Error; err != nil {
			return fmt.Errorf("failed to record release-label sources: %w", err)
		}
	}
	if len(news) > 0 {
		if err := accrueReleaseAlerts(tx, news, time.Now()); err != nil {
			return fmt.Errorf("failed to put releases in the roundup: %w", err)
		}
	}
	if len(labelNews) > 0 {
		if err := accrueLabelReleases(tx, labelNews, time.Now()); err != nil {
			return fmt.Errorf("failed to put releases in the label roundup: %w", err)
		}
	}
	return nil
}

func (a MusicBrainzAlbum) validate() error {
	switch {
	case a.ReleaseID == 0:
		return errors.New("the release id is required")
	case !utils.IsValidMBID(a.ReleaseGroupID):
		return errors.New("the release-group MBID is not valid")
	case strings.TrimSpace(a.Title) == "":
		return errors.New("release title is required")
	case len(a.Artists) == 0:
		return errors.New("the album has no artist")
	case (a.Announce || a.AnnounceToLabel) && a.ReleaseDate == nil:
		return errors.New("an album is not announced without its day")
	case a.AnnounceToLabel && a.LabelID == nil:
		return errors.New("an album without a label is not announced to its followers")
	}
	return nil
}
