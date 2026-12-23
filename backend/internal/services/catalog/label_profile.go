package catalog

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/geo"
)

// labelMatesSQL lists the other labels whose roster shares artists with this
// one, artist_labels on both sides, with the shared count. The label itself is
// never its own mate. Placeholders: label id, minimum shared, limit.
const labelMatesSQL = `
	SELECT other_label.id, COALESCE(other_label.slug, '') AS slug, other_label.name,
	       COUNT(DISTINCT mate.artist_id) AS shared_artist_count
	` + labelRosterFromSQL + `
	JOIN artist_labels mate ON mate.artist_id = al.artist_id
	JOIN labels other_label ON other_label.id = mate.label_id
	` + labelRosterWhereSQL + `
	  AND mate.label_id <> al.label_id
	GROUP BY other_label.id, other_label.slug, other_label.name
	HAVING COUNT(DISTINCT mate.artist_id) >= ?
	ORDER BY shared_artist_count DESC, other_label.name ASC, other_label.id ASC
	LIMIT ?`

// labelRosterPlacesSQL reads every roster artist's stored metro and home
// place in one statement. Placeholder: label id.
const labelRosterPlacesSQL = `
	SELECT artists.id, artists.metro, artists.city, artists.state, artists.country
	` + labelRosterFromSQL + `
	` + labelRosterWhereSQL

// metrosWithRoomsSQL keeps the metros with enough verified rooms for a scene
// page, the count sceneServingScope gates on. It only narrows which metros
// servedSceneLink is asked about, so a roster spread over many metros with no
// page costs one statement rather than a lookup each. Placeholders: metros,
// minimum rooms.
const metrosWithRoomsSQL = `
	SELECT metro FROM venues
	WHERE metro IN ? AND verified = true
	GROUP BY metro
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
// The statement count does not grow with the roster: one each for the roster's
// places, the metros with rooms, the stations and the label mates, then a scene
// lookup per listed metro, which the BasedIn cap bounds.
func (s *LabelService) GetLabelProfile(labelID uint) (*contracts.LabelProfile, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if err := s.requireLabel(labelID); err != nil {
		return nil, err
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
	mates := []contracts.LabelMate{}
	if err := s.db.Raw(labelMatesSQL, labelID,
		contracts.LabelProfileMinSharedArtists, contracts.LabelProfileMaxLabelMates,
	).Scan(&mates).Error; err != nil {
		return nil, fmt.Errorf("failed to read label mates: %w", err)
	}

	return &contracts.LabelProfile{BasedIn: basedIn, HeardOn: heardOn, LabelMates: mates}, nil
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
// A metro whose scene does not serve a page is skipped, so the next metro
// that does takes its place: a link must open a page. A failed scene lookup is
// logged and skipped the same way, as the detail pages treat their scene link.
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
	metros := make([]string, 0, len(counts))
	for cbsa, n := range counts {
		if n >= contracts.LabelProfileMinArtistsPerMetro {
			metros = append(metros, cbsa)
		}
	}
	if len(metros) == 0 {
		return scenes, nil
	}
	var withRooms []string
	if err := s.db.Raw(metrosWithRoomsSQL, metros, sceneMinVenues).Scan(&withRooms).Error; err != nil {
		return nil, fmt.Errorf("failed to read which roster metros have rooms: %w", err)
	}

	candidates := make([]labelMetroCount, 0, len(withRooms))
	for _, cbsa := range withRooms {
		if principal, ok := geo.MetroPrincipalByCBSA(cbsa); ok {
			candidates = append(candidates, labelMetroCount{principal: principal, artists: counts[cbsa]})
		}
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
		link, err := servedSceneLink(s.db, g, sceneLinkPlace{City: c.principal.City, State: c.principal.State})
		if err != nil {
			slog.Warn("label_profile_scene_lookup_failed", "label_id", labelID, "cbsa", c.principal.CBSACode, "error", err)
			continue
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
