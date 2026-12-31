package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// correction is one stored value that a person found wrong, with the right one.
type correction struct {
	ArtistID uint   `json:"artist_id"`
	Name     string `json:"name"`
	// Field is a link field, or one of city, state and country.
	Field string `json:"field"`
	// Before is what the value was when it was judged, or null for an empty one. A
	// part of a place can have the same After: it was judged too, and stays.
	Before *string `json:"before"`
	After  string  `json:"after"`
	// Part is the list's own grouping, which the output counts by.
	Part string `json:"part"`
}

var placeParts = []string{"city", "state", "country"}

// replacement is what is written together: one link, or every listed part of an
// artist's place, where one alone would leave a place that does not exist.
type replacement struct {
	artistID uint
	name     string
	field    string
	// before and after have the listed columns only.
	before, after values
	// account is whose page a new link is.
	account mbtool.Account
}

func readCorrections(path string) ([]correction, []replacement, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	var list []correction
	if err := mbtool.DecodeStrict(f, &list); err != nil {
		return nil, nil, fmt.Errorf("%s is not a list of corrections: %w", path, err)
	}
	if len(list) == 0 {
		return nil, nil, fmt.Errorf("%s has no corrections", path)
	}
	replacements, err := groupCorrections(list)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return list, replacements, nil
}

func groupCorrections(list []correction) ([]replacement, error) {
	var out []replacement
	names, newLinks := map[uint]string{}, map[mbtool.Account]uint{}
	for i, c := range list {
		fail := func(err error) ([]replacement, error) {
			return nil, fmt.Errorf("entry %d, artist %d, field %q: %w", i+1, c.ArtistID, c.Field, err)
		}
		if err := c.check(); err != nil {
			return fail(err)
		}
		if name, seen := names[c.ArtistID]; seen && name != c.Name {
			return fail(fmt.Errorf("another entry names the artist %q, not %q", name, c.Name))
		}
		names[c.ArtistID] = c.Name

		r := replacement{artistID: c.ArtistID, name: c.Name, field: c.Field}
		if slices.Contains(placeParts, c.Field) {
			r.field = placeField
		} else {
			r.account, _ = fills.PageAccount(c.After)
			if other, twice := newLinks[r.account]; twice && other != c.ArtistID {
				return fail(fmt.Errorf("artist %d would get the same link", other))
			}
			newLinks[r.account] = c.ArtistID
		}
		at := slices.IndexFunc(out, func(o replacement) bool { return o.artistID == r.artistID && o.field == r.field })
		if at < 0 {
			r.before, r.after = values{}, values{}
			out = append(out, r)
			at = len(out) - 1
		}
		if _, twice := out[at].after[c.Field]; twice {
			return fail(errors.New("it is there twice"))
		}
		out[at].before[c.Field], out[at].after[c.Field] = c.Before, &c.After
	}
	for _, r := range out {
		if r.before.same(r.after) {
			return nil, fmt.Errorf("artist %d, %s: every value stays the same", r.artistID, r.field)
		}
	}
	return out, nil
}

// check applies the same checks to a new value as a report's gets.
func (c correction) check() error {
	switch {
	case c.ArtistID == 0 || strings.TrimSpace(c.Name) == "":
		return errors.New("it names no artist")
	case c.After == "" || strings.TrimSpace(c.After) != c.After:
		return fmt.Errorf("the new value %q is empty or has space around it", c.After)
	case c.Before != nil && strings.TrimSpace(*c.Before) == "":
		return errors.New("the value before is blank; write null for an empty one")
	}
	switch c.Field {
	case "city":
		return fills.CheckPlace(fills.Place{City: c.After})
	case "state":
		if code, isName := utils.StateNameToAbbrev(c.After); isName && code != c.After {
			return fmt.Errorf("we store the state %q as %s", c.After, code)
		}
		return fills.CheckPlace(fills.Place{State: c.After})
	case "country":
		iso, _ := geo.CountryToISO(c.After)
		if name, known := geo.CanonicalCountryName(iso); !known {
			return fmt.Errorf("our list of countries does not have %q", c.After)
		} else if name != c.After {
			return fmt.Errorf("we store the country %q as %q", c.After, name)
		}
		return fills.CheckPlace(fills.Place{Country: c.After})
	}
	return fills.CheckPageLink(c.Field, c.After)
}

// planCorrections plans to replace each value that is still the one judged.
func planCorrections(replacements []replacement, now stored) plan {
	p := plan{Kind: mbtool.KindCorrect}
	g := geo.Default()
	// refused is a link that others have, with the index of its skip.
	type refused struct {
		skip   int
		page   mbtool.Account
		others []*storedArtist
	}
	var inUse []refused
	for _, r := range replacements {
		s := skip{ArtistID: r.artistID, Name: r.name, Field: r.field}
		artist, exists := now.byID[r.artistID]
		if !exists {
			s.Reason = skipGone
			p.Skips = append(p.Skips, s)
			continue
		}
		before := artist.columns(r.field)
		after := r.on(before, g)
		switch {
		case artist.Name != r.name:
			s.Reason, s.Detail = skipRenamed, fmt.Sprintf("%q", artist.Name)
		case before.same(after):
			s.Reason = skipSaved
		case !r.stillStored(before):
			s.Reason, s.Detail = skipNotJudged, before.String()
		case r.leavesState(before):
			s.Reason, s.Detail = skipOldState, before.String()
		default:
			if others := now.othersHolding(r.account, r.artistID); len(others) > 0 && r.field != placeField {
				s.Reason, s.Detail = skipInUse, fmt.Sprintf("%s: %s", after, others[0].describe())
				inUse = append(inUse, refused{len(p.Skips), r.account, others})
			}
		}
		if s.Reason != "" {
			p.Skips = append(p.Skips, s)
			continue
		}
		c := change{ArtistID: r.artistID, Name: r.name, Field: r.field, Before: before, After: after}
		for _, other := range now.holdingReplaced(c) {
			c.AlsoHeldBy = append(c.AlsoHeldBy, other.ID)
		}
		p.Changes = append(p.Changes, c)
	}
	for _, r := range inUse {
		if !slices.ContainsFunc(r.others, func(a *storedArtist) bool { return !p.takesFrom(a.ID, r.page) }) {
			p.Skips[r.skip].Detail += "; this plan takes it from there, so run the list again afterwards"
		}
	}
	return p
}

// takesFrom reports whether the plan replaces the artist's link to the page.
func (p plan) takesFrom(artistID uint, page mbtool.Account) bool {
	return slices.ContainsFunc(p.Changes, func(c change) bool {
		replaced, ok := c.replacedPage()
		return c.ArtistID == artistID && ok && replaced == page
	})
}

// leavesState reports whether the country changes while a state is stored
// that the list does not name. It can be one of the old country, and we would go
// on reading a country, and a metro, from it.
func (r replacement) leavesState(stored values) bool {
	country, listed := r.after["country"]
	_, state := r.after["state"]
	return listed && *country != shared.DerefOrEmpty(stored["country"]) && !state && trimmed(stored["state"]) != ""
}

// on gives the field's columns with the new values among the stored ones, and
// for a place the metro that follows from the whole.
func (r replacement) on(stored values, g geo.Geocoder) values {
	out := values{}
	for column, value := range stored {
		out[column] = value
	}
	for column, value := range r.after {
		out[column] = value
	}
	if r.field == placeField {
		p := out.place()
		out["metro"] = shared.DeriveMetro(g, shared.Location{City: p.City, State: p.State, Country: p.Country})
	}
	return out
}

// stillStored reports whether every listed column has the value that was judged.
func (r replacement) stillStored(stored values) bool {
	for column, judged := range r.before {
		value := stored[column]
		if judged == nil {
			if trimmed(value) != "" {
				return false
			}
		} else if value == nil || *value != *judged {
			return false
		}
	}
	return true
}
