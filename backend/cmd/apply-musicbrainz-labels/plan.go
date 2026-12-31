package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// change is one row of release_labels with its source, added by a save and removed
// by an undo. A save checks the names, ReleaseGroupID and Artists, and an undo only
// the ids of the album and the label. The rest is for a person to read.
//
// It is the form of the record files too, and an undo refuses a file with a field
// that is not here. A field can be added, but not renamed or removed, also not one of
// albumlabels.CreditedArtist.
type change struct {
	ReleaseID      uint   `json:"release_id"`
	Title          string `json:"title"`
	ReleaseGroupID string `json:"release_group_id"`
	Year           *int   `json:"year"`
	// Artists are those the album had when the label was found missing, and ArtistNames
	// their names.
	Artists     []albumlabels.CreditedArtist `json:"artists"`
	ArtistNames []string                     `json:"artist_names"`
	LabelID     uint                         `json:"label_id"`
	Name        string                       `json:"label"`
	// Theirs are the MusicBrainz labels that put ours on the album.
	Theirs []string          `json:"musicbrainz_label_ids"`
	Group  albumlabels.Group `json:"group"`
	// LabelRoundup is whether the save puts the album in the weekly roundup of the
	// label's followers.
	LabelRoundup bool `json:"label_roundup,omitempty"`
}

// skip is an album label the source names that is left as it is.
type skip struct {
	change
	Reason string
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

// chosen gives the album labels of the groups, by album and then by label. It
// refuses a label whose MusicBrainz labels no mapping file named.
func chosen(r *albumlabels.Report, groups []albumlabels.Group) ([]change, error) {
	var out []change
	for _, g := range groups {
		for _, m := range r.In(g) {
			if m.Decision != albumlabels.FromFile {
				return nil, fmt.Errorf("the MusicBrainz label of label %d, %q, was not confirmed: it is %q. Make the report again with a mapping file that names it", m.Label.LabelID, m.Label.Name, m.Decision)
			}
			out = append(out, change{ReleaseID: m.ReleaseID, Title: m.Title, ReleaseGroupID: m.ReleaseGroupID, Year: m.Year, Artists: m.CreditedHere, ArtistNames: m.Artists, LabelID: m.Label.LabelID, Name: m.Label.Name, Theirs: m.Evidence.Labels, Group: g})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the report has nothing in the groups to save")
	}
	slices.SortFunc(out, func(a, b change) int {
		return cmp.Or(cmp.Compare(a.ReleaseID, b.ReleaseID), cmp.Compare(a.LabelID, b.LabelID))
	})
	return out, nil
}

type storedRelease struct {
	ID    uint
	Title string
	MBID  string `gorm:"column:mbid"`
	// ReleaseDate is a whole day, or nil when only the year is known, or nothing.
	ReleaseDate *string
}

type pair struct{ ReleaseID, LabelID uint }

type storedLabel struct {
	ReleaseID, LabelID uint
	CatalogNumber      *string
	// Ours is set when MusicBrainz is its only source.
	Ours bool
}

// stored is what a plan is checked against.
type stored struct {
	// at decides which albums are new.
	at       time.Time
	releases map[uint]storedRelease
	// names are those of the labels, by id.
	names map[uint]string
	// artists are those of each album.
	artists map[uint][]albumlabels.CreditedArtist
	labels  map[pair]storedLabel
	// accrued are the album labels that a roundup of followed labels has or had.
	accrued map[pair]bool
}

// loadStored reads the albums and labels that changes name, and every label on
// those albums.
func loadStored(tx *gorm.DB, changes []change) (stored, error) {
	s := stored{at: time.Now(), accrued: map[pair]bool{}, releases: map[uint]storedRelease{}, names: map[uint]string{}, artists: map[uint][]albumlabels.CreditedArtist{}, labels: map[pair]storedLabel{}}
	var releases []storedRelease
	var labels []struct {
		ID   uint
		Name string
	}
	var credits []struct {
		ReleaseID, ArtistID uint
		MBID                string `gorm:"column:mbid"`
	}
	var rows []storedLabel
	var accrued []pair
	var releaseIDs, labelIDs []uint
	for _, c := range changes {
		releaseIDs, labelIDs = append(releaseIDs, c.ReleaseID), append(labelIDs, c.LabelID)
	}
	args := map[string]any{"releases": releaseIDs, "labels": labelIDs}
	for _, q := range []struct {
		sql  string
		into any
	}{
		{`SELECT id, title, coalesce(musicbrainz_release_group_id, '') AS mbid, to_char(release_date, 'YYYY-MM-DD') AS release_date FROM releases WHERE id IN @releases`, &releases},
		{`SELECT id, name FROM labels WHERE id IN @labels`, &labels},
		{`SELECT DISTINCT ar.release_id, ar.artist_id, coalesce(a.musicbrainz_artist_id, '') AS mbid FROM artist_releases ar JOIN artists a ON a.id = ar.artist_id
WHERE ar.release_id IN @releases ORDER BY ar.release_id, ar.artist_id`, &credits},
		{`SELECT rl.release_id, rl.label_id, rl.catalog_number, ` + mbtool.OnlyMusicBrainzSQL + ` AS ours FROM release_labels rl WHERE rl.release_id IN @releases`, &rows},
		{`SELECT release_id, label_id FROM label_release_alert_batch WHERE release_id IN @releases`, &accrued},
	} {
		if err := tx.Raw(q.sql, args).Scan(q.into).Error; err != nil {
			return stored{}, fmt.Errorf("reading albums and labels: %w", err)
		}
	}
	for _, r := range releases {
		r.MBID = mbdump.IDKey(r.MBID)
		s.releases[r.ID] = r
	}
	for _, l := range labels {
		s.names[l.ID] = l.Name
	}
	for _, c := range credits {
		s.artists[c.ReleaseID] = append(s.artists[c.ReleaseID], albumlabels.CreditedArtist{ArtistID: c.ArtistID, MBID: mbdump.IDKey(c.MBID)})
	}
	for _, l := range rows {
		s.labels[pair{l.ReleaseID, l.LabelID}] = l
	}
	for _, p := range accrued {
		s.accrued[p] = true
	}
	return s, nil
}

// planSave plans each of wanted, or a skip that says why not.
func planSave(wanted []change, now stored) plan {
	p := plan{Kind: mbtool.KindSave}
	for _, c := range wanted {
		if reason := whyNotSaved(c, now); reason != "" {
			p.Skips = append(p.Skips, skip{c, reason})
			continue
		}
		// An album label is news once, ever.
		c.LabelRoundup = !now.accrued[pair{c.ReleaseID, c.LabelID}] && catalog.LabelIsNews(now.releases[c.ReleaseID].ReleaseDate, now.at)
		p.Changes = append(p.Changes, c)
	}
	return p
}

func whyNotSaved(c change, now stored) string {
	release, exists := now.releases[c.ReleaseID]
	name, labelExists := now.names[c.LabelID]
	_, has := now.labels[pair{c.ReleaseID, c.LabelID}]
	switch {
	case !exists:
		return "the album no longer exists"
	case !labelExists:
		return "the label no longer exists"
	case has:
		return "the album has the label by now"
	case release.Title != c.Title:
		return fmt.Sprintf("the album is now named %q", release.Title)
	case release.MBID != c.ReleaseGroupID:
		return fmt.Sprintf("the album now has the MusicBrainz id %q", release.MBID)
	case name != c.Name:
		return fmt.Sprintf("the label is now named %q", name)
	}
	// An artist who was added since takes nothing away from what the others say.
	for _, a := range c.Artists {
		at := slices.IndexFunc(now.artists[c.ReleaseID], func(has albumlabels.CreditedArtist) bool { return has.ArtistID == a.ArtistID })
		switch {
		case at < 0:
			return fmt.Sprintf("the album no longer has artist %d", a.ArtistID)
		case now.artists[c.ReleaseID][at] != a:
			return fmt.Sprintf("artist %d of the album now has the MusicBrainz id %q", a.ArtistID, now.artists[c.ReleaseID][at].MBID)
		}
	}
	return ""
}

// planUndo plans to remove each saved album label that is still as it was saved.
func planUndo(saved []change, now stored) plan {
	p := plan{Kind: mbtool.KindUndo}
	for _, c := range saved {
		release, exists := now.releases[c.ReleaseID]
		// A person approves the names as they are now.
		if exists {
			c.Title = release.Title
		}
		if name, has := now.names[c.LabelID]; has {
			c.Name = name
		}
		l, has := now.labels[pair{c.ReleaseID, c.LabelID}]
		reason := ""
		switch {
		case !exists:
			reason = "the album no longer exists"
		case !has:
			reason = "the album does not have the label now"
		case l.CatalogNumber != nil:
			reason = fmt.Sprintf("the album label got the catalog number %q since", *l.CatalogNumber)
		case !l.Ours:
			reason = "MusicBrainz is not its only source by now; the label and all its sources stay"
		}
		if reason != "" {
			p.Skips = append(p.Skips, skip{c, reason})
			continue
		}
		p.Changes = append(p.Changes, c)
	}
	return p
}

const (
	rowsOfPlan = `jsonb_to_recordset(CAST(? AS jsonb)) AS v(release_id bigint, label_id bigint)`

	// insertSQL goes by album and label, so that of several new labels on one album
	// the lowest is stored first.
	insertSQL = `INSERT INTO release_labels (release_id, label_id) SELECT v.release_id, v.label_id FROM ` + rowsOfPlan + ` ORDER BY v.release_id, v.label_id`

	insertSourceSQL = `INSERT INTO release_label_assertions (release_id, label_id, source) SELECT v.release_id, v.label_id, '` + catalogm.ConnectionFactSourceMusicBrainz + `' FROM ` + rowsOfPlan

	// deleteSQL takes the source along, by its foreign key.
	deleteSQL = `DELETE FROM release_labels rl USING ` + rowsOfPlan + `
WHERE rl.release_id = v.release_id AND rl.label_id = v.label_id AND rl.catalog_number IS NULL AND ` + mbtool.OnlyMusicBrainzSQL

	// deleteNewsSQL takes the removed labels out of the roundup that was not sent. A
	// row that was sent stays, or the label would be news a second time when it comes
	// back; a sent roundup leaves out an album that is off the label.
	deleteNewsSQL = `DELETE FROM label_release_alert_batch b USING ` + rowsOfPlan + `
WHERE b.release_id = v.release_id AND b.label_id = v.label_id AND b.dispatched_at IS NULL`
)

// Write makes exactly the plan's changes, or returns an error for the caller to
// roll back on. One statement for all rows of a table, so that the triggers on it
// note each page to refresh once.
func (p plan) Write(tx *gorm.DB) error {
	var statements []string
	switch p.Kind {
	case mbtool.KindSave:
		statements = []string{insertSQL, insertSourceSQL}
	case mbtool.KindUndo:
		statements = []string{deleteSQL}
	default:
		return fmt.Errorf("no such plan: %q", p.Kind)
	}
	for _, sql := range statements {
		if err := mbtool.ExecOnAll(tx, p.Changes, sql); err != nil {
			return fmt.Errorf("writing the album labels: %w", err)
		}
	}
	if p.Kind == mbtool.KindUndo {
		doc, err := json.Marshal(p.Changes)
		if err != nil {
			return err
		}
		if err := tx.Exec(deleteNewsSQL, string(doc)).Error; err != nil {
			return fmt.Errorf("taking the album labels out of the roundup: %w", err)
		}
		return nil
	}
	if err := catalog.AccrueLabelReleases(tx, p.news(), time.Now()); err != nil {
		return fmt.Errorf("putting the album labels in the roundup: %w", err)
	}
	return nil
}

// news are the album labels that a save puts in the roundup of followed labels.
func (p plan) news() []catalogm.ReleaseLabel {
	var out []catalogm.ReleaseLabel
	for _, c := range p.Changes {
		if c.LabelRoundup {
			out = append(out, catalogm.ReleaseLabel{ReleaseID: c.ReleaseID, LabelID: c.LabelID})
		}
	}
	return out
}

// checkSaved refuses a record that this command cannot have written. It leaves the
// groups alone: a save stays undoable when the report has other groups later.
func checkSaved(r mbtool.Record[change]) error {
	if r.Kind != mbtool.KindSave {
		return fmt.Errorf("it records %q, not a save", r.Kind)
	}
	seen := map[pair]bool{}
	for _, c := range r.Changes {
		k := pair{c.ReleaseID, c.LabelID}
		switch {
		case c.ReleaseID == 0 || c.LabelID == 0:
			return errors.New("it has an album label without an album or a label")
		case seen[k]:
			return fmt.Errorf("label %d on release %d is there twice", c.LabelID, c.ReleaseID)
		}
		seen[k] = true
	}
	return nil
}
