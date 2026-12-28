package catalog

import (
	"fmt"
	"log/slog"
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
// tags, the roster's places, the metros with rooms, the stations and the label
// mates, then scene lookups that stop at the BasedIn cap. A metro
// that passes sceneRoomKeysSQL and still has no page costs one lookup more.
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

// labelMetroCount is one metro's share of the roster, with the principal city
// its scene is named for.
type labelMetroCount struct {
	principal geo.MetroPrincipal
	artists   int
}

// labelBasedIn returns the roster's home metros that clear the floor, most
// artists first, each as the scene page that serves it, at most the cap.
//
// An artist's metro is artists.metro. A roster artist whose metro is NULL is
// resolved with geo.MetroPointer, the same rule that writes artists.metro, so
// a row the metro backfill has not reached yet still counts where the scene
// roster already counts it. Artists with no metro (outside the US, or in a US
// place outside every CBSA) count toward none.
//
// The count is always metro-wide. A city whose rooms have no metro stored
// serves a page scoped to that city alone, so until those rooms are backfilled
// the count can include suburb artists its scene roster leaves out.
//
// A metro whose scene does not serve a page is skipped, so the next metro
// that does takes its place: a link must open a page. A failed scene lookup is
// logged and ends the list with the metros found so far, so a struggling
// database is not asked again for every remaining metro.
func (s *LabelService) labelBasedIn(labelID uint) ([]contracts.LabelBasedInScene, error) {
	var rows []labelRosterPlaceRow
	if err := s.db.Raw(labelRosterPlacesSQL, labelID).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read roster places: %w", err)
	}

	g := geo.Default()
	counts := map[string]int{}
	for _, r := range rows {
		cbsa := strings.TrimSpace(derefString(r.Metro))
		if cbsa == "" {
			if m := geo.MetroPointer(g, derefString(r.City), derefString(r.State), derefString(r.Country)); m != nil {
				cbsa = *m
			}
		}
		if cbsa != "" {
			counts[cbsa]++
		}
	}

	scenes := []contracts.LabelBasedInScene{}
	candidates := []labelMetroCount{}
	metros, slugs := []string{}, []string{}
	for cbsa, n := range counts {
		if n < contracts.LabelProfileMinArtistsPerMetro {
			continue
		}
		if principal, ok := geo.MetroPrincipalByCBSA(cbsa); ok {
			candidates = append(candidates, labelMetroCount{principal: principal, artists: n})
			metros = append(metros, cbsa)
			slugs = append(slugs, buildSceneSlug(principal.City, principal.State))
		}
	}
	if len(candidates) == 0 {
		return scenes, nil
	}
	var roomKeys []string
	if err := s.db.Raw(sceneRoomKeysSQL, metros, sceneMinVenues, slugs, sceneMinVenues).Scan(&roomKeys).Error; err != nil {
		return nil, fmt.Errorf("failed to read which roster metros have rooms: %w", err)
	}
	hasRooms := make(map[string]bool, len(roomKeys))
	for _, key := range roomKeys {
		hasRooms[key] = true
	}

	// City, state and CBSA code break a count tie so the order is total.
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.artists != b.artists {
			return a.artists > b.artists
		}
		if a.principal.City != b.principal.City {
			return a.principal.City < b.principal.City
		}
		if a.principal.State != b.principal.State {
			return a.principal.State < b.principal.State
		}
		return a.principal.CBSACode < b.principal.CBSACode
	})

	listed := map[string]bool{}
	for _, c := range candidates {
		if len(scenes) == contracts.LabelProfileMaxBasedIn {
			break
		}
		if !hasRooms[c.principal.CBSACode] && !hasRooms[buildSceneSlug(c.principal.City, c.principal.State)] {
			continue
		}
		link, err := servedSceneLink(s.db, g, sceneLinkPlace{City: c.principal.City, State: c.principal.State})
		if err != nil {
			slog.Warn("label_profile_scene_lookup_failed", "label_id", labelID, "cbsa", c.principal.CBSACode, "error", err)
			break
		}
		// Two metros never share a scene page today; the guard keeps one
		// page from being listed twice if a canonicalisation ever folds them.
		if link == nil || listed[link.Slug] {
			continue
		}
		listed[link.Slug] = true
		scenes = append(scenes, contracts.LabelBasedInScene{
			Slug: link.Slug, City: link.City, State: link.State, ArtistCount: c.artists,
		})
	}
	return scenes, nil
}
