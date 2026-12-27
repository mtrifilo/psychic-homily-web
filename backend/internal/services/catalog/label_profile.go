package catalog

import (
	"cmp"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/lib/pq"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/utils"
)

// labelSoundSQL lists the genre tags at least a minimum of roster artists
// carry, most artists first. It answers nothing for a label with a genre tag of
// its own, whose tags the page prints instead. Placeholders: label id, genre
// category, label id, genre category, minimum artists, limit.
const labelSoundSQL = `
	SELECT t.id AS tag_id, t.name, t.slug, COUNT(DISTINCT al.artist_id) AS artist_count
	` + labelRosterFromSQL + `
	JOIN entity_tags et ON et.entity_type = '` + catalogm.TagEntityArtist + `' AND et.entity_id = al.artist_id
	JOIN tags t ON t.id = et.tag_id
	` + labelRosterWhereSQL + `
	  AND t.category = ?
	  AND NOT EXISTS (
		SELECT 1 FROM entity_tags own
		JOIN tags own_tag ON own_tag.id = own.tag_id
		WHERE own.entity_type = '` + catalogm.TagEntityLabel + `' AND own.entity_id = ? AND own_tag.category = ?
	  )
	GROUP BY t.id, t.name, t.slug
	HAVING COUNT(DISTINCT al.artist_id) >= ?
	ORDER BY artist_count DESC, t.name ASC, t.id ASC
	LIMIT ?`

// labelMatesSQL lists the other labels whose roster shares artists with this
// one, artist_labels on both sides, with the shared count, the shared artists'
// names A to Z, and the number of mates before the limit. The label itself is
// never its own mate. (artist_id, label_id) is unique, so each name appears
// once. Placeholders: names per mate, label id, minimum shared, limit.
const labelMatesSQL = `
	SELECT other_label.id, COALESCE(other_label.slug, '') AS slug, other_label.name,
	       COUNT(*) AS shared_artist_count,
	       (ARRAY_AGG(artists.name ORDER BY LOWER(artists.name), artists.id))[1:?] AS shared_artist_names,
	       COUNT(*) OVER () AS total
	` + labelRosterFromSQL + `
	JOIN artist_labels mate ON mate.artist_id = al.artist_id
	JOIN labels other_label ON other_label.id = mate.label_id
	` + labelRosterWhereSQL + `
	  AND mate.label_id <> al.label_id
	GROUP BY other_label.id, other_label.slug, other_label.name
	HAVING COUNT(*) >= ?
	ORDER BY shared_artist_count DESC, other_label.name ASC, other_label.id ASC
	LIMIT ?`

type labelMateRow struct {
	ID                uint           `gorm:"column:id"`
	Slug              string         `gorm:"column:slug"`
	Name              string         `gorm:"column:name"`
	SharedArtistCount int            `gorm:"column:shared_artist_count"`
	SharedArtistNames pq.StringArray `gorm:"column:shared_artist_names;type:text[]"`
	Total             int            `gorm:"column:total"`
}

// labelRosterPlacesSQL reads every roster artist's stored metro and home
// place in one statement. Placeholder: label id.
const labelRosterPlacesSQL = `
	SELECT artists.id, artists.metro, artists.city, artists.state, artists.country
	` + labelRosterFromSQL + `
	` + labelRosterWhereSQL

type labelRosterPlaceRow struct {
	ID      uint    `gorm:"column:id"`
	Metro   *string `gorm:"column:metro"`
	City    *string `gorm:"column:city"`
	State   *string `gorm:"column:state"`
	Country *string `gorm:"column:country"`
}

// GetLabelProfile implements contracts.LabelProfileReader.
//
// The statement count does not grow with the roster: one each for the sound
// tags, the roster's places, the stations and the label mates, then at most one
// scene lookup for each city considered for BasedIn, which stops at its cap.
func (s *LabelService) GetLabelProfile(labelID uint) (*contracts.LabelProfile, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if err := s.requireLabel(labelID); err != nil {
		return nil, err
	}

	sound := []contracts.LabelSoundTag{}
	if err := s.db.Raw(labelSoundSQL, labelID, catalogm.TagCategoryGenre, labelID, catalogm.TagCategoryGenre,
		contracts.LabelProfileMinArtistsPerTag, contracts.LabelProfileMaxSound,
	).Scan(&sound).Error; err != nil {
		return nil, fmt.Errorf("failed to read roster genre tags: %w", err)
	}
	basedIn, err := s.labelBasedIn(labelID)
	if err != nil {
		return nil, err
	}
	heardOn, err := heardOnStations(s.db, labelPlaysScope(labelID),
		contracts.LabelProfileMinPlaysPerStation, contracts.LabelProfileMaxHeardOn)
	if err != nil {
		return nil, err
	}
	mates, mateTotal, err := s.labelMates(labelID)
	if err != nil {
		return nil, err
	}

	return &contracts.LabelProfile{
		Sound: sound, BasedIn: basedIn, HeardOn: heardOn, LabelMates: mates, LabelMateTotal: mateTotal,
	}, nil
}

// labelMates returns the labels sharing artists with this one, at most the cap,
// and how many there are in all.
func (s *LabelService) labelMates(labelID uint) ([]contracts.LabelMate, int, error) {
	var rows []labelMateRow
	if err := s.db.Raw(labelMatesSQL, contracts.LabelProfileSharedArtistNames, labelID,
		contracts.LabelProfileMinSharedArtists, contracts.LabelProfileMaxLabelMates,
	).Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to read label mates: %w", err)
	}
	mates := make([]contracts.LabelMate, len(rows))
	total := 0
	for i, r := range rows {
		mates[i] = contracts.LabelMate{
			ID: r.ID, Slug: r.Slug, Name: r.Name,
			SharedArtistCount: r.SharedArtistCount, SharedArtistNames: r.SharedArtistNames,
		}
		total = r.Total
	}
	return mates, total, nil
}

// labelCity is one home city of the roster with its artist count: a US metro,
// named for its principal city, or a stored city outside every metro.
type labelCity struct {
	// cbsa is the metro's code, empty for a stored city.
	cbsa string
	// name is the city to print, state its US state code, empty when the city
	// is outside the US or its state is not known.
	name  string
	state string
	// country is a storedCountry key, empty when no row names one.
	country string
	artists int
}

// nameOnly reports whether the city is known by little more than its name: it
// has no state, and its country is the US or blank. It may be the same place as
// a scene city with that name, and nothing stored settles which.
func (c labelCity) nameOnly() bool {
	return c.state == "" && (c.country == "" || c.country == "US")
}

// placeKey is the form two spellings of one place name share. A name in a
// script the geocoder does not fold keeps its own lowercased text.
func placeKey(name string) string {
	if key := geo.FoldPlaceName(name); key != "" {
		return key
	}
	return strings.ToLower(strings.TrimSpace(name))
}

// storedCountry keys the country column alone: an ISO code, the placeKey of a
// country the geocoder does not know, or empty for a blank one.
func storedCountry(country string) string {
	if iso, ok := geo.CountryToISO(country); ok {
		return iso
	}
	return placeKey(country)
}

// stateCountry is the country a state value points to: the US for a state code,
// a country for a province code or for a country's own name or code ("England",
// "GB"), or empty. Codes collide, so a short one is a hint and not a fact.
func stateCountry(state string) string {
	if iso := geo.ResolveCountryISO(state, ""); iso != "" {
		return iso
	}
	iso, _ := geo.CountryToISO(state)
	return iso
}

// labelPlace is one roster artist's stored home, normalised. country is empty
// until something names it.
type labelPlace struct {
	city, state, country string
}

// newLabelPlace normalises a row. A spelled-out US state becomes its code. A
// blank country is read from the state where the state names it in full, or where
// the geocoder finds the city there: "Berlin", "DE" is not in Delaware.
func newLabelPlace(g geo.Geocoder, r labelRosterPlaceRow) labelPlace {
	p := labelPlace{
		city:    strings.TrimSpace(derefString(r.City)),
		state:   strings.TrimSpace(derefString(r.State)),
		country: storedCountry(derefString(r.Country)),
	}
	if p.country == "" || p.country == "US" {
		if code, ok := utils.StateNameToAbbrev(p.state); ok {
			p.state = code
		}
	}
	if p.country == "" && p.state != "" {
		iso := stateCountry(p.state)
		if _, found := g.Resolve(p.city, p.state, iso); iso != "" && (found || len(p.state) > 2) {
			p.country = iso
		}
	}
	return p
}

// labelCities counts the roster's home cities, in no order.
//
// An artist's metro is artists.metro. Where that is NULL, or a code the dataset
// does not hold, geo.MetroPointer places the normalised row, so an artist the
// metro backfill has not reached yet still counts. The scene roster matches a
// NULL metro by two-letter state alone, so a spelled-out state or an unknown
// code can count here and be missing there. MetroPointer places a bare US city
// name only when the name is one place; this never guesses further.
//
// An artist with no metro counts toward the stored city. Such a row with no
// country takes the country the roster's other rows with that city name agree
// on, metro rows included. When they name none, or more than one, only its own
// state can still name one. An artist with no city counts toward none.
func labelCities(g geo.Geocoder, rows []labelRosterPlaceRow) []labelCity {
	metros := map[string]int{}
	outside := []labelPlace{}
	countries := map[string]map[string]bool{}
	for _, r := range rows {
		p := newLabelPlace(g, r)
		if p.country != "" {
			key := placeKey(p.city)
			if countries[key] == nil {
				countries[key] = map[string]bool{}
			}
			countries[key][p.country] = true
		}
		cbsa := strings.TrimSpace(derefString(r.Metro))
		if _, ok := geo.MetroPrincipalByCBSA(cbsa); !ok {
			if m := geo.MetroPointer(g, p.city, p.state, derefString(r.Country)); m != nil {
				cbsa = *m
			}
		}
		if _, ok := geo.MetroPrincipalByCBSA(cbsa); ok {
			metros[cbsa]++
		} else if p.city != "" {
			outside = append(outside, p)
		}
	}

	cities := make([]labelCity, 0, len(metros))
	for cbsa, n := range metros {
		principal, _ := geo.MetroPrincipalByCBSA(cbsa)
		cities = append(cities, labelCity{
			cbsa: cbsa, name: principal.City, state: principal.State, country: "US", artists: n,
		})
	}

	// The state is part of a city's key only in the US, where it separates
	// places with one name; elsewhere it is stored too unevenly to split on.
	spellings := map[labelPlace]map[string]int{}
	for _, p := range outside {
		key := labelPlace{city: placeKey(p.city), country: p.country}
		if key.country == "" {
			if named := countries[key.city]; len(named) == 1 {
				for only := range named {
					key.country = only
				}
			} else {
				key.country = stateCountry(p.state)
			}
		}
		if key.country == "US" && geo.IsUSStateCode(p.state) {
			key.state = strings.ToUpper(p.state)
		}
		if spellings[key] == nil {
			spellings[key] = map[string]int{}
		}
		spellings[key][p.city]++
	}
	for key, stored := range spellings {
		name, artists := mostStoredSpelling(stored)
		cities = append(cities, labelCity{name: name, state: key.state, country: key.country, artists: artists})
	}
	return cities
}

// mostStoredSpelling returns the spelling most rows store, the first A to Z on
// a tie, and the number of rows in all.
func mostStoredSpelling(stored map[string]int) (name string, rows int) {
	for spelling, n := range stored {
		rows += n
		if name == "" || n > stored[name] || (n == stored[name] && spelling < name) {
			name = spelling
		}
	}
	return name, rows
}

// compareLabelCities orders cities by artists, most first. The keys after the
// count make the order total. A nameOnly city follows a fuller one that ties
// with it, so the fuller one keeps the name.
func compareLabelCities(a, b labelCity) int {
	nameOnly := func(c labelCity) int {
		if c.nameOnly() {
			return 1
		}
		return 0
	}
	return cmp.Or(
		cmp.Compare(b.artists, a.artists),
		cmp.Compare(placeKey(a.name), placeKey(b.name)),
		cmp.Compare(nameOnly(a), nameOnly(b)),
		cmp.Compare(a.state, b.state),
		cmp.Compare(a.country, b.country),
		cmp.Compare(a.cbsa, b.cbsa),
	)
}

// labelListing is one city of the list with the scene page it links to, nil for
// none.
type labelListing struct {
	city labelCity
	link *contracts.SceneLinkResponse
}

// listLabelCities picks the cities to list from candidates in compareLabelCities
// order, at most the cap.
//
// The page tells cities with one name apart by state, so two of them are listed
// only when their states differ; of two that would print the same, the one with
// more artists is listed. A nameOnly city may be the same place as any city with
// its name, so it is never listed beside one. It keeps out a plain city with its
// name, and gives way to a scene city, unless that city would then miss the cap.
//
// linkOf answers false when it cannot tell whether a city has a scene page,
// which ends the list.
func listLabelCities(candidates []labelCity, linkOf func(labelCity) (*contracts.SceneLinkResponse, bool)) []labelListing {
	listed := []labelListing{}
	for _, c := range candidates {
		if len(listed) == contracts.LabelProfileMaxBasedIn {
			break
		}
		sameName := func(l labelListing) bool { return placeKey(l.city.name) == placeKey(c.name) }
		if slices.ContainsFunc(listed, func(l labelListing) bool {
			return sameName(l) && (c.nameOnly() || (!l.city.nameOnly() && l.city.state == c.state))
		}) {
			continue
		}
		link, ok := linkOf(c)
		if !ok {
			break
		}
		if link != nil && slices.ContainsFunc(listed, func(l labelListing) bool { return l.link != nil && l.link.Slug == link.Slug }) {
			continue
		}
		if i := slices.IndexFunc(listed, func(l labelListing) bool { return sameName(l) && l.city.nameOnly() }); i >= 0 {
			if link == nil {
				continue
			}
			// The nameOnly city also kept out any plain city with its name, so
			// the list without it is picked afresh.
			nameOnly := listed[i].city
			without := listLabelCities(slices.DeleteFunc(slices.Clone(candidates), func(o labelCity) bool { return o == nameOnly }), linkOf)
			if slices.ContainsFunc(without, func(l labelListing) bool { return l.city == c }) {
				return without
			}
			continue
		}
		listed = append(listed, labelListing{city: c, link: link})
	}
	return listed
}

// labelBasedIn returns the roster's home cities that clear the floor, as
// listLabelCities picks them. A metro or a US city whose scene serves a page
// carries its slug; every other city carries none, and the page prints it as
// text.
//
// A metro's count is always metro-wide. A city whose rooms have no metro stored
// serves a page scoped to that city alone, so until those rooms are backfilled
// the count can include suburb artists its scene roster leaves out.
//
// A failed scene lookup is logged and ends the list with the cities found so
// far: whether that city links is not known, and a struggling database is not
// asked again for the rest.
func (s *LabelService) labelBasedIn(labelID uint) ([]contracts.LabelBasedInCity, error) {
	var rows []labelRosterPlaceRow
	if err := s.db.Raw(labelRosterPlacesSQL, labelID).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read roster places: %w", err)
	}

	g := geo.Default()
	candidates := slices.DeleteFunc(labelCities(g, rows), func(c labelCity) bool {
		return c.artists < contracts.LabelProfileMinArtistsPerCity
	})
	slices.SortFunc(candidates, compareLabelCities)

	links := map[labelCity]*contracts.SceneLinkResponse{}
	failed := false
	listed := listLabelCities(candidates, func(c labelCity) (*contracts.SceneLinkResponse, bool) {
		if link, known := links[c]; known || failed {
			return link, known
		}
		// Answers nil without a query for a city with no US state.
		link, err := servedSceneLink(s.db, g, sceneLinkPlace{City: c.name, State: c.state})
		if err != nil {
			slog.Warn("label_profile_scene_lookup_failed", "label_id", labelID, "city", c.name, "state", c.state, "error", err)
			failed = true
			return nil, false
		}
		links[c] = link
		return link, true
	})

	names := map[string]int{}
	for _, l := range listed {
		names[placeKey(l.city.name)]++
	}
	out := make([]contracts.LabelBasedInCity, len(listed))
	for i, l := range listed {
		out[i] = contracts.LabelBasedInCity{
			City: l.city.name, State: l.city.state,
			SharesName: names[placeKey(l.city.name)] > 1, ArtistCount: l.city.artists,
		}
		if l.link != nil {
			out[i].Slug, out[i].City, out[i].State = l.link.Slug, l.link.City, l.link.State
		}
	}
	return out, nil
}
