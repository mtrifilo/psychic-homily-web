package main

import (
	"fmt"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

type ourArtist = mbtool.OurArtist

// ourRelease is one release of ours with the artists it credits.
type ourRelease struct {
	albums.Release
	artists []*ourArtist
	// words are the titleWords of its title.
	words []string
	// current is the current release group id, or empty when it has none that the
	// download has.
	current string
}

// ours is our side of the comparison.
type ours struct {
	// artists are in the order of the report.
	artists  []*ourArtist
	releases []*ourRelease
	labels   []albums.OurLabel
}

const (
	releasesSQL = `
SELECT r.id AS release_id, r.title, coalesce(r.slug, '') AS slug, r.release_type AS type,
       coalesce(r.release_year, extract(year FROM r.release_date)::int) AS year, coalesce(r.musicbrainz_release_group_id, '') AS release_group_id
FROM releases r
ORDER BY r.id`

	creditsSQL = `SELECT DISTINCT release_id, artist_id FROM artist_releases ORDER BY release_id, artist_id`

	labelsSQL = `SELECT id AS label_id, name FROM labels ORDER BY id`
)

// loadOurs reads every artist, release and label from one state of the database.
func loadOurs(database *gorm.DB) (ours, error) {
	var out ours
	var releases []albums.Release
	var credits []struct{ ReleaseID, ArtistID uint }
	if err := mbtool.ReadOnlySnapshot(database, func(tx *gorm.DB) error {
		var err error
		if out.artists, err = mbtool.ReadOurArtists(tx); err != nil {
			return err
		}
		for _, q := range []struct {
			sql  string
			into any
		}{{releasesSQL, &releases}, {creditsSQL, &credits}, {labelsSQL, &out.labels}} {
			if err := tx.Raw(q.sql).Scan(q.into).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return ours{}, fmt.Errorf("reading our artists, releases and labels: %w", err)
	}
	artistByID, releaseByID := map[uint]*ourArtist{}, map[uint]*ourRelease{}
	for _, a := range out.artists {
		artistByID[a.ArtistID] = a
	}
	for _, r := range releases {
		r.ReleaseGroupID = mbdump.IDKey(r.ReleaseGroupID)
		release := &ourRelease{Release: r}
		out.releases, releaseByID[r.ReleaseID] = append(out.releases, release), release
	}
	for _, c := range credits {
		release := releaseByID[c.ReleaseID]
		release.artists = append(release.artists, artistByID[c.ArtistID])
	}
	return out, nil
}
