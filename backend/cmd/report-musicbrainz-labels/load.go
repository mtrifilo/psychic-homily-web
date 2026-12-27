package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
	"psychic-homily-backend/internal/services/shared"
)

// snapshot is the stored state the report reads: from one read-only
// transaction (loadSnapshot) or from an earlier report (snapshotFromReport).
type snapshot struct {
	// Artists are our artists with a MusicBrainz id credited on an album, in
	// the walk order Order names.
	Artists []labelreport.Artist
	// Order is labelreport.OrderByID or labelreport.OrderByNextShow.
	Order string
	// Upcoming holds the artists in Artists that have an upcoming show. It
	// is read only from the database and under labelreport.OrderByNextShow, and
	// is nil otherwise.
	Upcoming map[uint]bool
	// ArtistsWithUpcomingShow and CoveredArtistsWithUpcomingShow are an earlier
	// report's own counts, which stand in for Upcoming.
	ArtistsWithUpcomingShow, CoveredArtistsWithUpcomingShow *int
	// RankedAt is the transaction's now(), or the earlier report's, the instant
	// the next and last shows were read against. It is set only under
	// labelreport.OrderByNextShow.
	RankedAt time.Time
	// Albums holds every release with a release group id that has such an
	// artist, by release id.
	Albums map[uint]*labelreport.Album
	// AlbumsByArtist lists each artist's albums by release id, ascending.
	AlbumsByArtist map[uint][]uint
	// ReleaseGroups holds the release group id of every album. More than one
	// album may carry the same id.
	ReleaseGroups map[string]bool
	Labels        []labelreport.LabelHere
	// AlbumsWithoutBrowsableArtist counts releases with a release group id
	// and no credited artist carrying a MusicBrainz id.
	AlbumsWithoutBrowsableArtist int
	// ArtistsLeftOut counts our artists with a MusicBrainz id that Artists
	// lacks: those an earlier report did not cover.
	ArtistsLeftOut int
}

// firstArtists are the first limit artists in order, or all when limit is 0.
func (s *snapshot) firstArtists(limit int) []labelreport.Artist {
	if limit > 0 && limit < len(s.Artists) {
		return s.Artists[:limit]
	}
	return s.Artists
}

// hasValue is the SQL test for a column holding a non-blank id.
const hasValue = "btrim(coalesce(%s, '')) <> ''"

var (
	// creditedAlbumsSQL reads every credit, whatever its role, of an artist
	// with a MusicBrainz id on a release with a release group id. loadSnapshot
	// relies on its order: rows of one artist are adjacent, and an artist's
	// releases ascend.
	creditedAlbumsSQL = `
SELECT DISTINCT r.id AS release_id, r.title, r.musicbrainz_release_group_id AS release_group_id,
       a.id AS artist_id, a.name AS artist_name, a.musicbrainz_artist_id AS artist_mbid
FROM releases r
JOIN artist_releases ar ON ar.release_id = r.id
JOIN artists a ON a.id = ar.artist_id
WHERE ` + fmt.Sprintf(hasValue, "r.musicbrainz_release_group_id") + `
  AND ` + fmt.Sprintf(hasValue, "a.musicbrainz_artist_id") + `
ORDER BY a.id, r.id`

	albumsWithoutBrowsableArtistSQL = `
SELECT COUNT(*) FROM releases r
WHERE ` + fmt.Sprintf(hasValue, "r.musicbrainz_release_group_id") + `
  AND NOT EXISTS (
	SELECT 1 FROM artist_releases ar JOIN artists a ON a.id = ar.artist_id
	WHERE ar.release_id = r.id AND ` + fmt.Sprintf(hasValue, "a.musicbrainz_artist_id") + `)`

	// artistsWithoutMBIDSQL counts, per release with a release group id, the
	// artists credited on it in any role that carry no MusicBrainz id.
	artistsWithoutMBIDSQL = `
SELECT ar.release_id, COUNT(DISTINCT ar.artist_id) AS artists
FROM artist_releases ar
JOIN artists a ON a.id = ar.artist_id
JOIN releases r ON r.id = ar.release_id
WHERE ` + fmt.Sprintf(hasValue, "r.musicbrainz_release_group_id") + `
  AND NOT ` + fmt.Sprintf(hasValue, "a.musicbrainz_artist_id") + `
GROUP BY ar.release_id`

	// artistShowsSQL reads, per artist with a MusicBrainz id, its next show,
	// the earliest approved, uncancelled show dated at or after now(), and
	// its last show, the latest such show dated before now(). now() is the
	// transaction's start, so both reads share one instant.
	artistShowsSQL = `
SELECT sa.artist_id,
       MIN(s.event_date) FILTER (WHERE s.event_date >= now()) AS next_show,
       MAX(s.event_date) FILTER (WHERE s.event_date < now()) AS last_show
FROM show_artists sa
JOIN shows s ON s.id = sa.show_id
JOIN artists a ON a.id = sa.artist_id
WHERE ` + shared.PublicShowPredicateSQL("s") + ` AND ` + shared.UncancelledShowPredicateSQL("s") + `
  AND ` + fmt.Sprintf(hasValue, "a.musicbrainz_artist_id") + `
GROUP BY sa.artist_id`

	releaseLabelsSQL = `
SELECT rl.release_id, rl.label_id
FROM release_labels rl
JOIN releases r ON r.id = rl.release_id
WHERE ` + fmt.Sprintf(hasValue, "r.musicbrainz_release_group_id") + `
ORDER BY rl.release_id, rl.label_id`
)

type creditRow struct {
	ReleaseID      uint   `gorm:"column:release_id"`
	Title          string `gorm:"column:title"`
	ReleaseGroupID string `gorm:"column:release_group_id"`
	ArtistID       uint   `gorm:"column:artist_id"`
	ArtistName     string `gorm:"column:artist_name"`
	ArtistMBID     string `gorm:"column:artist_mbid"`
}

type releaseLabelRow struct {
	ReleaseID uint `gorm:"column:release_id"`
	LabelID   uint `gorm:"column:label_id"`
}

type artistShowsRow struct {
	ArtistID uint       `gorm:"column:artist_id"`
	NextShow *time.Time `gorm:"column:next_show"`
	LastShow *time.Time `gorm:"column:last_show"`
}

type releaseCountRow struct {
	ReleaseID uint `gorm:"column:release_id"`
	Artists   int  `gorm:"column:artists"`
}

// normalizeMBID is the form ids are compared and cached in.
func normalizeMBID(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// snapshotTx is the transaction loadSnapshot reads in: read-only, so the
// server refuses any write, and repeatable read, so all reads see one
// snapshot.
var snapshotTx = sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}

// loadSnapshot runs every read in one snapshotTx transaction, and refuses to
// read unless the server reports the transaction read-only: a database
// already inside a transaction turns this one into a savepoint that ignores
// snapshotTx. Under labelreport.OrderByNextShow it also reads each artist's
// next and last show and puts the artists in that order; under
// labelreport.OrderByID they stay by id. Any other order is refused before
// anything is read.
func loadSnapshot(database *gorm.DB, order string) (*snapshot, error) {
	if order != labelreport.OrderByID && order != labelreport.OrderByNextShow {
		return nil, fmt.Errorf("unknown artist order %q; nothing was read", order)
	}
	var credits []creditRow
	var shows []artistShowsRow
	var rankedAt time.Time
	var labels []labelreport.LabelHere
	var releaseLabels []releaseLabelRow
	var withoutMBID []releaseCountRow
	var withoutArtist int64
	err := database.Transaction(func(tx *gorm.DB) error {
		var readOnly string
		if err := tx.Raw(`SHOW transaction_read_only`).Scan(&readOnly).Error; err != nil {
			return fmt.Errorf("checking the transaction is read-only: %w", err)
		}
		if readOnly != "on" {
			return errors.New("the snapshot transaction is not read-only (is the database handle already inside a transaction?); nothing was read")
		}
		if err := tx.Raw(creditedAlbumsSQL).Scan(&credits).Error; err != nil {
			return fmt.Errorf("reading albums and their artists: %w", err)
		}
		if err := tx.Raw(albumsWithoutBrowsableArtistSQL).Scan(&withoutArtist).Error; err != nil {
			return fmt.Errorf("counting albums with no artist carrying a MusicBrainz id: %w", err)
		}
		if err := tx.Raw(`SELECT id, name FROM labels ORDER BY id`).Scan(&labels).Error; err != nil {
			return fmt.Errorf("reading labels: %w", err)
		}
		if err := tx.Raw(releaseLabelsSQL).Scan(&releaseLabels).Error; err != nil {
			return fmt.Errorf("reading release labels: %w", err)
		}
		if err := tx.Raw(artistsWithoutMBIDSQL).Scan(&withoutMBID).Error; err != nil {
			return fmt.Errorf("counting credited artists with no MusicBrainz id: %w", err)
		}
		if order == labelreport.OrderByNextShow {
			if err := tx.Raw(`SELECT now()`).Scan(&rankedAt).Error; err != nil {
				return fmt.Errorf("reading the transaction's time: %w", err)
			}
			if err := tx.Raw(artistShowsSQL).Scan(&shows).Error; err != nil {
				return fmt.Errorf("reading artists' next and last shows: %w", err)
			}
		}
		return nil
	}, &snapshotTx)
	if err != nil {
		return nil, err
	}

	snap := &snapshot{
		Order:                        order,
		Albums:                       map[uint]*labelreport.Album{},
		AlbumsByArtist:               map[uint][]uint{},
		ReleaseGroups:                map[string]bool{},
		Labels:                       labels,
		AlbumsWithoutBrowsableArtist: int(withoutArtist),
	}
	for _, c := range credits {
		if n := len(snap.Artists); n == 0 || snap.Artists[n-1].ID != c.ArtistID {
			snap.Artists = append(snap.Artists, labelreport.Artist{ID: c.ArtistID, Name: c.ArtistName, MBID: normalizeMBID(c.ArtistMBID)})
		}
		album := snap.Albums[c.ReleaseID]
		if album == nil {
			album = &labelreport.Album{ReleaseID: c.ReleaseID, Title: c.Title, ReleaseGroupID: normalizeMBID(c.ReleaseGroupID)}
			snap.Albums[c.ReleaseID] = album
			snap.ReleaseGroups[album.ReleaseGroupID] = true
		}
		album.ArtistIDs = append(album.ArtistIDs, c.ArtistID)
		snap.AlbumsByArtist[c.ArtistID] = append(snap.AlbumsByArtist[c.ArtistID], c.ReleaseID)
	}
	for _, rl := range releaseLabels {
		if album := snap.Albums[rl.ReleaseID]; album != nil {
			album.LabelIDsHere = append(album.LabelIDsHere, rl.LabelID)
		}
	}
	for _, w := range withoutMBID {
		if album := snap.Albums[w.ReleaseID]; album != nil {
			album.ArtistsWithoutMBID = w.Artists
		}
	}
	if order == labelreport.OrderByNextShow {
		dates := make(map[uint]showDates, len(shows))
		for _, row := range shows {
			dates[row.ArtistID] = showDates{next: row.NextShow, last: row.LastShow}
		}
		snap.Artists = orderByNextShow(snap.Artists, dates)
		snap.RankedAt = rankedAt.UTC()
		snap.Upcoming = map[uint]bool{}
		for _, a := range snap.Artists {
			if dates[a.ID].upcoming() {
				snap.Upcoming[a.ID] = true
			}
		}
	}
	return snap, nil
}
