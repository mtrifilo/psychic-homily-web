package catalog

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// VenueBillNetworkIntegrationSuite covers the PSY-365 venue co-bill graph
// service entry point. Mirrors SceneGraphIntegrationSuite in shape — the two
// endpoints share the same response contract on the frontend, so they share
// the same kind of integration coverage on the backend.
//
// What we pin here:
//   - Edge weight is AT-VENUE shared shows, not global (`TestCrossVenueLeakagePrevented`).
//   - The min-shared-shows threshold gates an edge from surfacing
//     (`TestThreshold`).
//   - Time-window filter scopes the artist + edge sets (`TestWindowFilter`).
//   - Empty / sparse cases produce stable, non-nil array fields so the JSON
//     contract holds for the frontend.
//   - Isolate derivation matches the post-edge-filter graph
//     (`TestIsolatesAndUpcomingCount`).
type VenueBillNetworkIntegrationSuite struct {
	suite.Suite
	deps *testhelpers.IntegrationDeps
}

func (s *VenueBillNetworkIntegrationSuite) SetupSuite() {
	s.deps = testhelpers.SetupIntegrationDeps(s.T())
}

func (s *VenueBillNetworkIntegrationSuite) TearDownTest() {
	testhelpers.CleanupTables(s.deps.DB)
}

func (s *VenueBillNetworkIntegrationSuite) TearDownSuite() {
	s.deps.TestDB.Cleanup()
}

func TestVenueBillNetworkIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(VenueBillNetworkIntegrationSuite))
}

// --- Helpers ---

// seedArtistForVenueBills mirrors seedSceneArtist — bare row with a slug so
// the response payload looks complete.
func (s *VenueBillNetworkIntegrationSuite) seedArtist(name string) *catalogm.Artist {
	a := &catalogm.Artist{Name: name}
	s.deps.DB.Create(a)
	slug := name + "-slug"
	s.deps.DB.Model(a).Update("slug", slug)
	return a
}

// seedShowAtVenue mirrors the scene_graph_test helper — one approved show on
// `eventDate` at `venue` with the given artist IDs in lineup order.
func (s *VenueBillNetworkIntegrationSuite) seedShowAtVenue(eventDate time.Time, venue *catalogm.Venue, artistIDs ...uint) uint {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := &catalogm.Show{
		Title:       "Show",
		EventDate:   eventDate,
		City:        testhelpers.StringPtr(venue.City),
		State:       testhelpers.StringPtr(venue.State),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	s.deps.DB.Create(show)
	s.deps.DB.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, venue.ID)
	for i, aid := range artistIDs {
		setType := "opener"
		if i == 0 {
			setType = "headliner"
		}
		s.deps.DB.Exec(
			"INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, ?, ?)",
			show.ID, aid, i, setType,
		)
	}
	return show.ID
}

// --- Tests ---

// TestVenueNotFound: an unknown venue id surfaces the existing 404 path so
// the handler can map it to huma.Error404NotFound consistently with the
// other venue endpoints.
func (s *VenueBillNetworkIntegrationSuite) TestVenueNotFound() {
	_, err := s.deps.VenueService.GetVenueBillNetwork(999_999, "all", nil)
	s.Require().Error(err)
}

// TestEmptyVenue: a venue with zero approved shows still resolves; the
// payload arrays are non-nil empty so JSON is contract-stable.
func (s *VenueBillNetworkIntegrationSuite) TestEmptyVenue() {
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Empty Bar", "Phoenix", "AZ")

	graph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(venue.ID, graph.Venue.ID)
	s.Equal("Phoenix", graph.Venue.City)
	s.Equal(0, graph.Venue.ArtistCount)
	s.Equal(0, graph.Venue.EdgeCount)
	s.Equal(0, graph.Venue.ShowCount)
	s.Equal("all_time", graph.Venue.Window)
	s.Empty(graph.Nodes)
	s.Empty(graph.Links)
	s.Empty(graph.Clusters)
	s.NotNil(graph.Nodes, "nodes should be empty array, not nil")
	s.NotNil(graph.Links, "links should be empty array, not nil")
	s.NotNil(graph.Clusters, "clusters should be empty array, not nil")
}

// TestSingleShowNoCoBills: a venue with one show + one artist surfaces the
// artist as an isolate (no co-bills). No edges, AtVenueShowCount=1.
func (s *VenueBillNetworkIntegrationSuite) TestSingleShowNoCoBills() {
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Solo Bar", "Phoenix", "AZ")
	a := s.seedArtist("Solo")
	s.seedShowAtVenue(time.Now().UTC().AddDate(0, -1, 0), venue, a.ID)

	graph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(1, graph.Venue.ArtistCount)
	s.Equal(1, graph.Venue.ArtistTotal, "under the cap, total equals the graph count")
	s.False(graph.Venue.RosterTruncated, "under the cap, no truncation is disclosed")
	s.Equal(1, graph.Venue.ShowCount)
	s.Equal(0, graph.Venue.EdgeCount)
	s.Require().Len(graph.Nodes, 1)
	s.True(graph.Nodes[0].IsIsolate)
	s.Equal(1, graph.Nodes[0].AtVenueShowCount)
}

// TestThreshold: two artists must share at least venueBillMinSharedShows
// shows at the venue (= 2) for an edge to surface. One shared show → no edge,
// both artists are isolates. Two shared shows → edge surfaces.
func (s *VenueBillNetworkIntegrationSuite) TestThreshold() {
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Threshold Bar", "Phoenix", "AZ")
	a := s.seedArtist("Threshold-A")
	b := s.seedArtist("Threshold-B")

	now := time.Now().UTC()
	// One shared show — below threshold.
	s.seedShowAtVenue(now.AddDate(0, -1, 0), venue, a.ID, b.ID)

	graph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(0, graph.Venue.EdgeCount, "single shared show should not surface an edge (min=2)")
	s.Empty(graph.Links)
	for _, n := range graph.Nodes {
		s.True(n.IsIsolate, "%s should be isolate below threshold", n.Name)
	}

	// Add a second shared show — now above threshold.
	s.seedShowAtVenue(now.AddDate(0, -2, 0), venue, a.ID, b.ID)
	graph2, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(1, graph2.Venue.EdgeCount)
	s.Require().Len(graph2.Links, 1)
	s.Equal(catalogm.RelationshipTypeSharedBills, graph2.Links[0].Type)

	// Detail blob carries shared_count + last_shared per PSY-362 grammar.
	detail, ok := graph2.Links[0].Detail.(map[string]any)
	s.Require().True(ok, "Detail should be a map[string]any")
	s.Equal(2, detail["shared_count"])
	s.Contains(detail, "last_shared")

	for _, n := range graph2.Nodes {
		s.False(n.IsIsolate, "%s should not be isolate after edge surfaces", n.Name)
	}
}

// TestCrossVenueLeakagePrevented: the same two artists share shows at TWO
// different venues. The bill-network for venue A must only count the shows
// AT venue A in the edge weight — not the global pair count.
func (s *VenueBillNetworkIntegrationSuite) TestCrossVenueLeakagePrevented() {
	venueA := testhelpers.CreateVerifiedVenue(s.deps.DB, "Venue A", "Phoenix", "AZ")
	venueB := testhelpers.CreateVerifiedVenue(s.deps.DB, "Venue B", "Phoenix", "AZ")

	a := s.seedArtist("Cross-A")
	b := s.seedArtist("Cross-B")

	now := time.Now().UTC()
	// Two shared shows at A — surface the edge.
	s.seedShowAtVenue(now.AddDate(0, -1, 0), venueA, a.ID, b.ID)
	s.seedShowAtVenue(now.AddDate(0, -2, 0), venueA, a.ID, b.ID)
	// Three additional shared shows at B — must NOT count toward A's edge.
	s.seedShowAtVenue(now.AddDate(0, -3, 0), venueB, a.ID, b.ID)
	s.seedShowAtVenue(now.AddDate(0, -4, 0), venueB, a.ID, b.ID)
	s.seedShowAtVenue(now.AddDate(0, -5, 0), venueB, a.ID, b.ID)

	graphA, err := s.deps.VenueService.GetVenueBillNetwork(venueA.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(2, graphA.Venue.ShowCount)
	s.Require().Len(graphA.Links, 1)
	detailA := graphA.Links[0].Detail.(map[string]any)
	s.Equal(2, detailA["shared_count"], "edge weight at venue A is AT-A count, not global")

	graphB, err := s.deps.VenueService.GetVenueBillNetwork(venueB.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(3, graphB.Venue.ShowCount)
	s.Require().Len(graphB.Links, 1)
	detailB := graphB.Links[0].Detail.(map[string]any)
	s.Equal(3, detailB["shared_count"])
}

// TestWindowFilter: window=12m and window=year both scope the artist set +
// edge counts. A pair with two shared shows OUTSIDE the window must not
// surface as an edge in the windowed view.
func (s *VenueBillNetworkIntegrationSuite) TestWindowFilter() {
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Window Bar", "Phoenix", "AZ")
	a := s.seedArtist("Win-A")
	b := s.seedArtist("Win-B")

	now := time.Now().UTC()
	twoYearsAgo := now.Year() - 2
	// Two shows in one calendar year, out of 12m and out of the current year. Mid-year,
	// because "a month earlier" is another year when the test runs in January.
	s.seedShowAtVenue(time.Date(twoYearsAgo, time.July, 15, 20, 0, 0, 0, time.UTC), venue, a.ID, b.ID)
	s.seedShowAtVenue(time.Date(twoYearsAgo, time.June, 15, 20, 0, 0, 0, time.UTC), venue, a.ID, b.ID)

	all, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(1, all.Venue.EdgeCount, "all-time should surface the edge")

	last12m, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "12m", nil)
	s.Require().NoError(err)
	s.Equal("last_12m", last12m.Venue.Window)
	s.Equal(0, last12m.Venue.EdgeCount, "12m window should exclude shows from 2 years ago")
	s.Equal(0, last12m.Venue.ArtistCount)

	// Year filter: pick a year that's earlier than the seeded shows and
	// later than them — both scopes should be zero.
	currentYear := now.Year()
	yr := currentYear
	currentYrGraph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "year", &yr)
	s.Require().NoError(err)
	s.Equal("year", currentYrGraph.Venue.Window)
	s.Require().NotNil(currentYrGraph.Venue.Year)
	s.Equal(currentYear, *currentYrGraph.Venue.Year)
	s.Equal(0, currentYrGraph.Venue.EdgeCount)

	// The actual seeded year (2 years ago) should surface the edge.
	twoAgoGraph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "year", &twoYearsAgo)
	s.Require().NoError(err)
	s.Equal(1, twoAgoGraph.Venue.EdgeCount, "year=%d should surface the seeded edge", twoYearsAgo)
}

// TestUnknownWindowFallsBackToAll: a malformed window string degrades
// gracefully to "all" rather than 500ing or returning empty — same posture
// as the scene-graph types allowlist.
func (s *VenueBillNetworkIntegrationSuite) TestUnknownWindowFallsBackToAll() {
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Unknown Bar", "Phoenix", "AZ")
	a := s.seedArtist("Unk-A")
	b := s.seedArtist("Unk-B")

	now := time.Now().UTC()
	s.seedShowAtVenue(now.AddDate(0, -1, 0), venue, a.ID, b.ID)
	s.seedShowAtVenue(now.AddDate(0, -2, 0), venue, a.ID, b.ID)

	graph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "garbage", nil)
	s.Require().NoError(err)
	s.Equal("all_time", graph.Venue.Window, "unknown window should normalize to all-time")
	s.Equal(1, graph.Venue.EdgeCount)
}

// TestMultiArtistShow: a single show with three artists produces three
// distinct co-bill pairs (k(k-1)/2). With one show, none of those pairs hit
// the threshold; with two shows they all do.
func (s *VenueBillNetworkIntegrationSuite) TestMultiArtistShow() {
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Trio Bar", "Phoenix", "AZ")
	a := s.seedArtist("Trio-A")
	b := s.seedArtist("Trio-B")
	c := s.seedArtist("Trio-C")

	now := time.Now().UTC()
	s.seedShowAtVenue(now.AddDate(0, -1, 0), venue, a.ID, b.ID, c.ID)
	graph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(3, graph.Venue.ArtistCount)
	s.Equal(0, graph.Venue.EdgeCount, "one show below threshold (=2)")

	s.seedShowAtVenue(now.AddDate(0, -2, 0), venue, a.ID, b.ID, c.ID)
	graph2, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)
	s.Equal(3, graph2.Venue.EdgeCount, "k(k-1)/2 = 3 pairs all above threshold after 2 shared shows")
	for _, n := range graph2.Nodes {
		s.False(n.IsIsolate, "%s should not be isolate", n.Name)
	}
}

// TestIsolatesAndUpcomingCount: an artist with a venue show but no co-bills
// (single-headliner shows) is an isolate; UpcomingShowCount tracks future
// approved shows globally (not just at this venue).
func (s *VenueBillNetworkIntegrationSuite) TestIsolatesAndUpcomingCount() {
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Iso Bar", "Phoenix", "AZ")
	otherVenue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Other Bar", "Phoenix", "AZ")
	a := s.seedArtist("Iso")

	now := time.Now().UTC()
	// Past solo show at the venue — makes Iso part of the artist set.
	s.seedShowAtVenue(now.AddDate(0, -1, 0), venue, a.ID)
	// Future show at a DIFFERENT venue — should bump UpcomingShowCount but
	// not the at-venue count.
	s.seedShowAtVenue(now.AddDate(0, 1, 0), otherVenue, a.ID)

	graph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)
	s.Require().Len(graph.Nodes, 1)
	s.True(graph.Nodes[0].IsIsolate)
	s.Equal(1, graph.Nodes[0].AtVenueShowCount, "only past show at this venue counts")
	s.Equal(1, graph.Nodes[0].UpcomingShowCount, "UpcomingShowCount counts future shows globally")
}

// TestNodeCapKeepsVenueRegulars (PSY-1461): a roster over the 150-node
// ceiling is capped, keeping the highest at-venue show counts (the venue's
// regulars) and dropping the highest-ID one-off performers. ArtistCount
// reflects the capped graph (it must match the rendered node set), while
// ShowCount keeps describing the uncapped source data. The cap's ranking
// semantics are unit-tested next to the service (capVenueBillArtists);
// this pins the end-to-end wiring. The literal 150 mirrors
// venueBillMaxNodes in services/catalog (not exported).
func (s *VenueBillNetworkIntegrationSuite) TestNodeCapKeepsVenueRegulars() {
	const maxNodes = 150

	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Cap Bar", "Phoenix", "AZ")
	now := time.Now().UTC()

	// Two regulars with 2 shared shows — top of the ranking AND the only
	// pair above the edge threshold.
	r1 := s.seedArtist("Regular One")
	r2 := s.seedArtist("Regular Two")
	s.seedShowAtVenue(now.AddDate(0, -2, 0), venue, r1.ID, r2.ID)
	s.seedShowAtVenue(now.AddDate(0, -1, 0), venue, r1.ID, r2.ID)

	// maxNodes+1 one-off artists on a single big bill (equal count=1, equal
	// last-played) → ID-ascending tiebreak drops the 3 highest IDs once the
	// regulars take 2 of the maxNodes slots.
	oneOffs := make([]catalogm.Artist, maxNodes+1)
	for i := range oneOffs {
		oneOffs[i] = catalogm.Artist{Name: fmt.Sprintf("One-Off %03d", i)}
	}
	s.Require().NoError(s.deps.DB.Create(&oneOffs).Error)
	oneOffIDs := make([]uint, len(oneOffs))
	for i, a := range oneOffs {
		oneOffIDs[i] = a.ID
	}
	s.seedShowAtVenue(now.AddDate(0, -1, 0), venue, oneOffIDs...)

	graph, err := s.deps.VenueService.GetVenueBillNetwork(venue.ID, "all", nil)
	s.Require().NoError(err)

	s.Equal(maxNodes, graph.Venue.ArtistCount, "ArtistCount reflects the capped graph")
	s.Require().Len(graph.Nodes, maxNodes)
	s.Equal(maxNodes+3, graph.Venue.ArtistTotal, "ArtistTotal discloses the uncapped in-window roster")
	s.True(graph.Venue.RosterTruncated, "RosterTruncated discloses that the cap bit")
	s.Equal(3, graph.Venue.ShowCount, "ShowCount stays uncapped")
	s.Equal(1, graph.Venue.EdgeCount, "regulars' co-bill edge survives the cap")

	present := make(map[uint]bool, len(graph.Nodes))
	for _, n := range graph.Nodes {
		present[n.ID] = true
	}
	s.True(present[r1.ID], "regular must survive the cap")
	s.True(present[r2.ID], "regular must survive the cap")
	// With len==maxNodes and both regulars present, pinning the 3 dropped
	// IDs (highest one-off IDs, per the ID-asc tiebreak: maxNodes+1 one-offs
	// minus the maxNodes-2 slots left after the regulars) fully determines
	// the survivor set — the ranking internals themselves are unit-tested
	// next to capVenueBillArtists.
	for _, id := range oneOffIDs[maxNodes-2:] {
		s.Falsef(present[id], "one-off %d should be dropped by the cap", id)
	}
}
