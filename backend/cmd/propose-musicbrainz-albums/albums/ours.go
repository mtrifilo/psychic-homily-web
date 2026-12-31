package albums

import (
	"fmt"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// Ours is our side of the comparison.
type Ours struct {
	// Artists are in the order of the report.
	Artists  []*mbtool.OurArtist
	Releases []*OurRelease
	Labels   []OurLabel
}

// OurRelease is one release of ours with the artists it credits.
type OurRelease struct {
	Release
	By []*mbtool.OurArtist
	// Current is the current release group id, or empty when it has none that is
	// known to be MusicBrainz's.
	Current string
	// words and keys are the titleWords and the TitleKeys of its title.
	words, keys []string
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

// ReadOurs reads every artist, release and label. It leaves OurRelease.Current
// empty.
func ReadOurs(tx *gorm.DB) (Ours, error) {
	var out Ours
	var releases []Release
	var credits []struct{ ReleaseID, ArtistID uint }
	var err error
	if out.Artists, err = mbtool.ReadOurArtists(tx); err != nil {
		return Ours{}, fmt.Errorf("reading our artists: %w", err)
	}
	for _, q := range []struct {
		sql  string
		into any
	}{{releasesSQL, &releases}, {creditsSQL, &credits}, {labelsSQL, &out.Labels}} {
		if err := tx.Raw(q.sql).Scan(q.into).Error; err != nil {
			return Ours{}, fmt.Errorf("reading our releases and labels: %w", err)
		}
	}
	artistByID, releaseByID := map[uint]*mbtool.OurArtist{}, map[uint]*OurRelease{}
	for _, a := range out.Artists {
		artistByID[a.ArtistID] = a
	}
	for _, r := range releases {
		r.ReleaseGroupID = mbdump.IDKey(r.ReleaseGroupID)
		release := &OurRelease{Release: r}
		out.Releases, releaseByID[r.ReleaseID] = append(out.Releases, release), release
	}
	for _, c := range credits {
		release, artist := releaseByID[c.ReleaseID], artistByID[c.ArtistID]
		if release == nil || artist == nil {
			// Only when the statements do not see one state of the database.
			return Ours{}, fmt.Errorf("the credit of artist %d on release %d changed while it was read", c.ArtistID, c.ReleaseID)
		}
		release.By = append(release.By, artist)
	}
	return out, nil
}

// Shelf finds releases of ours by title.
type Shelf struct {
	// byArtist gives an artist's releases, and byArtistName those of all our
	// artists with a name, by mbtool.LooseKey.
	byArtist     map[uint][]*OurRelease
	byArtistName map[string][]*OurRelease
	// byNobody are the releases without an artist and without a current id.
	byNobody []*OurRelease
}

// NewShelf takes all our releases with OurRelease.Current filled in, and fills in
// Release.Artists.
func NewShelf(releases []*OurRelease) *Shelf {
	s := &Shelf{byArtist: map[uint][]*OurRelease{}, byArtistName: map[string][]*OurRelease{}}
	for _, release := range releases {
		release.words, release.keys = titleWords(release.Title), TitleKeys(release.Title)
		if len(release.By) == 0 && release.Current == "" {
			s.byNobody = append(s.byNobody, release)
		}
		names := map[string]bool{}
		release.Artists = []string{}
		for _, a := range release.By {
			release.Artists = append(release.Artists, a.Name)
			s.byArtist[a.ArtistID] = append(s.byArtist[a.ArtistID], release)
			names[mbtool.LooseKey(a.Name)] = true
		}
		for name := range names {
			s.byArtistName[name] = append(s.byArtistName[name], release)
		}
	}
	return s
}

// Find looks for the title of an album through our releases by its artists, by
// every artist of ours with one of names, and by nobody. possible can be the album
// itself: they have no current id. same have the title and another current id.
// A release with the album's own id is in neither. Both are in no order.
func (s *Shelf) Find(title, releaseGroupID string, artists []*mbtool.OurArtist, names []string) (possible, same []Release) {
	words, keys := titleWords(title), TitleKeys(title)
	seen := map[*OurRelease]bool{}
	// act are the words of the name under which the releases are looked up.
	compare := func(releases []*OurRelease, act []string) {
		for _, release := range releases {
			if seen[release] || release.Current == releaseGroupID {
				continue
			}
			switch {
			case release.Current == "" && (nearTitle(words, release.words) || nearTitle(ofAct(words, act), ofAct(release.words, act))):
				possible = append(possible, release.Release)
			case release.Current != "" && shareKey(keys, release.keys):
				same = append(same, release.Release)
			default:
				continue
			}
			seen[release] = true
		}
	}
	for _, a := range artists {
		compare(s.byArtist[a.ArtistID], titleWords(a.Name))
		compare(s.byArtistName[mbtool.LooseKey(a.Name)], titleWords(a.Name))
	}
	for _, name := range names {
		compare(s.byArtistName[mbtool.LooseKey(name)], titleWords(name))
	}
	for _, release := range s.byNobody {
		if sameTitle(words, release.words) {
			possible = append(possible, release.Release)
		}
	}
	return possible, same
}
