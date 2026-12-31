package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// change is one row of release_labels with its source, added by a save and removed
// by an undo. What is not an id of ours is for a person to read, but for
// ReleaseGroupID, which a save checks.
type change struct {
	ReleaseID      uint   `json:"release_id"`
	Title          string `json:"title"`
	ReleaseGroupID string `json:"release_group_id"`
	Year           *int   `json:"year"`
	LabelID        uint   `json:"label_id"`
	Name           string `json:"label"`
	// Theirs are the MusicBrainz labels that put ours on the album.
	Theirs []string          `json:"musicbrainz_label_ids"`
	Group  albumlabels.Group `json:"group"`
}

// skip is an album label the source names that is left as it is.
type skip struct {
	ReleaseID uint
	Title     string
	LabelID   uint
	Name      string
	Reason    string
}

func (c change) skip(reason string) skip {
	return skip{ReleaseID: c.ReleaseID, Title: c.Title, LabelID: c.LabelID, Name: c.Name, Reason: reason}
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
	confirmed := map[uint]bool{}
	for _, m := range r.Mapping {
		confirmed[m.LabelID] = len(m.IDs) > 0
	}
	var out []change
	for _, g := range groups {
		for _, m := range r.In(g) {
			if m.Decision != albumlabels.FromFile || !confirmed[m.Label.LabelID] {
				return nil, fmt.Errorf("the MusicBrainz label of label %d, %q, was not confirmed: it is %q. Make the report again with a mapping file that names it", m.Label.LabelID, m.Label.Name, m.Decision)
			}
			out = append(out, change{ReleaseID: m.ReleaseID, Title: m.Title, ReleaseGroupID: m.ReleaseGroupID, Year: m.Year, LabelID: m.Label.LabelID, Name: m.Label.Name, Theirs: m.Evidence.Labels, Group: g})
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
	releases map[uint]storedRelease
	// names are those of the labels, by id.
	names  map[uint]string
	labels map[pair]storedLabel
}

const onlyMusicBrainzSQL = `(SELECT coalesce(bool_and(said.source = '` + catalogm.ConnectionFactSourceMusicBrainz + `'), false)
 FROM release_label_assertions said WHERE said.release_id = rl.release_id AND said.label_id = rl.label_id)`

// loadStored reads the albums and labels named, and every label on those albums.
func loadStored(tx *gorm.DB, releaseIDs, labelIDs []uint) (stored, error) {
	s := stored{releases: map[uint]storedRelease{}, names: map[uint]string{}, labels: map[pair]storedLabel{}}
	var releases []storedRelease
	var labels []struct {
		ID   uint
		Name string
	}
	var rows []storedLabel
	args := map[string]any{"releases": releaseIDs, "labels": labelIDs}
	for _, q := range []struct {
		sql  string
		into any
	}{
		{`SELECT id, title, coalesce(musicbrainz_release_group_id, '') AS mbid FROM releases WHERE id IN @releases`, &releases},
		{`SELECT id, name FROM labels WHERE id IN @labels`, &labels},
		{`SELECT rl.release_id, rl.label_id, rl.catalog_number, ` + onlyMusicBrainzSQL + ` AS ours FROM release_labels rl WHERE rl.release_id IN @releases`, &rows},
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
	for _, l := range rows {
		s.labels[pair{l.ReleaseID, l.LabelID}] = l
	}
	return s, nil
}

// planSave plans each of wanted, or a skip that says why not.
func planSave(wanted []change, now stored) plan {
	p := plan{Kind: mbtool.KindSave}
	for _, c := range wanted {
		if reason := whyNotSaved(c, now); reason != "" {
			p.Skips = append(p.Skips, c.skip(reason))
			continue
		}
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
			reason = "another source than MusicBrainz says so too by now"
		}
		if reason != "" {
			p.Skips = append(p.Skips, c.skip(reason))
			continue
		}
		p.Changes = append(p.Changes, c)
	}
	return p
}

// lockCatalog closes the albums, the labels and what is between them to other
// writers; mbtool closes the artists after it. The order is the one in which the
// site writes: an album or a label before the rows that name it, and the artists
// last.
func lockCatalog(tx *gorm.DB) error {
	if err := tx.Exec(`LOCK TABLE releases, labels, release_labels, release_label_assertions IN SHARE ROW EXCLUSIVE MODE`).Error; err != nil {
		return fmt.Errorf("locking the albums and labels: %w", err)
	}
	return nil
}

const (
	rowsOfPlan = `jsonb_to_recordset(CAST(? AS jsonb)) AS v(release_id bigint, label_id bigint)`

	// insertSQL goes by album and label, so that of several new labels on one album
	// the lowest is stored first.
	insertSQL = `INSERT INTO release_labels (release_id, label_id) SELECT v.release_id, v.label_id FROM ` + rowsOfPlan + ` ORDER BY v.release_id, v.label_id`

	insertSourceSQL = `INSERT INTO release_label_assertions (release_id, label_id, source) SELECT v.release_id, v.label_id, '` + catalogm.ConnectionFactSourceMusicBrainz + `' FROM ` + rowsOfPlan

	// deleteSQL takes the source along, by its foreign key.
	deleteSQL = `DELETE FROM release_labels rl USING ` + rowsOfPlan + `
WHERE rl.release_id = v.release_id AND rl.label_id = v.label_id AND rl.catalog_number IS NULL AND ` + onlyMusicBrainzSQL
)

// Write makes exactly the plan's changes, or returns an error for the caller to
// roll back on. One statement for all rows of a table, so that the triggers on it
// note each page to refresh once.
func (p plan) Write(tx *gorm.DB) error {
	doc, err := json.Marshal(p.Changes)
	if err != nil {
		return err
	}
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
		res := tx.Exec(sql, string(doc))
		if res.Error != nil {
			return fmt.Errorf("writing the album labels: %w", res.Error)
		}
		if res.RowsAffected != int64(len(p.Changes)) {
			return fmt.Errorf("writing the album labels: %d changed, the plan has %d", res.RowsAffected, len(p.Changes))
		}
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
		k := pair{c.ReleaseID, c.LabelID}
		switch {
		case c.ReleaseID == 0 || c.LabelID == 0:
			return errors.New("it has an album label without an album or a label")
		case !slices.Contains(albumlabels.Groups, c.Group):
			return fmt.Errorf("label %d on release %d is of the group %q, which is never saved", c.LabelID, c.ReleaseID, c.Group)
		case seen[k]:
			return fmt.Errorf("label %d on release %d is there twice", c.LabelID, c.ReleaseID)
		}
		seen[k] = true
	}
	return nil
}
