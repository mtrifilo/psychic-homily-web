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

// CreateMusicBrainzAlbumTx creates a release from a copy of MusicBrainz, with
// MusicBrainz as the source of the release and of its label. Finding out whether
// we have the album is the caller's: a second release with the release group id is
// refused by the unique index.
//
// Unlike createReleaseTx it queues no cover search, since a copy is read so that
// nothing is asked outside, and it puts the album in the weekly roundup of the
// artists' followers only when the day is known: a year alone would count as new
// for all of that year.
func CreateMusicBrainzAlbumTx(tx *gorm.DB, album MusicBrainzAlbum) (*catalogm.Release, error) {
	switch {
	case album.ReleaseID == 0:
		return nil, errors.New("the release id is required")
	case !utils.IsValidMBID(album.ReleaseGroupID):
		return nil, fmt.Errorf("invalid release-group MBID %q", album.ReleaseGroupID)
	case strings.TrimSpace(album.Title) == "":
		return nil, errors.New("release title is required")
	case len(album.Artists) == 0:
		return nil, errors.New("the album has no artist")
	}
	req := &contracts.CreateReleaseRequest{Title: album.Title, ReleaseType: string(album.Type), ReleaseYear: album.ReleaseYear, ReleaseDate: album.ReleaseDate, Artists: album.Artists}
	release, err := insertReleaseTx(tx, req, catalogm.ConnectionFactSourceMusicBrainz, func(r *catalogm.Release) {
		r.ID = album.ReleaseID
		r.MusicBrainzReleaseGroupID = &album.ReleaseGroupID
	})
	if err != nil {
		return nil, err
	}
	if album.LabelID != nil {
		if err := tx.Create(&catalogm.ReleaseLabel{ReleaseID: release.ID, LabelID: *album.LabelID}).Error; err != nil {
			return nil, fmt.Errorf("failed to create release-label link: %w", err)
		}
		now := time.Now().UTC()
		if err := tx.Create(&catalogm.ReleaseLabelAssertion{ReleaseID: release.ID, LabelID: *album.LabelID,
			Source: catalogm.ConnectionFactSourceMusicBrainz, CreatedAt: &now}).Error; err != nil {
			return nil, fmt.Errorf("failed to record release-label source: %w", err)
		}
	}
	if album.ReleaseDate != nil {
		enqueueArtistReleaseAlerts(tx, release, creditedArtistIDs(req))
	}
	return release, nil
}

// ReleaseReferences gives, for each of the releases that has any, the tables with a
// row about it that a person or a radio play made: crate items, saves, tags,
// comments, edits, reports, requests, links and plays. Credits, labels and the
// roundup's own rows are part of a release and not among them, nor are the queue
// rows of our jobs.
func ReleaseReferences(tx *gorm.DB, releaseIDs []uint) (map[uint][]string, error) {
	out := map[uint][]string{}
	if len(releaseIDs) == 0 {
		return out, nil
	}
	add := func(table, sql string, args ...any) error {
		var ids []uint
		if err := tx.Raw(sql, args...).Scan(&ids).Error; err != nil {
			return fmt.Errorf("reading %s: %w", table, err)
		}
		for _, id := range ids {
			out[id] = append(out[id], table)
		}
		return nil
	}
	for _, ref := range entityRefsWalkedOnDelete() {
		if isSystemWritten(ref.table) {
			continue
		}
		// #nosec G201 -- the table and column names come from the hardcoded inventory.
		if err := add(ref.table, fmt.Sprintf("SELECT DISTINCT %s FROM %s WHERE entity_type = ? AND %[1]s IN ?", ref.idCol, ref.table), string(entityTypeRelease), releaseIDs); err != nil {
			return nil, err
		}
	}
	for _, table := range []string{"release_external_links", "radio_plays"} {
		// #nosec G201 -- the table names are the two above.
		if err := add(table, fmt.Sprintf("SELECT DISTINCT release_id FROM %s WHERE release_id IN ?", table), releaseIDs); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func isSystemWritten(table string) bool {
	actor, ok := engagementActorCols[table]
	return ok && actor == systemWrittenRows
}

// DeleteUnreferencedReleases deletes releases that ReleaseReferences has nothing
// about, in a few statements however many they are, and refuses all of them when it
// has. The caller holds a lock on their rows, which keeps new links, plays and
// saves away.
func DeleteUnreferencedReleases(tx *gorm.DB, releaseIDs []uint) error {
	refs, err := ReleaseReferences(tx, releaseIDs)
	if err != nil {
		return err
	}
	for id, tables := range refs {
		return fmt.Errorf("release %d has rows in %s by now", id, strings.Join(tables, ", "))
	}
	for _, ref := range entityRefsWalkedOnDelete() {
		if !isSystemWritten(ref.table) {
			continue
		}
		// #nosec G201 -- the table and column names come from the hardcoded inventory.
		if err := tx.Exec(fmt.Sprintf("DELETE FROM %s WHERE entity_type = ? AND %s IN ?", ref.table, ref.idCol), string(entityTypeRelease), releaseIDs).Error; err != nil {
			return fmt.Errorf("deleting from %s: %w", ref.table, err)
		}
	}
	res := tx.Where("id IN ?", releaseIDs).Delete(&catalogm.Release{})
	if res.Error != nil {
		return fmt.Errorf("failed to delete the releases: %w", res.Error)
	}
	if res.RowsAffected != int64(len(releaseIDs)) {
		return fmt.Errorf("%d releases deleted, not %d", res.RowsAffected, len(releaseIDs))
	}
	return nil
}
