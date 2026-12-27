package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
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

const hasID = "btrim(coalesce(a.musicbrainz_artist_id, '')) <> ''"

var (
	countedShowSQL = shared.PublicShowPredicateSQL("s") + " AND " + shared.UncancelledShowPredicateSQL("s")

	// upcomingSQL reads each artist's next show by the rule of
	// report-musicbrainz-labels --order next-show: approved, not cancelled, and
	// dated at or after the transaction's start.
	upcomingSQL = `
SELECT a.id, MIN(s.event_date) AS next_show
FROM artists a
JOIN show_artists sa ON sa.artist_id = a.id
JOIN shows s ON s.id = sa.show_id
WHERE ` + countedShowSQL + ` AND s.event_date >= now() AND NOT ` + hasID + `
GROUP BY a.id`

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
WHERE ` + countedShowSQL + `
ORDER BY sa.artist_id, v.city, v.state, country`

	billsSQL = `
WITH upcoming AS (` + upcomingSQL + `)
SELECT DISTINCT ON (sa.artist_id, a.id) sa.artist_id, a.id AS peer_id, a.name AS peer_name, a.musicbrainz_artist_id AS mbid, s.event_date AS date
FROM upcoming u
JOIN show_artists sa ON sa.artist_id = u.id
JOIN shows s ON s.id = sa.show_id
JOIN show_artists other ON other.show_id = s.id AND other.artist_id <> sa.artist_id
JOIN artists a ON a.id = other.artist_id
WHERE ` + countedShowSQL + ` AND ` + hasID + `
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

	idsInUseSQL = `SELECT a.id, a.name, a.musicbrainz_artist_id AS mbid FROM artists a WHERE ` + hasID + ` ORDER BY a.id DESC`
)

// mbidKey is the form MusicBrainz ids are compared in.
func mbidKey(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// socialLinks gives an artist's stored links as web addresses. A column may
// hold a bare handle.
func socialLinks(s catalogm.Social) []string {
	var links []string
	for _, c := range []struct {
		field string
		value *string
	}{
		{"website", s.Website}, {"bandcamp", s.Bandcamp}, {"spotify", s.Spotify}, {"instagram", s.Instagram},
		{"facebook", s.Facebook}, {"twitter", s.Twitter}, {"youtube", s.YouTube}, {"soundcloud", s.SoundCloud},
	} {
		if c.value == nil {
			continue
		}
		if link, ok := utils.ResolveStoredSocialValue(c.field, strings.TrimSpace(*c.value)); ok {
			links = append(links, link)
		}
	}
	return links
}

// loadSnapshot reads our side in one read-only transaction, so the server
// refuses any write and every read sees the same state. It refuses to read when
// the server does not report the transaction read-only, as when the handle is
// already inside another one.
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
	err := database.Transaction(func(tx *gorm.DB) error {
		var readOnly string
		if err := tx.Raw(`SHOW transaction_read_only`).Scan(&readOnly).Error; err != nil {
			return fmt.Errorf("checking the transaction is read-only: %w", err)
		}
		if readOnly != "on" {
			return errors.New("the transaction is not read-only; nothing was read")
		}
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
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}

	snap := &snapshot{IDsInUse: map[string]heldID{}}
	fromMusicBrainz := map[uint]map[account]bool{}
	for _, r := range accepted {
		if acc, ok := accountOf(r.URL); ok {
			if fromMusicBrainz[r.ArtistID] == nil {
				fromMusicBrainz[r.ArtistID] = map[account]bool{}
			}
			fromMusicBrainz[r.ArtistID][acc] = true
		}
	}
	byID := map[uint]*ourArtist{}
	for _, r := range artists {
		a := &ourArtist{ID: r.ID, Name: r.Name, NextShow: r.NextShow, Home: r.Place, HomeFromMusicBrainz: r.HomeFromMusicBrainz, Bills: map[string]bill{}}
		for _, link := range socialLinks(r.Social) {
			acc, _ := accountOf(link)
			a.Links = append(a.Links, storedLink{URL: link, FromMusicBrainz: fromMusicBrainz[r.ID][acc]})
		}
		byID[a.ID] = a
		snap.Artists = append(snap.Artists, a)
	}
	for _, r := range places {
		byID[r.ArtistID].ShowPlaces = append(byID[r.ArtistID].ShowPlaces, r.Place)
	}
	for _, r := range bills {
		byID[r.ArtistID].Bills[mbidKey(r.MBID)] = bill{PeerID: r.PeerID, PeerName: r.PeerName, Date: r.Date}
	}
	for _, r := range labels {
		byID[r.ArtistID].Labels = append(byID[r.ArtistID].Labels, r.Label)
	}
	// Read by falling id, so the oldest artist is named when two hold one id.
	for _, r := range held {
		snap.IDsInUse[mbidKey(r.MBID)] = heldID{ArtistID: r.ID, Name: r.Name}
	}
	return snap, nil
}
