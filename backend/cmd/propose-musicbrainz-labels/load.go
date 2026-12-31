package main

import (
	"fmt"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// ourRelease is one release of ours with its artists and labels.
type ourRelease struct {
	albumlabels.Release
	year    *int
	artists []*mbtool.OurArtist
	// stored gives, by label, who says that the release has it.
	stored map[uint][]string
}

// hasIndependently reports whether a source that is not known to be MusicBrainz
// says that the release has the label. MusicBrainz cannot confirm itself.
func (r *ourRelease) hasIndependently(label uint) bool {
	for _, source := range r.stored[label] {
		if source != catalogm.ConnectionFactSourceMusicBrainz {
			return true
		}
	}
	return false
}

// ours is our side of the comparison.
type ours struct {
	artists  []*mbtool.OurArtist
	releases []*ourRelease
	labels   []ourLabel
	// roster gives the artists on each label, without those who are there by
	// MusicBrainz, or by the labels of their releases, which can be from it.
	roster map[uint][]*mbtool.OurArtist
}

type ourLabel struct {
	albumlabels.OurLabel
	mbtool.Place
	Founded *int
}

const (
	releasesSQL = `
SELECT r.id AS release_id, r.title, coalesce(r.slug, '') AS slug, r.release_type AS type,
       coalesce(r.release_year, extract(year FROM r.release_date)::int) AS year, coalesce(r.musicbrainz_release_group_id, '') AS release_group_id
FROM releases r
ORDER BY r.id`

	creditsSQL = `SELECT release_id, artist_id FROM artist_releases GROUP BY release_id, artist_id ORDER BY release_id, min(position), artist_id`

	labelsSQL = `
SELECT id AS label_id, name, coalesce(city, '') AS city, coalesce(state, '') AS state, coalesce(country, '') AS country, founded_year AS founded
FROM labels ORDER BY id`

	// A stored label without an assertion has the source unknown, like one recorded
	// before sources were kept.
	storedSQL = `
SELECT rl.release_id, rl.label_id, coalesce(said.source, 'unknown') AS source
FROM release_labels rl LEFT JOIN release_label_assertions said ON said.release_id = rl.release_id AND said.label_id = rl.label_id
ORDER BY rl.release_id, rl.label_id, source`

	rosterSQL = `SELECT label_id, artist_id FROM artist_labels WHERE source NOT IN ('` + catalogm.ConnectionFactSourceMusicBrainz + `', '` + catalogm.ConnectionFactSourceReleases + `') ORDER BY label_id, artist_id`
)

// labelNames are our labels without what a report adds to them.
func (o ours) labelNames() []albumlabels.OurLabel {
	out := make([]albumlabels.OurLabel, len(o.labels))
	for i, l := range o.labels {
		out[i] = l.OurLabel
	}
	return out
}

// loadOurs reads every artist, release and label from one state of the database.
func loadOurs(database *gorm.DB) (ours, error) {
	out := ours{roster: map[uint][]*mbtool.OurArtist{}}
	var releases []struct {
		albumlabels.Release
		Year *int
	}
	var credits []struct{ ReleaseID, ArtistID uint }
	var stored []struct {
		ReleaseID, LabelID uint
		Source             string
	}
	var roster []struct{ LabelID, ArtistID uint }
	if err := mbtool.ReadOnlySnapshot(database, func(tx *gorm.DB) error {
		var err error
		if out.artists, err = mbtool.ReadOurArtists(tx); err != nil {
			return err
		}
		for _, q := range []struct {
			sql  string
			into any
		}{{releasesSQL, &releases}, {creditsSQL, &credits}, {labelsSQL, &out.labels}, {storedSQL, &stored}, {rosterSQL, &roster}} {
			if err := tx.Raw(q.sql).Scan(q.into).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return ours{}, fmt.Errorf("reading our artists, releases and labels: %w", err)
	}
	artistByID, releaseByID := map[uint]*mbtool.OurArtist{}, map[uint]*ourRelease{}
	for _, a := range out.artists {
		artistByID[a.ArtistID] = a
	}
	for _, r := range releases {
		r.ReleaseGroupID, r.Artists, r.CreditedHere = mbdump.IDKey(r.ReleaseGroupID), []string{}, []albumlabels.CreditedArtist{}
		release := &ourRelease{Release: r.Release, year: r.Year, stored: map[uint][]string{}}
		out.releases, releaseByID[r.ReleaseID] = append(out.releases, release), release
	}
	for _, c := range credits {
		release, artist := releaseByID[c.ReleaseID], artistByID[c.ArtistID]
		release.artists, release.Artists = append(release.artists, artist), append(release.Artists, artist.Name)
		release.CreditedHere = append(release.CreditedHere, albumlabels.CreditedArtist{ArtistID: artist.ArtistID, MBID: mbdump.IDKey(artist.MBID)})
	}
	for _, s := range stored {
		release := releaseByID[s.ReleaseID]
		release.stored[s.LabelID] = append(release.stored[s.LabelID], s.Source)
	}
	for _, r := range roster {
		out.roster[r.LabelID] = append(out.roster[r.LabelID], artistByID[r.ArtistID])
	}
	return out, nil
}
