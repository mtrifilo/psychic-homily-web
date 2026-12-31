package main

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// ourArtist is one artist without a MusicBrainz id that has an upcoming show,
// with everything we hold that can be compared with MusicBrainz.
type ourArtist struct {
	ID       uint
	Name     string
	NextShow time.Time
	Home     place
	Links    []storedLink
	// ShowPlaces are the cities of the artist's shows, past ones included.
	ShowPlaces []place
	// Bills holds one shared bill per artist with a MusicBrainz id, by that id.
	Bills map[string]bill
	// Labels are those of the artist and of its releases.
	Labels []storedLabel

	// HomeFromMusicBrainz is read from the artist's data_source, which names one
	// source for the whole record. A place typed by a person on such a record is
	// marked too, and one MusicBrainz filled on a record of another source is not.
	HomeFromMusicBrainz bool
}

// FromMusicBrainz marks a value that MusicBrainz is the only recorded source of.
type (
	storedLink struct {
		URL             string
		FromMusicBrainz bool
	}
	storedLabel struct {
		Name            string
		FromMusicBrainz bool `gorm:"column:from_musicbrainz"`
	}
)

type bill struct {
	PeerID   uint
	PeerName string
	Date     time.Time
}

// heldID is the artist of ours that already has a MusicBrainz id.
type heldID struct {
	ArtistID uint
	Name     string
}

// snapshot is our side, read in one read-only transaction.
type snapshot struct {
	// Artists are in the order of their next show, then by id.
	Artists  []*ourArtist
	IDsInUse map[string]heldID
}

var (
	upcomingSQL = mbtool.UpcomingSQL("NOT " + mbtool.HasIDSQL)

	artistsSQL = `
WITH upcoming AS (` + upcomingSQL + `)
SELECT a.id, a.name, u.next_show, coalesce(a.city, '') AS city, coalesce(a.state, '') AS state, coalesce(a.country, '') AS country,
       coalesce(a.data_source, '') = 'musicbrainz' AS home_from_musicbrainz,
       a.website, a.bandcamp, a.spotify, a.instagram, a.facebook, a.twitter, a.youtube, a.soundcloud
FROM artists a JOIN upcoming u ON u.id = a.id
ORDER BY u.next_show, a.id`

	showPlacesSQL = `
WITH upcoming AS (` + upcomingSQL + `)
SELECT DISTINCT sa.artist_id, v.city, v.state, coalesce(v.country, '') AS country
FROM upcoming u
JOIN show_artists sa ON sa.artist_id = u.id
JOIN shows s ON s.id = sa.show_id
JOIN show_venues sv ON sv.show_id = s.id
JOIN venues v ON v.id = sv.venue_id
WHERE ` + mbtool.CountedShowSQL + `
ORDER BY sa.artist_id, v.city, v.state, country`

	billsSQL = `
WITH upcoming AS (` + upcomingSQL + `)
SELECT DISTINCT ON (sa.artist_id, a.id) sa.artist_id, a.id AS peer_id, a.name AS peer_name, a.musicbrainz_artist_id AS mbid, s.event_date AS date
FROM upcoming u
JOIN show_artists sa ON sa.artist_id = u.id
JOIN shows s ON s.id = sa.show_id
JOIN show_artists other ON other.show_id = s.id AND other.artist_id <> sa.artist_id
JOIN artists a ON a.id = other.artist_id
WHERE ` + mbtool.CountedShowSQL + ` AND ` + mbtool.HasIDSQL + `
ORDER BY sa.artist_id, a.id, s.event_date DESC`

	labelsSQL = `
WITH upcoming AS (` + upcomingSQL + `), held AS (
	SELECT al.artist_id, al.label_id, al.source = 'musicbrainz' AS from_musicbrainz FROM artist_labels al
	UNION ALL
	SELECT ar.artist_id, rl.label_id, coalesce((
		SELECT bool_and(said.source = 'musicbrainz') FROM release_label_assertions said
		WHERE said.release_id = rl.release_id AND said.label_id = rl.label_id), false)
	FROM artist_releases ar JOIN release_labels rl ON rl.release_id = ar.release_id
)
SELECT held.artist_id, l.name, bool_and(held.from_musicbrainz) AS from_musicbrainz
FROM upcoming u JOIN held ON held.artist_id = u.id JOIN labels l ON l.id = held.label_id
GROUP BY held.artist_id, l.id
ORDER BY held.artist_id, l.name, l.id`

	acceptedLinksSQL = `
WITH upcoming AS (` + upcomingSQL + `)
SELECT ls.artist_id, ls.url FROM artist_link_suggestions ls JOIN upcoming u ON u.id = ls.artist_id
WHERE ls.status = 'accepted' AND ls.source = 'musicbrainz'`

	idsInUseSQL = `SELECT a.id, a.name, a.musicbrainz_artist_id AS mbid FROM artists a WHERE ` + mbtool.HasIDSQL + ` ORDER BY a.id DESC`
)

// loadSnapshot reads our side.
func loadSnapshot(database *gorm.DB) (*snapshot, error) {
	var artists []struct {
		ID       uint
		Name     string
		NextShow time.Time
		Place    place           `gorm:"embedded"`
		Social   catalogm.Social `gorm:"embedded"`

		HomeFromMusicBrainz bool `gorm:"column:home_from_musicbrainz"`
	}
	var places []struct {
		ArtistID uint
		Place    place `gorm:"embedded"`
	}
	var bills []struct {
		ArtistID, PeerID uint
		PeerName         string
		MBID             string `gorm:"column:mbid"`
		Date             time.Time
	}
	var labels []struct {
		ArtistID uint
		Label    storedLabel `gorm:"embedded"`
	}
	var accepted []struct {
		ArtistID uint
		URL      string `gorm:"column:url"`
	}
	var held []struct {
		ID   uint
		Name string
		MBID string `gorm:"column:mbid"`
	}
	err := mbtool.ReadOnlySnapshot(database, func(tx *gorm.DB) error {
		for _, q := range []struct {
			what, sql string
			into      any
		}{
			{"artists with an upcoming show", artistsSQL, &artists},
			{"the cities of their shows", showPlacesSQL, &places},
			{"their shared bills", billsSQL, &bills},
			{"their labels", labelsSQL, &labels},
			{"their links accepted from MusicBrainz", acceptedLinksSQL, &accepted},
			{"the MusicBrainz ids in use", idsInUseSQL, &held},
		} {
			if err := tx.Raw(q.sql).Scan(q.into).Error; err != nil {
				return fmt.Errorf("reading %s: %w", q.what, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	snap := &snapshot{IDsInUse: map[string]heldID{}}
	fromMusicBrainz := map[uint]map[mbtool.Account]bool{}
	for _, r := range accepted {
		if acc, ok := mbtool.AccountOf(r.URL); ok {
			if fromMusicBrainz[r.ArtistID] == nil {
				fromMusicBrainz[r.ArtistID] = map[mbtool.Account]bool{}
			}
			fromMusicBrainz[r.ArtistID][acc] = true
		}
	}
	byID := map[uint]*ourArtist{}
	for _, r := range artists {
		a := &ourArtist{ID: r.ID, Name: r.Name, NextShow: r.NextShow, Home: r.Place, HomeFromMusicBrainz: r.HomeFromMusicBrainz, Bills: map[string]bill{}}
		for _, column := range mbtool.LinkColumns(r.Social) {
			if column.URL == "" {
				continue
			}
			acc, _ := mbtool.AccountOf(column.URL)
			a.Links = append(a.Links, storedLink{URL: column.URL, FromMusicBrainz: fromMusicBrainz[r.ID][acc]})
		}
		byID[a.ID] = a
		snap.Artists = append(snap.Artists, a)
	}
	for _, r := range places {
		byID[r.ArtistID].ShowPlaces = append(byID[r.ArtistID].ShowPlaces, r.Place)
	}
	for _, r := range bills {
		byID[r.ArtistID].Bills[mbdump.IDKey(r.MBID)] = bill{PeerID: r.PeerID, PeerName: r.PeerName, Date: r.Date}
	}
	for _, r := range labels {
		byID[r.ArtistID].Labels = append(byID[r.ArtistID].Labels, r.Label)
	}
	// Read by falling id, so the oldest artist is named when two hold one id.
	for _, r := range held {
		snap.IDsInUse[mbdump.IDKey(r.MBID)] = heldID{ArtistID: r.ID, Name: r.Name}
	}
	return snap, nil
}
