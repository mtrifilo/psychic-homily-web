package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// maxTitle is how many characters a stored title can have.
const maxTitle = 255

// selection is the part of a report that a run saves.
type selection struct {
	report *albums.Report
	era    albums.Era
	// limit is the most albums to save, or 0 for all.
	limit    int
	excluded mbtool.Exclusions
	earlier  []earlierRun
}

// earlierRun is the record of a save or an undo.
type earlierRun struct {
	path    string
	applied bool
	mbtool.Record[change]
}

// history is what the records of earlier runs say.
type history struct {
	// recorded are the MusicBrainz ids of all albums in them.
	recorded map[string]bool
	// saved are the releases that they created and did not delete, by MusicBrainz id.
	saved map[string]uint
	// here are the MusicBrainz ids of all our releases, by release id.
	here map[uint]string
}

// history reads the records given. Of one that does not say its run was committed,
// the releases tell: a run is one transaction, so either all it did is there or
// nothing. An undo names only releases that it found, so its record tells of the
// save too.
func (s selection) history(ours albums.Ours) (history, error) {
	h := history{recorded: map[string]bool{}, saved: map[string]uint{}, here: map[uint]string{}}
	for _, r := range ours.Releases {
		h.here[r.ReleaseID] = r.ReleaseGroupID
	}
	undone := map[uint]string{}
	for _, run := range s.earlier {
		if run.Kind != mbtool.KindUndo {
			continue
		}
		if !run.applied && run.names(h.here) {
			return h, fmt.Errorf("the record %s does not say that its undo was committed, and releases of it are here: leave it away", run.path)
		}
		for _, c := range run.Changes {
			h.recorded[c.ReleaseGroupID] = true
			undone[c.ReleaseID] = c.ReleaseGroupID
		}
	}
	for _, run := range s.earlier {
		if run.Kind != mbtool.KindSave {
			continue
		}
		if !run.applied && !run.names(h.here) && !run.names(undone) {
			return h, fmt.Errorf("the record %s does not say that its save was committed, and none of its releases is here or in the record of an undo given: "+
				"add the record of its undo, if there was one; leave it away only if the save failed, since albums that somebody deleted would be created again", run.path)
		}
		for _, c := range run.Changes {
			h.recorded[c.ReleaseGroupID] = true
			if undone[c.ReleaseID] != c.ReleaseGroupID {
				h.saved[c.ReleaseGroupID] = c.ReleaseID
			}
		}
	}
	return h, nil
}

// names reports whether a release of the run is among releases, which has their
// MusicBrainz ids by id.
func (r earlierRun) names(releases map[uint]string) bool {
	return slices.ContainsFunc(r.Changes, func(c change) bool { return releases[c.ReleaseID] == c.ReleaseGroupID })
}

// whyNot says why an album that no release has now is not saved a second time.
// Else it is empty.
func (h history) whyNot(releaseGroupID string) string {
	id, saved := h.saved[releaseGroupID]
	if !saved {
		return ""
	}
	if other, here := h.here[id]; here {
		return fmt.Sprintf("it was saved before, as release %d, which has another MusicBrainz id now, %q", id, other)
	}
	return fmt.Sprintf("it was saved before, as release %d, and is gone since", id)
}

// lock closes what a save is planned from, besides the artists table, to other
// writers until the transaction ends, while reads go on. The order is that of a
// release being created: two transactions that each hold one of these and want the
// next would wait for each other. A merge or a delete locks its artist or label first and the tables later,
// so the rows that the new releases will refer to come before the tables.
func (s selection) lock(tx *gorm.DB) error {
	var artists, labels []uint
	for _, a := range s.report.Proposed {
		if a.Era != s.era {
			continue
		}
		for _, artist := range a.Artists {
			artists = append(artists, artist.ArtistID)
		}
		if a.Label.Proposed != nil {
			labels = append(labels, a.Label.Proposed.LabelID)
		}
	}
	if err := tx.Exec(`SELECT id FROM artists WHERE id = ANY(?) ORDER BY id FOR KEY SHARE`, pq.Array(artists)).Error; err != nil {
		return fmt.Errorf("locking the albums' artists: %w", err)
	}
	if err := tx.Exec(`SELECT id FROM labels WHERE id = ANY(?) ORDER BY id FOR KEY SHARE`, pq.Array(labels)).Error; err != nil {
		return fmt.Errorf("locking the albums' labels: %w", err)
	}
	if err := tx.Exec(`LOCK TABLE releases, artist_releases, labels IN SHARE ROW EXCLUSIVE MODE`).Error; err != nil {
		return fmt.Errorf("locking the releases and labels: %w", err)
	}
	return nil
}

// planSave plans the albums of the selection in the order of the report, each with
// what is true of our side now. at is the time that decides which are new.
func (s selection) planSave(ours albums.Ours, at time.Time) (plan, error) {
	check, err := s.newChecker(ours)
	if err != nil {
		return plan{}, err
	}
	before, err := s.history(ours)
	if err != nil {
		return plan{}, err
	}
	p := plan{Kind: mbtool.KindSave, ExcludedGone: check.excludedGone, Records: len(s.earlier)}
	for _, a := range s.report.Proposed {
		if a.Era != s.era {
			continue
		}
		if check.has[a.ReleaseGroupID] {
			p.Here++
			if !before.recorded[a.ReleaseGroupID] {
				p.Unrecorded++
			}
			continue
		}
		reason := cmp.Or(before.whyNot(a.ReleaseGroupID), check.whyNot(a))
		switch {
		case reason != "":
			p.Skips = append(p.Skips, skip{ReleaseGroupID: a.ReleaseGroupID, Title: a.Title, Reason: reason})
			continue
		case s.limit > 0 && len(p.Changes) == s.limit:
			p.Later++
			continue
		}
		p.Changes = append(p.Changes, newChange(a, at))
	}
	return p, nil
}

func newChange(a albums.Album, at time.Time) change {
	c := change{ReleaseGroupID: a.ReleaseGroupID, Title: a.Title, Type: a.Type, ReleaseDate: a.Date.ReleaseDate, ReleaseYear: a.Date.ReleaseYear, OtherArtists: len(a.NotOurs) > 0, Label: a.Label.Proposed}
	for _, artist := range a.Artists {
		c.Artists = append(c.Artists, credit{ArtistID: artist.ArtistID, Name: artist.Name, Role: artist.Role})
	}
	c.Roundup, c.LabelRoundup = c.album().Announceable(at), c.album().AnnounceableToLabel(at)
	return c
}

// checker compares proposals with our side as it is now. The report was compared
// with the download too, which this does without: an id that a release of ours got
// since then is taken to be a current one.
type checker struct {
	artists  map[uint]*mbtool.OurArtist
	ids      *mbtool.ArtistIDs
	labels   map[uint]string
	labelled map[string]int
	// has are the release group ids that releases of ours have.
	has   map[string]bool
	shelf *albums.Shelf
	// listed are the ids of the report's proposals. One we have by now was compared
	// with the others when the report was made.
	listed map[string]bool
	// excludedGone are the excluded artists that we do not have.
	excludedGone []mbtool.GoneArtist
}

func (s selection) newChecker(ours albums.Ours) (*checker, error) {
	c := &checker{artists: map[uint]*mbtool.OurArtist{}, labels: map[uint]string{}, labelled: map[string]int{}, has: map[string]bool{}, listed: map[string]bool{}}
	names, current := map[uint]string{}, map[string]string{}
	for _, a := range ours.Artists {
		c.artists[a.ArtistID], names[a.ArtistID] = a, a.Name
		if a.MBID != "" {
			current[a.MBID] = a.MBID
		}
	}
	for _, a := range s.report.Proposed {
		c.listed[a.ReleaseGroupID] = true
		for _, artist := range a.Artists {
			current[artist.MBID], current[artist.TheirID] = artist.TheirID, artist.TheirID
		}
	}
	if err := s.excluded.CheckNames(names); err != nil {
		return nil, err
	}
	excluded, gone := s.excluded.ForArtists(ours.Artists)
	c.excludedGone = gone
	c.ids = mbtool.NewArtistIDs(ours.Artists, current, excluded)
	for _, l := range ours.Labels {
		c.labels[l.LabelID] = l.Name
		c.labelled[mbtool.NameKey(l.Name)]++
	}
	for _, r := range ours.Releases {
		r.Current = r.ReleaseGroupID
		if r.ReleaseGroupID != "" {
			c.has[r.ReleaseGroupID] = true
		}
	}
	c.shelf = albums.NewShelf(ours.Releases)
	return c, nil
}

// whyNot says why an album that we do not have is not saved. Else it is empty.
func (c *checker) whyNot(a albums.Album) string {
	if n := utf8.RuneCountInString(a.Title); n > maxTitle {
		return fmt.Sprintf("its title has %d characters, and %d can be stored", n, maxTitle)
	}
	// The address of a page is the title. The site reads one of digits alone as the
	// number of a release.
	if slug := utils.GenerateArtistSlug(a.Title); slug == "" {
		return "its title has no letter or digit that a page address can have"
	} else if _, err := strconv.ParseUint(slug, 10, 32); err == nil {
		return fmt.Sprintf("its page address would be /releases/%s, which is the page of release %s", slug, slug)
	}
	if l := a.Label.Proposed; l != nil {
		switch name, exists := c.labels[l.LabelID]; {
		case !exists:
			return fmt.Sprintf("label %d, %q, no longer exists", l.LabelID, l.Name)
		case name != l.Name:
			return fmt.Sprintf("label %d is now named %q, not %q", l.LabelID, name, l.Name)
		case c.labelled[mbtool.NameKey(name)] > 1:
			return fmt.Sprintf("label %d is not the only one named %q now", l.LabelID, name)
		}
	}
	artists := make([]*mbtool.OurArtist, 0, len(a.Artists))
	names := []string{a.Credit}
	for _, proposed := range a.Artists {
		if reason := c.whyNotArtist(proposed); reason != "" {
			return reason
		}
		artists = append(artists, c.artists[proposed.ArtistID])
		names = append(names, proposed.TheirName, proposed.CreditedAs)
	}
	for _, stranger := range a.NotOurs {
		credited := mbdump.CreditedArtist{MBID: stranger.MBID, Name: stranger.Name, CreditedAs: stranger.CreditedAs}
		if here := slices.Concat(c.ids.Holders(stranger.MBID), c.ids.Named(credited)); len(here) > 0 {
			return fmt.Sprintf("the report says that we lack its artist %q, and artist %d, %q, can be that one", stranger.CreditedAs, here[0].ArtistID, here[0].Name)
		}
		names = append(names, stranger.Name, stranger.CreditedAs)
	}
	possible, same := c.shelf.Find(a.Title, a.ReleaseGroupID, artists, names)
	same = slices.DeleteFunc(same, func(r albums.Release) bool { return c.listed[r.ReleaseGroupID] || wasSeen(a, r) })
	if twins := append(possible, same...); len(twins) > 0 {
		r := twins[0]
		return fmt.Sprintf("release %d, %q, by %s, can be the same album", r.ReleaseID, r.Title, strings.Join(r.Artists, " and "))
	}
	return ""
}

// wasSeen reports whether the report has the release as another album with the
// title, and it is still as it was then.
func wasSeen(a albums.Album, r albums.Release) bool {
	return slices.ContainsFunc(a.SameTitle, func(seen albums.Release) bool {
		return seen.ReleaseID == r.ReleaseID && seen.ReleaseGroupID == r.ReleaseGroupID && seen.Title == r.Title && seen.Type == r.Type
	})
}

func (c *checker) whyNotArtist(a albums.Artist) string {
	now := c.artists[a.ArtistID]
	switch {
	case now == nil:
		return fmt.Sprintf("artist %d, %q, no longer exists", a.ArtistID, a.Name)
	case now.Name != a.Name:
		return fmt.Sprintf("artist %d is now named %q, not %q", a.ArtistID, now.Name, a.Name)
	case now.MBID == "":
		return fmt.Sprintf("artist %d, %q, has no MusicBrainz id now", a.ArtistID, a.Name)
	case now.MBID != a.MBID:
		return fmt.Sprintf("artist %d, %q, has another MusicBrainz id now, %q", a.ArtistID, a.Name, now.MBID)
	}
	for _, doubt := range []mbtool.IDDoubt{mbtool.Excluded, mbtool.SharedID} {
		if why := c.ids.WrongAct(now)[doubt]; why != "" {
			return why
		}
	}
	return c.ids.OtherWithName(now, mbdump.CreditedArtist{MBID: a.TheirID, Name: a.TheirName, CreditedAs: a.CreditedAs})
}

// reserve gives the plan's albums the ids they will have, so that the record can
// name them before the commit.
func reserve(tx *gorm.DB, p plan) (plan, error) {
	var ids []uint
	if err := tx.Raw(`SELECT nextval(pg_get_serial_sequence('releases', 'id')) FROM generate_series(1, ?)`, len(p.Changes)).Scan(&ids).Error; err != nil {
		return plan{}, fmt.Errorf("reserving release ids: %w", err)
	}
	if len(ids) != len(p.Changes) {
		return plan{}, fmt.Errorf("%d release ids reserved for %d albums", len(ids), len(p.Changes))
	}
	p.Changes = slices.Clone(p.Changes)
	for i := range p.Changes {
		p.Changes[i].ReleaseID = ids[i]
	}
	return p, nil
}

func (p plan) create(tx *gorm.DB) error {
	list := make([]catalog.MusicBrainzAlbum, len(p.Changes))
	for i, c := range p.Changes {
		list[i] = c.album()
	}
	return catalog.CreateMusicBrainzAlbumsTx(tx, list)
}

func (c change) album() catalog.MusicBrainzAlbum {
	album := catalog.MusicBrainzAlbum{ReleaseID: c.ReleaseID, ReleaseGroupID: c.ReleaseGroupID, Title: c.Title, Type: catalogm.ReleaseType(c.Type), ReleaseDate: c.ReleaseDate, ReleaseYear: c.ReleaseYear, OtherArtists: c.OtherArtists, Announce: c.Roundup, AnnounceToLabel: c.LabelRoundup}
	for _, a := range c.Artists {
		album.Artists = append(album.Artists, contracts.CreateReleaseArtistEntry{ArtistID: a.ArtistID, Role: a.Role})
	}
	if c.Label != nil {
		album.LabelID = &c.Label.LabelID
	}
	return album
}
