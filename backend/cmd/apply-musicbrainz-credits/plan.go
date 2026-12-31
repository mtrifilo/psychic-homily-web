package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// change is one row of artist_releases, added by a save and removed by an undo.
// Title and Name are for a person to read.
type change struct {
	ReleaseID uint   `json:"release_id"`
	Title     string `json:"title"`
	ArtistID  uint   `json:"artist_id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Position  int    `json:"position"`
	// Before are the credits that the album had at the save.
	Before []creditKey `json:"credits_before"`
}

type creditKey struct {
	ArtistID uint   `json:"artist_id"`
	Role     string `json:"role"`
}

// skip is a credit the source names that is left as it is.
type skip struct {
	ReleaseID uint
	Title     string
	ArtistID  uint
	Name      string
	Reason    string
}

// plan is everything a confirmed run writes, and what it leaves out.
type plan struct {
	Kind    string
	Changes []change
	Skips   []skip
}

func (p plan) PlanKind() string      { return p.Kind }
func (p plan) PlanChanges() []change { return p.Changes }

func (p plan) Digest(target string) (string, error) {
	return mbtool.DigestOf(fmt.Sprintf("%s%d-skip%d", p.Kind, len(p.Changes), len(p.Skips)), target, p)
}

// subjects are the albums and artists that a source names.
type subjects struct {
	releaseIDs, artistIDs []uint
	// mbids are the MusicBrainz ids of the artists, the stored and the current
	// ones, and of those the albums credit.
	mbids []string
}

func subjectsOf(proposed []credits.Credit) subjects {
	var of subjects
	for _, c := range proposed {
		of.releaseIDs = append(of.releaseIDs, c.Album.ReleaseID)
		of.artistIDs = append(of.artistIDs, c.Artist.ArtistID)
		of.mbids = append(of.mbids, c.Artist.MBID, c.MusicBrainz.ArtistID)
		for _, now := range c.CreditedNow {
			if now.MBID != "" {
				of.mbids = append(of.mbids, now.MBID)
			}
		}
	}
	return of
}

type storedRelease struct {
	ID    uint
	Title string
	Type  string
	MBID  string `gorm:"column:mbid"`
}

type storedArtist struct {
	ID   uint
	Name string
	MBID string `gorm:"column:mbid"`
}

type storedCredit struct {
	ReleaseID, ArtistID uint
	Role                string
	Position            int
	// Name and MBID are the artist's.
	Name string
	MBID string `gorm:"column:mbid"`
}

type pair struct{ ReleaseID, ArtistID uint }

// stored is what a plan is checked against.
type stored struct {
	releases map[uint]storedRelease
	artists  map[uint]storedArtist
	// holding lists the artists by their MusicBrainz id, the lowest first.
	holding map[string][]storedArtist
	credits map[uint][]storedCredit
	// announced are the pairs that a roundup of new releases has or had.
	announced map[pair]bool
}

// loadStored reads the albums and artists named, every credit on those albums, and
// the other artists that have one of the ids named.
func loadStored(tx *gorm.DB, of subjects) (stored, error) {
	s := stored{releases: map[uint]storedRelease{}, artists: map[uint]storedArtist{}, holding: map[string][]storedArtist{},
		credits: map[uint][]storedCredit{}, announced: map[pair]bool{}}
	var releases []storedRelease
	var artists []storedArtist
	var rows []storedCredit
	var announced []pair
	args := map[string]any{"releases": of.releaseIDs, "artists": of.artistIDs, "mbids": append([]string{""}, of.mbids...)}
	for _, q := range []struct {
		sql  string
		into any
	}{
		{`SELECT id, title, release_type AS type, coalesce(musicbrainz_release_group_id, '') AS mbid FROM releases WHERE id IN @releases`, &releases},
		{`SELECT id, name, coalesce(musicbrainz_artist_id, '') AS mbid FROM artists
WHERE id IN @artists OR (musicbrainz_artist_id IS NOT NULL AND lower(btrim(musicbrainz_artist_id)) IN @mbids) ORDER BY id`, &artists},
		{`SELECT ar.release_id, ar.artist_id, ar.role, ar.position, a.name, coalesce(a.musicbrainz_artist_id, '') AS mbid FROM artist_releases ar JOIN artists a ON a.id = ar.artist_id
WHERE ar.release_id IN @releases ORDER BY ar.release_id, ar.position, ar.artist_id, ar.role`, &rows},
		{`SELECT release_id, artist_id FROM artist_release_alert_batch WHERE release_id IN @releases AND artist_id IN @artists`, &announced},
	} {
		if err := tx.Raw(q.sql, args).Scan(q.into).Error; err != nil {
			return stored{}, fmt.Errorf("reading albums, artists and credits: %w", err)
		}
	}
	for _, r := range releases {
		r.MBID = mbdump.IDKey(r.MBID)
		s.releases[r.ID] = r
	}
	for _, a := range artists {
		a.MBID = mbdump.IDKey(a.MBID)
		s.artists[a.ID] = a
		if a.MBID != "" {
			s.holding[a.MBID] = append(s.holding[a.MBID], a)
		}
	}
	for _, c := range rows {
		c.MBID = mbdump.IDKey(c.MBID)
		s.credits[c.ReleaseID] = append(s.credits[c.ReleaseID], c)
	}
	for _, p := range announced {
		s.announced[p] = true
	}
	return s, nil
}

// planSave plans one credit per proposal, or a skip that says why not. The new
// credits of an album follow its own ones, in the order of MusicBrainz's credit.
func planSave(proposed []credits.Credit, now stored) plan {
	p := plan{Kind: mbtool.KindSave}
	next, before := map[uint]int{}, map[uint][]creditKey{}
	for id, rows := range now.credits {
		for _, c := range rows {
			next[id] = max(next[id], c.Position+1)
			before[id] = append(before[id], creditKey{c.ArtistID, c.Role})
		}
	}
	proposed = slices.Clone(proposed)
	slices.SortStableFunc(proposed, func(a, b credits.Credit) int {
		return cmp.Or(cmp.Compare(a.Album.ReleaseID, b.Album.ReleaseID), cmp.Compare(a.MusicBrainz.Position, b.MusicBrainz.Position))
	})
	for _, c := range proposed {
		release := c.Album.ReleaseID
		if reason := whyNotSaved(c, now); reason != "" {
			p.Skips = append(p.Skips, skip{ReleaseID: release, Title: c.Album.Title, ArtistID: c.Artist.ArtistID, Name: c.Artist.Name, Reason: reason})
			continue
		}
		p.Changes = append(p.Changes, change{ReleaseID: release, Title: c.Album.Title, ArtistID: c.Artist.ArtistID, Name: c.Artist.Name, Role: c.Role, Position: next[release], Before: before[release]})
		next[release]++
	}
	return p
}

func whyNotSaved(c credits.Credit, now stored) string {
	release, exists := now.releases[c.Album.ReleaseID]
	artist, artistExists := now.artists[c.Artist.ArtistID]
	switch {
	case !exists:
		return "the album no longer exists"
	case !artistExists:
		return "the artist no longer exists"
	case slices.ContainsFunc(now.credits[release.ID], func(has storedCredit) bool { return has.ArtistID == artist.ID }):
		return "the album credits the artist by now"
	case release.Title != c.Album.Title:
		return fmt.Sprintf("the album is now named %q", release.Title)
	case release.MBID != c.Album.ReleaseGroupID:
		return fmt.Sprintf("the album now has the MusicBrainz id %q", release.MBID)
	case release.Type != c.Album.Type:
		return fmt.Sprintf("the album is now of the type %q", release.Type)
	case artist.Name != c.Artist.Name:
		return fmt.Sprintf("the artist is now named %q", artist.Name)
	case artist.MBID != c.Artist.MBID:
		return fmt.Sprintf("the artist now has the MusicBrainz id %q", artist.MBID)
	}
	for _, id := range []string{c.Artist.MBID, c.MusicBrainz.ArtistID} {
		if other, has := now.otherHolder(id, artist.ID); has {
			return fmt.Sprintf("artist %d, %q, has the MusicBrainz id too", other.ID, other.Name)
		}
	}
	for _, credited := range c.CreditedNow {
		if other, has := now.otherHolder(credited.MBID, credited.ArtistID); has {
			return fmt.Sprintf("artist %d, %q, has the MusicBrainz id of artist %d, whom the album credits", other.ID, other.Name, credited.ArtistID)
		}
	}
	if !sameCredits(c.CreditedNow, now.credits[release.ID]) {
		return "the album's credits are not those of the report: " + describeCredits(now.credits[release.ID])
	}
	if now.announced[pair{release.ID, artist.ID}] {
		return "a roundup of new releases has the album for this artist, and could tell people of it"
	}
	return ""
}

// otherHolder gives the first artist but artistID that has the MusicBrainz id.
func (s stored) otherHolder(mbid string, artistID uint) (storedArtist, bool) {
	for _, a := range s.holding[mbid] {
		if a.ID != artistID {
			return a, true
		}
	}
	return storedArtist{}, false
}

// sameCredits compares the artists of an album, their names, MusicBrainz ids and
// roles. The report took the album for the right one by them.
func sameCredits(report []credits.CreditedNow, rows []storedCredit) bool {
	var a, b []string
	for _, c := range report {
		for _, role := range c.Roles {
			a = append(a, fmt.Sprintf("%d %q %q %q", c.ArtistID, c.Name, c.MBID, role))
		}
	}
	for _, c := range rows {
		b = append(b, fmt.Sprintf("%d %q %q %q", c.ArtistID, c.Name, c.MBID, c.Role))
	}
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func describeCredits(rows []storedCredit) string {
	var out []string
	for _, c := range rows {
		out = append(out, fmt.Sprintf("artist %d %q, %q, MusicBrainz id %q", c.ArtistID, c.Name, c.Role, c.MBID))
	}
	return cmp.Or(strings.Join(out, "; "), "none")
}

// planUndo plans to remove each saved credit that is still as it was saved, on
// albums that still have the credits from before the save. Where one of those is
// gone, a saved credit can stand for it: joining a joint entry into one of its
// artists leaves only the credit that was saved for that artist.
func planUndo(saved []change, now stored) plan {
	p := plan{Kind: mbtool.KindUndo}
	for _, c := range saved {
		lost, isLost := missing(now.credits[c.ReleaseID], c.Before)
		release, exists := now.releases[c.ReleaseID]
		// A person approves the names as they are now.
		if exists {
			c.Title = release.Title
		}
		if artist, has := now.artists[c.ArtistID]; has {
			c.Name = artist.Name
		}
		at := slices.IndexFunc(now.credits[c.ReleaseID], func(has storedCredit) bool { return has.ArtistID == c.ArtistID && has.Role == c.Role })
		reason := ""
		switch {
		case !exists:
			reason = "the album no longer exists"
		case at < 0:
			reason = "the album does not have this credit now: " + describeCredits(now.credits[c.ReleaseID])
		case now.credits[c.ReleaseID][at].Position != c.Position:
			reason = fmt.Sprintf("the credit was moved since, to place %d", now.credits[c.ReleaseID][at].Position)
		case isLost:
			reason = fmt.Sprintf("a credit that the album had before the save is gone, artist %d as %q: it has %s", lost.ArtistID, lost.Role, describeCredits(now.credits[c.ReleaseID]))
		}
		if reason != "" {
			p.Skips = append(p.Skips, skip{ReleaseID: c.ReleaseID, Title: c.Title, ArtistID: c.ArtistID, Name: c.Name, Reason: reason})
			continue
		}
		p.Changes = append(p.Changes, c)
	}
	return p
}

// missing gives the first of wanted that rows lack.
func missing(rows []storedCredit, wanted []creditKey) (creditKey, bool) {
	for _, w := range wanted {
		if !slices.ContainsFunc(rows, func(has storedCredit) bool { return has.ArtistID == w.ArtistID && has.Role == w.Role }) {
			return w, true
		}
	}
	return creditKey{}, false
}

// lockCatalog closes the albums and their credits to other writers; mbtool closes
// the artists after it. A new album with its place in a roundup needs the releases
// table, so that is closed too. The order is the one in which the site writes an
// album and joins artists: the artists last. Deleting or joining an artist at the same moment can still
// deadlock; Postgres then ends one of the two, which may be the editor's request.
func lockCatalog(tx *gorm.DB) error {
	if err := tx.Exec(`LOCK TABLE releases, artist_releases IN SHARE ROW EXCLUSIVE MODE`).Error; err != nil {
		return fmt.Errorf("locking the albums and credits: %w", err)
	}
	return nil
}

const (
	rowsOfPlan = `jsonb_to_recordset(CAST(? AS jsonb)) AS v(release_id bigint, artist_id bigint, role text, "position" int)`

	insertSQL = `INSERT INTO artist_releases (release_id, artist_id, role, "position") SELECT v.release_id, v.artist_id, v.role, v."position" FROM ` + rowsOfPlan

	deleteSQL = `DELETE FROM artist_releases ar USING ` + rowsOfPlan + `
WHERE ar.release_id = v.release_id AND ar.artist_id = v.artist_id AND ar.role = v.role AND ar."position" = v."position"`
)

// Write makes exactly the plan's changes, or returns an error for the caller to
// roll back on. One statement for all, so that the triggers on the table note each
// page to refresh once.
func (p plan) Write(tx *gorm.DB) error {
	doc, err := json.Marshal(p.Changes)
	if err != nil {
		return err
	}
	var sql string
	switch p.Kind {
	case mbtool.KindSave:
		sql = insertSQL
	case mbtool.KindUndo:
		sql = deleteSQL
	default:
		return fmt.Errorf("no such plan: %q", p.Kind)
	}
	res := tx.Exec(sql, string(doc))
	if res.Error != nil {
		return fmt.Errorf("writing the credits: %w", res.Error)
	}
	if res.RowsAffected != int64(len(p.Changes)) {
		return fmt.Errorf("writing the credits: %d changed, the plan has %d", res.RowsAffected, len(p.Changes))
	}
	return nil
}

// checkSaved refuses a record that this command cannot have written.
func checkSaved(r mbtool.Record[change]) error {
	if r.Kind != mbtool.KindSave {
		return fmt.Errorf("it records %q, not a save", r.Kind)
	}
	seen := map[pair]bool{}
	for _, c := range r.Changes {
		k := pair{c.ReleaseID, c.ArtistID}
		switch {
		case c.ReleaseID == 0 || c.ArtistID == 0 || c.Position < 1 || len(c.Before) == 0:
			return errors.New("it has a credit without an album or an artist, or one that does not follow another")
		case !credits.ProposesRole(c.Role):
			return fmt.Errorf("artist %d on release %d has the role %q, which is never saved", c.ArtistID, c.ReleaseID, c.Role)
		case seen[k]:
			return fmt.Errorf("artist %d on release %d is there twice", c.ArtistID, c.ReleaseID)
		}
		seen[k] = true
	}
	return nil
}
