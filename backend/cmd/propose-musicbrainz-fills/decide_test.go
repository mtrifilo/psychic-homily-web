package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

const (
	spotifyA = "https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA"
	spotifyB = "https://open.spotify.com/artist/BBBBBBBBBBBBBBBBBBBBBB"
	channel  = "UCaaaaaaaaaaaaaaaaaaaaaa"
)

func TestProfile(t *testing.T) {
	for _, tc := range []struct{ field, link, want string }{
		{"spotify", spotifyA, spotifyA},
		{"spotify", "http://open.spotify.com/intl-de/artist/AAAAAAAAAAAAAAAAAAAAAA/?si=1#x", spotifyA},
		{"spotify", "https://open.spotify.com/artist/short", ""},
		{"spotify", spotifyA + "/discography", ""},
		{"spotify", "https://open.spotify.com/album/AAAAAAAAAAAAAAAAAAAAAA", ""},
		{"spotify", "https://open.spotify.com/track/AAAAAAAAAAAAAAAAAAAAAA", ""},
		{"spotify", "https://open.spotify.com/playlist/AAAAAAAAAAAAAAAAAAAAAA", ""},
		{"spotify", "https://open.spotify.com/user/AAAAAAAAAAAAAAAAAAAAAA", ""},
		{"spotify", "https://open.spotify.com/search/artist/AAAAAAAAAAAAAAAAAAAAAA", ""},
		{"bandcamp", "http://Luna.bandcamp.com/", "https://luna.bandcamp.com"},
		{"bandcamp", "https://luna.bandcamp.com/music", "https://luna.bandcamp.com"},
		{"bandcamp", "https://luna.bandcamp.com/album/one", ""},
		{"bandcamp", "https://luna.bandcamp.com/track/one", ""},
		{"bandcamp", "https://bandcamp.com/luna", ""},
		{"bandcamp", "https://daily.bandcamp.com/", ""},
		{"bandcamp", "https://a.b.bandcamp.com/", ""},
		{"instagram", "https://www.instagram.com/Luna.Band/?hl=en", "https://instagram.com/Luna.Band"},
		{"instagram", "https://www.instagram.com/@luna", "https://instagram.com/luna"},
		{"instagram", "https://www.instagram.com/p/abc/", ""},
		{"instagram", "https://www.instagram.com/luna/reel/abc/", ""},
		{"instagram", "https://user@www.instagram.com/luna", ""},
		{"facebook", "https://m.facebook.com/Luna.Band", "https://facebook.com/Luna.Band"},
		{"facebook", "https://www.facebook.com/profile.php?id=1", ""},
		{"facebook", "https://www.facebook.com/home.php", ""},
		{"facebook", "https://www.facebook.com/pages/Luna/123", ""},
		{"facebook", "https://www.facebook.com/luna/posts/1", ""},
		{"twitter", "https://x.com/Luna", "https://twitter.com/Luna"},
		{"twitter", "https://twitter.com/luna/status/1", ""},
		{"twitter", "https://twitter.com/search?q=luna", ""},
		{"soundcloud", "https://soundcloud.com/luna-band/", "https://soundcloud.com/luna-band"},
		{"soundcloud", "https://soundcloud.com/luna/sets/one", ""},
		{"soundcloud", "https://on.soundcloud.com/AbC12dEf", ""},
		{"soundcloud", "https://soundcloud.com/logout", ""},
		{"facebook", "https://de-de.facebook.com/luna", "https://facebook.com/luna"},
		{"facebook", "https://developers.facebook.com/docs", ""},
		{"facebook", "https://www.facebook.com/marketplace", ""},
		{"facebook", "https://www.facebook.com/photo?fbid=1&set=a.2", ""},
		{"facebook", "https://www.facebook.com/photo", ""},
		{"facebook", "https://www.facebook.com/me", ""},
		{"facebook", "https://www.facebook.com/luna?story_fbid=1", ""},
		{"facebook", "https://www.facebook.com/luna?locale=de_DE", "https://facebook.com/luna"},
		{"instagram", "https://www.instagram.com/popular/", ""},
		{"facebook", "https://www.facebook.com/..", ""},
		{"instagram", "https://help.instagram.com/x", ""},
		{"instagram", "https://www.instagram.com/direct", ""},
		{"twitter", "https://twitter.com/settings", ""},
		{"spotify", "https://artists.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA", ""},
		{"youtube", "https://www.youtube.com/channel/" + channel, "https://www.youtube.com/channel/" + channel},
		{"youtube", "https://www.youtube.com/@Luna", "https://www.youtube.com/@Luna"},
		{"youtube", "https://www.youtube.com/user/luna", "https://www.youtube.com/user/luna"},
		{"youtube", "https://www.youtube.com/channel/luna", ""},
		{"youtube", "https://www.youtube.com/watch?v=abc", ""},
		{"youtube", "https://www.youtube.com/playlist?list=abc", ""},
		{"youtube", "https://youtu.be/abc", ""},
		{"youtube", "https://www.youtube.com/@luna/videos", ""},
	} {
		value, why := profile(tc.field, tc.link)
		assert.Equal(t, tc.want, value, tc.link)
		assert.Equal(t, tc.want == "", why != "", "a refusal has a reason: %s", tc.link)
		if value != "" {
			assert.NoError(t, fills.CheckLink(tc.field, value))
		}
	}
}

func TestHomepage(t *testing.T) {
	for link, want := range map[string]string{
		"http://Luna.example/":                                  "http://luna.example",
		"https://luna.example/Band/":                            "https://luna.example/Band/",
		"https://luna.example/a%20b":                            "https://luna.example/a%20b",
		"https://luna.example/?id=5":                            "",
		"https://luna.example/#band":                            "",
		"https://user:word@luna.example/":                       "",
		"https://alabel.bandcamp.com/luna":                      "",
		"https://web.archive.org/web/2020/http://luna.example/": "",
		"https://archive.org/details/luna":                      "https://archive.org/details/luna",
		"ftp://luna.example/":                                   "",
	} {
		value, why := homepage(mbdump.ArtistURL{URL: link, Relation: officialHomepage})
		assert.Equal(t, want, value, link)
		assert.Equal(t, want == "", why != "", link)
	}
}

func TestLinksByField(t *testing.T) {
	got := linksByField(&mbdump.Artist{URLs: []mbdump.ArtistURL{
		{URL: "https://luna.example/", Relation: officialHomepage, Shared: true},
		{URL: "https://luna.example/blog", Relation: "blog"},
		{URL: "https://www.facebook.com/luna", Relation: officialHomepage},
		{URL: "https://www.facebook.com/lunafans", Relation: "fanpage"},
		{URL: "https://music.youtube.com/channel/" + channel, Relation: "youtube music"},
		{URL: "https://www.youtube.com/watch?v=abc", Relation: "interview"},
		{URL: "https://" + strings.Repeat("a", 300) + ".example/", Relation: officialHomepage},
	}})
	require.Len(t, got, 3)
	require.Len(t, got["website"], 2)
	require.Len(t, got["youtube"], 2)
	for _, l := range got["youtube"] {
		assert.True(t, l.otherKind, l.raw)
		assert.Empty(t, l.value)
	}
	assert.Equal(t, "https://luna.example", got["website"][0].value)
	assert.True(t, got["website"][0].shared)
	assert.Empty(t, got["website"][1].value)
	assert.Contains(t, got["website"][1].why, "more than 255")
	require.Len(t, got["facebook"], 2)
	assert.True(t, got["facebook"][1].otherKind, "a page of fans is not the artist's")
	assert.Equal(t, `MusicBrainz has it as "fanpage"`, got["facebook"][1].why)
	assert.Contains(t, got["youtube"][0].why, "YouTube Music")
	assert.Equal(t, "https://facebook.com/luna", got["facebook"][0].value)
}

func TestLinksByField_KindsThatAreTheArtistsOwnPage(t *testing.T) {
	for _, kind := range []string{"official homepage", "social network", "bandcamp", "soundcloud", "youtube", "video channel",
		"free streaming", "streaming", "purchase for download", "download for free"} {
		got := linksByField(&mbdump.Artist{URLs: []mbdump.ArtistURL{{URL: "https://luna.bandcamp.com/", Relation: kind}}})
		require.Len(t, got["bandcamp"], 1, kind)
		assert.Equal(t, "https://luna.bandcamp.com", got["bandcamp"][0].value, kind)
	}
}

func TestCheckLink(t *testing.T) {
	for _, bad := range []string{
		"", "luna.example", "http://192.168.1.1/reboot", "http://127.0.0.1", "http://93.184.216.34", "http://[::1]/", "http://0x7f.1/", "http://router/",
		"http://localhost", "http://printer.local/", "https://luna.example:8443", "https://www.facebook\u3002com/groups/x",
		"http://luna\u202e.example", "https://EV\u0130L.example/", "https://user@luna.example", "javascript:alert(1)",
	} {
		assert.Error(t, fills.CheckLink("website", bad), bad)
	}
	assert.NoError(t, fills.CheckLink("website", "http://xn--mnchen-3ya.example/band"))
	assert.Error(t, fills.CheckLink("spotify", "https://luna.example"))
	assert.Error(t, fills.CheckLink("myspace", "https://luna.example"))
}

func TestDecideLink(t *testing.T) {
	good := func(value string, ended bool) theirLink {
		return theirLink{raw: value, page: value, value: value, ended: ended}
	}
	bad := theirLink{raw: "https://open.spotify.com/album/x", why: notAProfile}
	for _, tc := range []struct {
		name  string
		links []theirLink
		want  fills.Status
		value string
		found int
	}{
		{"nothing", nil, fills.None, "", 0},
		{"one", []theirLink{good(spotifyA, false)}, fills.Proposed, spotifyA, 1},
		{"one, spelled twice", []theirLink{good(spotifyA, false), {raw: spotifyA + "/", value: spotifyA}}, fills.Proposed, spotifyA, 2},
		{"one that ended", []theirLink{good(spotifyA, true)}, fills.EndedOnly, "", 1},
		{"one, and another that ended", []theirLink{good(spotifyA, true), good(spotifyB, false)}, fills.Proposed, spotifyB, 1},
		{"one that also ended", []theirLink{good(spotifyA, true), {raw: spotifyA + "/", value: spotifyA}}, fills.EndedOnly, "", 2},
		{"several", []theirLink{good(spotifyA, false), good(spotifyB, false)}, fills.Several, "", 2},
		{"one that is no profile", []theirLink{bad}, fills.Invalid, "", 1},
		{"one, and one that may be another profile", []theirLink{bad, good(spotifyA, false)}, fills.Several, "", 2},
		{"one, and a page below it", []theirLink{{raw: spotifyA + "/discography", why: notAProfile}, good(spotifyA, false)}, fills.Proposed, spotifyA, 1},
		{"one, and a track of it that ended", []theirLink{{raw: spotifyA + "/discography", ended: true}, good(spotifyA, false)}, fills.Proposed, spotifyA, 1},
		{"one, and an album on it", []theirLink{{raw: "https://notes.bandcamp.com/album/one", why: notAProfile}, good("https://notes.bandcamp.com", false)}, fills.Proposed, "https://notes.bandcamp.com", 1},
		{"one that another artist has too", []theirLink{{raw: spotifyA, value: spotifyA, shared: true}}, fills.Shared, "", 1},
		{"one of another kind", []theirLink{{raw: "x", why: "y", otherKind: true}}, fills.OtherKind, "", 1},
		{"one, and one of another kind", []theirLink{{raw: "x", why: "y", otherKind: true}, good(spotifyA, false)}, fills.Proposed, spotifyA, 1},
		{"one page as http and as https", []theirLink{good("http://www.luna.example", false), good("https://luna.example", false)}, fills.Proposed, "https://luna.example", 2},
	} {
		got := decideLink("spotify", tc.links)
		assert.Equal(t, tc.want, got.Status, tc.name)
		assert.Equal(t, tc.value, got.Value, tc.name)
		assert.Len(t, got.Found, tc.found, "%s: every link that counted is shown", tc.name)
	}
}

var (
	us         = mbdump.Area{Name: "United States", Type: "Country"}
	oregon     = mbdump.Area{Name: "Oregon", Type: "Subdivision"}
	portlandOR = []mbdump.Area{{Name: "Portland", Type: "City"}, {Name: "Multnomah County", Type: "County"}, oregon, us}
	portlandME = []mbdump.Area{{Name: "Portland", Type: "City"}, {Name: "Maine", Type: "Subdivision"}, us}
	seattle    = []mbdump.Area{{Name: "Seattle", Type: "City"}, {Name: "Washington", Type: "Subdivision"}, us}
	china      = mbdump.Area{Name: "China", Type: "Country"}
	germany    = mbdump.Area{Name: "Germany", Type: "Country"}
	leipzig    = []mbdump.Area{{Name: "Leipzig", Type: "City"}, {Name: "Sachsen", Type: "Subdivision"}, germany}
)

func TestPlaceOf(t *testing.T) {
	for _, tc := range []struct {
		name   string
		places [][]mbdump.Area
		status fills.Status
		want   mbtool.Place
		moved  bool
	}{
		{"nothing", nil, fills.None, mbtool.Place{}, false},
		{"a US city", [][]mbdump.Area{portlandOR}, fills.Proposed, mbtool.Place{City: "Portland", State: "OR", Country: "United States"}, false},
		{"a city elsewhere has no state", [][]mbdump.Area{leipzig}, fills.Proposed, mbtool.Place{City: "Leipzig", Country: "Germany"}, false},
		{"a region elsewhere with a US state's name", [][]mbdump.Area{{{Name: "Montana", Type: "City"}, {Name: "Montana", Type: "Subdivision"}, {Name: "Bulgaria", Type: "Country"}}},
			fills.Proposed, mbtool.Place{City: "Montana", Country: "Bulgaria"}, false},
		{"the city it began in, the state of that city", [][]mbdump.Area{portlandOR, seattle}, fills.Proposed, mbtool.Place{City: "Portland", State: "OR", Country: "United States"}, true},
		{"the city it began in, the area is another state", [][]mbdump.Area{portlandOR, {{Name: "Texas", Type: "Subdivision"}, us}}, fills.Proposed, mbtool.Place{City: "Portland", State: "OR", Country: "United States"}, true},
		{"the city it began in, the area is a town elsewhere", [][]mbdump.Area{leipzig, {{Name: "Kleinstadt", Type: "Municipality"}, germany}}, fills.Proposed, mbtool.Place{City: "Leipzig", Country: "Germany"}, true},
		{"it began in a district of the city", [][]mbdump.Area{append([]mbdump.Area{{Name: "Plagwitz", Type: "District"}}, leipzig...), leipzig}, fills.Proposed, mbtool.Place{City: "Leipzig", Country: "Germany"}, false},
		{"the city it began in, the area is around it", [][]mbdump.Area{portlandOR, {oregon, us}}, fills.Proposed, mbtool.Place{City: "Portland", State: "OR", Country: "United States"}, false},
		{"it began in a country, the area is a city", [][]mbdump.Area{{us}, seattle}, fills.Proposed, mbtool.Place{City: "Seattle", State: "WA", Country: "United States"}, false},
		{"it began in a state, the area is a city of another", [][]mbdump.Area{{oregon, us}, seattle}, fills.Several, mbtool.Place{}, false},
		{"a country within another", [][]mbdump.Area{{{Name: "Utrecht", Type: "City"}, {Name: "Netherlands", Type: "Country"}, {Name: "Kingdom of the Netherlands", Type: "Country"}}},
			fills.Proposed, mbtool.Place{City: "Utrecht", Country: "Netherlands"}, false},
		{"a US territory", [][]mbdump.Area{{{Name: "Ponce", Type: "City"}, {Name: "Puerto Rico", Type: "Country"}, us}}, fills.Proposed, mbtool.Place{City: "Ponce", Country: "Puerto Rico"}, false},
		{"a city in no country, the area is one", [][]mbdump.Area{{{Name: "Border", Type: "City"}}, {germany}}, fills.Invalid, mbtool.Place{}, false},
		{"two countries", [][]mbdump.Area{portlandOR, leipzig}, fills.Several, mbtool.Place{}, false},
		{"a state alone", [][]mbdump.Area{{oregon, us}}, fills.Proposed, mbtool.Place{State: "OR", Country: "United States"}, false},
		{"two states", [][]mbdump.Area{{oregon, us}, {{Name: "Texas", Type: "Subdivision"}, us}}, fills.Several, mbtool.Place{}, false},
		{"a country alone", [][]mbdump.Area{{germany}}, fills.Proposed, mbtool.Place{Country: "Germany"}, false},
		{"a region elsewhere", [][]mbdump.Area{{{Name: "Sachsen", Type: "Subdivision"}, germany}}, fills.UnreadArea, mbtool.Place{}, false},
		{"a region that is a country by our list", [][]mbdump.Area{{{Name: "Hong Kong", Type: "Subdivision"}, china}}, fills.Proposed, mbtool.Place{Country: "Hong Kong"}, false},
		{"that region and the country around it", [][]mbdump.Area{{{Name: "Hong Kong", Type: "Subdivision"}, china}, {china}}, fills.Several, mbtool.Place{}, false},
		{"two cities of one name", [][]mbdump.Area{portlandOR, {{Name: "Portland", Type: "City"}, {Name: "Maine", Type: "Subdivision"}, us}}, fills.Proposed, mbtool.Place{City: "Portland", State: "OR", Country: "United States"}, true},
		{"the capital, which is no state", [][]mbdump.Area{{{Name: "Washington, D.C.", Type: "Subdivision"}, us}}, fills.UnreadArea, mbtool.Place{}, false},
		{"a district, the area is a country", [][]mbdump.Area{{{Name: "Plagwitz", Type: "District"}, germany}, {germany}}, fills.UnreadArea, mbtool.Place{}, false},
		{"a country that MusicBrainz writes otherwise", [][]mbdump.Area{{{Name: "Türkiye", Type: "Country"}}}, fills.Proposed, mbtool.Place{Country: "Turkey"}, false},
		{"a district", [][]mbdump.Area{{{Name: "Brooklyn", Type: "District"}, {Name: "New York", Type: "City"}, {Name: "New York", Type: "Subdivision"}, us}}, fills.UnreadArea, mbtool.Place{}, false},
		{"a US city in no state", [][]mbdump.Area{{{Name: "Nowhere", Type: "City"}, us}}, fills.Invalid, mbtool.Place{}, false},
		{"a US city in two states", [][]mbdump.Area{{{Name: "Border", Type: "City"}, oregon, {Name: "Idaho", Type: "Subdivision"}, us}}, fills.Invalid, mbtool.Place{}, false},
		{"no country", [][]mbdump.Area{{{Name: "Europe"}}}, fills.Invalid, mbtool.Place{}, false},
		{"a country that is no more", [][]mbdump.Area{{{Name: "Soviet Union", Type: "Country"}}}, fills.Invalid, mbtool.Place{}, false},
		{"one that our list still has", [][]mbdump.Area{{{Name: "Serbia and Montenegro", Type: "Country"}}}, fills.Invalid, mbtool.Place{}, false},
		{"another of those", [][]mbdump.Area{{{Name: "Netherlands Antilles", Type: "Country"}}}, fills.Invalid, mbtool.Place{}, false},
		{"a name too long to store", [][]mbdump.Area{{{Name: strings.Repeat("a", 101), Type: "City"}, germany}}, fills.Invalid, mbtool.Place{}, false},
	} {
		got := placeOf(tc.places)
		assert.Equal(t, tc.status, got.Status, tc.name)
		assert.Equal(t, tc.want, mbtool.Place{City: got.City, State: got.State, Country: got.Country}, tc.name)
		assert.Equal(t, tc.moved, got.BeganElsewhere, tc.name)
		assert.Equal(t, tc.status != fills.Proposed && tc.status != fills.None, got.Why != "", tc.name)
	}
}

// artistOf gives an artist of ours with the stored links given by field.
func artistOf(id uint, mbid string, stored map[string]string) *ourArtist {
	social := catalogm.Social{}
	for field, column := range map[string]**string{"website": &social.Website, "bandcamp": &social.Bandcamp, "spotify": &social.Spotify,
		"instagram": &social.Instagram, "facebook": &social.Facebook, "twitter": &social.Twitter, "youtube": &social.YouTube, "soundcloud": &social.SoundCloud} {
		if value, ok := stored[field]; ok {
			*column = &value
		}
	}
	return &ourArtist{ID: id, Name: "Luna", MBID: mbid, Links: mbtool.LinkColumns(social)}
}

func linkOf(t *testing.T, e fills.Entry, field string) fills.Link {
	t.Helper()
	for _, l := range e.Links {
		if l.Field == field {
			return l
		}
	}
	require.Fail(t, "no entry for an empty field", field)
	return fills.Link{}
}

func TestDecide(t *testing.T) {
	theirs := &mbdump.Artist{MBID: "a", Name: "LUNA", Places: [][]mbdump.Area{portlandOR}, URLs: []mbdump.ArtistURL{
		{URL: spotifyA, Relation: "free streaming"},
		{URL: "https://luna.bandcamp.com/", Relation: "bandcamp"},
		{URL: "https://oldluna.bandcamp.com/", Relation: "bandcamp", Ended: true},
	}}

	t.Run("fills only what is empty", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"bandcamp": "https://luna.bandcamp.com", "website": "https://luna.example", "youtube": "not an address"}), theirs)
		assert.Empty(t, e.Contradictions)
		assert.Equal(t, []string{"bandcamp"}, e.Agrees)
		assert.False(t, e.MusicBrainz.NameDiffers)
		assert.Len(t, e.Links, 5, "a column with any value is not listed")
		assert.Equal(t, spotifyA, linkOf(t, e, "spotify").Value)
		assert.Equal(t, fills.None, linkOf(t, e, "instagram").Status)
		assert.Equal(t, fills.Place{Status: fills.Proposed, City: "Portland", State: "OR", Country: "United States"}, e.Place)
	})
	t.Run("a blank value is empty", func(t *testing.T) {
		assert.Equal(t, spotifyA, linkOf(t, decide(artistOf(1, "a", map[string]string{"spotify": " "}), theirs), "spotify").Value)
	})
	t.Run("another profile on a platform contradicts", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"bandcamp": "https://otherluna.bandcamp.com"}), theirs)
		require.Len(t, e.Contradictions, 1)
		assert.Equal(t, "bandcamp", e.Contradictions[0].Kind)
		assert.False(t, e.HasProposal())
		assert.Equal(t, fills.Contradicted, linkOf(t, e, "spotify").Status)
		assert.Equal(t, fills.Contradicted, e.Place.Status)
	})
	t.Run("an older page beside the one MusicBrainz has does not", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"bandcamp": "https://luna.bandcamp.com", "website": "https://earlyluna.bandcamp.com"}), theirs)
		assert.Empty(t, e.Contradictions)
		assert.Equal(t, []string{"bandcamp"}, e.Agrees)
	})
	t.Run("a link that ended is still the artist's", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"bandcamp": "https://oldluna.bandcamp.com"}), theirs)
		assert.Empty(t, e.Contradictions)
		assert.Equal(t, []string{"bandcamp"}, e.Agrees)
	})
	t.Run("an album of ours names its Bandcamp page", func(t *testing.T) {
		assert.Equal(t, []string{"bandcamp"}, decide(artistOf(1, "a", map[string]string{"bandcamp": "https://luna.bandcamp.com/album/one"}), theirs).Agrees)
		e := decide(artistOf(1, "a", map[string]string{"bandcamp": "https://alabel.bandcamp.com/album/one"}), theirs)
		assert.Len(t, e.Contradictions, 1)
		assert.False(t, e.HasProposal())
	})
	t.Run("a link of ours that cannot be read is marked", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"spotify": "https://open.spotify.com/album/AAAAAAAAAAAAAAAAAAAAAA"}), theirs)
		assert.Equal(t, []string{"spotify"}, e.NotCompared)
		assert.Empty(t, e.Contradictions)
	})
	t.Run("a track on another account is not the artist's profile", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"soundcloud": "https://soundcloud.com/luna"}), &mbdump.Artist{MBID: "a", Name: "Luna",
			URLs: []mbdump.ArtistURL{{URL: "https://soundcloud.com/alabel/luna-one", Relation: "soundcloud"}}})
		assert.Empty(t, e.Contradictions)
		assert.Equal(t, []string{"soundcloud"}, e.NotCompared)
	})
	t.Run("nor does it confirm that account", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"soundcloud": "https://soundcloud.com/alabel"}), &mbdump.Artist{MBID: "a", Name: "Luna",
			URLs: []mbdump.ArtistURL{{URL: "https://soundcloud.com/alabel/luna-one", Relation: "soundcloud"}, {URL: "https://soundcloud.com/luna", Relation: "soundcloud"}}})
		assert.Len(t, e.Contradictions, 1)
	})
	t.Run("a short link of ours is not compared", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"soundcloud": "https://on.soundcloud.com/AbC12"}), &mbdump.Artist{MBID: "a", Name: "Luna",
			URLs: []mbdump.ArtistURL{{URL: "https://soundcloud.com/luna", Relation: "soundcloud"}}})
		assert.Empty(t, e.Contradictions)
		assert.Equal(t, []string{"soundcloud"}, e.NotCompared)
	})
	t.Run("a Facebook page can have a name and a number", func(t *testing.T) {
		for _, theirs := range []string{"https://www.facebook.com/Luna-Band-124854007586346", "https://www.facebook.com/124854007586346", "https://www.facebook.com/pages/Luna/124854007586346"} {
			e := decide(artistOf(1, "a", map[string]string{"facebook": "https://facebook.com/lunaband"}), &mbdump.Artist{MBID: "a", Name: "Luna",
				URLs: []mbdump.ArtistURL{{URL: theirs, Relation: "social network"}}})
			assert.Empty(t, e.Contradictions, theirs)
			assert.Equal(t, []string{"facebook"}, e.NotCompared, theirs)
		}
		e := decide(artistOf(1, "a", map[string]string{"facebook": "https://facebook.com/Luna-Band-124854007586346"}), &mbdump.Artist{MBID: "a", Name: "Luna",
			URLs: []mbdump.ArtistURL{{URL: "https://www.facebook.com/lunaband", Relation: "social network"}}})
		assert.Empty(t, e.Contradictions)
		assert.Equal(t, []string{"facebook"}, e.NotCompared)
	})
	t.Run("a YouTube handle and an id are not compared", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"youtube": "https://www.youtube.com/@luna"}), &mbdump.Artist{MBID: "a", Name: "Luna",
			URLs: []mbdump.ArtistURL{{URL: "https://www.youtube.com/channel/" + channel, Relation: "youtube"}}})
		assert.Empty(t, e.Contradictions)
		assert.Equal(t, []string{"youtube"}, e.NotCompared)
	})
	t.Run("two YouTube channel ids are two channels", func(t *testing.T) {
		theirs := &mbdump.Artist{MBID: "a", Name: "Luna", URLs: []mbdump.ArtistURL{{URL: "https://www.youtube.com/channel/" + channel, Relation: "youtube"}}}
		other := "https://www.youtube.com/channel/UC" + strings.Repeat("b", 22)
		e := decide(artistOf(1, "a", map[string]string{"youtube": other}), theirs)
		require.Len(t, e.Contradictions, 1)
		assert.Equal(t, "youtube", e.Contradictions[0].Kind)
		assert.False(t, e.HasProposal())
		theirs.URLs = append(theirs.URLs, mbdump.ArtistURL{URL: other, Relation: "youtube"})
		got := linkOf(t, decide(artistOf(1, "a", nil), theirs), "youtube")
		assert.Equal(t, fills.Several, got.Status)
	})
	t.Run("a Bandcamp page can have the name of a page of another platform", func(t *testing.T) {
		e := decide(artistOf(1, "a", map[string]string{"bandcamp": "https://notes.bandcamp.com"}), &mbdump.Artist{MBID: "a", Name: "Luna",
			URLs: []mbdump.ArtistURL{{URL: "https://notes.bandcamp.com/", Relation: "bandcamp"}}})
		assert.Equal(t, []string{"bandcamp"}, e.Agrees)
	})
	t.Run("a platform without a current link contradicts nothing", func(t *testing.T) {
		assert.Empty(t, decide(artistOf(1, "a", map[string]string{"instagram": "luna"}), theirs).Contradictions)
	})
	t.Run("another country contradicts", func(t *testing.T) {
		a := artistOf(1, "a", nil)
		a.Home = mbtool.Place{Country: "Germany"}
		e := decide(a, theirs)
		require.Len(t, e.Contradictions, 1)
		assert.Equal(t, fills.CountryContradiction, e.Contradictions[0].Kind)
		assert.False(t, e.HasProposal())
	})
	t.Run("which countries contradict", func(t *testing.T) {
		dutch := [][]mbdump.Area{{{Name: "Netherlands", Type: "Country"}, {Name: "Kingdom of the Netherlands", Type: "Country"}}}
		ponce := [][]mbdump.Area{{{Name: "Puerto Rico", Type: "Country"}, us}}
		canada := [][]mbdump.Area{{{Name: "Canada", Type: "Country"}}}
		realm := [][]mbdump.Area{{{Name: "Old Realm", Type: "Country"}}}
		for _, tc := range []struct {
			home   mbtool.Place
			places [][]mbdump.Area
			want   countryVerdict
		}{
			{mbtool.Place{Country: "Netherlands"}, dutch, countryFits},
			{mbtool.Place{Country: "Germany"}, dutch, countryDiffers},
			{mbtool.Place{City: "Ponce", Country: "United States"}, ponce, countryFits},
			{mbtool.Place{City: "Ponce", State: "PR"}, ponce, countryFits},
			{mbtool.Place{City: "Ponce", State: "PR"}, [][]mbdump.Area{{us}}, countryFits},
			{mbtool.Place{City: "Ponce", State: "PR"}, [][]mbdump.Area{portlandOR}, countryDiffers},
			{mbtool.Place{City: "Portland", State: "OR"}, ponce, countryDiffers},
			{mbtool.Place{City: "Portland", State: "OR"}, [][]mbdump.Area{leipzig, portlandOR}, countryFits},
			{mbtool.Place{City: "Portland"}, [][]mbdump.Area{leipzig}, countryFits},
			{mbtool.Place{City: "Saskatoon", State: "SK"}, canada, countryFits},
			{mbtool.Place{City: "Whitehorse", State: "YT"}, canada, countryFits},
			{mbtool.Place{City: "Saskatoon", State: "SK"}, [][]mbdump.Area{portlandOR}, countryDiffers},
			{mbtool.Place{City: "Bratislava", State: "SK", Country: "Slovakia"}, canada, countryDiffers},
			{mbtool.Place{Country: "Germany"}, realm, countryNotRead},
			{mbtool.Place{Country: "Germany"}, append(realm, leipzig), countryFits},
			{mbtool.Place{Country: "Germany"}, append([][]mbdump.Area{portlandOR}, realm...), countryNotRead},
			{mbtool.Place{City: "Portland"}, realm, countryFits},
			{mbtool.Place{Country: "Northern Ireland"}, canada, countryNotRead},
			{mbtool.Place{Country: "Hong Kong"}, [][]mbdump.Area{{{Name: "Hong Kong", Type: "Subdivision"}, china}}, countryFits},
			{mbtool.Place{City: "Hong Kong", Country: "China"}, [][]mbdump.Area{{{Name: "Hong Kong", Type: "Subdivision"}, china}}, countryFits},
			{mbtool.Place{Country: "Hong Kong"}, [][]mbdump.Area{{china}}, countryDiffers},
			{mbtool.Place{Country: "Serbia and Montenegro"}, [][]mbdump.Area{{{Name: "Serbia", Type: "Country"}}}, countryNotRead},
			{mbtool.Place{Country: "Serbia and Montenegro"}, [][]mbdump.Area{leipzig}, countryDiffers},
			{mbtool.Place{Country: "CS"}, canada, countryDiffers},
			{mbtool.Place{Country: "Serbia and Montenegro"}, [][]mbdump.Area{{{Name: "Serbia and Montenegro", Type: "Country"}}}, countryNotRead},
			{mbtool.Place{Country: "AN"}, [][]mbdump.Area{{{Name: "Curaçao", Type: "Country"}}}, countryNotRead},
			{mbtool.Place{Country: "Netherlands Antilles"}, dutch, countryNotRead},
			{mbtool.Place{Country: "Netherlands Antilles"}, [][]mbdump.Area{portlandOR}, countryDiffers},
			{mbtool.Place{Country: "Serbia"}, [][]mbdump.Area{{{Name: "Serbia and Montenegro", Type: "Country"}}}, countryNotRead},
			{mbtool.Place{Country: "Turkey"}, [][]mbdump.Area{{{Name: "Türkiye", Type: "Country"}}}, countryFits},
			{mbtool.Place{Country: "Germany"}, nil, countryFits},
		} {
			assert.Equal(t, tc.want, compareCountry(tc.home, tc.places), "%+v", tc)
		}
	})
	t.Run("a place with a part set is never completed", func(t *testing.T) {
		for home, want := range map[mbtool.Place]fills.Status{
			{State: "OR"}:                                fills.PartlySet,
			{City: "Eugene", State: "OR"}:                fills.PartlySet,
			{Country: "United States"}:                   fills.PartlySet,
			{City: "Eugene", State: "OR", Country: "US"}: fills.Set,
		} {
			a := artistOf(1, "a", nil)
			a.Home = home
			e := decide(a, theirs)
			assert.Equal(t, want, e.Place.Status, home.String())
			assert.Empty(t, e.Place.City+e.Place.State+e.Place.Country, home.String())
			assert.Equal(t, spotifyA, linkOf(t, e, "spotify").Value, "the links are still proposed")
		}
	})
	t.Run("a part we lack is not hidden by a place that gives no proposal", func(t *testing.T) {
		brooklyn := [][]mbdump.Area{{{Name: "Brooklyn", Type: "District"}, us}}
		began := [][]mbdump.Area{{oregon, us}, seattle}
		for _, tc := range []struct {
			home   mbtool.Place
			places [][]mbdump.Area
			want   fills.Status
		}{
			{mbtool.Place{Country: "United States"}, brooklyn, fills.PartlySet},
			{mbtool.Place{City: "New York", Country: "United States"}, brooklyn, fills.PartlySet},
			{mbtool.Place{City: "New York", State: "NY", Country: "United States"}, brooklyn, fills.Set},
			{mbtool.Place{Country: "United States"}, began, fills.PartlySet},
			{mbtool.Place{City: "Tokyo", Country: "Japan"}, [][]mbdump.Area{{{Name: "Tokyo", Type: "Subdivision"}, {Name: "Japan", Type: "Country"}}}, fills.Set},
			{mbtool.Place{Country: "United States"}, nil, fills.Set},
		} {
			got := decidePlace(tc.home, placeOf(tc.places))
			assert.Equal(t, tc.want, got.Status, "%+v", tc)
			assert.Equal(t, tc.want == fills.PartlySet, got.Why != "", "%+v", tc)
		}
	})
	t.Run("a place that is only a birthplace is marked", func(t *testing.T) {
		for _, tc := range []struct {
			kind   string
			apart  bool
			places [][]mbdump.Area
			want   bool
		}{
			{"Person", true, [][]mbdump.Area{portlandOR, {us}}, true},
			{"Person", true, [][]mbdump.Area{portlandOR}, true},
			{"Person", true, [][]mbdump.Area{portlandOR, seattle}, true},
			{"Person", true, [][]mbdump.Area{{oregon, us}, portlandOR}, false},
			{"Person", true, [][]mbdump.Area{portlandOR, append([]mbdump.Area{{Name: "Kenton", Type: "District"}}, portlandOR...)}, false},
			{"Person", true, [][]mbdump.Area{portlandOR, append([]mbdump.Area{{Name: "Deering", Type: "District"}}, portlandME...)}, true},
			{"Person", true, [][]mbdump.Area{portlandOR, portlandME}, true},
			{"Person", true, [][]mbdump.Area{leipzig, append([]mbdump.Area{{Name: "Connewitz", Type: "District"}}, leipzig...)}, false},
			// One area for both.
			{"Person", false, [][]mbdump.Area{portlandOR}, false},
			{"Group", true, [][]mbdump.Area{portlandOR, {us}}, false},
			{"", true, [][]mbdump.Area{portlandOR, {us}}, false},
		} {
			got := placeOfArtist(&mbdump.Artist{Type: tc.kind, BeganApart: tc.apart, Places: tc.places})
			assert.Equal(t, fills.Proposed, got.Status, "%+v", tc)
			assert.Equal(t, tc.want, got.Birthplace, "%+v", tc)
		}
	})
	t.Run("another name is marked", func(t *testing.T) {
		assert.True(t, decide(artistOf(1, "a", nil), &mbdump.Artist{MBID: "a", Name: "Moon"}).MusicBrainz.NameDiffers)
		assert.True(t, nameDiffers("\u6708", "\u65e5"))
		assert.False(t, nameDiffers("\u6708", "\u6708"))
	})
}

func TestDecideAll_LeavesOut(t *testing.T) {
	theirs := &mbdump.Artists{MergedInto: map[string]string{"old-b": "b", "old-c": "c"}, ByID: map[string]*mbdump.Artist{}}
	for _, id := range []string{"a", "b", "c", "d"} {
		theirs.ByID[id] = &mbdump.Artist{MBID: id, Name: "Luna"}
	}
	entries, leftOut := decideAll([]*ourArtist{
		artistOf(1, "a", nil), artistOf(2, "a", nil),
		artistOf(3, "b", nil), artistOf(4, "old-b", nil),
		artistOf(5, "old-c", nil),
		artistOf(6, "gone", nil),
		artistOf(7, "", nil),
		artistOf(8, "d", nil),
	}, theirs)
	require.Len(t, entries, 1)
	assert.EqualValues(t, 8, entries[0].ArtistID)
	reasons := map[uint]string{}
	for _, l := range leftOut {
		reasons[l.ArtistID] = l.Reason
	}
	assert.Equal(t, map[uint]string{1: fills.SharedID, 2: fills.SharedID, 3: fills.SharedID, 4: fills.SharedID, 5: fills.MergedID, 6: fills.UnknownID}, reasons,
		"an old id and the one that replaced it are one id")
	assert.Equal(t, "artist 2, Luna", leftOut[0].Also)
	assert.Equal(t, "now c", leftOut[4].Also)
}

func TestDecideAll_WithholdsALinkInUse(t *testing.T) {
	with := func(id, link string) *mbdump.Artist {
		return &mbdump.Artist{MBID: id, Name: "Luna", URLs: []mbdump.ArtistURL{{URL: link, Relation: "free streaming"}, {URL: "https://www.instagram.com/" + id + "/", Relation: "social network"}}}
	}
	theirs := &mbdump.Artists{ByID: map[string]*mbdump.Artist{"a": with("a", spotifyA), "b": with("b", spotifyA), "c": with("c", spotifyB)}}
	entries, _ := decideAll([]*ourArtist{artistOf(1, "a", nil), artistOf(2, "b", nil), artistOf(3, "c", nil),
		artistOf(4, "", map[string]string{"spotify": spotifyB})}, theirs)
	require.Len(t, entries, 3)
	for i, why := range []string{"would also be proposed for our artist 2", "would also be proposed for our artist 1", "is the stored link of our artist 4"} {
		l := linkOf(t, entries[i], "spotify")
		assert.Equal(t, fills.InUse, l.Status)
		assert.Empty(t, l.Value)
		assert.Contains(t, l.Why, why)
		assert.Equal(t, fills.Proposed, linkOf(t, entries[i], "instagram").Status)
	}
}

func TestDrawSample(t *testing.T) {
	entriesOf := func(upcoming, others int) []fills.Entry {
		var es []fills.Entry
		at := time.Date(2027, 1, 5, 20, 0, 0, 0, time.UTC)
		for i := range upcoming + others {
			e := fills.Entry{ArtistID: uint(i + 1), Place: fills.Place{Status: fills.Proposed}}
			if i < upcoming {
				e.NextShow = &at
			}
			es = append(es, e)
		}
		return append(es, fills.Entry{ArtistID: 9999, Place: fills.Place{Status: fills.Set}})
	}
	for _, tc := range []struct{ upcoming, others, wantUpcoming, wantOthers int }{
		{200, 200, 25, 25}, {10, 200, 10, 40}, {200, 0, 50, 0}, {200, 10, 40, 10}, {3, 4, 3, 4}, {0, 0, 0, 0},
	} {
		entries := entriesOf(tc.upcoming, tc.others)
		s := drawSample(entries, sampleSize)
		upcoming, seen := 0, map[uint]bool{}
		for _, e := range s.Entries {
			seen[e.ArtistID] = true
			if e.NextShow != nil {
				upcoming++
			}
		}
		assert.Equal(t, tc.wantUpcoming, upcoming, "%+v", tc)
		assert.Len(t, seen, tc.wantUpcoming+tc.wantOthers, "nobody is drawn twice")
		assert.NotContains(t, seen, uint(9999), "an artist without a proposal is not drawn")
		for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
			entries[i], entries[j] = entries[j], entries[i]
		}
		assert.Equal(t, s, drawSample(entries, sampleSize), "another order of shows is the same draw")
	}
}

func TestParseOptions(t *testing.T) {
	opts, err := parseOptions([]string{"--dump", "d", "--out", "o", "--env", "e"})
	require.NoError(t, err)
	assert.Equal(t, options{envFile: "e", dumpDir: "d", outPath: "o"}, opts)
	for want, args := range map[string][]string{
		"--env":               {"--dump", "d", "--out", "o"},
		"--dump":              {"--env", "e", "--out", "o"},
		"--out":               {"--env", "e", "--dump", "d"},
		"unexpected argument": {"--env", "e", "--dump", "d", "stray", "--out", "o"},
		"not defined":         {"--env", "e", "--dump", "d", "--out", "o", "--confirm"},
	} {
		_, err := parseOptions(args)
		assert.ErrorContains(t, err, want)
	}
}
