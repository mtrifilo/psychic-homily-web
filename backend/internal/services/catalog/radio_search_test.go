package catalog

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// =============================================================================
// UNIT TESTS (No Database Required)
// =============================================================================

func TestNormalizeRadioSearchQuery(t *testing.T) {
	cases := []struct {
		in       string
		wantTerm string
		wantOK   bool
	}{
		{"", "", false},
		{"k", "k", false},
		{"   ", "", false},
		{" k ", "k", false},
		{"日", "日", false}, // one rune, three bytes
		{"ke", "ke", true},
		{"  ken  ", "ken", true},
		{"日本", "日本", true},
		{"\x00\x00", "\x00\x00", false}, // NUL: Postgres rejects it as text
		{"ke\x00n", "ke\x00n", false},   // NUL inside an otherwise searchable term
		{"\xff\xfe", "\xff\xfe", false}, // invalid UTF-8
		{"ken\xff", "ken\xff", false},   // invalid UTF-8 after valid letters
	}
	for _, c := range cases {
		term, ok := normalizeRadioSearchQuery(c.in)
		if term != c.wantTerm || ok != c.wantOK {
			t.Errorf("normalizeRadioSearchQuery(%q) = (%q, %v), want (%q, %v)", c.in, term, ok, c.wantTerm, c.wantOK)
		}
	}
}

func TestClampRadioSearchLimit(t *testing.T) {
	cases := map[int]int{
		-1:  RadioSearchDefaultLimit,
		0:   RadioSearchDefaultLimit,
		1:   1,
		5:   5,
		20:  20,
		21:  RadioSearchMaxLimit,
		500: RadioSearchMaxLimit,
	}
	for in, want := range cases {
		if got := clampRadioSearchLimit(in); got != want {
			t.Errorf("clampRadioSearchLimit(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestRadioSearchMatchRankSQL_BindsThreeValues(t *testing.T) {
	got := radioSearchMatchRankSQL("rsh.name")
	if n := strings.Count(got, "?"); n != len(newRadioSearchTerms("x").matchRankArgs()) {
		t.Errorf("radioSearchMatchRankSQL binds %d placeholders, matchRankArgs supplies %d: %q",
			n, len(newRadioSearchTerms("x").matchRankArgs()), got)
	}
}

// A short query, or one Postgres would reject as text, answers before the
// database is consulted, so a nil db is not an error for it; a searchable
// query on a nil db is.
func TestSearchRadio_ShortQueryNeedsNoDatabase(t *testing.T) {
	svc := &RadioService{db: nil}
	for _, q := range []string{"", "k", "   ", "日", "\x00\x00", "\xff\xfe"} {
		resp, err := svc.SearchRadio(q, 5)
		if err != nil {
			t.Fatalf("SearchRadio(%q): unexpected error %v", q, err)
		}
		if resp.Stations == nil || resp.Shows == nil || len(resp.Stations) != 0 || len(resp.Shows) != 0 {
			t.Errorf("SearchRadio(%q) = %+v, want two empty non-nil lists", q, resp)
		}
	}
	assertNilDBError(t, func() error { _, err := svc.SearchRadio("ken", 5); return err })
}

// =============================================================================
// INTEGRATION TESTS (RadioServiceIntegrationTestSuite)
// =============================================================================

// radioSearchSlugSeq keeps fixture slugs unique when show names collide
// case-insensitively ("Ken" and "KEN").
var radioSearchSlugSeq atomic.Int64

func (suite *RadioServiceIntegrationTestSuite) seedSearchStation(name, slug string, timezone *string, network *catalogm.RadioNetwork, flagship bool) *catalogm.RadioStation {
	st := &catalogm.RadioStation{
		Name:          name,
		Slug:          slug,
		Timezone:      timezone,
		BroadcastType: catalogm.BroadcastTypeBoth,
		IsFlagship:    flagship,
	}
	if network != nil {
		st.NetworkID = &network.ID
	}
	suite.Require().NoError(suite.db.Create(st).Error)
	return st
}

func (suite *RadioServiceIntegrationTestSuite) seedSearchNetwork(slug, name string) *catalogm.RadioNetwork {
	n := &catalogm.RadioNetwork{Slug: slug, Name: name}
	suite.Require().NoError(suite.db.Create(n).Error)
	return n
}

func (suite *RadioServiceIntegrationTestSuite) seedSearchShow(stationID uint, name string, host *string, lifecycle string) *catalogm.RadioShow {
	show := &catalogm.RadioShow{
		StationID:      stationID,
		Name:           name,
		Slug:           fmt.Sprintf("search-show-%d", radioSearchSlugSeq.Add(1)),
		HostName:       host,
		IsActive:       true,
		LifecycleState: lifecycle,
	}
	suite.Require().NoError(suite.db.Create(show).Error)
	return show
}

// seedNotYetAiredEpisode seeds an episode dated the station's local today
// whose window opens later: it passes the date bound, so only the visibility
// gate excludes it. stationTimezone must be the show's station's zone (nil for
// a station with none), or the date bound may exclude it first.
func (suite *RadioServiceIntegrationTestSuite) seedNotYetAiredEpisode(showID uint, stationTimezone *string) {
	today, err := suite.radioService.stationLocalToday(stationTimezone)
	suite.Require().NoError(err)
	starts := time.Now().UTC().Add(2 * time.Hour)
	ends := starts.Add(time.Hour)
	suite.createEpisodeWindowed(showID, today, &starts, &ends, 0)
}

func showNames(shows []contracts.RadioSearchShow) []string {
	names := make([]string, len(shows))
	for i, s := range shows {
		names[i] = s.Name
	}
	return names
}

func stationNames(stations []contracts.RadioSearchStation) []string {
	names := make([]string, len(stations))
	for i, s := range stations {
		names[i] = s.Name
	}
	return names
}

func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_NameMatchReturnsShowWithItsStation() {
	network := suite.seedSearchNetwork("wfmu", "WFMU")
	wfmu := suite.seedSearchStation("WFMU", "wfmu", nil, network, true)
	sydney := suite.seedSearchShow(wfmu.ID, "Sydney", strPtr("Sydney Host"), catalogm.RadioLifecycleActive)
	aired := suite.airDateDaysAgo(3)
	suite.createAiredEpisode(sydney.ID, aired)
	suite.seedSearchShow(wfmu.ID, "Unrelated Hour", nil, catalogm.RadioLifecycleActive)

	for _, q := range []string{"sydney", "SYD", "dne"} {
		resp, err := suite.radioService.SearchRadio(q, 5)
		suite.Require().NoError(err)
		suite.Require().Len(resp.Shows, 1, "q=%q", q)
		got := resp.Shows[0]
		suite.Equal(sydney.ID, got.ID)
		suite.Equal(sydney.Slug, got.Slug)
		suite.Equal("Sydney", got.Name)
		suite.Equal("wfmu", got.StationSlug)
		suite.Equal("WFMU", got.StationName)
		suite.Equal(wfmu.ID, got.StationID)
		suite.Equal(catalogm.RadioLifecycleActive, got.LifecycleState)
		suite.Equal(int64(1), got.EpisodeCount)
		suite.Require().NotNil(got.LatestAirDate)
		suite.Equal(aired, *got.LatestAirDate)
		suite.Require().NotNil(got.HostName)
		suite.Equal("Sydney Host", *got.HostName)
	}
}

func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_HostOnlyMatchReturnsThatHostsShows() {
	st := suite.seedSearchStation("Host Station", "host-station", nil, nil, false)
	morning := suite.seedSearchShow(st.ID, "Morning Mix", strPtr("Dana Okafor"), catalogm.RadioLifecycleActive)
	evening := suite.seedSearchShow(st.ID, "Evening Mix", strPtr("dana okafor"), catalogm.RadioLifecycleActive)
	suite.seedSearchShow(st.ID, "Other Mix", strPtr("Someone Else"), catalogm.RadioLifecycleActive)

	resp, err := suite.radioService.SearchRadio("okafor", 5)
	suite.Require().NoError(err)
	suite.Equal([]string{"Evening Mix", "Morning Mix"}, showNames(resp.Shows))
	ids := []uint{resp.Shows[0].ID, resp.Shows[1].ID}
	suite.ElementsMatch([]uint{morning.ID, evening.ID}, ids)
}

func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_NullHostShows() {
	st := suite.seedSearchStation("Null Host Station", "null-host-station", nil, nil, false)
	suite.seedSearchShow(st.ID, "Nightcrawl", nil, catalogm.RadioLifecycleActive)
	suite.seedSearchShow(st.ID, "Daybreak", nil, catalogm.RadioLifecycleActive)

	resp, err := suite.radioService.SearchRadio("night", 5)
	suite.Require().NoError(err)
	suite.Require().Equal([]string{"Nightcrawl"}, showNames(resp.Shows))
	suite.Nil(resp.Shows[0].HostName)

	resp, err = suite.radioService.SearchRadio("nomatch", 5)
	suite.Require().NoError(err)
	suite.Empty(resp.Shows, "a null host never matches")
}

// seedRankingFixture seeds shows matching "ken" across every rank key, created
// in an order that disagrees with the expected ranking (worst first, the
// exact match last) so neither insertion order nor id can produce it. It
// returns the names in the expected order.
func (suite *RadioServiceIntegrationTestSuite) seedRankingFixture() []string {
	st := suite.seedSearchStation("Rank Station", "rank-station", nil, nil, false)
	withEpisode := func(name string, host *string, lifecycle string, daysAgo int) {
		show := suite.seedSearchShow(st.ID, name, host, lifecycle)
		suite.createAiredEpisode(show.ID, suite.airDateDaysAgo(daysAgo))
	}
	without := func(name string, lifecycle string) {
		suite.seedSearchShow(st.ID, name, nil, lifecycle)
	}

	without("Old Ken Show", catalogm.RadioLifecycleRetired)
	withEpisode("Ken Retired", nil, catalogm.RadioLifecycleRetired, 1)
	without("Ken Dormant Empty", catalogm.RadioLifecycleDormant)
	withEpisode("Kenwood Archive", nil, catalogm.RadioLifecycleDormant, 1)
	// Only a not-yet-aired episode: ranks as "without".
	future := suite.seedSearchShow(st.ID, "Kenji Future", nil, catalogm.RadioLifecycleActive)
	suite.seedNotYetAiredEpisode(future.ID, st.Timezone)
	without("KEN", catalogm.RadioLifecycleActive)
	withEpisode("Morning Mix", strPtr("Ken Smith"), catalogm.RadioLifecycleActive, 1)
	withEpisode("Barbie and Ken", nil, catalogm.RadioLifecycleActive, 30)
	withEpisode("Kendo Beats", nil, catalogm.RadioLifecycleActive, 5)
	withEpisode("Kenai Radio", nil, catalogm.RadioLifecycleActive, 5)
	withEpisode("Kenny's Hour", nil, catalogm.RadioLifecycleActive, 1)
	withEpisode("Ken", nil, catalogm.RadioLifecycleActive, 10)
	// Does not match "ken" at all.
	withEpisode("Unrelated", strPtr("Someone"), catalogm.RadioLifecycleActive, 1)

	return []string{
		// active, with a visible aired episode
		"Ken",            // exact (oldest of the class: match beats recency)
		"Kenny's Hour",   // starts with, most recent
		"Kenai Radio",    // starts with, same day as the next: name breaks the tie
		"Kendo Beats",    // starts with
		"Barbie and Ken", // contains
		"Morning Mix",    // host only (most recent overall: still after every name match)
		// active, without
		"KEN",          // exact
		"Kenji Future", // starts with; its only episode has not aired
		// dormant
		"Kenwood Archive",
		"Ken Dormant Empty",
		// retired
		"Ken Retired",
		"Old Ken Show",
	}
}

func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_ShowRankingFullOrder() {
	want := suite.seedRankingFixture()

	resp, err := suite.radioService.SearchRadio("ken", RadioSearchMaxLimit)
	suite.Require().NoError(err)
	suite.Equal(want, showNames(resp.Shows))
}

// The LIMIT cuts the RANKED list: the exact match, created last (highest id)
// and alphabetically after "Barbie and Ken", is still the first row.
func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_LimitCutsRankedList() {
	want := suite.seedRankingFixture()

	resp, err := suite.radioService.SearchRadio("ken", 5)
	suite.Require().NoError(err)
	suite.Equal(want[:5], showNames(resp.Shows))

	resp, err = suite.radioService.SearchRadio("ken", 1)
	suite.Require().NoError(err)
	suite.Equal([]string{"Ken"}, showNames(resp.Shows))

	resp, err = suite.radioService.SearchRadio("ken", 0)
	suite.Require().NoError(err)
	suite.Len(resp.Shows, RadioSearchDefaultLimit, "a non-positive limit means the default")
}

// A show whose only episode has not aired ranks and reports as "without
// episodes", and both shared fields agree with the station directory.
func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_NotYetAiredOnlyCountsAsWithoutEpisodes() {
	st := suite.seedSearchStation("Pulse Station", "pulse-station", nil, nil, false)
	future := suite.seedSearchShow(st.ID, "Pulse Future", nil, catalogm.RadioLifecycleActive)
	suite.seedNotYetAiredEpisode(future.ID, st.Timezone)
	past := suite.seedSearchShow(st.ID, "Pulse Past", nil, catalogm.RadioLifecycleActive)
	suite.createAiredEpisode(past.ID, suite.airDateDaysAgo(2))
	suite.seedNotYetAiredEpisode(past.ID, st.Timezone)

	resp, err := suite.radioService.SearchRadio("pulse", 5)
	suite.Require().NoError(err)
	suite.Require().Equal([]string{"Pulse Past", "Pulse Future"}, showNames(resp.Shows))
	suite.Nil(resp.Shows[1].LatestAirDate)
	suite.Equal(int64(1), resp.Shows[1].EpisodeCount, "the count includes the upcoming placeholder")
	suite.Equal(int64(2), resp.Shows[0].EpisodeCount)

	listed, err := suite.radioService.ListShows(st.ID, "")
	suite.Require().NoError(err)
	byID := map[uint]*contracts.RadioShowListResponse{}
	for _, l := range listed {
		byID[l.ID] = l
	}
	for _, got := range resp.Shows {
		l := byID[got.ID]
		suite.Require().NotNil(l)
		suite.Equal(l.EpisodeCount, got.EpisodeCount, "episode_count for %s", got.Name)
		suite.Equal(l.LatestAirDate, got.LatestAirDate, "latest_air_date for %s", got.Name)
	}
}

// The aired-by-today bound resolves each show's own station zone. Kiritimati
// (UTC+14) and Pago Pago (UTC-11) are 25 hours apart, so their local dates
// always differ: an episode dated Kiritimati's today has aired there and has
// not in Pago Pago. Any single zone for both rows gets one of them wrong.
func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_AiredBoundIsPerStation() {
	kiriTZ, pagoTZ := "Pacific/Kiritimati", "Pacific/Pago_Pago"
	kiri := suite.seedSearchStation("Kiritimati FM", "kiritimati-fm", &kiriTZ, nil, false)
	pago := suite.seedSearchStation("Pago FM", "pago-fm", &pagoTZ, nil, false)
	kiriToday, err := suite.radioService.stationLocalToday(&kiriTZ)
	suite.Require().NoError(err)

	ahead := suite.seedSearchShow(kiri.ID, "Tide Zulu", nil, catalogm.RadioLifecycleActive)
	behind := suite.seedSearchShow(pago.ID, "Tide Alpha", nil, catalogm.RadioLifecycleActive)
	// Windowless with plays passes the visibility gate, so only the date bound decides.
	suite.createEpisodeWindowed(ahead.ID, kiriToday, nil, nil, 3)
	suite.createEpisodeWindowed(behind.ID, kiriToday, nil, nil, 3)

	resp, err := suite.radioService.SearchRadio("tide", 5)
	suite.Require().NoError(err)
	suite.Require().Equal([]string{"Tide Zulu", "Tide Alpha"}, showNames(resp.Shows))
	suite.Require().NotNil(resp.Shows[0].LatestAirDate)
	suite.Equal(kiriToday, *resp.Shows[0].LatestAirDate)
	suite.Nil(resp.Shows[1].LatestAirDate, "dated tomorrow or later in Pago Pago")
	suite.Equal("kiritimati-fm", resp.Shows[0].StationSlug)
	suite.Equal("pago-fm", resp.Shows[1].StationSlug)
}

func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_StationsMatchOrderAndNetwork() {
	network := suite.seedSearchNetwork("wfmu", "WFMU")
	city, state := "Jersey City", "NJ"
	freq := 91.1
	// Created worst match first so id order disagrees with the ranking.
	suite.seedSearchStation("KEXP", "kexp", nil, nil, false)
	suite.seedSearchStation("Friends of WFMU", "friends-of-wfmu", nil, nil, false)
	suite.seedSearchStation("Sheena's Jungle Room", "wfmu-sheena", nil, network, false)
	suite.seedSearchStation("WFMU Rock'n'Soul Radio", "wfmu-rocknsoulradio", nil, network, false)
	suite.seedSearchStation("WFMU Give the Drummer", "wfmu-drummer", nil, network, false)
	flagship := &catalogm.RadioStation{
		Name: "WFMU", Slug: "wfmu", City: &city, State: &state, FrequencyMHz: &freq,
		BroadcastType: catalogm.BroadcastTypeBoth, NetworkID: &network.ID, IsFlagship: true,
	}
	suite.Require().NoError(suite.db.Create(flagship).Error)

	resp, err := suite.radioService.SearchRadio("wfmu", 5)
	suite.Require().NoError(err)
	suite.Require().Equal(
		[]string{"WFMU", "WFMU Give the Drummer", "WFMU Rock'n'Soul Radio", "Friends of WFMU"},
		stationNames(resp.Stations),
	)

	top := resp.Stations[0]
	suite.Equal(flagship.ID, top.ID)
	suite.Equal("wfmu", top.Slug)
	suite.Equal(&city, top.City)
	suite.Equal(&state, top.State)
	suite.Equal(catalogm.BroadcastTypeBoth, top.BroadcastType)
	suite.Require().NotNil(top.FrequencyMHz)
	suite.InDelta(91.1, *top.FrequencyMHz, 0.001)
	suite.Equal(&contracts.RadioNetworkInfo{Slug: "wfmu", Name: "WFMU", IsFlagship: true}, top.Network)

	sub := resp.Stations[2]
	suite.Equal("wfmu-rocknsoulradio", sub.Slug)
	suite.Equal(&contracts.RadioNetworkInfo{Slug: "wfmu", Name: "WFMU", IsFlagship: false}, sub.Network)

	suite.Nil(resp.Stations[3].Network, "a station with no network")

	resp, err = suite.radioService.SearchRadio("wfmu", 2)
	suite.Require().NoError(err)
	suite.Equal([]string{"WFMU", "WFMU Give the Drummer"}, stationNames(resp.Stations))
}

func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_WildcardsMatchLiterally() {
	st := suite.seedSearchStation("100% Radio", "hundred-percent-radio", nil, nil, false)
	suite.seedSearchStation("1000 Radio", "thousand-radio", nil, nil, false)
	suite.seedSearchShow(st.ID, "100% Pure Funk", nil, catalogm.RadioLifecycleActive)
	suite.seedSearchShow(st.ID, "100 Pure Funk", nil, catalogm.RadioLifecycleActive)
	suite.seedSearchShow(st.ID, "DJ a_b", nil, catalogm.RadioLifecycleActive)
	suite.seedSearchShow(st.ID, "DJ axb", nil, catalogm.RadioLifecycleActive)

	resp, err := suite.radioService.SearchRadio("0% p", 5)
	suite.Require().NoError(err)
	suite.Equal([]string{"100% Pure Funk"}, showNames(resp.Shows))

	resp, err = suite.radioService.SearchRadio("0% r", 5)
	suite.Require().NoError(err)
	suite.Equal([]string{"100% Radio"}, stationNames(resp.Stations))

	resp, err = suite.radioService.SearchRadio("a_b", 5)
	suite.Require().NoError(err)
	suite.Equal([]string{"DJ a_b"}, showNames(resp.Shows))
}

// The match-quality rank escapes wildcards too: "axb a_b" contains the literal
// "a_b" but does not start with it, so the real prefix match outranks it even
// though "axb a_b" aired more recently. An unescaped prefix pattern would
// rank both as "starts with" and let recency flip them.
func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_WildcardsLiteralInMatchRank() {
	st := suite.seedSearchStation("a_b FM", "a-b-fm", nil, nil, false)
	suite.seedSearchStation("axb FM", "axb-fm", nil, nil, false)
	prefix := suite.seedSearchShow(st.ID, "a_b first", nil, catalogm.RadioLifecycleActive)
	suite.createAiredEpisode(prefix.ID, suite.airDateDaysAgo(10))
	contains := suite.seedSearchShow(st.ID, "axb a_b", nil, catalogm.RadioLifecycleActive)
	suite.createAiredEpisode(contains.ID, suite.airDateDaysAgo(1))

	resp, err := suite.radioService.SearchRadio("a_b", 5)
	suite.Require().NoError(err)
	suite.Equal([]string{"a_b first", "axb a_b"}, showNames(resp.Shows))
	suite.Equal([]string{"a_b FM"}, stationNames(resp.Stations))
}

// With rows that WOULD match, a too-short query still returns nothing.
func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_ShortQueriesReturnEmptyLists() {
	st := suite.seedSearchStation("K Station", "k-station", nil, nil, false)
	suite.seedSearchShow(st.ID, "K", nil, catalogm.RadioLifecycleActive)
	suite.seedSearchShow(st.ID, "日", nil, catalogm.RadioLifecycleActive)

	for _, q := range []string{"", "k", "   ", " k ", "日", "\x00\x00", "K\x00", "\xff\xfe"} {
		resp, err := suite.radioService.SearchRadio(q, 5)
		suite.Require().NoError(err, "q=%q", q)
		suite.NotNil(resp.Stations)
		suite.NotNil(resp.Shows)
		suite.Empty(resp.Stations, "q=%q", q)
		suite.Empty(resp.Shows, "q=%q", q)
	}
}

func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_TwoCharacterMultibyteQuery() {
	st := suite.seedSearchStation("日本ラジオ", "nihon-radio", nil, nil, false)
	suite.seedSearchShow(st.ID, "日本の音楽", nil, catalogm.RadioLifecycleActive)

	resp, err := suite.radioService.SearchRadio(" 日本 ", 5)
	suite.Require().NoError(err)
	suite.Equal([]string{"日本の音楽"}, showNames(resp.Shows))
	suite.Equal([]string{"日本ラジオ"}, stationNames(resp.Stations))
}

func (suite *RadioServiceIntegrationTestSuite) TestSearchRadio_EmptyListsMarshalAsArrays() {
	st := suite.seedSearchStation("Array Station", "array-station", nil, nil, false)
	suite.seedSearchShow(st.ID, "Array Show", nil, catalogm.RadioLifecycleActive)

	for _, q := range []string{"zzzz", "", "z"} {
		resp, err := suite.radioService.SearchRadio(q, 5)
		suite.Require().NoError(err)
		raw, err := json.Marshal(resp)
		suite.Require().NoError(err)
		suite.JSONEq(`{"stations":[],"shows":[]}`, string(raw), "q=%q", q)
	}
}
