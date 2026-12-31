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
}

// Announceable reports whether the album is news at now. Its day must be known: by
// a year alone, ReleaseAnnounceable would call it new for all of that year.
func (a MusicBrainzAlbum) Announceable(now time.Time) bool {
	if a.ReleaseDate == nil {
		return false
	}
	is, _ := catalogm.ReleaseAnnounceable(&catalogm.Release{ReleaseDate: a.ReleaseDate, ReleaseYear: a.ReleaseYear}, now)
	return is
}

// CreateMusicBrainzAlbumTx creates a release from a copy of MusicBrainz, with
// MusicBrainz as the source of the release and of its label. Finding out whether
// we have the album is the caller's: a second release with the release group id is
// refused by the unique index.
//
// Unlike createReleaseTx it queues no cover search, since a copy is read so that
// nothing is asked outside, and only an Announceable album goes in the weekly
// roundup of the artists' followers.
func CreateMusicBrainzAlbumTx(tx *gorm.DB, album MusicBrainzAlbum) error {
	switch {
	case album.ReleaseID == 0:
		return errors.New("the release id is required")
	case !utils.IsValidMBID(album.ReleaseGroupID):
		return fmt.Errorf("invalid release-group MBID %q", album.ReleaseGroupID)
	case strings.TrimSpace(album.Title) == "":
		return errors.New("release title is required")
	case len(album.Artists) == 0:
		return errors.New("the album has no artist")
	}
	req := &contracts.CreateReleaseRequest{Title: album.Title, ReleaseType: string(album.Type), ReleaseYear: album.ReleaseYear, ReleaseDate: album.ReleaseDate, Artists: album.Artists}
	release, err := insertReleaseTx(tx, req, catalogm.ConnectionFactSourceMusicBrainz, func(r *catalogm.Release) {
		r.ID = album.ReleaseID
		r.MusicBrainzReleaseGroupID = &album.ReleaseGroupID
	})
	if err != nil {
		return err
	}
	if album.LabelID != nil {
		if err := tx.Create(&catalogm.ReleaseLabel{ReleaseID: release.ID, LabelID: *album.LabelID}).Error; err != nil {
			return fmt.Errorf("failed to create release-label link: %w", err)
		}
		if err := tx.Create(&catalogm.ReleaseLabelAssertion{ReleaseID: release.ID, LabelID: *album.LabelID, Source: catalogm.ConnectionFactSourceMusicBrainz}).Error; err != nil {
			return fmt.Errorf("failed to record release-label source: %w", err)
		}
	}
	if album.Announceable(time.Now()) {
		enqueueArtistReleaseAlerts(tx, release, creditedArtistIDs(req))
	}
	return nil
}
