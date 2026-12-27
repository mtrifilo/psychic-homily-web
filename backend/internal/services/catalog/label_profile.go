package catalog

import (
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"

	"github.com/lib/pq"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/geo"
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

// sceneRoomKeysSQL answers which of the given metros, and which of the given
// scene slugs, have enough verified rooms to publish a scene page, as one list
// of keys: a CBSA code is digits and a scene slug ends in a state, so the two
// never collide.
//
// It reads both because publishedSceneGroup does: a metro's page is published by
// the rooms carrying its CBSA or, where those rooms have no metro stored, by the
// rooms under its principal city's slug. It must stay a superset of what
// servedSceneLink serves, which decides. Placeholders: metros, minimum rooms,
// slugs, minimum rooms.
const sceneRoomKeysSQL = `
	SELECT metro AS key FROM venues
	WHERE verified = true AND metro IN ?
	GROUP BY metro
	HAVING COUNT(*) >= ?
	UNION ALL
	SELECT ` + sceneSlugExprSQL + ` AS key FROM venues
	WHERE verified = true AND ` + sceneSlugExprSQL + ` IN ?
	GROUP BY ` + sceneSlugExprSQL + `
	HAVING COUNT(*) >= ?`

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
// tags, the roster's places, the cities with rooms, the stations and the label
// mates, then at most one scene lookup for each city considered for BasedIn,
// which stops at its cap.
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
	// country is the ISO code, or the folded text of a country the geocoder
	// does not know, empty when no row names one.
	country string
	artists int
}

// nameOnly reports whether the city is known by little more than its name: it
// has no state, and its country is the US or blank. It may be the same place as
// a scene city with that name, and nothing stored settles which.
func (c labelCity) nameOnly() bool {
	return c.cbsa == "" && c.state == "" && (c.country == "" || c.country == "US")
}

// labelStoredCity groups the artists outside every metro. The state is part of
// the key only in the US, where it separates places with one name; elsewhere it
// is stored too unevenly to split a city on.
type labelStoredCity struct {
	name, state, country string
}

// countryKey is the country a row names: an ISO code, the folded text of a
// country the geocoder does not know, or empty for none. A stored country wins
// over the state, since codes collide: "Perth", "WA", "Australia" is not in
// Washington.
func countryKey(state, country string) string {
	if strings.TrimSpace(country) == "" {
		return geo.ResolveCountryISO(state, "")
	}
	if iso, ok := geo.CountryToISO(country); ok {
		return iso
	}
	return geo.FoldPlaceName(country)
}

// labelCities counts the roster's home cities, in no order.
//
// An artist's metro is artists.metro. A roster artist whose metro is NULL is
// resolved with geo.MetroPointer, the same rule that writes artists.metro, so
// a row the metro backfill has not reached yet still counts where the scene
// roster already counts it. MetroPointer places a bare US city name only when
// the name is one place; this never guesses further.
//
// An artist with no metro counts toward the stored city. Such a row with no
// country takes the country the roster's other rows with that city name agree
// on, metro rows included. When they name none, or more than one, it stays
// apart from them. An artist with no city counts toward none.
func labelCities(g geo.Geocoder, rows []labelRosterPlaceRow) []labelCity {
	type unplaced struct {
		city, name, state, country string
	}
	metros := map[string]int{}
	rest := []unplaced{}
	countries := map[string]map[string]bool{}
	for _, r := range rows {
		city, state, country := strings.TrimSpace(derefString(r.City)), derefString(r.State), derefString(r.Country)
		name := geo.FoldPlaceName(city)
		if key := countryKey(state, country); key != "" {
			if countries[name] == nil {
				countries[name] = map[string]bool{}
			}
			countries[name][key] = true
		}
		cbsa := strings.TrimSpace(derefString(r.Metro))
		if cbsa == "" {
			if m := geo.MetroPointer(g, city, state, country); m != nil {
				cbsa = *m
			}
		}
		if _, ok := geo.MetroPrincipalByCBSA(cbsa); ok {
			metros[cbsa]++
		} else if name != "" {
			rest = append(rest, unplaced{city: city, name: name, state: state, country: country})
		}
	}

	cities := make([]labelCity, 0, len(metros))
	for cbsa, n := range metros {
		principal, _ := geo.MetroPrincipalByCBSA(cbsa)
		cities = append(cities, labelCity{
			cbsa: cbsa, name: principal.City, state: principal.State, country: "US", artists: n,
		})
	}

	spellings := map[labelStoredCity]map[string]int{}
	for _, r := range rest {
		key := labelStoredCity{name: r.name, country: countryKey(r.state, r.country)}
		if key.country == "US" && geo.IsUSStateCode(r.state) {
			key.state = strings.ToUpper(strings.TrimSpace(r.state))
		}
		if named := countries[r.name]; key.country == "" && len(named) == 1 {
			for only := range named {
				key.country = only
			}
		}
		if spellings[key] == nil {
			spellings[key] = map[string]int{}
		}
		spellings[key][r.city]++
	}
	for key, stored := range spellings {
		c := labelCity{state: key.state, country: key.country}
		most := 0
		for spelling, n := range stored {
			c.artists += n
			// The most stored spelling is printed, the first A to Z on a tie.
			if n > most || (n == most && spelling < c.name) {
				c.name, most = spelling, n
			}
		}
		cities = append(cities, c)
	}
	return cities
}

// labelBasedIn returns the roster's home cities that clear the floor, most
// artists first, at most the cap. A metro or a US city whose scene serves a page
// carries its slug; every other city carries none, and the page prints it as
// text.
//
// The count is always metro-wide. A city whose rooms have no metro stored
// serves a page scoped to that city alone, so until those rooms are backfilled
// the count can include suburb artists its scene roster leaves out.
//
// No city name is listed twice, since the page prints the name alone. The city
// with more artists keeps it, except that a scene city takes it from a nameOnly
// one, which may be the same place.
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
	candidates := []labelCity{}
	metros, slugs := []string{}, []string{}
	for _, c := range labelCities(g, rows) {
		if c.artists < contracts.LabelProfileMinArtistsPerCity {
			continue
		}
		candidates = append(candidates, c)
		if c.cbsa != "" {
			metros = append(metros, c.cbsa)
		}
		if c.state != "" {
			slugs = append(slugs, buildSceneSlug(c.name, c.state))
		}
	}
	hasRooms := map[string]bool{}
	if len(slugs) > 0 {
		var roomKeys []string
		if err := s.db.Raw(sceneRoomKeysSQL, metros, sceneMinVenues, slugs, sceneMinVenues).Scan(&roomKeys).Error; err != nil {
			return nil, fmt.Errorf("failed to read which roster cities have rooms: %w", err)
		}
		for _, key := range roomKeys {
			hasRooms[key] = true
		}
	}

	// The keys after the count make the order total. A nameOnly city follows a
	// fuller one that ties with it, so the fuller one keeps the name.
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.artists != b.artists {
			return a.artists > b.artists
		}
		if an, bn := geo.FoldPlaceName(a.name), geo.FoldPlaceName(b.name); an != bn {
			return an < bn
		}
		if a.nameOnly() != b.nameOnly() {
			return b.nameOnly()
		}
		if a.state != b.state {
			return a.state < b.state
		}
		if a.country != b.country {
			return a.country < b.country
		}
		return a.cbsa < b.cbsa
	})

	listed := []labelCity{}
	out := []contracts.LabelBasedInCity{}
	for _, c := range candidates {
		if len(listed) == contracts.LabelProfileMaxBasedIn {
			break
		}
		same := slices.IndexFunc(listed, func(l labelCity) bool { return geo.SamePlaceName(l.name, c.name) })
		if same >= 0 && !listed[same].nameOnly() {
			continue
		}
		city := contracts.LabelBasedInCity{City: c.name, State: c.state, ArtistCount: c.artists}
		if hasRooms[c.cbsa] || hasRooms[buildSceneSlug(c.name, c.state)] {
			link, err := servedSceneLink(s.db, g, sceneLinkPlace{City: c.name, State: c.state})
			if err != nil {
				slog.Warn("label_profile_scene_lookup_failed", "label_id", labelID, "cbsa", c.cbsa, "error", err)
				break
			}
			if link != nil {
				city.Slug, city.City, city.State = link.Slug, link.City, link.State
			}
		}
		if same >= 0 {
			if city.Slug == "" {
				continue
			}
			listed, out = slices.Delete(listed, same, same+1), slices.Delete(out, same, same+1)
		}
		listed, out = append(listed, c), append(out, city)
	}
	return out, nil
}
