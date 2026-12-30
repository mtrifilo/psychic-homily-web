package catalog

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// SceneService handles computed city-level aggregations for "scene" pages.
// No new tables — all data is derived from existing venue, show, and artist tables.
type SceneService struct {
	db *gorm.DB
	// geocoder resolves a (city, state) to its centroid coordinates from the
	// embedded offline dataset — the same geocoder VenueService/ShowService hold
	// (PSY-985/PSY-981). Stateless, so sharing geo.Default() is safe.
	//
	// COUPLING (PSY-1255 step C): metro keying relies on this geocoder and the
	// venues.metro column having been written by the SAME geo build — scopeFor
	// (here) and the principal-city/slug lookup (geo.MetroPrincipalByCBSA, a
	// package fn on geo.Default()) must agree, or list-grouping and per-scene
	// scoping could desync. In production both are geo.Default(); a test that
	// injects a different stub geocoder would break that invariant.
	geocoder geo.Geocoder

	// now is the clock this service's live-night decisions (tonightDate) read.
	// Tests replace it to choose which night is "tonight".
	now func() time.Time

	// slugMisses is a process-local negative cache for ParseSceneSlug. Hits are
	// not stored: a cached hit would keep resolving a slug after its last
	// verified venue disappeared. Misses expire so a scene that appears later
	// does not stay 404 past sceneSlugMissCacheTTL (PSY-1804).
	missMu     sync.Mutex
	slugMisses map[string]time.Time
}

// NewSceneService creates a new scene service.
func NewSceneService(database *gorm.DB) *SceneService {
	if database == nil {
		database = db.GetDB()
	}
	return &SceneService{
		db:         database,
		geocoder:   geo.Default(),
		now:        time.Now,
		slugMisses: make(map[string]time.Time),
	}
}

// Thresholds for a city to qualify as a "scene".
const (
	sceneMinVenues = 2
	sceneMinShows  = 3

	// sceneGraphRosterLimit caps the scene graph node set to the top-N metro-roster
	// artists by approved show activity (PSY-1277). Mirrors stationGraphDefaultNodeLimit
	// (PSY-1081) — same graph-density budget, not a silent cap: MetroRosterTotal +
	// RosterTruncated surface the full roster size.
	sceneGraphRosterLimit = 75

	// sceneThisWeekDays is the seven-day length of the "next 7 days" window
	// (PSY-1309): the slice of a scene's upcoming shows that drives the Atlas
	// globe's pulse treatment and the preview panel's "Next 7 days" row.
	//
	// A LENGTH, not a window: each consumer supplies its own anchor, and they
	// differ. The scenes directory counts seven venue-local NIGHTS from the night
	// in progress (shared.VenueLocalNightWindowCondition), so its edges move once
	// a night rather than with every request.
	//
	// The NAME says "this week" and the UI says "next 7 days" (PSY-1732). The UI
	// half is the correct one: no consumer's window is the Monday-to-Sunday week
	// /scenes/{slug}/week serves. Nothing outside this package reads the name, so
	// it is renameable if it ever misleads someone.
	sceneThisWeekDays = 7

	// sceneRosterActiveOrderBy is the canonical active-first roster ordering,
	// shared by GetActiveArtists (the paginated roster) and GetRepresentativeEmbed
	// (the full-roster embed pick) so the "representative" embed matches the top of
	// the displayed roster. a.id is the final UNIQUE tiebreak — without it a tie on
	// the first three keys is nondeterministic under LIMIT/pagination, which would
	// let the embed (a single LIMIT 1 row) flip between homonym bands (PSY-1294
	// review). Columns are aliases/`a.`-qualified, so both queries must SELECT
	// is_active + show_count and alias the artists table `a`.
	sceneRosterActiveOrderBy = "is_active DESC, show_count DESC, a.name ASC, a.id ASC"

	// representativeEmbedCandidates is how deep the representative-embed query
	// looks before giving up. It is a LIMIT because the shape rule that picks the
	// winner runs in Go (see GetRepresentativeEmbed), so SQL can only narrow to
	// "has something stored" and the rest is a scan.
	//
	// Ten, not one, and not the whole roster: one would let a single legacy row
	// at the top of the active ordering silence a metro's player entirely, and
	// the whole roster would trade that for an unbounded scan on a preview panel.
	// Ten covers the case this exists for: a handful of unrenderable rows ahead
	// of a good one, and a metro whose ten most active bands ALL hold a value
	// nothing can render has a data problem, not a pagination problem.
	representativeEmbedCandidates = 10
)

// usCountry is the country passed to the geocoder when resolving a scene's
// metro. Scenes only key on a Census CBSA for US places; everything else falls
// back to (city, state) — see scopeFor.
const usCountry = "US"

// sceneGroupKeySQL is the SQL identity of "one scene" for VENUES aliased v:
// the CBSA metro when the venue rolls up to one, else a (city,state) fallback
// key. Shared by the scenes list (ListScenes), the charts summary's
// active-scenes count and both of sitemap.go's scene projections. Surfaces
// disagreeing on what a scene IS would publish contradictory scene sets.
//
// Two use modes, and only one of them may stop here. KEYING a batched lookup by
// group (sceneTimezonesByKey, sceneCalendarWeekCounts; Go-side twin
// sceneKeyForGroup) wants this key raw, because a group's own key is what those
// maps are keyed by. ENUMERATING scenes must not: the key is FINER than the
// published slug, so a drifted venues.metro or a second spelling of one city is
// two rows for one scene. ListScenes, the charts active-scenes count and both
// of sitemap.go's scene projections settle that through
// collapseSceneGroupsToCanonicalSlug, so each published scene carries the
// aggregates of the one group its slug resolves to.
//
// NOTE the ARTIST-side scene key
// (sceneGenreCounts) is a separate inline expression with subtly different
// semantics — it NULLIFs an empty-string metro into the fallback, this one
// does not (venues get metro from the geocoder, never ''); an identity
// change here must be weighed against that twin, not assumed to cover it.
const sceneGroupKeySQL = `COALESCE(v.metro, LOWER(TRIM(v.city)) || '|' || LOWER(TRIM(v.state)))`

// sceneVenueEligibilitySQL is the venue eligibility that goes with
// sceneGroupKeySQL: verified venues with a usable (city,state). Fragment
// (leading AND), not a full WHERE.
const sceneVenueEligibilitySQL = `AND v.verified = true
		  AND v.city IS NOT NULL AND v.city != ''
		  AND v.state IS NOT NULL AND v.state != ''`

// sceneGroupIdentitySQL projects the three columns that MAKE a sceneVenueGroup
// out of a `GROUP BY sceneGroupKeySQL` over venues aliased v: the group's CBSA
// (empty for a fallback group) and its literal city/state. Callers needing
// further aggregates append them after a comma.
//
// Welded to sceneGroupKeySQL, not merely paired with it. MAX(v.metro) is only
// well defined because that key is the grouping, and MIN(city)/MIN(state) are
// load-bearing for the collapse: sceneGroupOutranks picks a contested slug's
// winner by comparing them (byte-wise, with the collation caveat that function
// documents), so a call site projecting the identity differently stops
// corresponding to the slug it publishes — silently, since the rows still scan.
//
// Call sites: ListScenes below, sitemap.go's listQualifyingScenes and the
// charts summary's activeSceneCount.
const sceneGroupIdentitySQL = `COALESCE(MAX(v.metro), '') AS metro,
		       MIN(v.city)  AS city,
		       MIN(v.state) AS state`

// noExtraJoins is sceneQualifyingGroupingSQL's argument for a caller that
// projects no venue-local bound and so needs no zone lateral.
const noExtraJoins = ""

// sceneQualifyingGroupingSQL is everything after the select list in "the
// qualifying scene set": eligible venues LEFT JOINed to their approved shows,
// grouped by sceneGroupKeySQL, keeping the groups that clear both floors. The
// LEFT JOIN is what lets a verified room that has never hosted an approved show
// count toward the venue floor.
//
// It binds three placeholders, in this order: the approved show status, then
// the venue and show minima. A caller's own select-list placeholders bind ahead
// of them.
//
// The shows table is UNALIASED, and call sites project from `shows` rather than
// from a short alias of their own, because shared.VenueTZJoin's lateral
// correlates on `shows.id`. extraJoins is spliced between that join and the
// WHERE so a caller wanting venue-local bounds passes it there; it is
// interpolated, never bound, so it must be a compile-time literal.
//
// The show_venues alias is scene_sv, not sv, because shared.VenueTZJoin opens
// its own `show_venues sv` inside the lateral. Distinct names mean a reader of
// either fragment is looking at the row set it names, and a subquery spliced in
// here can reference the outer join without first having to be un-shadowed.
//
// Shared by ListScenes below and sitemap.go's listQualifyingScenes, which
// publish one scene set between them. A call site spelling this body out again
// can move its own half of that set without moving the other, and the rows
// still scan either way. The charts summary's activeSceneCount deliberately
// does NOT use it: that surface is window-bounded with no floor at all.
func sceneQualifyingGroupingSQL(extraJoins string) string {
	return `
		FROM venues v
		LEFT JOIN show_venues scene_sv ON scene_sv.venue_id = v.id
		LEFT JOIN shows ON shows.id = scene_sv.show_id AND shows.status = ?
			AND ` + shared.NotPartyNightSQL("shows") + `
		` + extraJoins + `
		WHERE true
		  ` + sceneVenueEligibilitySQL + `
		GROUP BY ` + sceneGroupKeySQL + `
		HAVING COUNT(DISTINCT v.id) >= ?
		   AND COUNT(DISTINCT shows.id) >= ?`
}

// sceneVenueGroup is one row of the sceneGroupKeySQL grouping: the group's CBSA
// (empty for a fallback group), its literal city/state, the counts ListScenes
// publishes, and the newest approved show at its rooms. Package-level (rather
// than local to ListScenes) so the slug collapse below is a plain function over
// it.
//
// Fields are projected per call site, and an unselected column scans as the
// zero value rather than failing. sceneGroupOutranks says which ones that makes
// unsafe to read.
type sceneVenueGroup struct {
	Metro         string    `gorm:"column:metro"`
	City          string    `gorm:"column:city"`
	State         string    `gorm:"column:state"`
	VenueCount    int       `gorm:"column:venue_count"`
	ShowCount     int       `gorm:"column:show_count"`
	UpcomingCount int       `gorm:"column:upcoming_count"`
	ThisWeekCount int       `gorm:"column:this_week_count"`
	UpdatedAt     time.Time `gorm:"column:updated_at"`
}

// collapseSceneGroupsToCanonicalSlug returns at most one group per DISPLAY SLUG.
//
// sceneGroupKeySQL is FINER than a scene's published identity, in two ways.
// It separates a CBSA group from a no-metro fallback group, so the two carry
// one slug whenever the fallback group's literal city is that metro's principal
// city — Phoenix, AZ does exactly that as soon as any verified Phoenix room's
// denormalized `venues.metro` is missing or stale, the drift
// ReconcileVenueMetros exists to repair and the BACKGROUND location writers
// named there still introduce. It also only lower/trims, while buildSceneSlug
// maps spaces to dashes, so "Saint Jerome, QC" and "Saint-Jerome, QC" are two
// groups under one slug with no drift involved at all.
//
// Either way `GET /scenes` publishes two rows a reader cannot tell apart,
// ordered against each other arbitrarily, both pointing at the same page;
// /shows renders that list keyed by slug and React reconciles the pair
// undefined (PSY-1831).
//
// THREE production callers, reading three different things from the return.
// ListScenes publishes the returned rows; the charts masthead's
// activeSceneCount reads only len() (PSY-1949); the sitemap's
// sceneWeekEntries takes each survivor's DISPLAY identity, re-resolves a
// scope from it, and turns that scope's rooms into week permalinks (the
// survivor's own Metro is not carried through). Any future change to the
// CARDINALITY of the return (an early return, a skip for groups carrying no
// counts, which is every group on the charts path since that caller selects
// none) moves a user-visible stat and a set of indexed URLs, not just a list.
// `surface` names the caller in the log below.
//
// The survivor is the group ParseSceneSlug resolves the slug to, so the row's
// counts are the counts its destination page will print and its scope is the
// scope that page is built from. sceneGroupOutranks holds that correspondence
// and carries a branch per collision shape. That function is a TOTAL order over
// the groups, so the survivor does not depend on the order the caller's
// ungrouped scan returned the rows in.
//
// The losers are DROPPED, not summed into the survivor. venuePredicate selects
// a scene's rooms by the survivor's key alone — `venues.metro = <CBSA>` for a
// metro scene, the literal city/state for a fallback one — so a loser's rooms
// and shows are already absent from every number that page prints and from its
// venue list; folding them in here would make the directory contradict the page
// it links to, which is the one thing the list and the detail page must never
// do. Nothing reachable is lost — only a row whose destination never showed it.
//
// It does NOT fix the asymmetric case, where the group a slug resolves to falls
// below the HAVING thresholds and a colliding group clears them: the survivor is
// then the only row, and its page still 404s. That is a pre-existing hole in the
// list/detail correspondence, not one this collapse opens, and closing it means
// dropping a scene from the directory outright — a listing decision, not a
// dedupe.
//
// A collapse is logged rather than performed silently: it always means
// venues.metro no longer equals geo.ResolveMetro(city, state), which
// cmd/backfill-entity-metro repairs. Deduping quietly would leave a fixed
// symptom sitting on top of a live data fault.
func collapseSceneGroupsToCanonicalSlug(groups []sceneVenueGroup, g geo.Geocoder, surface string) []sceneVenueGroup {
	indexesBySlug := make(map[string][]int, len(groups))
	slugOrder := make([]string, 0, len(groups))
	for i := range groups {
		slug := sceneGroupSlug(groups[i])
		if _, seen := indexesBySlug[slug]; !seen {
			slugOrder = append(slugOrder, slug)
		}
		indexesBySlug[slug] = append(indexesBySlug[slug], i)
	}
	if len(indexesBySlug) == len(groups) {
		return groups // no drift: every group already owns its slug outright
	}

	collapsed := make([]sceneVenueGroup, 0, len(indexesBySlug))
	contested := make([]string, 0, len(groups)-len(indexesBySlug))
	for _, slug := range slugOrder {
		candidates := indexesBySlug[slug]
		winner := candidates[0]
		for _, i := range candidates[1:] {
			if sceneGroupOutranks(groups[i], groups[winner], g) {
				winner = i
			}
		}
		if len(candidates) > 1 {
			for _, i := range candidates {
				if i == winner {
					continue
				}
				contested = append(contested, slug+" dropped "+sceneKeyForGroup(groups[i].Metro, groups[i].City, groups[i].State))
			}
		}
		collapsed = append(collapsed, groups[winner])
	}

	// The message names both causes rather than asserting one: a collision is
	// either venues.metro drift (cmd/backfill-entity-metro repairs it) or two
	// spellings of one city name (only an edit to the venue rows repairs that),
	// and sending an operator to the reconciler for the second would be a no-op
	// that leaves the real cause invisible. The contested keys tell them which.
	//
	// One line per call, not per collision. ListScenes is uncached and /scenes
	// also feeds the Atlas globe and the home scene graph, so this repeats until
	// the data is fixed; that is deliberate, because a once-per-process log goes
	// quiet after a deploy while the fault is still live. The charts caller adds
	// a slower stream on top (one line per masthead cache miss, ~1/min per key),
	// and the sitemap three more (one line per scenes, scene_weeks and
	// scene_periods fetch).
	//
	// `surface` is not decoration, because the callers do NOT see one collision
	// set. The directory's is all-time and gated on sceneMinVenues and
	// sceneMinShows; the sitemap's is the same population, gated the same way;
	// the masthead's is window-bounded with no floor at all, so it alone can
	// report a collision between groups too small to appear on /scenes, and an
	// operator who checks the directory for one of those would find a clean row
	// and write the warning off as noise.
	slog.Default().Warn(
		"scene slug collision collapsed; two venue groups publish one scene identity — check venues.metro drift and city spelling variants",
		"surface", surface,
		"collisions", contested,
	)
	return collapsed
}

// sceneGroupSlug is the PUBLISHED identity of a venue group: the slug built from
// the display city/state metroDisplayIdentity resolves for it. Its twin
// sceneKeyForGroup is the group's INTERNAL identity (the SQL group key); the two
// are deliberately different, and the gap between them is what this file's
// collapse exists to close.
func sceneGroupSlug(grp sceneVenueGroup) string {
	city, state := metroDisplayIdentity(grp.Metro, grp.City, grp.State)
	return buildSceneSlug(city, state)
}

// sceneGroupOutranks reports whether group a has a better claim to a contested
// slug than group b — "better" meaning ParseSceneSlug will resolve the slug to
// a, so a's counts are the ones its page prints.
//
// This IS that resolution for any slug a group publishes: ParseSceneSlug picks
// its identity from publishedSceneGroup, whose winner is this function's. Two
// shapes of collision reach it, decided by different rules:
//
//  1. CBSA vs no-CBSA. The group holding the CBSA wins. This is the
//     venues.metro drift case (a Phoenix room missing its metro), and the CBSA
//     group is the one whose display city pins that same metro back.
//
//  2. Two no-CBSA groups. sceneGroupKeySQL only lower/trims while buildSceneSlug
//     also maps spaces to dashes, so "Saint Jerome, QC" and "Saint-Jerome, QC"
//     are two groups under one slug with no drift involved. The LOWEST literal
//     pair wins, which is also what ParseSceneSlug's `ORDER BY city, state LIMIT
//     1` picks for the groups too small to be published. MIN(city)/MIN(state)
//     are the group's own minima, so comparing them picks the same row LIMIT 1
//     does. City always decides: two groups sharing a slug share a lowercased
//     state, and a differing SQL key means a differing MIN(city).
//
// Case 2 compares those minima BYTE-WISE while Postgres orders them under the
// database's collation, so a collation that sorts punctuation differently makes
// the two disagree on the sub-floor groups only this file's ORDER BY still
// resolves. TestSceneSlugOrderByAgreesWithTheGroupMinima asserts they agree
// rather than assuming it.
//
// The count and key comparisons below only make the order TOTAL for a shape
// neither branch separates, so a collapse stays stable across calls rather than
// reintroducing the reshuffling this function exists to remove.
//
// Besides the identity triple, VenueCount and ShowCount are the ONLY fields of
// sceneVenueGroup this may read, and each of them arrives ZERO on some caller's
// rows: publishedSceneGroup projects VenueCount alone, and the charts summary's
// activeSceneCount projects neither. Both comparisons are therefore inert
// wherever the field is unprojected, and the group key below is what keeps the
// order total there.
//
// UpcomingCount, ThisWeekCount and UpdatedAt are projected by one caller each,
// so a tiebreak added on any of them would compile, leave that caller correct,
// and pick a different survivor on every other path: a different set of indexed
// URLs on the sitemap path, and on the resolution path a page scoped to rooms
// the directory counted for another group.
func sceneGroupOutranks(a, b sceneVenueGroup, g geo.Geocoder) bool {
	if am, bm := sceneGroupMatchesItsSlugScope(a, g), sceneGroupMatchesItsSlugScope(b, g); am != bm {
		return am
	}
	if am, bm := a.Metro != "", b.Metro != ""; am != bm {
		return am
	}
	if a.Metro == "" && b.Metro == "" {
		if a.City != b.City {
			return a.City < b.City
		}
		if a.State != b.State {
			return a.State < b.State
		}
	}
	if a.VenueCount != b.VenueCount {
		return a.VenueCount > b.VenueCount
	}
	if a.ShowCount != b.ShowCount {
		return a.ShowCount > b.ShowCount
	}
	return sceneKeyForGroup(a.Metro, a.City, a.State) < sceneKeyForGroup(b.Metro, b.City, b.State)
}

// sceneGroupMatchesItsSlugScope reports whether a group is the one its own slug
// resolves back to. A CBSA group round-trips (its display city is the metro's
// principal, which pins that metro again); a fallback group in a city that DOES
// pin a CBSA does not, and is the drifted half of a collision.
//
// It separates case 1 above and NOT case 2: two no-CBSA groups both answer true,
// which is why sceneGroupOutranks carries a second branch rather than treating
// this as the whole test.
func sceneGroupMatchesItsSlugScope(grp sceneVenueGroup, g geo.Geocoder) bool {
	city, state := metroDisplayIdentity(grp.Metro, grp.City, grp.State)
	return metroScopeFor(g, city, state).metro == grp.Metro
}

// sceneScope captures how a scene is keyed for querying (PSY-1255 step C). A US
// place that resolves to a Census CBSA is keyed by that metro code, so the
// scene's roster = bands BASED in the whole metro (boroughs/suburbs rolled up),
// not just touring acts who played one city's venue (the PSY-1233 played-here
// model this replaces). A non-US / no-CBSA place falls back to the literal
// (city, state) so the Atlas globe can still grow globally.
//
// city/state always hold the scene's DISPLAY identity: the metro's principal
// city for a metro scene, the literal city for a fallback scene.
type sceneScope struct {
	metro string // CBSA code; "" => (city, state) fallback scene
	city  string
	state string
	// groupKeyed narrows a FALLBACK scope to the rooms whose sceneGroupKeySQL
	// key is this (city, state): the ones carrying no metro. Set when the scope
	// comes from a published venue group (sceneScopeForGroup), because a room
	// in the same city that DOES carry a CBSA belongs to that metro's group and
	// is counted, listed and published there instead. Without it a city holding
	// both would serve rooms the group that published its slug never counted,
	// and put one room on two scene pages.
	//
	// Meaningless on a metro scope, whose key is the CBSA itself. A scope built
	// from a place rather than a group leaves it false and keeps matching every
	// room in the city, which is what the Atlas rail's union reads.
	groupKeyed bool
}

func (sc sceneScope) isMetro() bool { return sc.metro != "" }

// scopeFor is the scope a scene addressed by its DISPLAY (city, state) queries
// through: the scope of the venue group that publishes the scene's slug, and
// the geocoder's reading of the place when no group publishes it.
//
// It reads the venue rows rather than the geocoder alone because the scenes
// DIRECTORY does. ListScenes groups verified rooms by sceneGroupKeySQL, so a
// city whose rooms all carry a NULL venues.metro is a FALLBACK group even
// though the city itself pins a CBSA, and the slug that group publishes is the
// city's own. The geocoder reading of that slug is the metro, whose rooms are a
// different set and, in that shape, an empty one.
//
// The geocoder reading answers for the slugs no group publishes: a metro member
// slug (mesa-az), which canonicalizes onto its metro's page, and a place with
// too few verified rooms to be a scene, which the caller's own existence gate
// turns into a 404.
//
// A failed lookup returns the error: the geocoded scope holds a different room
// set, so answering with it serves another scene's rooms.
func (s *SceneService) scopeFor(city, state string) (sceneScope, error) {
	return sceneScopeFor(s.db, s.geocoder, city, state)
}

// sceneScopeFor is scopeFor without a SceneService, so any service in this
// package resolves a place to the SAME scope. ArtistService reads it for the
// /artists missing-listen-link filter, whose whole contract is that its rows
// are the rows GetSceneGaps counts.
func sceneScopeFor(database *gorm.DB, g geo.Geocoder, city, state string) (sceneScope, error) {
	geocoded := metroScopeFor(g, city, state)
	grp, ok, err := publishedSceneGroup(database, g, buildSceneSlug(city, state), geocoded.metro)
	if err != nil {
		return sceneScope{}, err
	}
	if !ok {
		return geocoded, nil
	}
	return sceneScopeForGroup(grp), nil
}

// sceneScopeForGroup is the scope a venue group's own rows form: its CBSA for a
// metro group, its literal (city, state) for a fallback group.
//
// The scope's city/state carry the group's DISPLAY identity, so buildSceneSlug
// over them reproduces the slug the group publishes. Taking the scope from the
// group's KEY is what keeps a group's rooms and its page's rooms one set.
func sceneScopeForGroup(grp sceneVenueGroup) sceneScope {
	if grp.Metro != "" {
		city, state := metroDisplayIdentity(grp.Metro, grp.City, grp.State)
		return sceneScope{metro: grp.Metro, city: city, state: state}
	}
	return sceneScope{city: grp.City, state: grp.State, groupKeyed: true}
}

// publishedSceneGroup returns the venue group that publishes a scene slug, and
// false when no group does.
//
// Exactly two kinds of group can carry a slug, and they are read separately
// because one is a lookup and the other is a count:
//
//   - FALLBACK groups, keyed on a literal (city, state). Their rooms carry no
//     metro, which sceneGroupKeySQL's COALESCE reads from NULL and from '' alike,
//     and their own slug form is the slug, which idx_venues_verified_scene_slug
//     answers. There can be several: sceneGroupKeySQL only lower/trims while
//     buildSceneSlug also maps spaces to dashes, so two spellings of one city
//     are two groups under one slug.
//   - The METRO group of the CBSA the slug's place pins, which displays under
//     that metro's principal city. It carries the slug only when the slug IS the
//     principal's, so a member slug (mesa-az) reads no metro rows at all, and
//     v.metro = ? is one indexed count rather than a grouped scan.
//
// COUNT(*) rather than COUNT(DISTINCT v.id): neither read joins, so a venue is
// one row.
//
// The winner among candidates is sceneGroupOutranks', the rule
// collapseSceneGroupsToCanonicalSlug publishes the directory and the sitemap by.
// The collapse itself is not reused because it logs a collision per call, which
// belongs to the surfaces that enumerate scenes rather than to a resolution
// every scene request performs. ShowCount is unprojected here, so it ties at
// zero and the group key decides, as it does for any set the counts cannot
// separate.
//
// The venue floor is applied to every candidate; the DIRECTORY's show floor
// only separates candidates that contest the slug (sceneGroupsClearingTheShowFloor).
// One candidate is one answer either way, and applying the show floor to it
// would refuse a scope to a scene whose page has always rendered: GetSceneDetail
// gates on verified rooms alone. Two candidates need it, because the directory
// chose between them with it, and a page scoped to the group the directory did
// not count is a page contradicting the row that links to it.
func publishedSceneGroup(database *gorm.DB, g geo.Geocoder, slug, cbsa string) (sceneVenueGroup, bool, error) {
	if database == nil {
		return sceneVenueGroup{}, false, fmt.Errorf("database not initialized")
	}
	slug = strings.ToLower(strings.TrimSpace(slug))
	if slug == "" {
		return sceneVenueGroup{}, false, nil
	}

	// sceneSlugExprSQL names bare columns, which resolve against the single
	// venues table this scans.
	var groups []sceneVenueGroup
	if err := database.Raw(`
		SELECT `+sceneGroupIdentitySQL+`,
		       COUNT(*) AS venue_count
		FROM venues v
		WHERE true
		  `+sceneVenueEligibilitySQL+`
		  AND COALESCE(v.metro, '') = ''
		  AND `+sceneSlugExprSQL+` = ?
		GROUP BY `+sceneGroupKeySQL+`
		HAVING COUNT(*) >= ?
	`, slug, sceneMinVenues).Scan(&groups).Error; err != nil {
		return sceneVenueGroup{}, false, fmt.Errorf("failed to resolve the fallback venue groups for scene slug %q: %w", slug, err)
	}

	if cbsa != "" {
		principal, ok := geo.MetroPrincipalByCBSA(cbsa)
		if ok && buildSceneSlug(principal.City, principal.State) == slug {
			// COALESCE, because an aggregate with no GROUP BY answers one row
			// even for a metro holding no rooms, and MIN is NULL on that row.
			var metroGroup sceneVenueGroup
			if err := database.Raw(`
				SELECT COALESCE(MIN(v.city), '')  AS city,
				       COALESCE(MIN(v.state), '') AS state,
				       COUNT(*) AS venue_count
				FROM venues v
				WHERE true
				  `+sceneVenueEligibilitySQL+`
				  AND v.metro = ?
			`, cbsa).Scan(&metroGroup).Error; err != nil {
				return sceneVenueGroup{}, false, fmt.Errorf("failed to count the metro venue group for scene slug %q: %w", slug, err)
			}
			metroGroup.Metro = cbsa
			if metroGroup.VenueCount >= sceneMinVenues {
				groups = append(groups, metroGroup)
			}
		}
	}

	candidates := make([]sceneVenueGroup, 0, len(groups))
	for _, grp := range groups {
		if sceneGroupSlug(grp) == slug {
			candidates = append(candidates, grp)
		}
	}
	if len(candidates) > 1 {
		listed, err := sceneGroupsClearingTheShowFloor(database, candidates)
		if err != nil {
			return sceneVenueGroup{}, false, err
		}
		if len(listed) > 0 {
			candidates = listed
		}
	}

	var winner sceneVenueGroup
	found := false
	for _, grp := range candidates {
		if !found || sceneGroupOutranks(grp, winner, g) {
			winner, found = grp, true
		}
	}
	return winner, found, nil
}

// sceneGroupsClearingTheShowFloor returns the groups with at least sceneMinShows
// approved shows at their own rooms: the second floor sceneQualifyingGroupingSQL
// applies, asked of a handful of groups instead of all of them.
//
// It runs only where it can change an answer, which is a contested slug. The
// directory chose between those groups with this floor, so a resolution that
// skipped it could scope a page to the group the directory left out. An empty
// result means the directory lists none of them, and the caller keeps its
// venue-floor answer rather than refusing a page that renders today.
func sceneGroupsClearingTheShowFloor(database *gorm.DB, groups []sceneVenueGroup) ([]sceneVenueGroup, error) {
	clearing := make([]sceneVenueGroup, 0, len(groups))
	for _, grp := range groups {
		vp, args := sceneScopeForGroup(grp).venuePredicate("v")
		var shows int64
		if err := database.Raw(`
			SELECT COUNT(DISTINCT s.id)
			FROM shows s
			JOIN show_venues sv ON sv.show_id = s.id
			JOIN venues v ON v.id = sv.venue_id
			WHERE `+vp+`
			  AND s.status = ?
			  AND `+shared.NotPartyNightSQL("s")+`
			  AND true `+sceneVenueEligibilitySQL+`
		`, append(append([]any{}, args...), catalogm.ShowStatusApproved)...).Scan(&shows).Error; err != nil {
			return nil, fmt.Errorf("failed to count the approved shows of a contested scene group: %w", err)
		}
		if shows >= sceneMinShows {
			clearing = append(clearing, grp)
		}
	}
	return clearing, nil
}

// metroScopeFor is the GEOCODER's reading of a place: the CBSA it pins, else
// the literal (city, state). Package-level so the venue list can key the Atlas
// city rail on the same reading the scene scopes start from (PSY-1574). A
// second, independently-written "near this city" rule would drift from the
// scene rosters and give two different answers to one question.
//
// It knows the geo dataset and nothing about which rooms exist, so a scene
// addressed by its slug goes through scopeFor instead. The venue list stays on
// this one: metroRollupPredicate unions the literal city into its metro
// predicate, so a NULL-metro room in a CBSA city is already in its answer.
func metroScopeFor(g geo.Geocoder, city, state string) sceneScope {
	if g != nil {
		if m, ok := g.ResolveMetro(city, state, usCountry); ok {
			return sceneScope{metro: m.CBSACode, city: city, state: state}
		}
	}
	return sceneScope{city: city, state: state}
}

// venuePredicate returns a WHERE fragment (on the given venues alias) selecting
// the scene's venues, plus its positional bind args. Splice it as the FIRST
// predicate of a raw WHERE so its args lead the arg list. The fallback branch is
// case-insensitive + trimmed to match BOTH the ListScenes fallback grouping key
// and artistPredicate — otherwise a mixed-case no-CBSA scene could list but then
// 404 on its detail page (the matching MUST agree across list/detail/existence).
//
// A groupKeyed fallback scope adds the other half of that grouping key: the
// rooms with no metro. sceneGroupKeySQL is the whole rule, and its COALESCE
// reads a metro of '' the same way it reads NULL, so this does too.
func (sc sceneScope) venuePredicate(alias string) (string, []any) {
	if sc.isMetro() {
		return alias + ".metro = ?", []any{sc.metro}
	}
	pred := "LOWER(TRIM(" + alias + ".city)) = LOWER(TRIM(?)) AND LOWER(TRIM(" + alias + ".state)) = LOWER(TRIM(?))"
	if sc.groupKeyed {
		pred += " AND COALESCE(" + alias + ".metro, '') = ''"
	}
	return pred, []any{sc.city, sc.state}
}

// artistPredicate returns a WHERE fragment (on the given artists alias) selecting
// the scene's roster — bands whose HOME metro is the scene's CBSA, or whose home
// city/state match for a fallback scene — plus its positional bind args. The
// city/state branch is case-insensitive + trimmed; an artist with a NULL/blank
// home city is excluded (we can't claim they're based here). For a metro scene,
// roster membership is primarily artists.metro = CBSA (PSY-1255); PSY-1237 also
// matches NULL-metro artists whose home (city, state) is any CBSA member place
// from the geo dataset (Brooklyn↔New York City, Cambridge↔Boston, etc.).
func (s *SceneService) artistPredicate(scope sceneScope, alias string) (string, []any) {
	return scope.artistPredicate(alias)
}

// artistPredicate is the rule itself, on the scope rather than the service: it
// reads nothing from the service, and ArtistService applies it to the /artists
// missing-listen-link filter.
func (scope sceneScope) artistPredicate(alias string) (string, []any) {
	if scope.isMetro() {
		pred := alias + ".metro = ?"
		args := []any{scope.metro}
		if members, ok := geo.MetroMemberPlaces(scope.metro); ok && len(members) > 0 {
			orParts := make([]string, 0, len(members))
			for _, m := range members {
				orParts = append(orParts,
					"(LOWER(TRIM("+alias+".city)) = LOWER(TRIM(?)) AND LOWER(TRIM("+alias+".state)) = LOWER(TRIM(?)))")
				args = append(args, m.City, m.State)
			}
			nullMetro := alias + ".metro IS NULL AND " + alias + ".city IS NOT NULL AND " + alias + ".city <> '' AND " +
				alias + ".state IS NOT NULL AND " + alias + ".state <> ''"
			pred = "(" + pred + " OR (" + nullMetro + " AND (" + strings.Join(orParts, " OR ") + ")))"
		}
		return pred, args
	}
	return "LOWER(TRIM(" + alias + ".city)) = LOWER(TRIM(?)) AND LOWER(TRIM(" + alias + ".state)) = LOWER(TRIM(?))",
		[]any{scope.city, scope.state}
}

// verifiedVenueCount counts the scene's verified venues — the existence gate
// shared by GetSceneDetail / GetActiveArtists / GetSceneGraph.
//
// It counts through trackedVenuePredicate rather than respelling the rule,
// because the detail payload publishes BOTH this number (as Stats.VenueCount)
// and the rooms it counts (as Venues). Two hand-rolled spellings of one set is
// a page that contradicts itself the first time either is edited. GORM's
// Model(&Venue{}) emits an unaliased `FROM "venues"`, which is why the alias is
// the bare table name.
func (s *SceneService) verifiedVenueCount(scope sceneScope) (int64, error) {
	pred, args := trackedVenuePredicate(scope, "venues")
	var n int64
	if err := s.db.Model(&catalogm.Venue{}).Where(pred, args...).Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// sceneGenreCounts returns each scene's genre distribution (per-genre distinct
// artist counts) keyed by the SAME key ListScenes groups on — the artist's CBSA
// metro, or lower/trimmed city|state for a non-metro roster — in one grouped query
// (no per-scene N+1). NULLIF folds an empty-string metro into the city|state
// fallback so its key matches the Go-side `g.Metro == ""` branch. Artists with
// neither a metro nor a home city+state are excluded (unattributable to a scene).
// The caller rolls these up to genre families (dominantGenreFamily) for the Atlas
// dot tint (PSY-1315). The GROUP BY references the scene_key SELECT alias — valid
// in PostgreSQL (this project's only DB), which resolves output-column names in
// GROUP BY.
func (s *SceneService) sceneGenreCounts() (map[string][]contracts.GenreCount, error) {
	type genreRow struct {
		SceneKey string `gorm:"column:scene_key"`
		Slug     string `gorm:"column:slug"`
		Count    int    `gorm:"column:count"`
	}
	var rows []genreRow
	err := s.db.Raw(`
		SELECT COALESCE(NULLIF(a.metro, ''), LOWER(TRIM(a.city)) || '|' || LOWER(TRIM(a.state))) AS scene_key,
		       t.slug AS slug,
		       COUNT(DISTINCT a.id) AS count
		FROM artists a
		JOIN entity_tags et ON et.entity_type = 'artist' AND et.entity_id = a.id
		JOIN tags t ON t.id = et.tag_id AND t.category = 'genre'
		WHERE (a.metro IS NOT NULL AND a.metro <> '')
		   OR (a.city IS NOT NULL AND a.city <> '' AND a.state IS NOT NULL AND a.state <> '')
		GROUP BY scene_key, t.slug
	`).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate scene genres: %w", err)
	}

	out := make(map[string][]contracts.GenreCount)
	for _, r := range rows {
		out[r.SceneKey] = append(out[r.SceneKey], contracts.GenreCount{Slug: r.Slug, Count: r.Count})
	}
	return out, nil
}

// sceneDirectoryCountsSQL is the directory's one grouped pass: distinct venues,
// approved shows, and the two night-bounded subsets, per scene.
//
// Rendered once at init rather than per request: it carries no runtime input,
// and every night condition in it expands the venue-local zone chain, so
// building it per call would rebuild several KB of that CASE on every
// GET /scenes.
//
// The counts are FILTER aggregates over a scan with no date bound of its own,
// so the lateral fires once per (verified venue x approved show ever) row. The
// growth axis is lifetime show volume, not upcoming volume.
//
// COST on postgres:18 at 8000 approved shows, measured with jit on: 20-21 ms
// warm, most of it JIT compiling the zone expansions; the lateral costs 0.002
// ms per row. Backend sessions run with jit off (db.Connect), so that compile
// cost is not paid on the request path; re-measure with jit off before tuning.
var sceneDirectoryCountsSQL = `
		SELECT ` + sceneGroupIdentitySQL + `,
		       COUNT(DISTINCT v.id) AS venue_count,
		       COUNT(DISTINCT shows.id) AS show_count,
		       COUNT(DISTINCT shows.id) FILTER (WHERE ` + shared.VenueLocalNightDateCondition + `) AS upcoming_count,
		       COUNT(DISTINCT shows.id) FILTER (WHERE ` + shared.VenueLocalNightWindowCondition(sceneThisWeekDays) + `) AS this_week_count` +
	sceneQualifyingGroupingSQL(shared.VenueTZJoin)

// ListScenes returns the metros — and non-US / no-CBSA fallback cities — that
// meet scene thresholds: 2+ verified venues AND 3+ approved shows (past or
// upcoming). Verified venues roll up to their Census CBSA (PSY-1255 step C), so
// a metro's boroughs/suburbs form ONE scene displayed under the metro's
// principal city; a venue with no CBSA groups by its literal (city, state).
func (s *SceneService) ListScenes() ([]*contracts.SceneListResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	now := time.Now().UTC()

	// Group verified venues by CBSA metro (or by (city,state) when the venue has
	// no metro), counting distinct venues + approved shows + the upcoming subset
	// in ONE pass — the FILTER aggregate replaces the former per-scene N+1 query.
	// sceneGroupIdentitySQL contributes the group's CBSA + literal city/state. A
	// metro group displays its principal city instead, so its MIN city goes
	// unread unless that CBSA no longer resolves in the embedded dataset, which
	// is metroDisplayIdentity's fallback.
	//
	// Both count filters are bounded at the NIGHT in progress in each show's own
	// venue zone, which is the boundary GetSceneDetail's headline figure takes. A
	// card here links to that page, so the two numbers must name the same night.
	//
	// This count reaches only verified rooms, as GetSceneDetail's headline figure
	// now does, so the two agree on every corpus the site actually holds.
	// sceneVenueEligibilitySQL is still the STRICTER rule: it also requires a
	// usable city and state, which trackedVenuePredicate does not, so a verified
	// room carrying a metro and a blank city counts on the page and not here.
	//
	// this_week_count is the sceneThisWeekDays-night slice of that same set
	// (PSY-1309), driving the Atlas globe's pulse: one more FILTER aggregate in
	// the same pass, not a new query. It shares the night-start anchor, which is
	// what makes it a subset of upcoming_count rather than a number that can
	// exceed it.
	//
	// A verified room with no approved show yields no lateral row; its NULL
	// event_date fails both filters, so the zone resolved for it is never read.
	var groups []sceneVenueGroup
	err := s.db.Raw(sceneDirectoryCountsSQL,
		catalogm.ShowStatusApproved, sceneMinVenues, sceneMinShows).Scan(&groups).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list scenes: %w", err)
	}

	// One row per PUBLISHED scene, not per SQL group key — the two are not the
	// same thing when venues.metro has drifted. Collapsing HERE (rather than
	// after hydration) also keeps the per-scene calendar-week query below to one
	// per canonical scene, which is why the sitemap collapses at the same point.
	groups = collapseSceneGroupsToCanonicalSlug(groups, s.geocoder, "scenes-directory")

	results := make([]*contracts.SceneListResponse, 0, len(groups))
	if len(groups) == 0 {
		return results, nil // no scenes qualify -> skip the genre scan entirely
	}

	// Dominant genre family per scene for the Atlas dot tint (PSY-1315), in ONE
	// batched query — group the genre distribution of artists BASED in each scene
	// by the SAME key ListScenes groups venues by (a.metro CBSA, or city|state for a
	// fallback scene), so there is no per-scene N+1. Aggregation into families + the
	// confident-dominance test happen in Go (dominantGenreFamily) so the SQL stays a
	// plain grouped scan.
	//
	// Metro-keyed roster caveat: this counts artists by a.metro (+ city|state
	// fallback) only — NOT the fuller roster GetSceneGenreDistribution builds for the
	// scene detail page, which ALSO folds in PSY-1237 NULL-metro member-place artists
	// via a per-metro geo lookup. For a big metro (NYC/Boston/Chicago) those
	// member-place artists can be a LARGE share of the roster, so the globe dot's
	// dominant family can differ from — even out-rank — the detail page's. That is
	// intentional and permanent: a dot color is a coarse discovery signal, and
	// aligning the two would mean joining the geo member-place set into this bulk
	// query (cost not worth it for a tint). Do NOT "fix" the divergence.
	//
	// The tint is cosmetic, so a failure here must NOT blank the whole scene list:
	// on error, log and continue with no genre data (a nil map reads as no genres ->
	// dominantGenreFamily returns "" -> every dot keeps the default orange).
	genresByScene, gErr := s.sceneGenreCounts()
	if gErr != nil {
		slog.Default().Error("scene genre aggregation failed; rendering scenes untinted", "error", gErr)
		genresByScene = nil
	}

	// Each scene's OWN Monday-Sunday week, in its own venue timezone — the
	// number its /scenes/{slug}/week page will print (PSY-1623). It cannot ride
	// along in the grouped query above, whose window is a single pair of bind
	// args: this one needs a different Monday per scene.
	//
	// FAILS CLOSED, unlike the genre tint above it, and the trade is not free:
	// GET /scenes also feeds the Atlas globe, the home scene graph and the
	// scenes list, none of which read this field, so an error here takes those
	// down too. Serving zeros instead would mute every live scene's week link
	// and understate every busy city — a confident wrong answer, which is the
	// exact failure this field was added to remove, and it would reach the
	// reader looking like fact rather than like an outage. The two queries also
	// share a connection, so a failure here strongly predicts the grouped query
	// above was about to fail anyway. If that balance ever needs revisiting, the
	// answer is a nullable field the two week-link surfaces can drop a count
	// for, NOT a silent zero.
	targets := make([]sceneCalendarWeekTarget, 0, len(groups))
	for i := range groups {
		// The DISPLAY state, not the group's MIN(state): a multi-state metro
		// (Chicago spans IL/IN/WI) would otherwise back its timezone fallback
		// with a neighbouring state's zone. The week page resolves its fallback
		// from the principal city's state, so this must too.
		_, displayState := metroDisplayIdentity(groups[i].Metro, groups[i].City, groups[i].State)
		targets = append(targets, sceneCalendarWeekTarget{
			key:   sceneKeyForGroup(groups[i].Metro, groups[i].City, groups[i].State),
			state: displayState,
		})
	}
	calendarWeekByScene, err := s.sceneCalendarWeekCounts(now, targets)
	if err != nil {
		return nil, err
	}

	for i := range groups {
		g := &groups[i]

		// Display identity + map point. A metro scene shows under its principal
		// (highest-population) city, placed at that city's centroid. A fallback
		// scene (or a metro whose principal we somehow can't resolve) uses its
		// literal city/state geocoded the SAME way as GetShowCities (PSY-985/981),
		// so a scene plots at the same point here and on the shows-by-city map. A
		// geocoder miss leaves coords nil: the scene still lists, just unplaceable.
		//
		// Inlined rather than delegated to metroDisplayIdentity because this is the
		// one caller that also needs the principal's COORDINATES, and splitting the
		// lookup in two would resolve the same CBSA twice. The city/state half must
		// stay identical to that function: it is the definition every scene slug is
		// built from.
		city, state := g.City, g.State
		var lat, lng *float64
		if g.Metro != "" {
			if mp, ok := geo.MetroPrincipalByCBSA(g.Metro); ok {
				city, state = mp.City, mp.State
				latV, lngV := mp.Latitude, mp.Longitude
				lat, lng = &latV, &lngV
			}
		}
		if lat == nil && s.geocoder != nil {
			lat, lng, _ = geo.LookupPointers(s.geocoder, city, state, "")
		}

		// Match the batched genre + calendar-week aggregations on the SAME key
		// the venue groups use: the CBSA for a metro scene, else the
		// lower/trimmed city|state of a fallback scene.
		sceneKey := sceneKeyForGroup(g.Metro, g.City, g.State)

		results = append(results, &contracts.SceneListResponse{
			City:              city,
			State:             state,
			Slug:              buildSceneSlug(city, state),
			VenueCount:        g.VenueCount,
			UpcomingShowCount: g.UpcomingCount,
			TotalShowCount:    g.ShowCount,
			ShowsThisWeek:     g.ThisWeekCount,
			ShowsCalendarWeek: calendarWeekByScene[sceneKey],
			Latitude:          lat,
			Longitude:         lng,
			DominantGenre:     dominantGenreFamily(genresByScene[sceneKey]),
		})
	}

	// Sort by total show count descending, then upcoming shows as tiebreaker.
	// Simple insertion sort is fine for a small number of scenes.
	for i := 1; i < len(results); i++ {
		for j := i; j > 0; j-- {
			if results[j].TotalShowCount > results[j-1].TotalShowCount ||
				(results[j].TotalShowCount == results[j-1].TotalShowCount &&
					results[j].UpcomingShowCount > results[j-1].UpcomingShowCount) {
				results[j], results[j-1] = results[j-1], results[j]
			} else {
				break
			}
		}
	}

	return results, nil
}

// GetSceneDetail returns computed aggregation stats and pulse for a scene,
// addressed by its (principal) city/state. Venue/show stats span the scene's
// whole metro (or its literal city for a no-CBSA fallback scene); the artist
// roster + "new artists" count bands BASED in the metro, regardless of where
// they've played (PSY-1255 step C).
func (s *SceneService) GetSceneDetail(city, state string) (*contracts.SceneDetailResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	now := time.Now().UTC()
	// sceneServingScope is the existence rule, shared with the /scenes soft-404
	// gate and the detail-page scene links.
	scope, venueCount, serves, err := s.sceneServingScope(city, state)
	if err != nil {
		return nil, err
	}
	if !serves {
		return nil, apperrors.ErrSceneNotFound(fmt.Sprintf("scene not found: %s, %s", city, state))
	}
	vp, vargs := trackedVenuePredicate(scope, "v")
	ap, aargs := s.artistPredicate(scope, "a2")
	// venueArgs returns the venue-predicate args (copied to avoid append aliasing
	// across queries) followed by extra args, in placeholder order.
	venueArgs := func(extra ...any) []any { return append(append([]any{}, vargs...), extra...) }

	// Upcoming show count, bounded at the NIGHT in progress rather than at the
	// request instant. The status band prints this figure beside a count of the
	// shows on tonight, and the tonight bucket holds a night until 06:00 local,
	// so a boundary drawn anywhere earlier reports fewer shows to come than the
	// page lists under it.
	//
	// The scene test is an EXISTS rather than a join, so a show booked into two
	// metro rooms contributes ONE row and the zone lateral resolves once per
	// show rather than once per room. Same shape, and the same reason, as
	// batchRosterUpcoming.
	//
	// The shows table must be UNALIASED: shared.VenueTZJoin's lateral correlates
	// on `shows.id`.
	//
	// Placeholder order: status, then the scope's venue args. The night
	// condition binds nothing.
	upcomingArgs := append([]any{catalogm.ShowStatusApproved}, vargs...)
	var upcomingShowCount int64
	if err := s.db.Raw(`
		SELECT COUNT(*)
		FROM shows
		`+shared.VenueTZJoin+`
		WHERE shows.status = ?
		  AND `+shared.NotPartyNightSQL("shows")+`
		  AND `+shared.VenueLocalNightDateCondition+`
		  AND EXISTS (
			SELECT 1
			FROM show_venues sv
			JOIN venues v ON v.id = sv.venue_id
			WHERE sv.show_id = shows.id AND `+vp+`
		  )
	`, upcomingArgs...).Scan(&upcomingShowCount).Error; err != nil {
		return nil, fmt.Errorf("failed to count upcoming shows: %w", err)
	}

	// The rooms leaderboard, drawn on the same night boundary as the headline
	// figure above so a reader cannot find the two disagreeing.
	venues, err := s.sceneVenueLeaderboard(scope)
	if err != nil {
		return nil, err
	}

	// Artist count: bands BASED in the metro (the roster size), regardless of
	// whether they've played a local show — this is the scene's headline figure
	// under the new "based-in" model.
	var artistCount int64
	if err := s.db.Raw(`SELECT COUNT(*) FROM artists a2 WHERE `+ap, aargs...).Scan(&artistCount).Error; err != nil {
		return nil, fmt.Errorf("failed to count artists: %w", err)
	}

	// Festival count: festivals held in the scene's metro (PSY-1278) — the
	// denormalized festivals.metro column rolls member-city festivals up (a
	// St. Paul festival counts toward the Minneapolis-principal Twin Cities
	// scene). A no-CBSA fallback scene matches its literal city/state, same as
	// the venue/artist predicates.
	festivalQ := s.db.Model(&catalogm.Festival{})
	if scope.isMetro() {
		festivalQ = festivalQ.Where("metro = ?", scope.metro)
	} else {
		festivalQ = festivalQ.Where("LOWER(TRIM(city)) = LOWER(TRIM(?)) AND LOWER(TRIM(state)) = LOWER(TRIM(?))", scope.city, scope.state)
	}
	var festivalCount int64
	if err := festivalQ.Count(&festivalCount).Error; err != nil {
		return nil, fmt.Errorf("failed to count festivals: %w", err)
	}

	// ── Pulse computations ──

	// Current month boundaries
	thisMonthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	nextMonthStart := thisMonthStart.AddDate(0, 1, 0)
	prevMonthStart := thisMonthStart.AddDate(0, -1, 0)

	// Shows this month
	var showsThisMonth int64
	s.db.Raw(`
		SELECT COUNT(DISTINCT s.id)
		FROM shows s
		JOIN show_venues sv ON sv.show_id = s.id
		JOIN venues v ON v.id = sv.venue_id
		WHERE `+vp+`
		  AND s.status = ?
		  AND `+shared.NotPartyNightSQL("s")+`
		  AND s.event_date >= ? AND s.event_date < ?
	`, venueArgs(catalogm.ShowStatusApproved, thisMonthStart, nextMonthStart)...).Scan(&showsThisMonth)

	// Shows previous month
	var showsPrevMonth int64
	s.db.Raw(`
		SELECT COUNT(DISTINCT s.id)
		FROM shows s
		JOIN show_venues sv ON sv.show_id = s.id
		JOIN venues v ON v.id = sv.venue_id
		WHERE `+vp+`
		  AND s.status = ?
		  AND `+shared.NotPartyNightSQL("s")+`
		  AND s.event_date >= ? AND s.event_date < ?
	`, venueArgs(catalogm.ShowStatusApproved, prevMonthStart, thisMonthStart)...).Scan(&showsPrevMonth)

	// Trend string
	diff := int(showsThisMonth) - int(showsPrevMonth)
	showsTrend := "0"
	if diff > 0 {
		showsTrend = fmt.Sprintf("+%d", diff)
	} else if diff < 0 {
		showsTrend = fmt.Sprintf("%d", diff)
	}

	// New artists in last 30 days: metro-based bands whose FIRST approved show
	// ANYWHERE (not just locally) was in the last 30 days — the "newly gigging
	// local band" signal under the based-in model (PSY-1255 step C).
	thirtyDaysAgo := now.AddDate(0, 0, -30)
	naArgs := append([]any{catalogm.ShowStatusApproved}, aargs...)
	naArgs = append(naArgs, thirtyDaysAgo)
	var newArtists30d int64
	s.db.Raw(`
		SELECT COUNT(*)
		FROM (
			SELECT sa.artist_id, MIN(s.event_date) AS first_show
			FROM show_artists sa
			JOIN shows s ON s.id = sa.show_id
			WHERE s.status = ?
			  AND sa.artist_id IN (SELECT a2.id FROM artists a2 WHERE `+ap+`)
			GROUP BY sa.artist_id
			HAVING MIN(s.event_date) >= ?
		) AS new_artists
	`, naArgs...).Scan(&newArtists30d)

	// Active venues this month: venues with at least 1 approved show this month
	var activeVenuesThisMonth int64
	s.db.Raw(`
		SELECT COUNT(DISTINCT v.id)
		FROM venues v
		JOIN show_venues sv ON sv.venue_id = v.id
		JOIN shows s ON s.id = sv.show_id
		WHERE `+vp+`
		  AND s.status = ?
		  AND `+shared.NotPartyNightSQL("s")+`
		  AND s.event_date >= ? AND s.event_date < ?
	`, venueArgs(catalogm.ShowStatusApproved, thisMonthStart, nextMonthStart)...).Scan(&activeVenuesThisMonth)

	// Shows by month: last 6 months (from 5 months ago through current month)
	showsByMonth := make([]int, 6)
	for i := 5; i >= 0; i-- {
		monthStart := thisMonthStart.AddDate(0, -i, 0)
		monthEnd := monthStart.AddDate(0, 1, 0)
		var count int64
		s.db.Raw(`
			SELECT COUNT(DISTINCT s.id)
			FROM shows s
			JOIN show_venues sv ON sv.show_id = s.id
			JOIN venues v ON v.id = sv.venue_id
			WHERE `+vp+`
			  AND s.status = ?
			  AND `+shared.NotPartyNightSQL("s")+`
			  AND s.event_date >= ? AND s.event_date < ?
		`, venueArgs(catalogm.ShowStatusApproved, monthStart, monthEnd)...).Scan(&count)
		showsByMonth[5-i] = int(count)
	}

	slug := buildSceneSlug(city, state)
	description, tagline := s.sceneCurated(slug)

	return &contracts.SceneDetailResponse{
		City:        city,
		State:       state,
		Slug:        slug,
		Description: description,
		Tagline:     tagline,
		Stats: contracts.SceneStats{
			VenueCount:        int(venueCount),
			ArtistCount:       int(artistCount),
			UpcomingShowCount: int(upcomingShowCount),
			FestivalCount:     int(festivalCount),
		},
		Pulse: contracts.ScenePulse{
			ShowsThisMonth:        int(showsThisMonth),
			ShowsPrevMonth:        int(showsPrevMonth),
			ShowsTrend:            showsTrend,
			NewArtists30d:         int(newArtists30d),
			ActiveVenuesThisMonth: int(activeVenuesThisMonth),
			ShowsByMonth:          showsByMonth,
		},
		Venues: venues,
	}, nil
}

// GetSceneUpcomingShows returns the scene's next approved shows within
// windowDays, soonest first (id as the same-date tiebreak), capped at limit —
// the Atlas preview panel's "Next 7 days" row (PSY-1309). Scoped by the scene's
// venue predicate so a metro scene includes member-city shows (a Tempe show
// counts toward Phoenix) — the literal-city upcoming-shows endpoint can't do
// that. VenueName is the alphabetically-first IN-SCOPE venue on the bill, and
// every other Venue* field comes from that same row — see the DISTINCT ON pick
// in GetSceneShowsInRange.
func (s *SceneService) GetSceneUpcomingShows(city, state string, windowDays, limit int) ([]contracts.SceneShowSummary, error) {
	now := time.Now().UTC()
	// time.UTC preserves this method's original date formatting exactly — the
	// weekly city page passes the scene's own zone instead (see
	// GetSceneShowsInRange).
	return s.GetSceneShowsInRange(city, state, now, now.AddDate(0, 0, windowDays), time.UTC, limit)
}

// GetSceneShowsInRange returns the scene's approved shows in the half-open
// window [from, to), soonest first (id as the same-date tiebreak), capped at
// limit. That order is this function's; sceneShowsInRange below serves the one
// caller that needs another. This is the shared engine behind both GetSceneUpcomingShows (a
// rolling window from now) and the weekly city page (a fixed calendar week),
// so the digest email and the public page can never disagree about which shows
// belong to a scene.
//
// The room set is trackedVenuePredicate: the scene's VERIFIED rooms, the same
// set the rooms leaderboard ranks, the day and week payloads name under
// TrackedVenues, and SceneStats.UpcomingShowCount is counted over. A show whose
// only room in the scope is unverified is not listed by any scene surface.
//
// `loc` is the zone EventDate is rendered in. It matters: a show at 21:00
// Sunday in Chicago is 02:00 Monday UTC, so formatting in UTC would file it
// under the wrong day — and, at a week boundary, under the wrong week.
// Callers that group by day MUST pass the scene's own location.
func (s *SceneService) GetSceneShowsInRange(city, state string, from, to time.Time, loc *time.Location, limit int) ([]contracts.SceneShowSummary, error) {
	return s.sceneShowsInRange(city, state, from, to, loc, limit, nil)
}

// sceneShowsInRange is GetSceneShowsInRange plus the one ordering choice its
// callers do not all share.
//
// A non-nil sinkStartedAt sorts every row whose start instant is at or before it
// AFTER every row still to come, each half keeping clock order. Only the also
// tonight rail passes one, and only on the live night: it is the caller whose cap
// actually bites, and a cap applied to clock order drops the latest sets, which
// on a live night are exactly the rows a reader can still get to. Ordering in SQL
// rather than after the read is the whole point, since the rows the cap never
// returned cannot be promoted afterwards.
//
// Every other caller passes nil and reads the night earliest-first, which is the
// order a schedule is read in. The rail passes one only for the date its own
// payload calls IsTonight, which is the gate the client applies too; any other
// date is read earliest-first here whatever mix of started and upcoming rows it
// holds.
func (s *SceneService) sceneShowsInRange(city, state string, from, to time.Time, loc *time.Location, limit int, sinkStartedAt *time.Time) ([]contracts.SceneShowSummary, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if loc == nil {
		loc = time.UTC
	}

	scope, err := s.scopeFor(city, state)
	if err != nil {
		return nil, err
	}
	if n, err := s.verifiedVenueCount(scope); err != nil {
		return nil, fmt.Errorf("failed to count venues: %w", err)
	} else if n < sceneMinVenues {
		return nil, apperrors.ErrSceneNotFound(fmt.Sprintf("scene not found: %s, %s", city, state))
	}

	vp, vargs := trackedVenuePredicate(scope, "v")
	now := from
	windowEnd := to

	type showRow struct {
		ID             uint      `gorm:"column:id"`
		Slug           string    `gorm:"column:slug"`
		Title          string    `gorm:"column:title"`
		EventDate      time.Time `gorm:"column:event_date"`
		Price          *float64  `gorm:"column:price"`
		DoorPrice      *float64  `gorm:"column:door_price"`
		AgeRequirement string    `gorm:"column:age_requirement"`
		IsSoldOut      bool      `gorm:"column:is_sold_out"`
		IsCancelled    bool      `gorm:"column:is_cancelled"`
		VenueName      string    `gorm:"column:venue_name"`
		VenueSlug      string    `gorm:"column:venue_slug"`
		VenueAddress   string    `gorm:"column:venue_address"`
		VenueCity      string    `gorm:"column:venue_city"`
		VenueState     string    `gorm:"column:venue_state"`
		VenueCountry   string    `gorm:"column:venue_country"`
		VenueTimezone  string    `gorm:"column:venue_timezone"`
		VenueAgePolicy string    `gorm:"column:venue_age_policy"`
	}
	// Placeholder order: venue predicate, then status/window bounds, then the
	// ordering instant where there is one, then the cap.
	args := append(append([]any{}, vargs...), catalogm.ShowStatusApproved, now, windowEnd)
	// Both branches are compile-time literals; only the instant is a bind arg.
	// `<=` is the boundary the client's own hasShowStarted uses, so the two agree
	// on a row starting exactly at the instant they are given. A row that starts
	// between this answer and a client re-sort moves to the started half, which is
	// what re-sorting is for.
	const clockOrder = "picked.event_date ASC, picked.id ASC"
	orderBy := "ORDER BY " + clockOrder
	if sinkStartedAt != nil {
		orderBy = "ORDER BY (picked.event_date <= ?) ASC, " + clockOrder
		args = append(args, sinkStartedAt.UTC())
	}
	args = append(args, limit)
	var rows []showRow
	// Every venue column must come from ONE venue row: the weekly page publishes
	// them as a postal address, and `MIN(v.name)` + GROUP BY would have paired a
	// multi-venue show's alphabetically-first NAME with a sibling room's street
	// address. `DISTINCT ON (s.id)` keeps the whole row of the venue it picks,
	// and ordering that pick by name reproduces exactly what MIN(name) chose.
	//
	// The join stays venue-driven rather than becoming a LATERAL off `shows`,
	// deliberately: the scene predicate is by far the most selective term, and a
	// lateral would force `shows` to be the outer relation, leaving a global scan
	// of the window's approved shows. This is also the Atlas preview row and the
	// weekly digest's query.
	//
	// Distinct from `primaryVenueLateralSQL` (charts_service.go), which picks by
	// lowest venue_id for venue ATTRIBUTION. This pick is scene-scoped and
	// name-ordered because it is a display label with an address attached.
	//
	// The pick is over the rooms the WHERE admitted, so a bill split between a
	// tracked room and an untracked one is listed under the TRACKED room. That is
	// the only room of the pair this surface may name, and the show is on the
	// scene's calendar because of it.
	//
	// The venue_address CASE is unreachable: the WHERE already pins v.verified on
	// this same alias. It is kept fail-closed, because this one query projects
	// the address for every scene listing surface there is, and a widening of the
	// predicate would otherwise publish a house address by default.
	if err := s.db.Raw(`
		SELECT * FROM (
			SELECT DISTINCT ON (s.id)
			       s.id, COALESCE(s.slug, '') AS slug, s.title, s.event_date, s.price, s.door_price,
			       COALESCE(s.age_requirement, '') AS age_requirement,
			       s.is_sold_out, s.is_cancelled,
			       v.name AS venue_name,
			       COALESCE(v.slug, '') AS venue_slug,
			       CASE WHEN v.verified THEN COALESCE(v.address, '') ELSE '' END AS venue_address,
			       v.city AS venue_city,
			       v.state AS venue_state,
			       COALESCE(v.country, '') AS venue_country,
			       COALESCE(v.timezone, '') AS venue_timezone,
			       COALESCE(v.age_policy, '') AS venue_age_policy
			FROM shows s
			JOIN show_venues sv ON sv.show_id = s.id
			JOIN venues v ON v.id = sv.venue_id
			WHERE `+vp+`
			  AND s.status = ?
			  AND `+shared.NotPartyNightSQL("s")+`
			  AND s.event_date >= ?
			  AND s.event_date < ?
			ORDER BY s.id, v.name ASC, v.id ASC -- DISTINCT ON needs s.id to lead
		) picked
		`+orderBy+`
		LIMIT ?
	`, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to get scene upcoming shows: %w", err)
	}

	// Bill artists per show, position order — the row's display-name source
	// when the title is empty (see SceneShowSummary.ArtistNames, PSY-1325), and
	// the link targets behind the linked-bill row (PSY-1846).
	//
	// ONE batch read for the whole page, and the ONLY artist read on this path,
	// which every scene surface funnels through — a per-row lookup here would be
	// a per-show query on all of them. Both DTO artist fields are projected from
	// this one result below.
	//
	// One builder serves surfaces with very different needs, and the slug half
	// is not free for all of them: the ICS feed (sceneFeedShowLimit = 1000, the
	// largest cap here) and the digest email render the bill as plain text and
	// read ArtistNames only, so they now carry a slug column and a pairs slice
	// they never look at. That is bounded transient garbage behind a 5-minute
	// cache, and it buys one builder instead of two — but it is a real cost, not
	// a free ride, so weigh it before raising any cap on this path.
	ids := make([]uint, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	artistsByShow, err := shared.BatchResolveShowArtists(s.db, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get scene show artists: %w", err)
	}
	// A reader of ArtistNames prints it before the title, so the text-only names
	// go in only when nothing else names the show.
	var nameless []uint
	for _, r := range rows {
		if len(artistsByShow[r.ID]) == 0 && strings.TrimSpace(r.Title) == "" {
			nameless = append(nameless, r.ID)
		}
	}
	textNames := map[uint][]string{}
	if err := shared.AddTextOnlyBills(s.db, textNames, nameless); err != nil {
		return nil, fmt.Errorf("failed to get scene show text acts: %w", err)
	}

	results := make([]contracts.SceneShowSummary, len(rows))
	for i, r := range rows {
		bill := artistsByShow[r.ID]
		artistNames := make([]string, len(bill))
		artists := make([]contracts.SceneShowArtist, len(bill))
		for j, a := range bill {
			artistNames[j] = a.Name
			artists[j] = contracts.SceneShowArtist{Name: a.Name, Slug: a.Slug}
		}
		if names := textNames[r.ID]; names != nil {
			artistNames = names
		}

		results[i] = contracts.SceneShowSummary{
			ID:             r.ID,
			Slug:           r.Slug,
			Title:          r.Title,
			EventDate:      r.EventDate.In(loc).Format("2006-01-02"),
			StartsAt:       r.EventDate.UTC(),
			Price:          r.Price,
			DoorPrice:      r.DoorPrice,
			AgeRequirement: r.AgeRequirement,
			VenueName:      r.VenueName,
			ArtistNames:    artistNames,
			Artists:        artists,
			IsSoldOut:      r.IsSoldOut,
			IsCancelled:    r.IsCancelled,
			VenueSlug:      r.VenueSlug,
			VenueAddress:   r.VenueAddress,
			VenueCity:      r.VenueCity,
			VenueState:     r.VenueState,
			VenueCountry:   r.VenueCountry,
			VenueTimezone:  r.VenueTimezone,
			VenueAgePolicy: r.VenueAgePolicy,
		}
	}
	return results, nil
}

// GetSceneNewArtistsSince returns bands based in the scene whose catalog row
// was created after `since` (up to `now`), newest first, capped at `limit`,
// plus the TOTAL number in the window — the "new bands based here" stream of
// the weekly scene digest (PSY-1342). The total lets the caller render a
// "+N more" affordance so the cap never SILENTLY drops bands: the digest
// advances its per-follow cursor to `now` after a send, so any band beyond the
// cap would otherwise fall before next cycle's window and be lost forever.
// Uses the same roster scope (artistPredicate) as GetActiveArtists, so the
// additions match the roster the user sees on the scene page. Created-at (not
// updated-at) is the "new to the scene" signal: stable, "new to the catalog,"
// where updated-at would re-surface an old band on any edit. Unlike
// GetSceneUpcomingShows this does NOT gate on venue count — a followed scene
// that temporarily dips below the venue threshold still has a real roster.
func (s *SceneService) GetSceneNewArtistsSince(city, state string, since, now time.Time, limit int) ([]contracts.SceneNewArtist, int, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	scope, err := s.scopeFor(city, state)
	if err != nil {
		return nil, 0, err
	}
	ap, aargs := s.artistPredicate(scope, "a")

	// Total in the window (uncapped) so the caller can show "+N more".
	var total int64
	countArgs := append(append([]any{}, aargs...), since, now)
	if err := s.db.Raw(`
		SELECT COUNT(*) FROM artists a
		WHERE `+ap+` AND a.created_at > ? AND a.created_at <= ?
	`, countArgs...).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count scene new artists: %w", err)
	}
	if total == 0 {
		return nil, 0, nil
	}

	type row struct {
		ID        uint      `gorm:"column:id"`
		Slug      string    `gorm:"column:slug"`
		Name      string    `gorm:"column:name"`
		CreatedAt time.Time `gorm:"column:created_at"`
	}
	// TWIN QUERY: GetSceneLatestArtists (scene_new_artists.go) is this same
	// shape without the created_at bounds — the scene page's module, which
	// PSY-1844 deliberately un-windowed while this one KEPT its window because
	// the digest advances a per-follow cursor after each send. Only the window
	// may differ: the projection, the nullable-slug COALESCE, the ordering and
	// the created_at -> FirstListedAt mapping must move together in both.
	//
	// id DESC is a load-bearing tiebreak, not tidiness — a seeding batch writes
	// many rows inside the same second, so created_at alone would let the cap
	// return a different subset of one batch on every call.
	args := append(append([]any{}, aargs...), since, now, limit)
	var rows []row
	if err := s.db.Raw(`
		SELECT a.id, COALESCE(a.slug, '') AS slug, a.name, a.created_at
		FROM artists a
		WHERE `+ap+`
		  AND a.created_at > ?
		  AND a.created_at <= ?
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT ?
	`, args...).Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to get scene new artists: %w", err)
	}

	out := make([]contracts.SceneNewArtist, len(rows))
	for i, r := range rows {
		out[i] = contracts.SceneNewArtist{ID: r.ID, Slug: r.Slug, Name: r.Name, FirstListedAt: r.CreatedAt}
	}
	return out, int(total), nil
}

// GetActiveArtists returns the scene's roster — bands BASED in the metro — with
// the ACTIVE ones sorted first, then by total approved show count, then name
// (PSY-1255 step C). "Active" = an upcoming approved show OR one within
// `periodDays`, played ANYWHERE (the default window is ~6 months; see the
// handler). Pre-step-C this returned only bands who'd played a LOCAL show in the
// window; membership is now metro residence, decoupled from where the band has
// gigged, so the full roster paginates here with is_active flagging the live ones.
func (s *SceneService) GetActiveArtists(city, state string, activeWindowDays, limit, offset int) ([]*contracts.SceneArtistResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	scope, err := s.scopeFor(city, state)
	if err != nil {
		return nil, 0, err
	}
	if n, err := s.verifiedVenueCount(scope); err != nil {
		return nil, 0, fmt.Errorf("failed to count venues: %w", err)
	} else if n < sceneMinVenues {
		return nil, 0, apperrors.ErrSceneNotFound(fmt.Sprintf("scene not found: %s, %s", city, state))
	}

	ap, aargs := s.artistPredicate(scope, "a")
	activeCutoff := time.Now().UTC().AddDate(0, 0, -activeWindowDays)

	// Total roster size = every band based in the metro.
	var total int64
	if err := s.db.Raw(`SELECT COUNT(*) FROM artists a WHERE `+ap, aargs...).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count scene artists: %w", err)
	}

	type artistRow struct {
		ID               uint    `gorm:"column:id"`
		Slug             *string `gorm:"column:slug"`
		Name             string  `gorm:"column:name"`
		City             *string `gorm:"column:city"`
		State            *string `gorm:"column:state"`
		ShowCount        int     `gorm:"column:show_count"`
		IsActive         bool    `gorm:"column:is_active"`
		BandcampEmbedURL *string `gorm:"column:bandcamp_embed_url"`
	}

	// Each roster artist's total approved show count + most-recent show date (any
	// venue) come from one grouped subquery; is_active = that latest show falls in
	// the active window (an upcoming show has event_date >= now >= cutoff, so it's
	// covered). Computing is_active in SQL keeps the active-first ordering correct
	// across pagination. Placeholder order: cutoff (SELECT), status (subquery),
	// roster predicate, then LIMIT/OFFSET.
	rowsArgs := append([]any{activeCutoff, catalogm.ShowStatusApproved}, aargs...)
	rowsArgs = append(rowsArgs, limit, offset)
	var rows []artistRow
	if err := s.db.Raw(`
		SELECT a.id, a.slug, a.name, a.city, a.state,
		       a.bandcamp_embed_url,
		       COALESCE(ss.show_count, 0) AS show_count,
		       COALESCE(ss.last_show >= ?, false) AS is_active
		FROM artists a
		LEFT JOIN (
			SELECT sa.artist_id,
			       COUNT(DISTINCT s.id) AS show_count,
			       MAX(s.event_date) AS last_show
			FROM show_artists sa
			JOIN shows s ON s.id = sa.show_id
			WHERE s.status = ?
			GROUP BY sa.artist_id
		) ss ON ss.artist_id = a.id
		WHERE `+ap+`
		ORDER BY `+sceneRosterActiveOrderBy+`
		LIMIT ? OFFSET ?
	`, rowsArgs...).Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to get scene artists: %w", err)
	}

	results := make([]*contracts.SceneArtistResponse, len(rows))
	for i, r := range rows {
		slug := ""
		if r.Slug != nil {
			slug = *r.Slug
		}
		results[i] = &contracts.SceneArtistResponse{
			ID:               r.ID,
			Slug:             slug,
			Name:             r.Name,
			City:             r.City,
			State:            r.State,
			ShowCount:        r.ShowCount,
			IsActive:         r.IsActive,
			BandcampEmbedURL: r.BandcampEmbedURL,
		}
	}

	return results, total, nil
}

// GetRepresentativeEmbed returns the single band whose Bandcamp embed represents
// the scene — the top band with a non-null bandcamp_embed_url in the same
// active-first ordering as GetActiveArtists, computed over the FULL metro roster
// (PSY-1294). Returns nil when no band based here has an embed. This is the
// full-roster FALLBACK: the handler first looks for the embed in the fetched
// roster page (where the top embed-having band almost always is) and only calls
// this when the page has none but the roster is larger, so it decouples the
// /atlas preview's player from the fetched window without a query per preview.
func (s *SceneService) GetRepresentativeEmbed(city, state string, activeWindowDays int) (*contracts.SceneRepresentativeEmbed, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	scope, err := s.scopeFor(city, state)
	if err != nil {
		return nil, err
	}
	if n, err := s.verifiedVenueCount(scope); err != nil {
		return nil, fmt.Errorf("failed to count venues: %w", err)
	} else if n < sceneMinVenues {
		return nil, apperrors.ErrSceneNotFound(fmt.Sprintf("scene not found: %s, %s", city, state))
	}

	ap, aargs := s.artistPredicate(scope, "a")
	activeCutoff := time.Now().UTC().AddDate(0, 0, -activeWindowDays)

	type embedRow struct {
		Slug             *string `gorm:"column:slug"`
		Name             string  `gorm:"column:name"`
		BandcampEmbedURL string  `gorm:"column:bandcamp_embed_url"`
	}

	// Same active-first ordering as GetActiveArtists (shared sceneRosterActiveOrderBy
	// const), restricted to bands that HAVE an embed, top 1. The is_active and
	// show_count SELECT aliases are REQUIRED by that ORDER BY and must stay even
	// though embedRow ignores them — dropping them makes Postgres fail to resolve
	// the ORDER BY. Active bands surface first; a dormant band is the fallback
	// (PSY-1294 decision). Placeholder order mirrors GetActiveArtists: cutoff
	// (SELECT), status (subquery), then the roster predicate args.
	args := append([]any{activeCutoff, catalogm.ShowStatusApproved}, aargs...)
	var rows []embedRow
	result := s.db.Raw(`
		SELECT a.slug, a.name, a.bandcamp_embed_url,
		       COALESCE(ss.last_show >= ?, false) AS is_active,
		       COALESCE(ss.show_count, 0) AS show_count
		FROM artists a
		LEFT JOIN (
			SELECT sa.artist_id,
			       COUNT(DISTINCT s.id) AS show_count,
			       MAX(s.event_date) AS last_show
			FROM show_artists sa
			JOIN shows s ON s.id = sa.show_id
			WHERE s.status = ?
			GROUP BY sa.artist_id
		) ss ON ss.artist_id = a.id
		WHERE `+ap+` AND a.bandcamp_embed_url IS NOT NULL AND a.bandcamp_embed_url <> ''
		ORDER BY `+sceneRosterActiveOrderBy+`
		LIMIT ?
	`, append(args, representativeEmbedCandidates)...).Scan(&rows)
	if result.Error != nil {
		return nil, fmt.Errorf("failed to get representative embed: %w", result.Error)
	}
	// Candidates, then the shape rule in Go (PSY-1966). SQL can filter on
	// non-emptiness but not on "the renderer will accept this", and since the
	// preview now gates its heading on exactly that, a LIMIT 1 that landed on a
	// junk row would suppress the whole Listen block for the metro instead of
	// falling through to the next band. Keeping the rule in one Go predicate,
	// rather than restating a host anchor in SQL, is what stops the two from
	// disagreeing.
	for _, row := range rows {
		if !utils.IsResolvableBandcampURL(row.BandcampEmbedURL) {
			continue
		}
		slug := ""
		if row.Slug != nil {
			slug = *row.Slug
		}
		return &contracts.SceneRepresentativeEmbed{
			EmbedURL:   row.BandcampEmbedURL,
			ArtistName: row.Name,
			ArtistSlug: slug,
		}, nil
	}
	// Nothing renderable in the candidate window: the preview shows no player.
	return nil, nil
}

// sceneSlugExprSQL is the no-CBSA slug form stored on venues. Must stay
// byte-for-byte identical to idx_venues_verified_scene_slug (PSY-1804), which
// serves both readers: publishedSceneGroup's candidate lookup and
// ParseSceneSlug's literal fallback. Re-parsing the slug by collapsing hyphens
// to spaces would break hyphenated cities ("Winston-Salem").
const sceneSlugExprSQL = `LOWER(REPLACE(city, ' ', '-')) || '-' || LOWER(state)`

const (
	// sceneSlugMissCacheTTL bounds how long an unresolvable slug stays 404
	// without re-checking the DB. A verified venue that appears later must
	// resolve once this window elapses.
	sceneSlugMissCacheTTL = 2 * time.Minute
	// sceneSlugMissCacheMax caps the miss map so a crawler enumerating unique
	// slugs cannot grow it without bound. On overflow the whole map is dropped
	// rather than evicted LRU-style: the TTL is short, a cold miss is two
	// indexed reads on venues, and a crude bound that is obviously correct
	// beats an LRU that is subtly wrong (same pattern as the public calendar
	// feeds).
	sceneSlugMissCacheMax = 4096
)

// parseSceneSlugParts splits a scene slug "city-state" into its raw lowercase
// city and 2-letter state. The LAST '-' separates the state; earlier '-' are
// part of a multi-word city ("los-angeles-ca" → "los angeles", "ca"). Returns
// ("","") for a slug with no usable separator. ParseSceneSlug splits a slug
// with it to ask the geocoder which CBSA the place pins, and hands that answer
// to publishedSceneGroup as its metro candidate.
func parseSceneSlugParts(slug string) (city, state string) {
	slug = strings.TrimSpace(strings.ToLower(slug))
	i := strings.LastIndex(slug, "-")
	if i <= 0 || i == len(slug)-1 {
		return "", ""
	}
	return strings.ReplaceAll(slug[:i], "-", " "), slug[i+1:]
}

// ParseSceneSlug resolves a scene slug to the scene's canonical DISPLAY identity
// (city, state), in three readings, narrowest first.
//
// The slug's own venue group answers first: the group that publishes this slug
// displays under the identity its page must serve, and that is the identity the
// scenes directory published the slug under. A city whose verified rooms all
// carry a NULL venues.metro is such a group, and the metro reading below would
// answer with a principal city those rooms are not in.
//
// A slug NO group publishes resolves through the geo dataset: a US slug whose
// (city,state) pins a Census CBSA resolves to that metro's PRINCIPAL city, so a
// member slug ("tempe-az", "brooklyn-ny") lands on its metro's canonical scene
// instead of 404ing (PSY-1255 step C). A slug with no CBSA falls back to
// matching a verified venue's literal (city, state).
//
// Only the first reading knows whether a scene EXISTS, and it is not a gate:
// the two below resolve identities with too few verified rooms to be a scene,
// and GetSceneDetail's own >= sceneMinVenues check is what turns those into a
// 404.
func (s *SceneService) ParseSceneSlug(slug string) (string, string, error) {
	if s.db == nil {
		return "", "", fmt.Errorf("database not initialized")
	}
	if s.slugMissCached(slug) {
		return "", "", apperrors.ErrSceneNotFound(fmt.Sprintf("scene not found for slug: %s", slug))
	}

	cbsa := ""
	if city, state := parseSceneSlugParts(slug); city != "" && s.geocoder != nil {
		if m, ok := s.geocoder.ResolveMetro(city, state, usCountry); ok {
			cbsa = m.CBSACode
		}
	}

	grp, ok, err := publishedSceneGroup(s.db, s.geocoder, slug, cbsa)
	if err != nil {
		return "", "", err
	}
	if ok {
		city, state := metroDisplayIdentity(grp.Metro, grp.City, grp.State)
		return city, state, nil
	}

	if cbsa != "" {
		if mp, ok := geo.MetroPrincipalByCBSA(cbsa); ok {
			return mp.City, mp.State, nil
		}
	}

	// No CBSA (non-US, or a US place not in any metro): resolve to a verified
	// venue's literal city/state, exactly as before. DISTINCT is omitted so
	// idx_venues_verified_scene_slug can serve an Index Only Scan; ORDER BY
	// city, state LIMIT 1 still picks a stable pair when several rows match.
	type cityState struct {
		City  string
		State string
	}
	var result cityState
	if err = s.db.Raw(`
		SELECT city, state
		FROM venues
		WHERE verified = true
		  AND `+sceneSlugExprSQL+` = ?
		ORDER BY city, state
		LIMIT 1
	`, strings.ToLower(slug)).Scan(&result).Error; err != nil {
		return "", "", fmt.Errorf("failed to resolve scene slug: %w", err)
	}
	if result.City == "" {
		s.rememberSlugMiss(slug)
		return "", "", apperrors.ErrSceneNotFound(fmt.Sprintf("scene not found for slug: %s", slug))
	}

	return result.City, result.State, nil
}

func (s *SceneService) slugMissCached(slug string) bool {
	if s.slugMisses == nil {
		return false
	}
	key := strings.ToLower(slug)
	s.missMu.Lock()
	defer s.missMu.Unlock()
	exp, ok := s.slugMisses[key]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(s.slugMisses, key)
		return false
	}
	return true
}

func (s *SceneService) rememberSlugMiss(slug string) {
	if s.slugMisses == nil {
		return
	}
	key := strings.ToLower(slug)
	s.missMu.Lock()
	defer s.missMu.Unlock()
	if len(s.slugMisses) >= sceneSlugMissCacheMax {
		s.slugMisses = make(map[string]time.Time, sceneSlugMissCacheMax)
	}
	s.slugMisses[key] = time.Now().Add(sceneSlugMissCacheTTL)
}

// sceneKeyForGroup is the Go-side spelling of sceneGroupKeySQL: the CBSA metro
// of a scene's venue group, else its lower/trimmed city|state fallback.
//
// Two batched lookups (the genre distribution and the calendar-week counts) key
// their results by that SQL expression, so anything matching a Go-side group to
// one of those maps has to build the key identically. One function, so a change
// to the SQL identity has one Go counterpart to change with it.
//
// NOT the scene's published identity — that is sceneGroupSlug, and it is COARSER
// than this key (see collapseSceneGroupsToCanonicalSlug). Reach for this one to
// look a group up in a batched aggregation, for that one to name a scene.
func sceneKeyForGroup(metro, city, state string) string {
	if metro != "" {
		return metro
	}
	return strings.ToLower(strings.TrimSpace(city)) + "|" + strings.ToLower(strings.TrimSpace(state))
}

// metroDisplayIdentity resolves a scene's DISPLAY (city, state): the metro's
// principal city when the scene keys on a CBSA, the literal place otherwise.
//
// The same resolution ParseSceneSlug performs, which is what makes a slug built
// from this answer round-trip back to the scene it names. Takes the three fields
// rather than a scope so the sitemap's grouped rows and the query scopes can
// share one definition — two of them would eventually disagree about which city
// a metro is displayed under, and the slug would stop resolving.
func metroDisplayIdentity(metro, city, state string) (string, string) {
	if metro != "" {
		if mp, ok := geo.MetroPrincipalByCBSA(metro); ok {
			return mp.City, mp.State
		}
	}
	return city, state
}

// buildSceneSlug generates a URL-safe slug from city and state.
// Example: "Phoenix", "AZ" → "phoenix-az"
func buildSceneSlug(city, state string) string {
	slug := strings.ToLower(city)
	slug = strings.ReplaceAll(slug, " ", "-")
	slug = slug + "-" + strings.ToLower(state)
	return slug
}

// Thresholds for genre intelligence.
const (
	sceneGenreMinTaggedArtists     = 30
	sceneDiversityMinTaggedArtists = 50
	sceneDiversityMinGenres        = 5
	venueGenreMinShows             = 10
)

// GetSceneGenreDistribution returns genre tags ranked by the number of distinct
// artists BASED in the metro that carry that genre tag (PSY-1255 step C).
// Returns empty if fewer than 30 tagged artists exist for the scene.
func (s *SceneService) GetSceneGenreDistribution(city, state string) ([]contracts.GenreCount, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	scope, err := s.scopeFor(city, state)
	if err != nil {
		return nil, err
	}
	ap, aargs := s.artistPredicate(scope, "a")

	type genreRow struct {
		TagID uint   `gorm:"column:tag_id"`
		Name  string `gorm:"column:name"`
		Slug  string `gorm:"column:slug"`
		Count int    `gorm:"column:count"`
	}

	var rows []genreRow
	err = s.db.Raw(`
		SELECT t.id AS tag_id, t.name, t.slug, COUNT(DISTINCT a.id) AS count
		FROM artists a
		JOIN entity_tags et ON et.entity_type = 'artist' AND et.entity_id = a.id
		JOIN tags t ON t.id = et.tag_id AND t.category = 'genre'
		WHERE `+ap+`
		GROUP BY t.id, t.name, t.slug
		ORDER BY count DESC
	`, aargs...).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to get scene genre distribution: %w", err)
	}

	// Check if total tagged artists meets threshold
	totalTagged := 0
	for _, r := range rows {
		totalTagged += r.Count
	}
	if totalTagged < sceneGenreMinTaggedArtists {
		return []contracts.GenreCount{}, nil
	}

	result := make([]contracts.GenreCount, len(rows))
	for i, r := range rows {
		result[i] = contracts.GenreCount{
			TagID: r.TagID,
			Name:  r.Name,
			Slug:  r.Slug,
			Count: r.Count,
		}
	}

	return result, nil
}

// GetGenreDiversityIndex computes the normalized Shannon entropy of the genre
// distribution across the bands BASED in the metro (PSY-1255 step C). Returns a
// value in [0, 1] where higher values indicate more genre diversity. Returns -1
// when there is insufficient data (fewer than 50 tagged artists or fewer than 5
// genres).
func (s *SceneService) GetGenreDiversityIndex(city, state string) (float64, error) {
	if s.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}

	scope, err := s.scopeFor(city, state)
	if err != nil {
		return 0, err
	}
	ap, aargs := s.artistPredicate(scope, "a")

	type genreRow struct {
		Count int `gorm:"column:count"`
	}

	var rows []genreRow
	err = s.db.Raw(`
		SELECT COUNT(DISTINCT a.id) AS count
		FROM artists a
		JOIN entity_tags et ON et.entity_type = 'artist' AND et.entity_id = a.id
		JOIN tags t ON t.id = et.tag_id AND t.category = 'genre'
		WHERE `+ap+`
		GROUP BY t.id
		ORDER BY count DESC
	`, aargs...).Scan(&rows).Error
	if err != nil {
		return 0, fmt.Errorf("failed to get genre diversity index: %w", err)
	}

	// Check thresholds
	totalTagged := 0
	counts := make([]int, len(rows))
	for i, r := range rows {
		totalTagged += r.Count
		counts[i] = r.Count
	}

	if totalTagged < sceneDiversityMinTaggedArtists || len(counts) < sceneDiversityMinGenres {
		return -1, nil
	}

	return NormalizedShannonEntropy(counts), nil
}

// NormalizedShannonEntropy computes normalized Shannon entropy in [0, 1].
// Exported for testing.
func NormalizedShannonEntropy(counts []int) float64 {
	total := 0
	for _, c := range counts {
		total += c
	}
	if total == 0 {
		return 0
	}
	entropy := 0.0
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / float64(total)
		entropy -= p * math.Log2(p)
	}
	maxEntropy := math.Log2(float64(len(counts)))
	if maxEntropy == 0 {
		return 0
	}
	return entropy / maxEntropy
}

// DiversityLabel returns a human-readable label for a diversity index value.
func DiversityLabel(index float64) string {
	if index < 0 {
		return ""
	}
	if index >= 0.8 {
		return "Highly diverse"
	}
	if index >= 0.5 {
		return "Mixed"
	}
	if index >= 0.2 {
		return "Genre-focused"
	}
	return ""
}

// ──────────────────────────────────────────────
// Scene graph (PSY-367)
// ──────────────────────────────────────────────

// Cluster sizing constants for the scene graph. v1 cluster signal is each artist's
// most-frequently-played venue within the scene; clusters smaller than the
// threshold roll up to a single "other" bucket, and the visible palette caps at
// the Okabe-Ito 8-color set (see docs/features/scene-graph-layout.md §5).
const (
	sceneClusterMinSize       = 6 // first-class cluster floor (else rolled to "other")
	sceneClusterMaxFirstClass = 8 // cap = Okabe-Ito palette size
	sceneClusterOtherID       = "other"
	sceneClusterOtherLabel    = "Other"
)

// allowedSceneEdgeTypes whitelists relationship types that the scene graph
// surfaces. shared_bills + shared_label + member_of carry signal at scene scale;
// `similar` is an editorial vote that doesn't compose well across many artists,
// and `radio_cooccurrence` is station-level rather than scene-level. Constrain
// here so the API surface stays predictable as new types are added.
var allowedSceneEdgeTypes = map[string]bool{
	"shared_bills": true,
	"shared_label": true,
	"member_of":    true,
	"side_project": true,
}

// sceneArtistRow is the unified result of the scene-artists + primary-venue CTE.
type sceneArtistRow struct {
	ArtistID         uint    `gorm:"column:artist_id"`
	Name             string  `gorm:"column:name"`
	Slug             *string `gorm:"column:slug"`
	City             *string `gorm:"column:city"`
	State            *string `gorm:"column:state"`
	PrimaryVenueID   *uint   `gorm:"column:primary_venue_id"`
	PrimaryVenueName *string `gorm:"column:primary_venue_name"`
	RosterTotal      int     `gorm:"column:roster_total"` // full metro roster (same on every row)
}

// sceneRelationshipRow is the in-scope relationship payload from artist_relationships.
type sceneRelationshipRow struct {
	SourceArtistID   uint            `gorm:"column:source_artist_id"`
	TargetArtistID   uint            `gorm:"column:target_artist_id"`
	RelationshipType string          `gorm:"column:relationship_type"`
	Score            float32         `gorm:"column:score"`
	Detail           json.RawMessage `gorm:"column:detail"`
}

// GetSceneGraph returns the typed-edge artist relationship graph scoped to a
// single scene (city + state). Cluster IDs are computed at query time from each
// artist's most-frequent venue within the scene; the result is read-only (no
// vote data) and includes derived fields (`is_isolate`, `is_cross_cluster`)
// that the frontend would otherwise have to recompute on every render.
//
// types filters to the subset of allowed scene edge types (see
// allowedSceneEdgeTypes); empty/nil means "all allowed types".
//
// clusterBy selects the cluster signal (PSY-1262): "venue" (default) keeps
// the PSY-367 most-played-venue clusters; "community" projects the persisted
// Leiden similarity partition (artists.community_id, labeled "Around
// {artist}"). Unknown values fall back to venue; artists without a community
// (or when the partition has never been computed) roll into "other".
func (s *SceneService) GetSceneGraph(city, state string, types []string, clusterBy string) (*contracts.SceneGraphResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Validate scene exists (mirrors GetActiveArtists / GetSceneDetail).
	scope, err := s.scopeFor(city, state)
	if err != nil {
		return nil, err
	}
	if n, err := s.verifiedVenueCount(scope); err != nil {
		return nil, fmt.Errorf("failed to count venues: %w", err)
	} else if n < sceneMinVenues {
		return nil, apperrors.ErrSceneNotFound(fmt.Sprintf("scene not found: %s, %s", city, state))
	}

	// Whitelist + dedupe types. Empty input means "all allowed types"; an input
	// that was non-empty but resolved to nothing (every value unknown to the
	// allowlist) must short-circuit to zero edges, not silently fall back to
	// "all types".
	resolvedTypes := resolveSceneEdgeTypes(types)
	noEdgesByFilter := len(types) > 0 && len(resolvedTypes) == 0

	// 1. Single CTE query — top-N metro-roster artists (by approved show activity)
	//    + each one's most-frequent venue ACROSS the metro.
	rows, rosterTotal, err := s.querySceneArtistsWithPrimaryVenue(scope)
	if err != nil {
		return nil, fmt.Errorf("failed to query scene artists: %w", err)
	}

	resp := &contracts.SceneGraphResponse{
		Scene: contracts.SceneGraphInfo{
			Slug:             buildSceneSlug(city, state),
			City:             city,
			State:            state,
			ArtistCount:      len(rows),
			MetroRosterTotal: rosterTotal,
			RosterTruncated:  rosterTotal > len(rows),
		},
		Clusters: []contracts.SceneGraphCluster{},
		Nodes:    []contracts.SceneGraphNode{},
		Links:    []contracts.SceneGraphLink{},
	}

	if len(rows) == 0 {
		return resp, nil
	}

	// 2+3. Cluster pass + per-artist assignment. Venue mode counts artists per
	//    primary venue (PSY-367); community mode projects the persisted Leiden
	//    partition (PSY-1262). Both share the first-class rules: size >=
	//    sceneClusterMinSize, capped at the Okabe-Ito palette, long tail rolls
	//    into "other".
	artistIDs := make([]uint, 0, len(rows))
	for _, r := range rows {
		artistIDs = append(artistIDs, r.ArtistID)
	}

	var clusterByArtist map[uint]string
	if clusterBy == "community" {
		communityClusters, communityByArtist, err := s.buildCommunityClusters(artistIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to build community clusters: %w", err)
		}
		resp.Clusters = communityClusters
		clusterByArtist = communityByArtist
	} else {
		clusters, clusterIDByVenue := buildSceneClusters(rows)
		resp.Clusters = clusters
		clusterByArtist = make(map[uint]string, len(rows))
		for _, r := range rows {
			clusterID := sceneClusterOtherID
			if r.PrimaryVenueID != nil {
				if cid, ok := clusterIDByVenue[*r.PrimaryVenueID]; ok {
					clusterID = cid
				}
			}
			clusterByArtist[r.ArtistID] = clusterID
		}
	}

	// 4. Batch query upcoming-show-count for every node (mirror GetArtistGraph §4).
	upcomingByArtist := s.batchUpcomingShowCount(artistIDs)

	// 4a. Batch query each node's next-show summary (PSY-1449) — ONE query for
	// the whole artist set so a date/venue chip never costs N graph-card fetches.
	nextShowByArtist := batchArtistNextShows(s.db, artistIDs)

	// 4b. Batch query playable-audio for every node (PSY-1379): which artists have
	// an embed the node-select panel will actually play, so the canvas can mark them.
	playableByArtist := batchArtistPlayableAudio(s.db, artistIDs)

	// 5. Query in-scope relationships — both endpoints in the scene's artist set.
	var links []sceneRelationshipRow
	if !noEdgesByFilter {
		fetched, err := queryRelationshipsAmongArtists(s.db, artistIDs, resolvedTypes, RadioBackboneAlpha())
		if err != nil {
			return nil, fmt.Errorf("failed to query scene relationships: %w", err)
		}
		links = fetched
	}

	// 5a. Collapse label rosters into hub nodes (PSY-1530). A label with
	// labelHubMinRoster+ in-scene artists arrives from
	// DeriveSharedLabels as a complete C(n,2) clique; one hub plus n
	// membership spokes carries the same fact in a drawable shape. The builder
	// is scope-agnostic, so this is the scene scope of it: the in-scene roster
	// is both the artist set and the bound on the membership read. Hub
	// failure is non-fatal: the scene graph still renders as pairwise edges
	// (today's behavior) rather than 500ing on a decorative layer.
	var hubs labelHubs
	// Hubs are a projection of shared_label, so a filter that excludes that
	// type must exclude the hubs too — otherwise a caller who asked not to see
	// label edges still gets hubs whose spokes they excluded.
	if !noEdgesByFilter && slices.Contains(resolvedTypes, catalogm.RelationshipTypeSharedLabel) {
		rosterRows, err := queryLabelRosters(s.db, artistIDs)
		if err != nil {
			slog.Error("scene graph: label roster query failed; falling back to pairwise label edges",
				"scene", resp.Scene.Slug, "artist_count", len(artistIDs), "error", err)
		} else if built, err := buildLabelHubs(rosterRows, artistIDs); err != nil {
			slog.Error("scene graph: label hub build failed; falling back to pairwise label edges",
				"scene", resp.Scene.Slug, "artist_count", len(artistIDs),
				"roster_rows", len(rosterRows), "error", err)
		} else {
			hubs = built
		}
	}

	// 6. Build the link payload + flag cross-cluster ties. Pairwise
	// `shared_label` edges whose every shared label became a hub are dropped —
	// the spokes already carry them.
	connected := make(map[uint]bool, len(rows))
	for _, l := range links {
		if l.RelationshipType == catalogm.RelationshipTypeSharedLabel &&
			hubs.replacesSharedLabelEdge(l.SourceArtistID, l.TargetArtistID) {
			continue
		}

		srcCluster := clusterByArtist[l.SourceArtistID]
		tgtCluster := clusterByArtist[l.TargetArtistID]

		var detail any
		if len(l.Detail) > 0 {
			_ = json.Unmarshal(l.Detail, &detail)
		}

		resp.Links = append(resp.Links, contracts.SceneGraphLink{
			SourceID:       l.SourceArtistID,
			TargetID:       l.TargetArtistID,
			Type:           l.RelationshipType,
			Score:          float64(l.Score),
			Detail:         detail,
			IsCrossCluster: srcCluster != tgtCluster,
		})

		connected[l.SourceArtistID] = true
		connected[l.TargetArtistID] = true
	}

	// 6a. Append the membership spokes. A roster artist reached only by a spoke
	// is connected — it anchors to its hub, so it must not also land on the
	// not-yet-connected shelf.
	for _, spoke := range hubs.Spokes {
		resp.Links = append(resp.Links, spoke)
		connected[spoke.TargetID] = true
	}
	resp.Scene.EdgeCount = len(resp.Links)

	// 7. Build node list with is_isolate set from the post-filter link set.
	for _, r := range rows {
		slug := ""
		if r.Slug != nil {
			slug = *r.Slug
		}
		ncity := ""
		if r.City != nil {
			ncity = *r.City
		}
		nstate := ""
		if r.State != nil {
			nstate = *r.State
		}
		resp.Nodes = append(resp.Nodes, contracts.SceneGraphNode{
			ID:                r.ArtistID,
			EntityType:        contracts.SceneNodeKindArtist,
			Name:              r.Name,
			Slug:              slug,
			City:              ncity,
			State:             nstate,
			UpcomingShowCount: upcomingByArtist[r.ArtistID],
			ClusterID:         clusterByArtist[r.ArtistID],
			IsIsolate:         !connected[r.ArtistID],
			HasPlayableAudio:  playableByArtist[r.ArtistID],
			NextShow:          nextShowByArtist[r.ArtistID], // nil (omitted) when no upcoming show
		})
	}

	// 7a. Append label hub nodes after the artists so the artist ordering the
	// existing consumers rely on is untouched.
	resp.Nodes = append(resp.Nodes, hubs.Nodes...)
	resp.Scene.LabelCount = len(hubs.Nodes)

	return resp, nil
}

// resolveSceneEdgeTypes filters the caller's requested types against the
// scene-graph allowlist and returns a deterministic slice. Empty input → all
// allowed types.
func resolveSceneEdgeTypes(requested []string) []string {
	if len(requested) == 0 {
		out := make([]string, 0, len(allowedSceneEdgeTypes))
		for t := range allowedSceneEdgeTypes {
			out = append(out, t)
		}
		// Deterministic order so query plans + tests don't churn.
		sortStringsAsc(out)
		return out
	}
	seen := make(map[string]bool, len(requested))
	out := make([]string, 0, len(requested))
	for _, t := range requested {
		if !allowedSceneEdgeTypes[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	sortStringsAsc(out)
	return out
}

// sortStringsAsc is a tiny insertion sort on strings — same shape as the
// insertion sort patterns in artist_relationship_service.go. Kept inline to
// avoid pulling in `sort` for one call site.
func sortStringsAsc(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// querySceneArtistsWithPrimaryVenue runs the CTE that selects the top-N bands
// BASED in the scene's metro (PSY-1255 step C), ranked by approved show count
// at metro venues (tie-break: most recent show, then name). Each selected
// artist's most-frequently-played venue ACROSS the metro is resolved in the
// same pass. Returns the capped roster rows and the full metro roster size
// (for the PSY-1277 truncation flag).
func (s *SceneService) querySceneArtistsWithPrimaryVenue(scope sceneScope) ([]sceneArtistRow, int, error) {
	ap, aargs := s.artistPredicate(scope, "a")
	// Two predicates, because the CTEs below answer different questions.
	//
	// activityPredicate RANKS the roster and decides which bands survive
	// sceneGraphRosterLimit. It is the bare scope: a band's standing in a town is
	// every show it played there, and scoring its DIY bookings at zero would sink
	// the busiest local band below one that has never played.
	//
	// labelPredicate picks primary_venue_name, which is PUBLISHED as a roster
	// row's room and as a scene-graph cluster label, so it is the tracked rule.
	// A band whose only bookings are at untracked rooms keeps a NULL primary
	// venue, the same state a band with no bookings at all is in, which
	// buildSceneClusters skips.
	//
	// Both carry the same args: the verified term binds nothing.
	activityPredicate, vargs := scope.venuePredicate("v")
	labelPredicate, _ := trackedVenuePredicate(scope, "v")
	const q = `
		WITH scene_artists AS (
			SELECT a.id AS artist_id FROM artists a WHERE %s
		),
		roster_total AS (
			SELECT COUNT(*)::bigint AS total FROM scene_artists
		),
		artist_metro_activity AS (
			SELECT
				sa.artist_id,
				COUNT(DISTINCT s.id) AS show_count,
				MAX(s.event_date) AS last_show
			FROM show_artists sa
			JOIN shows s ON s.id = sa.show_id AND s.status = ?
			JOIN show_venues sv ON sv.show_id = s.id
			JOIN venues v ON v.id = sv.venue_id AND %s
			WHERE sa.artist_id IN (SELECT artist_id FROM scene_artists)
			GROUP BY sa.artist_id
		),
		ranked_roster AS (
			SELECT
				sca.artist_id,
				ROW_NUMBER() OVER (
					ORDER BY COALESCE(ama.show_count, 0) DESC,
					         ama.last_show DESC NULLS LAST,
					         a.name ASC
				) AS rn
			FROM scene_artists sca
			JOIN artists a ON a.id = sca.artist_id
			LEFT JOIN artist_metro_activity ama ON ama.artist_id = sca.artist_id
		),
		selected_roster AS (
			SELECT artist_id FROM ranked_roster WHERE rn <= ?
		),
		artist_venue_counts AS (
			SELECT
				sa.artist_id,
				v.id AS venue_id,
				v.name AS venue_name,
				COUNT(DISTINCT s.id) AS plays,
				MAX(s.event_date) AS last_played,
				ROW_NUMBER() OVER (
					PARTITION BY sa.artist_id
					ORDER BY COUNT(DISTINCT s.id) DESC, MAX(s.event_date) DESC
				) AS rn
			FROM show_artists sa
			JOIN shows s ON s.id = sa.show_id
			JOIN show_venues sv ON sv.show_id = s.id
			JOIN venues v ON v.id = sv.venue_id
			WHERE %s AND s.status = ?
				AND sa.artist_id IN (SELECT artist_id FROM selected_roster)
			GROUP BY sa.artist_id, v.id, v.name
		)
		SELECT
			a.id   AS artist_id,
			a.name AS name,
			a.slug AS slug,
			a.city AS city,
			a.state AS state,
			avc.venue_id   AS primary_venue_id,
			avc.venue_name AS primary_venue_name,
			rt.total AS roster_total
		FROM artists a
		JOIN selected_roster sr ON sr.artist_id = a.id
		CROSS JOIN roster_total rt
		LEFT JOIN artist_venue_counts avc ON avc.artist_id = a.id AND avc.rn = 1
		ORDER BY a.name ASC
	`
	args := append(append([]any{}, aargs...), catalogm.ShowStatusApproved)
	args = append(args, vargs...)
	args = append(args, sceneGraphRosterLimit)
	args = append(args, vargs...)
	args = append(args, catalogm.ShowStatusApproved)
	var rows []sceneArtistRow
	if err := s.db.Raw(fmt.Sprintf(q, ap, activityPredicate, labelPredicate), args...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	rosterTotal := 0
	if len(rows) > 0 {
		rosterTotal = rows[0].RosterTotal
	} else {
		// Empty capped roster — still need the full metro count for the truncation flag.
		var n int64
		countQ := "SELECT COUNT(*) FROM artists a WHERE " + ap
		if err := s.db.Raw(countQ, aargs...).Scan(&n).Error; err != nil {
			return nil, 0, err
		}
		rosterTotal = int(n)
	}
	return rows, rosterTotal, nil
}

// queryRelationshipsAmongArtists fetches all stored relationships where BOTH
// source and target artist IDs are in the given artist set, optionally
// filtered to the resolved type list. Since PSY-1323 the derive steps keep
// one-off co-bills (minShows=1) with a low score rather than excluding them,
// and this query applies NO weight filter — every stored edge among the
// roster is returned. The blast radius is bounded by the roster cap upstream
// and by the frontend's score-scaled edge rendering (edgeGrammar.edgeWidth),
// which de-emphasizes low-score one-off edges visually; if dense scenes
// hairball after the PSY-1323 re-derive, add a min-score filter or per-node
// cap here. Shared by the scene graph (PSY-367) and the festival graph
// (PSY-1080).
//
// backboneAlpha applies the PSY-1293 disparity-filter backbone to the dense
// radio_cooccurrence edges: when alpha > 0, a radio_cooccurrence edge is kept
// only if its backbone_significance < alpha (NULL significance = not in the
// backbone = dropped); non-radio relationship types are always kept. alpha <= 0
// disables the filter entirely (all edges kept, the pre-PSY-1293 behavior) — the
// festival graph passes 0 as the backbone is a scene-scale tool (see the ego
// treatment in GetArtistGraph, which UNIONs the backbone rather than replacing
// its top-k floor).
func queryRelationshipsAmongArtists(db *gorm.DB, artistIDs []uint, types []string, backboneAlpha float64) ([]sceneRelationshipRow, error) {
	if len(artistIDs) < 2 {
		return nil, nil
	}
	var rows []sceneRelationshipRow
	q := db.Table("artist_relationships").
		Select("source_artist_id, target_artist_id, relationship_type, score, detail").
		Where("source_artist_id IN ? AND target_artist_id IN ?", artistIDs, artistIDs)
	if len(types) > 0 {
		q = q.Where("relationship_type IN ?", types)
	}
	if backboneAlpha > 0 {
		q = q.Where("relationship_type <> ? OR backbone_significance < ?",
			catalogm.RelationshipTypeRadioCooccurrence, backboneAlpha)
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// batchUpcomingShowCount returns a map of artist_id → upcoming approved show
// count, mirroring the batch pattern in GetArtistGraph step 4. Returns an empty
// map (never nil) so callers can index without a nil check. Delegates to the
// shared graph helper (PSY-1081).
func (s *SceneService) batchUpcomingShowCount(artistIDs []uint) map[uint]int {
	return batchArtistUpcomingShowCounts(s.db, artistIDs)
}

// buildSceneClusters converts the per-artist primary-venue rows into a sorted
// list of cluster definitions. Clusters >= sceneClusterMinSize are first-class
// (capped at sceneClusterMaxFirstClass = 8, the Okabe-Ito palette size); the
// remainder roll up to a single "other" cluster. Returns the cluster list
// (caller-facing) and a venue_id → cluster_id lookup (used to assign nodes).
func buildSceneClusters(rows []sceneArtistRow) ([]contracts.SceneGraphCluster, map[uint]string) {
	type venueCount struct {
		venueID uint
		name    string
		count   int
	}
	byVenue := make(map[uint]*venueCount)
	for _, r := range rows {
		if r.PrimaryVenueID == nil {
			continue
		}
		entry, ok := byVenue[*r.PrimaryVenueID]
		if !ok {
			name := ""
			if r.PrimaryVenueName != nil {
				name = *r.PrimaryVenueName
			}
			entry = &venueCount{venueID: *r.PrimaryVenueID, name: name}
			byVenue[*r.PrimaryVenueID] = entry
		}
		entry.count++
	}

	venues := make([]*venueCount, 0, len(byVenue))
	for _, v := range byVenue {
		venues = append(venues, v)
	}
	// Sort by count desc, then name asc for deterministic ordering on ties.
	for i := 1; i < len(venues); i++ {
		for j := i; j > 0; j-- {
			a, b := venues[j], venues[j-1]
			better := a.count > b.count || (a.count == b.count && a.name < b.name)
			if !better {
				break
			}
			venues[j], venues[j-1] = b, a
		}
	}

	clusterIDByVenue := make(map[uint]string, len(venues))
	clusters := make([]contracts.SceneGraphCluster, 0, len(venues)+1)
	otherSize := 0

	for i, v := range venues {
		if v.count >= sceneClusterMinSize && len(clusters) < sceneClusterMaxFirstClass {
			cid := fmt.Sprintf("v_%d", v.venueID)
			clusterIDByVenue[v.venueID] = cid
			clusters = append(clusters, contracts.SceneGraphCluster{
				ID:         cid,
				Label:      v.name,
				Size:       v.count,
				ColorIndex: i,
			})
			continue
		}
		// Falls into "other" — reuses the bucket id; no per-venue mapping needed.
		clusterIDByVenue[v.venueID] = sceneClusterOtherID
		otherSize += v.count
	}

	// Artists with no primary venue (defensive — e.g. data anomalies) land in "other".
	for _, r := range rows {
		if r.PrimaryVenueID == nil {
			otherSize++
		}
	}

	if otherSize > 0 {
		clusters = append(clusters, contracts.SceneGraphCluster{
			ID:         sceneClusterOtherID,
			Label:      sceneClusterOtherLabel,
			Size:       otherSize,
			ColorIndex: -1,
		})
	}

	return clusters, clusterIDByVenue
}

// buildCommunityClusters projects the persisted Leiden partition (PSY-1262)
// onto the scene's artist set: communities are counted by IN-SCENE members,
// first-classed by the same size/palette rules as venue clusters, labeled
// "Around {artist}" from artist_communities, and everything else — artists
// with NULL community_id, or members of communities below the size floor —
// rolls into "other". A never-computed partition therefore degrades to a
// single "other" cluster rather than erroring.
//
// Deliberate semantics worth knowing (adversarial review, 2026-07-02):
//   - Community identity is GLOBAL: the "Around {artist}" anchor is the
//     community's globally strongest member and may be based OUTSIDE this
//     scene — the same community carries the same label on every scene,
//     which is the point of one global partition. Cluster Size is in-scene;
//     artist_communities.member_count is global.
//   - In-scene connectivity is NOT validated: the Leiden guarantee holds on
//     the global input graph, but two in-scene members can be linked only
//     through out-of-scene artists or non-scene edge types, so a colored
//     cluster may render as visually separate islands (venue clusters make
//     no connectivity claim either).
//   - Assignments + labels are read in ONE statement so a request can't
//     straddle the nightly partition swap and mislabel clusters (the swap is
//     writer-atomic, but two separate reads would get two snapshots).
func (s *SceneService) buildCommunityClusters(artistIDs []uint) ([]contracts.SceneGraphCluster, map[uint]string, error) {
	type artistCommunityRow struct {
		ID          uint    `gorm:"column:id"`
		CommunityID *int    `gorm:"column:community_id"`
		LabelName   *string `gorm:"column:label_name"`
	}
	var rows []artistCommunityRow
	if err := s.db.Table("artists a").
		Select("a.id, a.community_id, la.name AS label_name").
		Joins("LEFT JOIN artist_communities ac ON ac.id = a.community_id").
		Joins("LEFT JOIN artists la ON la.id = ac.label_artist_id").
		Where("a.id IN ?", artistIDs).
		Scan(&rows).Error; err != nil {
		return nil, nil, fmt.Errorf("failed to load community assignments: %w", err)
	}

	communityByArtist := make(map[uint]int, len(rows))
	counts := make(map[int]int)
	labelByCommunity := make(map[int]string)
	for _, r := range rows {
		if r.CommunityID == nil {
			continue
		}
		communityByArtist[r.ID] = *r.CommunityID
		counts[*r.CommunityID]++
		if r.LabelName != nil {
			labelByCommunity[*r.CommunityID] = "Around " + *r.LabelName
		}
	}

	type communityCount struct {
		communityID int
		count       int
	}
	ordered := make([]communityCount, 0, len(counts))
	for c, n := range counts {
		ordered = append(ordered, communityCount{communityID: c, count: n})
	}
	// Size desc, community id asc on ties — deterministic like the venue sort.
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].count != ordered[j].count {
			return ordered[i].count > ordered[j].count
		}
		return ordered[i].communityID < ordered[j].communityID
	})

	clusterIDByCommunity := make(map[int]string, len(ordered))
	clusters := make([]contracts.SceneGraphCluster, 0, len(ordered)+1)
	otherSize := 0
	for _, cc := range ordered {
		if cc.count >= sceneClusterMinSize && len(clusters) < sceneClusterMaxFirstClass {
			cid := fmt.Sprintf("c_%d", cc.communityID)
			clusterIDByCommunity[cc.communityID] = cid
			label, ok := labelByCommunity[cc.communityID]
			if !ok {
				// Label row missing (partition/label drift) — degrade honestly.
				label = fmt.Sprintf("Community %d", cc.communityID)
			}
			clusters = append(clusters, contracts.SceneGraphCluster{
				ID:         cid,
				Label:      label,
				Size:       cc.count,
				ColorIndex: len(clusters),
			})
			continue
		}
		clusterIDByCommunity[cc.communityID] = sceneClusterOtherID
		otherSize += cc.count
	}

	clusterByArtist := make(map[uint]string, len(artistIDs))
	for _, id := range artistIDs {
		comm, ok := communityByArtist[id]
		if !ok {
			clusterByArtist[id] = sceneClusterOtherID
			otherSize++
			continue
		}
		clusterByArtist[id] = clusterIDByCommunity[comm]
	}

	if otherSize > 0 {
		clusters = append(clusters, contracts.SceneGraphCluster{
			ID:         sceneClusterOtherID,
			Label:      sceneClusterOtherLabel,
			Size:       otherSize,
			ColorIndex: -1,
		})
	}

	return clusters, clusterByArtist, nil
}
