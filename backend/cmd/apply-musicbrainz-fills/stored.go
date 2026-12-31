package main

import (
	"fmt"
	"strings"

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
	all   values
	Home  mbtool.Place
	Links []mbtool.LinkColumn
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
	// removed has the columns that an edit once emptied.
	removed map[columnOf]bool
}

// columnOf is one column of one artist.
type columnOf struct {
	ArtistID uint
	Column   string
}

// holdingLink gives the artists with a link to the page that a change saved.
func (s stored) holdingLink(c change) []*storedArtist {
	if c.Field == placeField {
		return nil
	}
	page, _ := mbtool.AccountOf(*c.After[c.Field])
	return s.holdingPage[page]
}

// othersHolding lists the artists besides this one with a link to the page.
func (s stored) othersHolding(page mbtool.Account, artistID uint) []*storedArtist {
	var others []*storedArtist
	for _, other := range s.holdingPage[page] {
		if other.ID != artistID {
			others = append(others, other)
		}
	}
	return others
}

// holdingReplaced lists the other artists that have the link that a change
// replaces.
func (s stored) holdingReplaced(c change) []*storedArtist {
	page, ok := c.replacedPage()
	if !ok {
		return nil
	}
	return s.othersHolding(page, c.ArtistID)
}

// replacedPage is whose page the link was that a change replaces, if it was one.
func (c change) replacedPage() (mbtool.Account, bool) {
	if c.Field == placeField {
		return mbtool.Account{}, false
	}
	for _, column := range mbtool.LinkColumns(socialOf(c.Before)) {
		if page, ok := fills.PageAccount(column.URL); ok {
			return page, true
		}
	}
	return mbtool.Account{}, false
}

func socialOf(v values) catalogm.Social {
	return catalogm.Social{Website: v["website"], Bandcamp: v["bandcamp"], Spotify: v["spotify"], Instagram: v["instagram"],
		Facebook: v["facebook"], Twitter: v["twitter"], YouTube: v["youtube"], SoundCloud: v["soundcloud"]}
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
	s := stored{byID: make(map[uint]*storedArtist, len(rows)), holdingID: map[string][]*storedArtist{}, holdingPage: map[mbtool.Account][]*storedArtist{}, removed: map[columnOf]bool{}}
	for _, r := range rows {
		a := &storedArtist{ID: r.ID, Name: r.Name, MBID: mbdump.IDKey(shared.DerefOrEmpty(r.MBID)),
			Home:  mbtool.Place{City: trimmed(r.City), State: trimmed(r.State), Country: trimmed(r.Country)},
			Links: mbtool.LinkColumns(r.Social),
			all: values{"city": r.City, "state": r.State, "country": r.Country, "metro": r.Metro,
				"website": r.Social.Website, "bandcamp": r.Social.Bandcamp, "spotify": r.Social.Spotify, "instagram": r.Social.Instagram,
				"facebook": r.Social.Facebook, "twitter": r.Social.Twitter, "youtube": r.Social.YouTube, "soundcloud": r.Social.SoundCloud}}
		s.byID[a.ID] = a
		if a.MBID != "" {
			s.holdingID[a.MBID] = append(s.holdingID[a.MBID], a)
		}
		for _, column := range a.Links {
			if page, ok := fills.PageAccount(column.URL); ok {
				s.holdingPage[page] = append(s.holdingPage[page], a)
			}
		}
	}
	var removed []columnOf
	if err := tx.Raw(`
SELECT DISTINCT r.entity_id AS artist_id, c ->> 'field' AS "column"
FROM revisions r, jsonb_array_elements(CASE WHEN jsonb_typeof(r.field_changes) = 'array' THEN r.field_changes ELSE '[]' END) c
WHERE r.entity_type = 'artist' AND btrim(coalesce(c ->> 'old_value', '')) <> '' AND btrim(coalesce(c ->> 'new_value', '')) = ''`).
		Scan(&removed).Error; err != nil {
		return stored{}, fmt.Errorf("reading the edits that emptied a field: %w", err)
	}
	for _, c := range removed {
		s.removed[c] = true
	}
	return s, nil
}

func trimmed(s *string) string { return strings.TrimSpace(shared.DerefOrEmpty(s)) }
