package main

import (
	"fmt"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
)

// storedArtist is an artist as the database has it now.
type storedArtist struct {
	ID   uint
	Name string
	MBID string
	// all has every column this command can write, exactly as stored.
	all values
	// urls has the web address of each link column that has one.
	urls map[string]string
}

func (a *storedArtist) describe() string { return fmt.Sprintf("artist %d, %q", a.ID, a.Name) }

// columns gives the columns of a field, exactly as stored.
func (a *storedArtist) columns(field string) values {
	v := values{}
	for _, column := range columnsOf(field) {
		v[column] = a.all[column]
	}
	return v
}

// stored is what a plan is checked against.
type stored struct {
	byID map[uint]*storedArtist
	// holdingID lists, by MusicBrainz id, the artists that have it, and
	// holdingPage, by account, those with a link to it. The lowest artist id
	// comes first.
	holdingID   map[string][]*storedArtist
	holdingPage map[mbtool.Account][]*storedArtist
}

// holdingLink gives the artists with a link to the page that a change saved.
func (s stored) holdingLink(c change) []*storedArtist {
	if c.Field == placeField {
		return nil
	}
	page, _ := mbtool.AccountOf(*c.After[c.Field])
	return s.holdingPage[page]
}

// loadStored reads every artist, since any of them can hold a planned link.
func loadStored(tx *gorm.DB) (stored, error) {
	var rows []struct {
		ID                          uint
		Name                        string
		MBID                        *string `gorm:"column:musicbrainz_artist_id"`
		City, State, Country, Metro *string
		Social                      catalogm.Social `gorm:"embedded"`
	}
	if err := tx.Raw(`
SELECT id, name, musicbrainz_artist_id, city, state, country, metro,
       website, bandcamp, spotify, instagram, facebook, twitter, youtube, soundcloud
FROM artists ORDER BY id`).Scan(&rows).Error; err != nil {
		return stored{}, fmt.Errorf("reading artists: %w", err)
	}
	s := stored{byID: make(map[uint]*storedArtist, len(rows)), holdingID: map[string][]*storedArtist{}, holdingPage: map[mbtool.Account][]*storedArtist{}}
	for _, r := range rows {
		a := &storedArtist{ID: r.ID, Name: r.Name, MBID: mbdump.IDKey(shared.DerefOrEmpty(r.MBID)), urls: map[string]string{},
			all: values{"city": r.City, "state": r.State, "country": r.Country, "metro": r.Metro,
				"website": r.Social.Website, "bandcamp": r.Social.Bandcamp, "spotify": r.Social.Spotify, "instagram": r.Social.Instagram,
				"facebook": r.Social.Facebook, "twitter": r.Social.Twitter, "youtube": r.Social.YouTube, "soundcloud": r.Social.SoundCloud}}
		s.byID[a.ID] = a
		if a.MBID != "" {
			s.holdingID[a.MBID] = append(s.holdingID[a.MBID], a)
		}
		for _, column := range mbtool.LinkColumns(r.Social) {
			if column.URL == "" {
				continue
			}
			a.urls[column.Field] = column.URL
			if page, ok := fills.PageAccount(column.URL); ok {
				s.holdingPage[page] = append(s.holdingPage[page], a)
			}
		}
	}
	return s, nil
}
