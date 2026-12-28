package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

func TestAccountOf(t *testing.T) {
	for _, same := range [][]string{
		{"https://luna.bandcamp.com", "http://Luna.bandcamp.com/", "https://luna.bandcamp.com/music"},
		{"https://open.spotify.com/artist/4QtHE540?si=x", "https://open.spotify.com/intl-de/artist/4QtHE540/", "https://open.spotify.com/embed/artist/4QtHE540"},
		{"https://www.instagram.com/Luna/", "https://instagram.com/luna?hl=en"},
		{"https://twitter.com/luna", "https://x.com/Luna/status/1"},
		{"https://www.facebook.com/luna", "https://m.facebook.com/Luna/", "https://www.facebook.com/pg/luna/about"},
		{"https://www.youtube.com/@Luna", "https://youtube.com/@luna/videos"},
		{"https://www.luna.example/", "http://luna.example?utm_source=x&fbclid=y"},
		{"https://luna.example/artist?b=2&a=1", "https://luna.example/artist?a=1&b=2"},
	} {
		want, ok := accountOf(same[0])
		require.True(t, ok, same[0])
		for _, link := range same[1:] {
			got, ok := accountOf(link)
			require.True(t, ok, link)
			assert.Equal(t, want, got, link)
		}
	}
	for _, different := range [][2]string{
		{"https://open.spotify.com/artist/4QtHE540", "https://open.spotify.com/artist/4qthe540"},
		{"https://luna.bandcamp.com", "https://lunaband.bandcamp.com"},
		{"https://luna.example/us", "https://luna.example/uk"},
		{"https://site.example/artist.php?id=5", "https://site.example/artist.php?id=9"},
	} {
		a, _ := accountOf(different[0])
		b, _ := accountOf(different[1])
		assert.NotEqual(t, a, b, different[0])
	}
	for _, nobody := range []string{
		"", "luna", "javascript:alert(1)", "https://", "https://bandcamp.com/luna",
		"https://alabel.bandcamp.com/album/luna", "https://open.spotify.com/album/4QtHE540", "https://open.spotify.com/",
		"https://open.spotify.com/user/artist/playlist/x",
		"https://www.instagram.com/p/abc/", "https://www.instagram.com/", "https://www.instagram.com/accounts/login/", "https://www.facebook.com/pg/", "https://www.facebook.com/profile.php?id=1",
		"https://youtu.be/abc", "https://www.youtube.com/watch?v=abc", "https://music.youtube.com/channel/UCabc",
	} {
		_, ok := accountOf(nobody)
		assert.False(t, ok, nobody)
	}
}

var (
	brooklyn = []mbdump.Area{{Name: "Brooklyn", Type: "District"}, {Name: "New York", Type: "City"}, {Name: "Kings County", Type: "County"},
		{Name: "New York", Type: "Subdivision"}, {Name: "United States", Type: "Country"}}
	portlandOR = []mbdump.Area{{Name: "Portland", Type: "City"}, {Name: "Oregon", Type: "Subdivision"}, {Name: "United States", Type: "Country"}}
	theUS      = []mbdump.Area{{Name: "United States", Type: "Country"}}
	newYork    = []mbdump.Area{{Name: "New York", Type: "Subdivision"}, {Name: "United States", Type: "Country"}}
	capital    = []mbdump.Area{{Name: "Washington, D.C.", Type: "Subdivision"}, {Name: "United States", Type: "Country"}}
	berlin     = []mbdump.Area{{Name: "Berlin", Type: "Subdivision"}, {Name: "Germany", Type: "Country"}}
	perth      = []mbdump.Area{{Name: "Perth", Type: "City"}, {Name: "Western Australia", Type: "Subdivision"}, {Name: "Australia", Type: "Country"}}
	sanJuan    = []mbdump.Area{{Name: "San Juan", Type: "City"}, {Name: "Puerto Rico", Type: "Country"}}
	mars       = []mbdump.Area{{Name: "Mars"}}
	newYorkNY  = []mbdump.Area{{Name: "New York", Type: "City", Districts: []string{"Brooklyn", "The Bronx"}}, {Name: "New York", Type: "Subdivision"}, {Name: "United States", Type: "Country"}}
	longIsland = []mbdump.Area{{Name: "Long Island", Type: "Island"}, {Name: "New York", Type: "Subdivision"}, {Name: "United States", Type: "Country"}}
	ireland    = []mbdump.Area{{Name: "Ireland", Type: "Country"}, {Name: "Ireland", Type: "Island"}}
	campinas   = []mbdump.Area{{Name: "Campinas", Type: "City"}, {Name: "S\u00e3o Paulo", Type: "Subdivision"}, {Name: "Brazil", Type: "Country"}}
	croydon    = []mbdump.Area{{Name: "Croydon", Type: "Subdivision"}, {Name: "London", Type: "City"}, {Name: "England", Type: "Subdivision"}, {Name: "United Kingdom", Type: "Country"}}
	kreuzberg  = []mbdump.Area{{Name: "Kreuzberg", Type: "District"}, {Name: "Berlin", Type: "Subdivision"}, {Name: "Germany", Type: "Country"}}
)

func TestCompareHome(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ours   place
		theirs [][]mbdump.Area
		want   placeVerdict
	}{
		{"a district", place{City: "Brooklyn", State: "NY"}, [][]mbdump.Area{brooklyn}, sameCity},
		{"the city around a district", place{City: "New York", State: "New York", Country: "USA"}, [][]mbdump.Area{brooklyn}, sameCity},
		{"a district of their city", place{City: "Brooklyn", State: "NY"}, [][]mbdump.Area{newYorkNY}, sameCity},
		{"a district with an article", place{City: "Bronx", State: "NY"}, [][]mbdump.Area{newYorkNY}, sameCity},
		{"a subdivision inside a city", place{City: "Croydon", Country: "UK"}, [][]mbdump.Area{croydon}, sameCity},
		{"the city around a subdivision", place{City: "London", Country: "UK"}, [][]mbdump.Area{croydon}, sameCity},
		{"a district in a city that is a subdivision", place{City: "Berlin", Country: "Germany"}, [][]mbdump.Area{kreuzberg}, sameCity},
		{"an island of the state", place{City: "Huntington", State: "NY"}, [][]mbdump.Area{longIsland}, sameState},
		{"an island around the country", place{City: "Dublin", Country: "Ireland"}, [][]mbdump.Area{ireland}, placeUnknown},
		{"a region named like our city", place{City: "S\u00e3o Paulo", Country: "Brazil"}, [][]mbdump.Area{campinas}, placeUnknown},
		{"a US territory in full", place{City: "San Juan", State: "Puerto Rico", Country: "US"}, [][]mbdump.Area{sanJuan}, sameCity},
		{"a US territory without its name", place{City: "San Juan", Country: "US"}, [][]mbdump.Area{sanJuan}, placeUnknown},
		{"another city of the state", place{City: "Buffalo", State: "NY"}, [][]mbdump.Area{brooklyn}, otherCity},
		{"the state alone on our side", place{State: "NY"}, [][]mbdump.Area{brooklyn}, sameState},
		{"another city of a country", place{City: "Sydney", Country: "Australia"}, [][]mbdump.Area{perth}, otherCity},
		{"another city, and an area too wide to say", place{City: "Buffalo", State: "NY"}, [][]mbdump.Area{brooklyn, theUS}, placeUnknown},
		{"another city, and another state", place{City: "Buffalo", State: "NY"}, [][]mbdump.Area{brooklyn, portlandOR}, otherCity},
		{"a state named like its city", place{City: "New York", State: "NY"}, [][]mbdump.Area{newYork}, sameState},
		{"a city of the same name elsewhere", place{City: "Portland", State: "ME"}, [][]mbdump.Area{portlandOR}, placeDiffers},
		{"the capital", place{City: "Washington", State: "DC"}, [][]mbdump.Area{capital}, sameCity},
		{"the country alone", place{City: "Portland", State: "OR"}, [][]mbdump.Area{theUS}, placeUnknown},
		{"our country alone", place{Country: "United States"}, [][]mbdump.Area{portlandOR}, placeUnknown},
		{"another country", place{City: "Berlin", Country: "Germany"}, [][]mbdump.Area{theUS}, placeDiffers},
		{"a city that is its own subdivision", place{City: "Berlin", Country: "DE"}, [][]mbdump.Area{berlin}, sameCity},
		{"a state code of another country", place{City: "Perth", State: "WA", Country: "Australia"}, [][]mbdump.Area{perth}, sameCity},
		{"a state in full and no country", place{City: "Portland", State: "Oregon"}, [][]mbdump.Area{portlandOR}, sameCity},
		{"a US territory", place{City: "San Juan", State: "PR", Country: "US"}, [][]mbdump.Area{sanJuan}, sameCity},
		{"nothing of ours", place{}, [][]mbdump.Area{portlandOR}, placeUnknown},
		{"nothing of theirs", place{City: "Portland", State: "OR"}, nil, placeUnknown},
		{"no country of theirs", place{City: "Portland", State: "OR"}, [][]mbdump.Area{mars}, placeUnknown},
		{"moved, one of two agrees", place{City: "Berlin", Country: "Germany"}, [][]mbdump.Area{portlandOR, berlin}, sameCity},
		{"one of two is not known to differ", place{City: "Austin", State: "TX"}, [][]mbdump.Area{portlandOR, theUS}, placeUnknown},
	} {
		assert.Equal(t, tc.want, compareHome(tc.ours, tc.theirs), tc.name)
	}
}

func TestNameKey(t *testing.T) {
	assert.Equal(t, nameKey("Sam  & The Band\u2019s"), nameKey("SAM and the band's"))
	assert.Equal(t, nameKey("Jay-Z 'n' Co"), nameKey("Jay\u2010Z \u2018n\u2019 Co"))
	assert.Equal(t, nameKey("Ayr"), nameKey("A\u202ay\u200br"))
	for _, pair := range [][2]string{{"Bjork", "Björk"}, {"A.B.", "AB"}, {"坂本", "山本"}, {"The Moon", "Moon"}} {
		assert.NotEqual(t, nameKey(pair[0]), nameKey(pair[1]))
	}
}

var showDay = time.Date(2027, 1, 5, 20, 0, 0, 0, time.UTC)

func luna(mbid string, change func(*mbdump.Namesake)) *mbdump.Namesake {
	n := &mbdump.Namesake{MBID: mbid, Name: "Luna", Places: [][]mbdump.Area{portlandOR}}
	if change != nil {
		change(n)
	}
	return n
}

func withURL(link string, ended bool) func(*mbdump.Namesake) {
	return func(n *mbdump.Namesake) { n.URLs = append(n.URLs, mbdump.ArtistURL{URL: link, Ended: ended}) }
}

func links(urls ...string) []storedLink {
	var out []storedLink
	for _, u := range urls {
		out = append(out, storedLink{URL: u})
	}
	return out
}

func evidenceKinds(es []evidence) []string { return append([]string{}, kinds(es)...) }

func TestDecide(t *testing.T) {
	const bandcamp = "https://luna.bandcamp.com"
	for _, tc := range []struct {
		name         string
		ours         ourArtist
		named, other []*mbdump.Namesake
		outcome      string
		tier         int
		proposed     string
		inFavour     []string
		against      []string
		notCounted   []string
	}{
		{name: "the link agrees", ours: ourArtist{Links: links(bandcamp)},
			named: []*mbdump.Namesake{luna("a", withURL(bandcamp+"/", false))}, outcome: outcomeProposed, tier: tierLink, proposed: "a", inFavour: []string{forStreaming}},
		{name: "the link picks one of several", ours: ourArtist{Links: links(bandcamp)},
			named: []*mbdump.Namesake{luna("a", nil), luna("b", withURL(bandcamp, true))}, outcome: outcomeProposed, tier: tierLink, proposed: "b", inFavour: []string{forStreaming}},
		{name: "two artists have the link", ours: ourArtist{Links: links(bandcamp)},
			named: []*mbdump.Namesake{luna("a", withURL(bandcamp, false)), luna("b", withURL(bandcamp, false)), luna("c", nil)}, outcome: outcomeSeveral},
		{name: "an artist known by another name has the link too", ours: ourArtist{Links: links(bandcamp)},
			named: []*mbdump.Namesake{luna("a", withURL(bandcamp, false))}, other: []*mbdump.Namesake{luna("b", withURL(bandcamp, false))}, outcome: outcomeSeveral},
		{name: "only an artist known by another name has the link", ours: ourArtist{Links: links(bandcamp), Home: place{City: "Portland", State: "OR"}},
			named: []*mbdump.Namesake{luna("a", nil)}, other: []*mbdump.Namesake{luna("b", withURL(bandcamp, false))}, outcome: outcomeSeveral},
		{name: "a fact fits an artist known by another name", ours: ourArtist{Home: place{City: "Portland", State: "OR"}},
			named: []*mbdump.Namesake{luna("a", nil)}, other: []*mbdump.Namesake{luna("b", nil)}, outcome: outcomeSeveral},
		{name: "the link agrees, and a fact fits another", ours: ourArtist{Links: links("https://luna.example"), Home: place{City: "Portland", State: "OR"}},
			named: []*mbdump.Namesake{luna("a", withURL("https://luna.example", false))}, other: []*mbdump.Namesake{luna("b", nil)},
			outcome: outcomeProposed, tier: tierLink, proposed: "a", inFavour: []string{forStoredPlace, forLink}, against: []string{againstOther}},
		{name: "the link agrees, and a fact fits another of the name", ours: ourArtist{Links: links("https://luna.example"), Home: place{City: "Portland", State: "OR"}},
			named:   []*mbdump.Namesake{luna("a", func(n *mbdump.Namesake) { withURL("https://luna.example", false)(n); n.Places = nil }), luna("b", nil)},
			outcome: outcomeProposed, tier: tierLink, proposed: "a", inFavour: []string{forLink}, against: []string{againstOther}},
		{name: "all that agrees came from MusicBrainz", ours: ourArtist{
			Links: []storedLink{{URL: bandcamp, FromMusicBrainz: true}}, Labels: []storedLabel{{Name: "First Label", FromMusicBrainz: true}},
			Home: place{City: "Portland", State: "OR"}, HomeFromMusicBrainz: true},
			named: []*mbdump.Namesake{luna("a", func(n *mbdump.Namesake) {
				n.Labels = []mbdump.NamesakeLabel{{Name: "First Label", SameName: 1}}
				withURL(bandcamp, false)(n)
			})}, outcome: outcomeNameOnly, tier: tierName, proposed: "a", notCounted: []string{forSharedLabel, forStreaming, forStoredPlace}},
		{name: "a label named after the artist", ours: ourArtist{Labels: []storedLabel{{Name: "LUNA"}}},
			named:   []*mbdump.Namesake{luna("a", func(n *mbdump.Namesake) { n.Labels = []mbdump.NamesakeLabel{{Name: "Luna", SameName: 1}} })},
			outcome: outcomeNameOnly, tier: tierName, proposed: "a"},
		{name: "an old id of the artist is ours already",
			named:   []*mbdump.Namesake{luna("a", func(n *mbdump.Namesake) { n.MergedIDs = []string{"held"} })},
			outcome: outcomeNameOnly, tier: tierName, proposed: "a", against: []string{againstIDInUse}},
		{name: "the link agrees and the place does not", ours: ourArtist{Links: links(bandcamp), Home: place{City: "Austin", State: "TX"}},
			named: []*mbdump.Namesake{luna("a", withURL(bandcamp, false))}, outcome: outcomeProposed, tier: tierLink, proposed: "a",
			inFavour: []string{forStreaming}, against: []string{againstPlace}},
		{name: "the stored place agrees", ours: ourArtist{Home: place{City: "Portland", State: "OR"}},
			named: []*mbdump.Namesake{luna("a", nil)}, outcome: outcomeProposed, tier: tierFact, proposed: "a", inFavour: []string{forStoredPlace}},
		{name: "a show at home", ours: ourArtist{ShowPlaces: []place{{City: "Austin", State: "TX"}, {City: "Portland", State: "OR"}}},
			named: []*mbdump.Namesake{luna("a", nil)}, outcome: outcomeProposed, tier: tierFact, proposed: "a", inFavour: []string{forShowsAtHome}},
		{name: "a show merely in the home state", ours: ourArtist{ShowPlaces: []place{{City: "Salem", State: "OR"}}},
			named: []*mbdump.Namesake{luna("a", nil)}, outcome: outcomeNameOnly, tier: tierName, proposed: "a"},
		{name: "a shared bill", ours: ourArtist{Bills: map[string]bill{"peer": {PeerID: 7, PeerName: "Moon", Date: showDay}}},
			named:   []*mbdump.Namesake{luna("a", func(n *mbdump.Namesake) { n.Peers = []mbdump.NamesakePeer{{MBID: "peer", Relation: "member of band"}} })},
			outcome: outcomeProposed, tier: tierFact, proposed: "a", inFavour: []string{forSharedBill}},
		{name: "a link to an artist on another's bill", ours: ourArtist{Bills: map[string]bill{"peer": {}}},
			named:   []*mbdump.Namesake{luna("a", func(n *mbdump.Namesake) { n.Peers = []mbdump.NamesakePeer{{MBID: "stranger"}} })},
			outcome: outcomeNameOnly, tier: tierName, proposed: "a"},
		{name: "a shared label", ours: ourArtist{Labels: []storedLabel{{Name: "First Label"}, {Name: "Akashic"}}},
			named: []*mbdump.Namesake{luna("a", func(n *mbdump.Namesake) {
				n.Labels = []mbdump.NamesakeLabel{{Name: "first label", SameName: 1}, {Name: "Akashic", SameName: 21}}
			})},
			outcome: outcomeProposed, tier: tierFact, proposed: "a", inFavour: []string{forSharedLabel}, notCounted: []string{forSharedLabel}},
		{name: "no label is no label", ours: ourArtist{Labels: []storedLabel{{Name: "[no label]"}, {Name: "DistroKid"}}},
			named: []*mbdump.Namesake{luna("a", func(n *mbdump.Namesake) {
				n.Labels = []mbdump.NamesakeLabel{{Name: "[no label]", SameName: 1}, {Name: "DistroKid", SameName: 1}}
			})},
			outcome: outcomeNameOnly, tier: tierName, proposed: "a"},
		{name: "only the name", named: []*mbdump.Namesake{luna("a", nil)}, outcome: outcomeNameOnly, tier: tierName, proposed: "a"},
		{name: "only the name, and everything else differs", ours: ourArtist{Links: links(bandcamp), Home: place{Country: "Germany"}},
			named: []*mbdump.Namesake{luna("held", func(n *mbdump.Namesake) {
				n.Ended, n.EndYear = true, 1978
				withURL("https://otherluna.bandcamp.com", false)(n)
			})}, outcome: outcomeNameOnly, tier: tierName, proposed: "held",
			against: []string{againstEnded, againstIDInUse, againstLink, againstPlace}},
		{name: "a former account elsewhere is no contradiction", ours: ourArtist{Links: links(bandcamp)},
			named: []*mbdump.Namesake{luna("a", withURL("https://otherluna.bandcamp.com", true))}, outcome: outcomeNameOnly, tier: tierName, proposed: "a"},
		{name: "several of the name, one with a fact", ours: ourArtist{Home: place{City: "Portland", State: "OR"}},
			named:   []*mbdump.Namesake{luna("a", nil), luna("b", func(n *mbdump.Namesake) { n.Places = nil })},
			outcome: outcomeSeveral},
		{name: "only another name, even with the link", ours: ourArtist{Links: links(bandcamp)},
			other: []*mbdump.Namesake{luna("a", withURL(bandcamp, false))}, outcome: outcomeOtherNameOnly},
		{name: "nobody", outcome: outcomeNoMatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.ours.Name = "luna"
			found := &mbdump.Namesakes{ByName: map[string][]*mbdump.Namesake{"luna": tc.named}, ByOtherName: map[string][]*mbdump.Namesake{"luna": tc.other}}
			e := decide(&tc.ours, found, map[string]heldID{"held": {ArtistID: 9, Name: "Luna!"}})
			assert.Equal(t, tc.outcome, e.Outcome)
			assert.Equal(t, tc.tier, e.Tier)
			if tc.proposed == "" {
				assert.Nil(t, e.Proposed, "nothing is chosen")
				assert.Len(t, e.SameName, len(tc.named), "every artist of the name is listed")
				assert.Len(t, e.OtherName, len(tc.other))
				return
			}
			require.NotNil(t, e.Proposed)
			assert.Equal(t, tc.proposed, e.Proposed.MBID)
			assert.Len(t, e.SameName, len(tc.named)-1)
			assert.Equal(t, append([]string{}, tc.inFavour...), evidenceKinds(e.Proposed.For))
			assert.Equal(t, append([]string{}, tc.against...), evidenceKinds(e.Proposed.Against))
			assert.Equal(t, append([]string{}, tc.notCounted...), evidenceKinds(e.Proposed.NotCounted))
			assert.Equal(t, e.Tier == tierName, e.Outcome == outcomeNameOnly)
			assert.Equal(t, e.Tier == tierName, e.Status == "not applied: only the name agrees", e.Status)
			assert.Equal(t, len(tc.named) > 1, strings.Contains(e.Status, "other artists of the name"), e.Status)
		})
	}
}

func TestDecideAll_MarksAnIDProposedTwice(t *testing.T) {
	ours := &snapshot{Artists: []*ourArtist{{ID: 1, Name: "Sun & Moon"}, {ID: 2, Name: "Sun and Moon"}, {ID: 3, Name: "Luna"}}}
	found := &mbdump.Namesakes{ByName: map[string][]*mbdump.Namesake{"sun and moon": {luna("a", nil)}, "luna": {luna("b", nil)}}}
	entries := decideAll(ours, found)
	assert.Equal(t, []evidence{{Kind: againstProposed, Text: "the same id is proposed for our artist 2, Sun and Moon"}}, entries[0].Proposed.Against)
	assert.Equal(t, []evidence{{Kind: againstProposed, Text: "the same id is proposed for our artist 1, Sun & Moon"}}, entries[1].Proposed.Against)
	assert.Empty(t, entries[2].Proposed.Against)
}

func TestDrawSample(t *testing.T) {
	entriesOf := func(first, second int) []entry {
		var es []entry
		for i := range first + second + 100 {
			tier := tierName
			if i < first {
				tier = tierLink
			} else if i < first+second {
				tier = tierFact
			}
			es = append(es, entry{ArtistID: uint(i + 1), Tier: tier, Name: fmt.Sprint(i)})
		}
		return es
	}
	for _, tc := range []struct{ first, second, wantFirst, wantSecond int }{
		{200, 200, 25, 25}, {10, 200, 10, 40}, {200, 0, 50, 0}, {200, 10, 40, 10}, {3, 4, 3, 4}, {0, 0, 0, 0},
	} {
		entries := entriesOf(tc.first, tc.second)
		s := drawSample(entries, sampleSize)
		got := map[int]int{}
		seen := map[uint]bool{}
		for _, e := range s.Entries {
			got[e.Tier]++
			seen[e.ArtistID] = true
		}
		assert.Equal(t, [3]int{tc.wantFirst, tc.wantSecond, 0}, [3]int{got[tierLink], got[tierFact], got[tierName]}, "%+v", tc)
		assert.Len(t, seen, len(s.Entries), "nobody is drawn twice")

		// Another order of shows is the same draw.
		for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
			entries[i], entries[j] = entries[j], entries[i]
		}
		assert.Equal(t, s, drawSample(entries, sampleSize))
	}
}

func TestParseOptions(t *testing.T) {
	opts, err := parseOptions([]string{"--dump", "d", "--out", "o", "--env", "e"})
	require.NoError(t, err)
	assert.Equal(t, options{envFile: "e", dumpDir: "d", outPath: "o"}, opts)
	for want, args := range map[string][]string{
		"--dump":              {"--out", "o"},
		"--out":               {"--dump", "d"},
		"unexpected argument": {"--dump", "d", "stray", "--out", "o"},
		"not defined":         {"--dump", "d", "--out", "o", "--confirm"},
	} {
		_, err := parseOptions(args)
		assert.ErrorContains(t, err, want)
	}
}

func TestLoadNamedEnv_MustNameTheDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", "the shell's")
	t.Setenv("ENVIRONMENT", "")
	file := filepath.Join(t.TempDir(), "env")
	require.NoError(t, os.WriteFile(file, []byte("ENVIRONMENT=stage\n"), 0o600))
	assert.ErrorContains(t, loadNamedEnv(file), "sets no DATABASE_URL")
	assert.Empty(t, os.Getenv("ENVIRONMENT"), "a refused file changes nothing")

	require.NoError(t, os.WriteFile(file, []byte("DATABASE_URL=the-file's\nENVIRONMENT=stage\n"), 0o600))
	require.NoError(t, loadNamedEnv(file))
	assert.Equal(t, "the-file's", os.Getenv("DATABASE_URL"))
}

func TestWriteReport_ShowsInvisibleCharacters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	name := "A\u202eB\u0085C\U000e0041"
	require.NoError(t, writeReport(path, report{Artists: []entry{{Name: name}}}))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `A\u202eB\u0085C\udb40\udc41`)
	var back report
	require.NoError(t, json.Unmarshal(raw, &back))
	assert.Equal(t, name, back.Artists[0].Name)
}
