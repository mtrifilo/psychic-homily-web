package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/decide"
	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
)

// placeColumns are written together. The metro follows from the other three.
var placeColumns = []string{"city", "state", "country", "metro"}

// columnsOf gives the columns that belong to a field.
func columnsOf(field string) []string {
	if field == placeField {
		return placeColumns
	}
	return []string{field}
}

// values are columns of one artist, with nil for NULL.
type values map[string]*string

// change is one write: the columns of one link field, or of the place, go from
// Before, exactly as stored, to After.
type change struct {
	ArtistID uint   `json:"artist_id"`
	Name     string `json:"name"`
	Field    string `json:"field"`
	Before   values `json:"before"`
	After    values `json:"after"`
	// AlsoHeldBy are other artists that had the replaced link too, so that an undo
	// can tell them from one that has it since.
	AlsoHeldBy []uint `json:"also_held_by,omitempty"`
}

// The reasons for a skip, in the order they are printed.
const (
	skipGone         = "the artist no longer exists"
	skipRenamed      = "the artist has another name now"
	skipID           = "the artist has another MusicBrainz id now, or none"
	skipSharedID     = "another of our artists has the MusicBrainz id too"
	skipContradicted = "what we have now contradicts MusicBrainz, so the artist gets nothing"
	skipSaved        = "it already has this value"
	skipFilled       = "it has another value now"
	skipInUse        = "another of our artists has the link"
	skipNotJudged    = "it no longer has the value that the list gives as the one before"
	skipOldState     = "the list replaces the country, and does not say whether the stored state stays"
	skipRemoved      = "somebody removed a value there by an edit"
	skipChanged      = "it was changed since the save, and stays"
	skipEmpty        = "it is empty now"
)

var skipReasons = []string{skipGone, skipRenamed, skipID, skipSharedID, skipContradicted, skipFilled, skipNotJudged, skipOldState, skipInUse, skipRemoved, skipChanged, skipEmpty, skipSaved}

// skip is a value the source names that is not written.
type skip struct {
	ArtistID uint
	Name     string
	Field    string
	Reason   string
	Detail   string
}

// plan is everything a confirmed run writes, and what it leaves out.
type plan struct {
	Kind string
	// Exclusions is the digest of the --exclude file, so that a plan reviewed with
	// one cannot be written with another. An undo has none.
	Exclusions string
	Changes    []change
	Skips      []skip
}

func (p plan) PlanKind() string      { return p.Kind }
func (p plan) PlanChanges() []change { return p.Changes }

func (p plan) Digest(target string) (string, error) {
	return mbtool.DigestOf(fmt.Sprintf("%s%d-skip%d", p.Kind, len(p.Changes), len(p.Skips)), target, p)
}

// fill is one value to save.
type fill struct {
	field string
	after values
	// account is whose page a link is.
	account mbtool.Account
}

// fillsOf is what is left to save for one artist.
type fillsOf struct {
	artistID   uint
	name, mbid string
	fills      []fill
	// judgedWrong are the fields that a person excluded. There MusicBrainz is
	// wrong, so a value of ours that differs from it says nothing against the id.
	// The website is never one: only an account that we have there can contradict
	// MusicBrainz, and that is not the homepage that was judged.
	judgedWrong []string
	// their is the MusicBrainz artist, as the download has it.
	their *mbdump.Artist
}

// chosen is what of a report may be saved, and what is left out.
type chosen struct {
	artists       []fillsOf
	links, places int
	// placesByRule are left out by the rule for places. birthplaces and apart
	// count them by reason, and both those that have the two.
	placesByRule             []string
	birthplaces, apart, both int
	// excluded are left out by a person.
	excluded []excludedValue
}

type excludedValue struct {
	artistID            uint
	name, field, reason string
}

// choose leaves out the places that rest on a birthplace alone or lie apart from
// where the artist is now, and what a person excluded. The report has no proposal
// for an artist it calls contradicted.
func choose(r *fills.Report, exclusions []exclusion) chosen {
	var c chosen
	g := geo.Default()
	byArtist := map[uint][]exclusion{}
	for _, x := range exclusions {
		byArtist[x.ArtistID] = append(byArtist[x.ArtistID], x)
	}
	for _, e := range r.Artists {
		a := fillsOf{artistID: e.ArtistID, name: e.Name, mbid: e.MusicBrainz.ID}
		reasons := map[string]string{}
		for _, x := range byArtist[e.ArtistID] {
			for _, field := range allFields {
				if x.matches(field) {
					reasons[field] = x.Reason
					if field != fills.Website {
						a.judgedWrong = append(a.judgedWrong, field)
					}
				}
			}
		}
		excluded := func(field string) bool {
			reason, is := reasons[field]
			if is {
				c.excluded = append(c.excluded, excludedValue{e.ArtistID, e.Name, field, reason})
			}
			return is
		}
		for _, l := range e.Links {
			if l.Status != fills.Proposed || excluded(l.Field) {
				continue
			}
			account, _ := mbtool.AccountOf(l.Value)
			a.fills = append(a.fills, fill{field: l.Field, after: values{l.Field: &l.Value}, account: account})
			c.links++
		}
		switch p := e.Place; {
		case p.Status != fills.Proposed:
		case p.Birthplace || p.BeganElsewhere:
			c.placesByRule = append(c.placesByRule, fmt.Sprintf("artist %d %q", e.ArtistID, e.Name))
			if p.Birthplace {
				c.birthplaces++
			}
			if p.BeganElsewhere {
				c.apart++
			}
			if p.Birthplace && p.BeganElsewhere {
				c.both++
			}
		case excluded(placeField):
		default:
			a.fills = append(a.fills, fill{field: placeField, after: placeValues(g, p)})
			c.places++
		}
		if len(a.fills) > 0 {
			c.artists = append(c.artists, a)
		}
	}
	return c
}

// placeValues gives the columns of a place as the artist API writes them: NULL
// for a name that is not known, and the metro that follows from the place.
func placeValues(g geo.Geocoder, p fills.Place) values {
	known := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	return values{"city": known(p.City), "state": known(p.State), "country": known(p.Country),
		"metro": shared.DeriveMetro(g, shared.Location{City: p.City, State: p.State, Country: p.Country})}
}

// blank reports whether every column but the metro is empty.
func (v values) blank() bool {
	for column, value := range v {
		if column != "metro" && value != nil && strings.TrimSpace(*value) != "" {
			return false
		}
	}
	return true
}

// same reports whether both have the same values, the metro aside: a job works
// it out anew from the place.
func (v values) same(other values) bool {
	for column, value := range v {
		theirs := other[column]
		if column != "metro" && ((value == nil) != (theirs == nil) || value != nil && *value != *theirs) {
			return false
		}
	}
	return true
}

func (v values) place() mbtool.Place {
	return mbtool.Place{City: shared.DerefOrEmpty(v["city"]), State: shared.DerefOrEmpty(v["state"]), Country: shared.DerefOrEmpty(v["country"])}
}

func (v values) String() string {
	if _, isPlace := v["city"]; isPlace {
		if metro := v["metro"]; metro != nil && v.blank() {
			return fmt.Sprintf("%q with the metro %q", "", *metro)
		}
		return fmt.Sprintf("%q", v.place().String())
	}
	for _, value := range v {
		return fmt.Sprintf("%q", shared.DerefOrEmpty(value))
	}
	return ""
}

// planSave plans one change for each value, or a skip that says why not. merged
// gives the old ids of each MusicBrainz artist.
func planSave(artists []fillsOf, merged map[string][]string, now stored) plan {
	p := plan{Kind: mbtool.KindSave}
	for _, a := range artists {
		current := now.byID[a.artistID]
		reason, detail := whyNotTheArtist(a, merged[a.mbid], now)
		for _, f := range a.fills {
			s := skip{ArtistID: a.artistID, Name: a.name, Field: f.field, Reason: reason, Detail: detail}
			var before values
			if reason == "" {
				before = current.columns(f.field)
				s.Reason, s.Detail = whyNotTheValue(a, f, before, now)
			}
			if s.Reason != "" {
				p.Skips = append(p.Skips, s)
				continue
			}
			p.Changes = append(p.Changes, change{ArtistID: a.artistID, Name: a.name, Field: f.field, Before: before, After: f.after})
		}
	}
	return p
}

func whyNotTheArtist(a fillsOf, mergedIDs []string, now stored) (reason, detail string) {
	artist, exists := now.byID[a.artistID]
	switch {
	case !exists:
		return skipGone, ""
	case artist.Name != a.name:
		return skipRenamed, fmt.Sprintf("%q", artist.Name)
	case artist.MBID != a.mbid:
		return skipID, artist.MBID
	}
	for _, id := range append([]string{a.mbid}, mergedIDs...) {
		for _, other := range now.holdingID[id] {
			if other.ID != a.artistID {
				return skipSharedID, other.describe()
			}
		}
	}
	for _, c := range decide.Contradictions(artist.Home, artist.Links, a.their) {
		field := c.Kind
		if field == fills.CountryContradiction {
			field = placeField
		}
		if !slices.Contains(a.judgedWrong, field) {
			return skipContradicted, c.Text
		}
	}
	return "", ""
}

func whyNotTheValue(a fillsOf, f fill, before values, now stored) (reason, detail string) {
	switch {
	case before.same(f.after):
		return skipSaved, ""
	case !before.blank():
		return skipFilled, before.String()
	// Anybody can edit MusicBrainz, so a value that an editor of ours took away
	// may be the one that is still there.
	case slices.ContainsFunc(columnsOf(f.field), func(column string) bool { return now.removed[columnOf{a.artistID, column}] }):
		return skipRemoved, ""
	case f.field == placeField:
		return "", ""
	}
	if others := now.othersHolding(f.account, a.artistID); len(others) > 0 {
		return skipInUse, fmt.Sprintf("%s: %s", f.after, others[0].describe())
	}
	return "", ""
}

// planUndo plans to put back what each saved change replaced, where the artist
// still has exactly what was saved.
func planUndo(saved []change, now stored) plan {
	p := plan{Kind: mbtool.KindUndo}
	for _, c := range saved {
		artist, exists := now.byID[c.ArtistID]
		var before values
		if exists {
			before = artist.columns(c.Field)
		}
		s := skip{ArtistID: c.ArtistID, Name: c.Name, Field: c.Field}
		switch {
		case exists && before.same(c.After):
			held := slices.DeleteFunc(now.holdingReplaced(c), func(a *storedArtist) bool { return slices.Contains(c.AlsoHeldBy, a.ID) })
			if len(held) > 0 {
				s.Reason, s.Detail = skipInUse, fmt.Sprintf("%s: %s", c.Before, held[0].describe())
				break
			}
			p.Changes = append(p.Changes, change{ArtistID: c.ArtistID, Name: artist.Name, Field: c.Field, Before: before, After: c.Before})
			continue
		case !exists:
			s.Reason = skipGone
			if held := now.holdingLink(c); len(held) > 0 {
				s.Detail = fmt.Sprintf("%s has %s now and keeps it", held[0].describe(), c.After)
			}
		case before.blank():
			s.Reason = skipEmpty
		default:
			s.Reason, s.Detail = skipChanged, before.String()
		}
		p.Skips = append(p.Skips, s)
	}
	return p
}

// checkSaved refuses a record that this command cannot have written.
func checkSaved(r mbtool.Record[change]) error {
	type key struct {
		artist uint
		field  string
	}
	seen := map[key]bool{}
	for _, c := range r.Changes {
		if c.ArtistID == 0 || c.Field != placeField && !slices.Contains(fills.LinkFields, c.Field) {
			return fmt.Errorf("artist %d, field %q: no such artist or field", c.ArtistID, c.Field)
		}
		for _, v := range []values{c.Before, c.After} {
			if len(v) != len(columnsOf(c.Field)) {
				return fmt.Errorf("artist %d, field %s: it has other columns", c.ArtistID, c.Field)
			}
			for _, column := range columnsOf(c.Field) {
				if _, ok := v[column]; !ok {
					return fmt.Errorf("artist %d, field %s: it lacks the column %s", c.ArtistID, c.Field, column)
				}
			}
		}
		if c.After.blank() || r.Kind == mbtool.KindSave && !c.Before.blank() || c.Before.same(c.After) {
			return fmt.Errorf("artist %d, field %s: a %s does not make such a change", c.ArtistID, c.Field, r.Kind)
		}
		k := key{c.ArtistID, c.Field}
		if seen[k] {
			return fmt.Errorf("artist %d, field %s is there twice", c.ArtistID, c.Field)
		}
		seen[k] = true
	}
	return nil
}

// writtenColumns are all columns this command can write, besides updated_at.
var writtenColumns = slices.Concat(fills.LinkFields, placeColumns)

// writeSQL gives each artist the values in after, where the ones in before are
// still stored. A column that they do not name keeps its value and is not
// compared.
var writeSQL = func() string {
	var set, unchanged []string
	for _, column := range writtenColumns {
		set = append(set, fmt.Sprintf(`%[1]s = CASE WHEN v."after" -> '%[1]s' IS NULL THEN a.%[1]s ELSE v."after" ->> '%[1]s' END`, column))
		unchanged = append(unchanged, fmt.Sprintf(`(v."before" -> '%[1]s' IS NULL OR a.%[1]s IS NOT DISTINCT FROM v."before" ->> '%[1]s')`, column))
	}
	return `
UPDATE artists a SET updated_at = @now, ` + strings.Join(set, ", ") + `
FROM jsonb_to_recordset(CAST(@rows AS jsonb)) AS v(artist_id bigint, "before" jsonb, "after" jsonb)
WHERE a.id = v.artist_id AND ` + strings.Join(unchanged, " AND ")
}()

// Write moves updated_at, as an edit through the API does: the artist's page
// shows the links and the place, and that column is the sitemap's lastmod.
func (p plan) Write(tx *gorm.DB) error {
	type row struct {
		ArtistID uint   `json:"artist_id"`
		Before   values `json:"before"`
		After    values `json:"after"`
	}
	byArtist := map[uint]*row{}
	var rows []*row
	for _, c := range p.Changes {
		if p.Kind == mbtool.KindSave && !c.Before.blank() {
			return fmt.Errorf("artist %d, field %s has a value, and a save fills only what is empty", c.ArtistID, c.Field)
		}
		r := byArtist[c.ArtistID]
		if r == nil {
			r = &row{ArtistID: c.ArtistID, Before: values{}, After: values{}}
			byArtist[c.ArtistID] = r
			rows = append(rows, r)
		}
		for _, column := range columnsOf(c.Field) {
			r.Before[column], r.After[column] = c.Before[column], c.After[column]
		}
	}
	doc, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	res := tx.Exec(writeSQL, map[string]any{"rows": string(doc), "now": time.Now().UTC()})
	if res.Error != nil {
		return fmt.Errorf("writing the values: %w", res.Error)
	}
	if res.RowsAffected != int64(len(rows)) {
		return fmt.Errorf("writing the values: %d artists changed, the plan has %d", res.RowsAffected, len(rows))
	}
	return nil
}
