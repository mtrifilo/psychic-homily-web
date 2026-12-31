package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/testutil"
)

var today = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

// catalog is our side and theirs. An artist's MusicBrainz id is its name in lower
// case unless a test says otherwise.
type catalog struct {
	ours      albums.Ours
	found     mbdump.FoundAlbums
	theirs    mbdump.AlbumCredits
	pressings map[string][]*mbdump.Pressing
	excluded  exclusions
}

func newCatalog() *catalog {
	return &catalog{theirs: mbdump.AlbumCredits{Albums: map[string]*mbdump.AlbumCredit{}, Artists: map[string]string{}}, pressings: map[string][]*mbdump.Pressing{},
		excluded: exclusions{artists: mbtool.Exclusions{Artists: map[uint][]string{}, Names: map[uint][]string{}}, releases: map[uint][]string{}}}
}

func (c *catalog) artist(id uint, name, mbid string) *mbtool.OurArtist {
	a := &mbtool.OurArtist{ArtistID: id, Name: name, MBID: mbid}
	c.ours.Artists = append(c.ours.Artists, a)
	if mbid != "" {
		c.theirs.Artists[mbid] = mbid
	}
	return a
}

func (c *catalog) release(id uint, title, releaseGroup string, by ...*mbtool.OurArtist) {
	c.ours.Releases = append(c.ours.Releases, &albums.OurRelease{Release: albums.Release{ReleaseID: id, Title: title, ReleaseGroupID: releaseGroup}, By: by})
}

func pressing(status, date string, labels ...mbdump.PressingLabel) *mbdump.Pressing {
	p := &mbdump.Pressing{Status: status, Labels: labels}
	_, _ = fmt.Sscanf(date, "%d-%d-%d", &p.Date.Year, &p.Date.Month, &p.Date.Day)
	return p
}

// album adds one of theirs, whose id is the title in lower case. credit is a list
// of name, joining text, name and so on.
func (c *catalog) album(title string, pressings []*mbdump.Pressing, credit ...string) *mbdump.AlbumCredit {
	id := strings.ToLower(title)
	their := &mbdump.AlbumCredit{MBID: id, Title: title}
	for i := 0; i < len(credit); i += 2 {
		credited := mbdump.CreditedArtist{MBID: strings.ToLower(credit[i]), Name: credit[i], CreditedAs: credit[i]}
		if i+1 < len(credit) {
			credited.JoinPhrase = credit[i+1]
		}
		their.Credits = append(their.Credits, credited)
	}
	c.found.Albums = append(c.found.Albums, mbdump.FoundAlbum{MBID: id, PrimaryType: "Album", ByLabel: true})
	c.theirs.Albums[id], c.pressings[id] = their, pressings
	return their
}

func official(date string) []*mbdump.Pressing { return []*mbdump.Pressing{pressing("Official", date)} }

func (c *catalog) decide(t *testing.T) albums.Report {
	t.Helper()
	r := albums.Report{GeneratedAt: today, NewFromYear: 2026}
	d := newDecider(&r, c.ours, newOurLabels(c.ours.Labels), &c.found, &c.theirs, c.excluded)
	require.NoError(t, d.decide(d.choose(c.found.Albums, &c.theirs), func(id string) ([]*mbdump.Pressing, error) { return c.pressings[id], nil }))
	count(&r)
	left := 0
	for _, n := range r.Counts.OtherTypes {
		left += n
	}
	k := r.Counts
	assert.Equal(t, k.Credited, left+k.SecondaryType+k.Had+k.NoPressing+k.NothingButBootlegs+len(r.Proposed)+len(r.Held), "every release group of a safe artist is accounted for")
	return r
}

// lines writes albums as "title: artist role, artist role", with the reasons.
func lines(list []albums.Album) []string {
	out := []string{}
	for _, a := range list {
		var artists []string
		for _, artist := range a.Artists {
			artists = append(artists, strings.TrimSpace(fmt.Sprint(artist.ArtistID, " ", artist.Role)))
		}
		line := a.Title + ": " + strings.Join(artists, ", ")
		if len(a.Reasons) > 0 {
			line += fmt.Sprint(" ", a.Reasons)
		}
		out = append(out, line)
	}
	return out
}

func TestDecide_ProposesWhatWeLack(t *testing.T) {
	c := newCatalog()
	show := today.AddDate(0, 0, 5)
	moon := c.artist(2, "Moon", "old-moon")
	moon.NextShow = &show
	c.theirs.Artists["old-moon"] = "moon"
	sun := c.artist(1, "Sun", "sun")
	c.album("Old", official("1999"), "Sun")
	c.album("Fresh", official("2026-11-02"), "Sun", " & ", "Moon", " feat. ", "Stranger")
	c.album("Early", official("2026-01-05"), "Moon")
	c.album("Dateless", official(""), "Moon")
	c.album("Month", official("2027-02"), "Sun")
	c.album("Have it", official("2026"), "Sun")
	c.release(10, "Another title", "have it", sun)
	r := c.decide(t)

	assert.Equal(t, []string{"Early: 2 main", "Fresh: 1 main, 2 main", "Month: 1 main", "Old: 1 main", "Dateless: 2 main"}, lines(r.Proposed),
		"new ones first; an album by two stands with the one who has a show")
	assert.Empty(t, r.Held)
	fresh := r.Proposed[1]
	day, year := "2026-11-02", 2026
	assert.Equal(t, albums.Album{ReleaseGroupID: "fresh", Title: "Fresh", Type: "lp", Era: albums.New,
		Date: albums.Date{Value: day, Precision: "full", ReleaseDate: &day, ReleaseYear: &year}, Credit: "Sun & Moon feat. Stranger",
		Artists: []albums.Artist{{OurArtist: *sun, Role: "main", CreditedAs: "Sun", TheirID: "sun", TheirName: "Sun"},
			{OurArtist: *moon, Role: "main", Position: 1, CreditedAs: "Moon", TheirID: "moon", TheirName: "Moon"}},
		NotOurs:   []albums.Stranger{{MBID: "stranger", Name: "Stranger", CreditedAs: "Stranger", Role: "featured", Position: 2}},
		Pressings: albums.Pressings{Official: 1, Other: map[string]int{}}, Label: albums.Label{State: albums.NoLabelOfOurs}, Announceable: true}, fresh)

	month := r.Proposed[2].Date
	assert.Equal(t, []string{"2027-02", "month"}, []string{month.Value, month.Precision})
	assert.Nil(t, month.ReleaseDate, "a month never becomes a day")
	assert.Equal(t, 2027, *month.ReleaseYear)
	assert.Equal(t, albums.Date{Precision: "none"}, r.Proposed[4].Date)

	announceable := []string{}
	for _, a := range r.Proposed {
		announceable = append(announceable, fmt.Sprint(a.Announceable, a.NotAnnounceable))
	}
	assert.Equal(t, []string{"falseback_catalogue", "true", "true", "falseback_catalogue", "falseundated"}, announceable)
	assert.Equal(t, 1, r.Counts.Had)
	assert.Equal(t, []albums.Year{{Year: 2027, Others: 1}, {Year: 2026, Upcoming: 2}, {Year: 1999, Others: 1}, {Upcoming: 1}}, r.Counts.ByYear)
	fresh2 := r.Counts.Proposed[albums.New]
	assert.Equal(t, []int{3, 2, 2, 1, 2, 1, 1}, []int{fresh2.Albums, fresh2.Upcoming, fresh2.Artists, fresh2.ArtistsUpcoming, fresh2.Announceable, fresh2.WithStranger, fresh2.SeveralOfUs})
	assert.Equal(t, map[string]int{"full": 1, "month": 1}, fresh2.AnnounceableBy)
}

func TestDecide_ABarJoinsEquals(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Sun", "sun")
	c.artist(2, "Moon", "moon")
	c.album("Gnosis", official("2026"), "Sun", " | ", "Moon")
	assert.Equal(t, []string{"Gnosis: 1 main, 2 main"}, lines(c.decide(t).Proposed))
}

func TestDecide_LeavesOut(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Sun", "sun")
	c.artist(2, "Out", "out")
	c.excluded.artists.Artists[2] = []string{"wrong act"}
	c.album("Live", official("2026"), "Sun").SecondaryTypes = []string{"Live"}
	c.album("Song", official("2026"), "Sun")
	c.found.Albums[1].PrimaryType = "Single"
	c.album("Untyped", official("2026"), "Sun")
	c.found.Albums[2].PrimaryType = ""
	c.album("Taped", []*mbdump.Pressing{pressing("Bootleg", "2026"), pressing("Pseudo-Release", "2026")}, "Sun")
	c.album("Empty", nil, "Sun")
	c.album("Not theirs", official("2026"), "Out")
	c.album("Various", official("2026"), "Stranger", " & ", "Another")
	r := c.decide(t)
	assert.Empty(t, r.Proposed)
	assert.Empty(t, r.Held)
	assert.Equal(t, map[string]int{"Single": 1, "none": 1}, r.Counts.OtherTypes)
	assert.Equal(t, []int{5, 1, 0, 1, 1}, []int{r.Counts.Credited, r.Counts.SecondaryType, r.Counts.Had, r.Counts.NoPressing, r.Counts.NothingButBootlegs})
	assert.Equal(t, []int{2, 1}, []int{r.Counts.Artists, r.Counts.ArtistsSafe})
	assert.Equal(t, map[mbtool.IDDoubt]int{mbtool.Excluded: 1}, r.Counts.ArtistsDoubted)
}

func TestDecide_HoldsBack(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(c *catalog, sun *mbtool.OurArtist)
		want string
	}{
		"one we have without an id": {func(c *catalog, sun *mbtool.OurArtist) {
			c.release(10, "Gnosis (Deluxe)", "", sun)
			c.album("Gnosis EP", official("2026"), "Sun")
		}, "Gnosis EP: 1 main [possible_match]"},
		"one we have with an id that the download lacks": {func(c *catalog, sun *mbtool.OurArtist) {
			c.release(10, "Gnosis", "deleted", sun)
			c.album("Gnosis", official("2026"), "Sun")
		}, "Gnosis: 1 main [possible_match]"},
		"one we have by a second entry of the artist": {func(c *catalog, _ *mbtool.OurArtist) {
			c.release(10, "Gnosis", "", c.artist(3, "SUN", ""))
			c.album("Gnosis", official("2026"), "Sun")
		}, "Gnosis: 1 main [possible_match]"},
		"one we have by a second entry with other marks in the name": {func(c *catalog, _ *mbtool.OurArtist) {
			c.release(10, "Gnosis", "", c.artist(3, "S\u00fan!", ""))
			c.album("Gnosis", official("2026"), "Sun")
		}, "Gnosis: 1 main [possible_match]"},
		"one excluded for the artist, by its merged id": {func(c *catalog, _ *mbtool.OurArtist) {
			c.theirs.Albums["old"] = c.album("Gnosis", official("2026"), "Sun")
			c.excluded.albums = mbtool.AlbumExclusions{{ArtistID: 1, ReleaseGroupID: "old"}, {ArtistID: 1, ReleaseGroupID: "gone"}}
		}, "Gnosis: 1 main [album_excluded_for_the_artist]"},
		"one we have by a joint entry": {func(c *catalog, _ *mbtool.OurArtist) {
			c.release(10, "Gnosis", "", c.artist(3, "Sun and Stranger", ""))
			c.album("Gnosis", official("2026"), "Sun", " & ", "Stranger")
		}, "Gnosis: 1 main [possible_match]"},
		"one we have by nobody": {func(c *catalog, _ *mbtool.OurArtist) {
			c.release(10, "Gnosis", "")
			c.release(11, "Gnosis II", "")
			c.album("Gnosis", official("2026"), "Sun")
		}, "Gnosis: 1 main [possible_match]"},
		"one we have under another id": {func(c *catalog, sun *mbtool.OurArtist) {
			c.release(10, "Gnosis!", "sisong", sun)
			c.theirs.Albums["sisong"] = &mbdump.AlbumCredit{MBID: "sisong"}
			c.album("Gnosis", official("2026"), "Sun")
			c.ours.Releases[0].Type = "lp"
		}, "Gnosis: 1 main [same_title_and_type_here]"},
		"one whose guest is ours and whose main artist is in doubt": {func(c *catalog, _ *mbtool.OurArtist) {
			c.artist(3, "Moon", "")
			c.album("Gnosis", official("2026"), "Moon", " feat. ", "Sun")
		}, "Gnosis: 1 featured [our_artist_has_no_id]"},
		"one by an artist whose excluded entry is gone": {func(c *catalog, _ *mbtool.OurArtist) {
			c.artist(3, "Moon", "moon")
			c.excluded.artists.Artists[9], c.excluded.artists.Names[9] = []string{"wrong act"}, []string{"M.O.O.N."}
			c.album("Gnosis", official("2026"), "Sun", " & ", "Moon")
		}, "Gnosis: 1 main [artist_excluded]"},
		"an old one with an earlier promotion": {func(c *catalog, _ *mbtool.OurArtist) {
			c.album("Gnosis", []*mbdump.Pressing{pressing("Official", "2001"), pressing("Promotion", "2000")}, "Sun")
		}, "Gnosis: 1 main [may_be_older_than_its_date]"},
		"one named after the act": {func(c *catalog, sun *mbtool.OurArtist) {
			c.release(10, "Self-Titled", "", sun)
			c.album("Sun", official("2026"), "Sun")
		}, "Sun: 1 main [possible_match]"},
		"one named after an act with a The": {func(c *catalog, _ *mbtool.OurArtist) {
			c.release(10, "S/T", "", c.artist(3, "The Cowboy", "the cowboy"))
			c.album("The Cowboy", official("2026"), "The Cowboy")
		}, "The Cowboy: 3 main [possible_match]"},
		"one on an excluded release": {func(c *catalog, sun *mbtool.OurArtist) {
			c.excluded.releases[10] = []string{"wrong match"}
			c.release(10, "Gnosis", "gnosis", sun)
			c.album("Gnosis", official("2026"), "Sun")
		}, "Gnosis: 1 main [here_on_an_excluded_release]"},
		"one with another of ours who has no id": {func(c *catalog, _ *mbtool.OurArtist) {
			c.artist(3, "Moon", "")
			c.album("Gnosis", official("2026"), "Sun", " & ", "Moon")
		}, "Gnosis: 1 main [our_artist_has_no_id]"},
		"one with another of ours who is excluded": {func(c *catalog, _ *mbtool.OurArtist) {
			c.artist(3, "Luna", "moon")
			c.excluded.artists.Artists[3] = []string{"wrong act"}
			c.album("Gnosis", official("2026"), "Sun", " & ", "Moon")
		}, "Gnosis: 1 main [artist_excluded]"},
		"one with two of ours who share an id": {func(c *catalog, _ *mbtool.OurArtist) {
			c.artist(3, "Moon", "moon")
			c.artist(4, "Luna", "moon")
			c.album("Gnosis", official("2026"), "Sun", " & ", "Moon")
		}, "Gnosis: 1 main [id_on_several_artists]"},
		"one with another of ours whose id is unknown": {func(c *catalog, _ *mbtool.OurArtist) {
			c.artist(3, "Moon", "gone")
			delete(c.theirs.Artists, "gone")
			c.album("Gnosis", official("2026"), "Sun", " & ", "Moon")
		}, "Gnosis: 1 main [artist_id_not_in_download]"},
		"one whose artist another entry of ours is named like": {func(c *catalog, _ *mbtool.OurArtist) {
			c.artist(3, "Sol", "sonne")
			c.artist(4, "Sonne", "")
			c.album("Gnosis", official("2026"), "Sonne")
		}, "Gnosis: 3 main [another_artist_has_the_name]"},
		"one where ours is a guest": {func(c *catalog, _ *mbtool.OurArtist) {
			c.album("Gnosis", official("2026"), "Stranger", " feat. ", "Sun")
		}, "Gnosis: 1 featured [our_artists_are_only_guests]"},
		"one that was cancelled": {func(c *catalog, _ *mbtool.OurArtist) {
			c.album("Gnosis", []*mbdump.Pressing{pressing("Cancelled", "2026"), pressing("Bootleg", "2020")}, "Sun")
		}, "Gnosis: 1 main [no_official_pressing]"},
		"a new one with a pressing without a date": {func(c *catalog, _ *mbtool.OurArtist) {
			c.album("Gnosis", append(official("2026-03-01"), official("")...), "Sun")
		}, "Gnosis: 1 main [may_be_older_than_its_date]"},
		"a new one with an older promotional pressing": {func(c *catalog, _ *mbtool.OurArtist) {
			c.album("Gnosis", append(official("2026-03-01"), pressing("Promotion", "2011")), "Sun")
		}, "Gnosis: 1 main [may_be_older_than_its_date]"},
		"an unclear word": {func(c *catalog, _ *mbtool.OurArtist) {
			c.album("Gnosis", official("2026"), "Sun", " with ", "Stranger")
		}, "Gnosis: 1 [unclear_joining_word]"},
		"a word outside the rule": {func(c *catalog, _ *mbtool.OurArtist) {
			c.album("Gnosis", official("2026"), "Sun", "; ", "Stranger")
		}, "Gnosis: 1 main [unconfirmed_joining_word]"},
		"with every reason, the first first": {func(c *catalog, sun *mbtool.OurArtist) {
			c.release(10, "Gnosis", "", sun)
			c.album("Gnosis", []*mbdump.Pressing{pressing("", "2026")}, "Sun", " with ", "Stranger")
		}, "Gnosis: 1 [possible_match no_official_pressing unclear_joining_word]"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCatalog()
			tc.set(c, c.artist(1, "Sun", "sun"))
			r := c.decide(t)
			assert.Empty(t, r.Proposed)
			assert.Equal(t, []string{tc.want}, lines(r.Held))
			require.Len(t, r.Held[0].Why, len(r.Held[0].Reasons))
			assert.Equal(t, 1, r.Counts.Held[r.Held[0].Reasons[0]])
			assert.Empty(t, slices.DeleteFunc(r.Held[0].SameTitle, func(same albums.Release) bool { return same.ReleaseGroupID != "gnosis" }), "not the album itself")
			if r.Held[0].Reasons[0] == albums.PossibleMatch {
				assert.Equal(t, uint(10), r.Held[0].PossibleMatches[0].ReleaseID)
			}
		})
	}
}

func TestDecide_AnotherAlbumOfTheTitleIsNoMatch(t *testing.T) {
	c := newCatalog()
	sun, star := c.artist(1, "Sun", "sun"), c.artist(2, "Star", "star")
	c.album("Sun", official("2020"), "Sun")
	c.album("Sun EP", official("2021"), "Sun")
	c.release(10, "Sun", "sun", sun)
	c.release(11, "Sun", "", star)
	r := c.decide(t)
	assert.Equal(t, []string{"Sun EP: 1 main"}, lines(r.Proposed))
	require.Len(t, r.Proposed[0].SameTitle, 1, "an album of another artist does not count")
	assert.Empty(t, r.Proposed[0].SameTitleListed)
	assert.Equal(t, uint(10), r.Proposed[0].SameTitle[0].ReleaseID)
}

func TestDecide_AnAlbumExcludedForOneArtistIsProposedForAnother(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Sun", "sun")
	c.artist(3, "Star", "star")
	c.album("Gnosis", official("2026"), "Sun")
	c.excluded.albums = mbtool.AlbumExclusions{{ArtistID: 3, ReleaseGroupID: "gnosis"}}
	r := c.decide(t)
	assert.Equal(t, []string{"Gnosis: 1 main"}, lines(r.Proposed))
	assert.Zero(t, r.Counts.HeldAny[albums.ArtistBlocked])
}

// Two acts whose names differ only by punctuation: a title can hold an album back
// for comparison, and never moves it to the other act.
func TestDecide_KeepsNamesApartThatDifferByPunctuation(t *testing.T) {
	c := newCatalog()
	c.artist(1, "S.P.Y", "s.p.y")
	band := c.artist(2, "Spy", "")
	c.excluded.artists.Artists[2] = []string{"another act"}
	c.album("Alone", official("2026"), "S.P.Y")
	c.album("Twice", official("2026"), "S.P.Y")
	c.album("Habitual", official("2026"), "SPY")
	c.release(20, "Twice", "", band)
	c.release(21, "Again", "the band's", band)
	c.theirs.Albums["the band's"] = &mbdump.AlbumCredit{MBID: "the band's"}
	c.ours.Releases[1].Type = "lp"
	c.album("Again", official("2026"), "S.P.Y")
	r := c.decide(t)
	assert.Equal(t, []string{"Alone: 1 main"}, lines(r.Proposed))
	assert.Equal(t, []string{"Again: 1 main [same_title_and_type_here]", "Twice: 1 main [possible_match]"}, lines(r.Held))
	assert.Equal(t, []string{"release 21, Again by Spy, of an unknown year, has the id the band's"}, r.Held[0].Why, "it shows whose release it is")
	assert.Empty(t, r.Held[1].InDoubt)
	assert.Empty(t, r.ByStrangers)
}

func TestDecide_OneReleaseThatIsNotExcludedIsEnoughToHaveAnAlbum(t *testing.T) {
	for _, order := range [][]uint{{10, 20}, {20, 10}} {
		c := newCatalog()
		sun := c.artist(1, "Sun", "sun")
		c.theirs.Albums["old"] = c.album("Gnosis", official("2026"), "Sun")
		c.excluded.releases[20] = []string{"wrong match"}
		for _, id := range order {
			c.release(id, "Gnosis", map[uint]string{10: "gnosis", 20: "old"}[id], sun)
		}
		r := c.decide(t)
		assert.Equal(t, 1, r.Counts.Had, order)
		assert.Empty(t, r.Held)
	}
}

func TestDecide_HoldsBackAllOfOneTitleAndType(t *testing.T) {
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	c.release(10, "Gnosis", "first", sun)
	c.theirs.Albums["first"] = &mbdump.AlbumCredit{MBID: "first"}
	c.ours.Releases[0].Type, c.ours.Releases[0].Year = "lp", testutil.Ptr(1999)
	c.album("Gnosis", official("2020"), "Sun")
	c.album("The Gnosis", nil, "Sun")
	c.pressings["the gnosis"] = []*mbdump.Pressing{pressing("Official", "")}
	c.album("Gnosis (Deluxe)", official("2020"), "Sun")
	c.album("Gnosis LP", official("2021"), "Sun")
	r := c.decide(t)
	assert.Equal(t, []string{"Gnosis (Deluxe): 1 main"}, lines(r.Proposed), "nothing holds an edition back")
	both := ": 1 main [same_title_and_type_here same_title_and_type_in_this_report]"
	assert.Equal(t, []string{"Gnosis" + both, "Gnosis LP" + both, "The Gnosis" + both}, lines(r.Held), "whatever the year")
	assert.Equal(t, []string{"release 10, Gnosis by Sun, of 1999, has the id first",
		"gnosis lp, Gnosis LP, of 2021 is in this report too; the gnosis, The Gnosis, of an unknown year is in this report too"}, r.Held[0].Why)
	assert.Equal(t, []string{"gnosis (deluxe)", "gnosis lp", "the gnosis"}, r.Held[0].SameTitleListed)
}

func TestDecide_SeesOneTitleWithAndWithoutBrackets(t *testing.T) {
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	c.release(10, "Gnosis (Volume 2)", "first", sun)
	c.theirs.Albums["first"] = &mbdump.AlbumCredit{MBID: "first"}
	c.ours.Releases[0].Type = "lp"
	c.album("Gnosis, Vol. II", official("2020"), "Sun")
	c.album("Demo 2020", official("2020"), "Sun")
	c.album("Demo (2020)", official("2020"), "Sun")
	r := c.decide(t)
	assert.Empty(t, r.Proposed)
	listed := ": 1 main [same_title_and_type_in_this_report]"
	assert.Equal(t, []string{"Demo (2020)" + listed, "Demo 2020" + listed, "Gnosis, Vol. II: 1 main [same_title_and_type_here]"}, lines(r.Held))
}

func TestDecide_NamesEveryArtistInDoubt(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Sun", "sun")
	c.artist(2, "Moon", "")
	c.artist(3, "Star", "")
	c.album("Gnosis", official("2026"), "Sun", " & ", "Moon", " feat. ", "Star")
	r := c.decide(t)
	require.Len(t, r.Held, 1)
	none := []mbtool.IDDoubt{mbtool.NoID}
	assert.Equal(t, []albums.Doubted{{ArtistID: 2, Name: "Moon", CreditedAs: "Moon", Role: "main", Position: 1, Doubts: none},
		{ArtistID: 3, Name: "Star", CreditedAs: "Star", Role: "featured", Position: 2, Doubts: none}}, r.Held[0].InDoubt)
	assert.Contains(t, r.Held[0].Why[0], "artist 2, Moon")
	assert.Contains(t, r.Held[0].Why[0], "artist 3, Star")
}

func TestGiveReasons_RefusesAReasonOutsideTheList(t *testing.T) {
	a := &judged{held: held{}}
	a.held.add("new_doubt", "why")
	assert.ErrorContains(t, a.giveReasons(), "new_doubt")
}

func TestDecide_NotesTwoListedAlbumsOfOneTitle(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Sun", "sun")
	c.artist(2, "Star", "star")
	c.album("Gnosis", official("2020"), "Sun")
	c.album("Gnosis EP", official("2021"), "Sun", " with ", "Stranger")
	c.found.Albums[1].PrimaryType = "EP"
	c.album("The Gnosis", official("2021"), "Star")
	r := c.decide(t)
	assert.Equal(t, []string{"gnosis ep"}, r.Proposed[0].SameTitleListed)
	assert.Empty(t, r.Proposed[1].SameTitleListed)
	assert.Equal(t, []string{"gnosis"}, r.Held[0].SameTitleListed)
	assert.Equal(t, 1, r.Counts.Proposed[albums.Older].SameTitleListed)
}

func TestDecide_TakesTheDateOfTheOfficialPressings(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Sun", "sun")
	c.album("Gnosis", []*mbdump.Pressing{pressing("Bootleg", "1990"), pressing("Official", "2001-05"), pressing("Official", "2001-05-09"), pressing("Official", ""), pressing("Promotion", "2001-04"),
		pressing("Withdrawn", "2002")}, "Sun")
	r := c.decide(t)
	require.Len(t, r.Proposed, 1)
	assert.Equal(t, "2001-05-09", r.Proposed[0].Date.Value)
	assert.Equal(t, albums.Pressings{Official: 3, OfficialUndated: 1, Other: map[string]int{"Bootleg": 1, "Promotion": 1, "Withdrawn": 1}, EarliestOther: "2001-04"}, r.Proposed[0].Pressings)
	assert.Equal(t, "1 of its 3 official pressings have no date", r.Proposed[0].DateDoubt)
}

func TestDecide_CountsTheAlbumsOfALabel(t *testing.T) {
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	c.artist(2, "Moon", "")
	c.ours.Labels = []albums.OurLabel{{LabelID: 7, Name: "Sacred"}, {LabelID: 8, Name: "Nowhere"}}
	c.found.Labels = []mbdump.Label{{MBID: "sacred", Name: "Sacred", Type: "Imprint"}}
	on := func(date string) []*mbdump.Pressing {
		return []*mbdump.Pressing{pressing("Official", date, mbdump.PressingLabel{MBID: "sacred", Name: "Sacred"})}
	}
	c.album("Ours", on("2026"), "Sun")
	c.album("Here", on("2026"), "Sun")
	c.release(10, "Here", "here", sun)
	c.album("Older", on("2001"), "Sun")
	c.album("Debut", append(on("2026-04-01"), pressing("Promotion", "2025")), "Stranger")
	c.album("Old debut", on("2025"), "Stranger")
	c.album("By a name", on("2026"), "Moon")
	sampler := c.album("Sampler", on("2026"), "Various Artists")
	sampler.Credits[0].Disambiguation = "special purpose artist"
	c.album("Mix", on("2026"), "Stranger").SecondaryTypes = []string{"Compilation"}
	c.album("Bootleg", []*mbdump.Pressing{pressing("Bootleg", "2026", mbdump.PressingLabel{MBID: "sacred", Name: "Sacred"})}, "Stranger")
	r := c.decide(t)

	assert.Equal(t, []albums.LabelRow{{LabelMatch: albums.LabelMatch{OurLabel: c.ours.Labels[0], MBID: "sacred", Name: "Sacred", Likeness: albums.SameName}, Type: "Imprint",
		New: 5, NewHere: 1, NewByStrangers: 1, NewByDoubted: 1, NewByNobody: 1, Proposed: map[albums.Era]int{albums.New: 1, albums.Older: 1}}}, r.Labels)
	assert.Equal(t, []albums.OurLabel{{LabelID: 8, Name: "Nowhere"}}, r.LabelsUnmatched)
	c.album("Unclear", on("2026"), "Sun", " with ", "Stranger")
	assert.Equal(t, 1, c.decide(t).Labels[0].NewHeld)
	require.Len(t, r.ByStrangers, 1)
	assert.Equal(t, []string{"Debut", "a pressing of status Promotion is dated 2025"}, []string{r.ByStrangers[0].Title, r.ByStrangers[0].DateDoubt})
	assert.Equal(t, []albums.LabelCount{{OurLabel: c.ours.Labels[0], Albums: map[albums.Era]int{albums.New: 1, albums.Older: 1}}}, r.Counts.ByLabel)
	assert.Equal(t, &c.ours.Labels[0], r.Proposed[0].Label.Proposed)
}

func TestDecide_CountsExclusionsThatNameNothingHere(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Sun", "sun")
	c.release(10, "Gnosis", "gnosis")
	c.excluded.artists.Artists[9], c.excluded.releases[10], c.excluded.releases[11] = nil, nil, nil
	c.artist(2, "Moon", "moon")
	c.artist(3, "MOON", "other-moon")
	c.excluded.albums = mbtool.AlbumExclusions{{ArtistID: 8, Name: "Moon", ReleaseGroupID: "unknown"}, {ArtistID: 1, ReleaseGroupID: "unknown"}}
	r := c.decide(t)
	assert.Equal(t, 1, r.Counts.ExcludedAlbumsUnknown, "one album, however many artists it is excluded for")
	assert.Equal(t, []mbtool.GoneArtist{{ArtistID: 8, Names: []string{"Moon"}, AppliesTo: []uint{2, 3}}}, r.ExcludedAlbumsGone)
	assert.Equal(t, []mbtool.GoneArtist{{ArtistID: 9, Names: []string{}, AppliesTo: []uint{}}}, r.ExcludedGone)
	assert.Equal(t, []uint{11}, r.ExcludedReleasesGone)
	assert.Equal(t, []int{1, 0, 1}, []int{r.Counts.Releases, r.Counts.ReleasesWithoutID, r.Counts.ReleasesUnknownID})
}

func TestDrawSample_TakesHalfFromTheNewOnesAndRepeats(t *testing.T) {
	proposed := []albums.Album{}
	for i := range 40 {
		era := albums.Older
		if i%4 == 0 {
			era = albums.New
		}
		proposed = append(proposed, albums.Album{ReleaseGroupID: fmt.Sprint(i), Era: era})
	}
	s := drawSample(proposed, 10)
	fresh := 0
	for _, a := range s.Albums {
		if a.Era == albums.New {
			fresh++
		}
	}
	assert.Len(t, s.Albums, 10)
	assert.Equal(t, 5, fresh)
	slices.Reverse(proposed)
	assert.Equal(t, s, drawSample(proposed, 10), "whatever the order of the report, which changes with the shows")
}

func TestDecide_MarksAnArtistOfAnotherNameThanMusicBrainzHas(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Sun", "sun duo")
	c.album("Gnosis", official("2026"), "Sun Duo").Credits[0].CreditedAs = "Sun"
	r := c.decide(t)
	require.Len(t, r.Proposed, 1)
	assert.True(t, r.Proposed[0].Artists[0].NameDiffers, "though it is credited by ours")
}

func TestCount(t *testing.T) {
	show, year := today.AddDate(0, 0, 5), 2026
	by := func(id uint, shows bool) albums.Artist {
		a := albums.Artist{OurArtist: mbtool.OurArtist{ArtistID: id}}
		if shows {
			a.NextShow = &show
		}
		return a
	}
	seven := &albums.OurLabel{LabelID: 7, Name: "Sacred"}
	r := albums.Report{
		Proposed: []albums.Album{
			{Era: albums.New, Type: "lp", Date: albums.Date{Precision: "full", ReleaseYear: &year}, Announceable: true, Artists: []albums.Artist{by(1, true), by(2, false)},
				Label: albums.Label{State: albums.OneLabel, Proposed: seven, WithoutPage: []string{"Other"}}, NotOurs: []albums.Stranger{{}}},
			{Era: albums.New, Type: "ep", Date: albums.Date{Precision: "year", ReleaseYear: &year}, NotAnnounceable: "back_catalogue", Artists: []albums.Artist{by(2, false)},
				Label: albums.Label{State: albums.NoLabelOfOurs, WithoutPage: []string{"Other"}}, SameTitle: []albums.Release{{}}, SameTitleListed: []string{"x"}, DateDoubt: "why"},
			{Era: albums.Undated, Type: "lp", Date: albums.Date{Precision: "none"}, NotAnnounceable: "undated", Label: albums.Label{State: albums.NoLabelOfOurs},
				Artists: []albums.Artist{{OurArtist: mbtool.OurArtist{ArtistID: 3}, NameDiffers: true}}},
		},
		Held: []albums.Album{
			{Era: albums.New, Reasons: []albums.Reason{albums.NoOfficialPressing, albums.UnclearWord}, HeldWord: "with"},
			{Era: albums.Older, Reasons: []albums.Reason{albums.UnclearWord}, HeldWord: "with"},
			{Era: albums.New, Reasons: []albums.Reason{albums.UnconfirmedWord}, HeldWord: ";"},
		},
	}
	count(&r)
	type byText = map[string]int
	none := albums.Group{NotAnnounceable: byText{}, ByType: byText{}, ByPrecision: byText{}, AnnounceableBy: byText{}, ByLabel: map[albums.LabelState]int{}}
	assert.Equal(t, map[albums.Era]albums.Group{
		albums.New: {Albums: 2, Upcoming: 1, Artists: 2, ArtistsUpcoming: 1, Announceable: 1, NotAnnounceable: byText{"back_catalogue": 1}, ByType: byText{"lp": 1, "ep": 1},
			ByPrecision: byText{"full": 1, "year": 1}, AnnounceableBy: byText{"full": 1}, ByLabel: map[albums.LabelState]int{albums.OneLabel: 1, albums.NoLabelOfOurs: 1},
			WithoutPage: 1, WithStranger: 1, SeveralOfUs: 1, DateDoubted: 1, SameTitle: 1, SameTitleListed: 1},
		albums.Older: none,
		albums.Undated: {Albums: 1, Artists: 1, NotAnnounceable: byText{"undated": 1}, ByType: byText{"lp": 1}, ByPrecision: byText{"none": 1}, AnnounceableBy: byText{},
			ByLabel: map[albums.LabelState]int{albums.NoLabelOfOurs: 1}, NameDiffers: 1},
	}, r.Counts.Proposed)
	assert.Equal(t, []albums.Year{{Year: 2026, Upcoming: 1, Others: 1}, {Others: 1}}, r.Counts.ByYear)
	assert.Equal(t, []albums.LabelCount{{OurLabel: *seven, Albums: map[albums.Era]int{albums.New: 1}}}, r.Counts.ByLabel)

	left := func(counts map[albums.Reason]int) map[albums.Reason]int {
		assert.Len(t, counts, len(albums.Reasons), "a reason without an album is there as 0")
		maps.DeleteFunc(counts, func(_ albums.Reason, n int) bool { return n == 0 })
		return counts
	}
	assert.Equal(t, map[albums.Reason]int{albums.NoOfficialPressing: 1, albums.UnclearWord: 1, albums.UnconfirmedWord: 1}, left(r.Counts.Held))
	assert.Equal(t, map[albums.Reason]int{albums.NoOfficialPressing: 1, albums.UnclearWord: 2, albums.UnconfirmedWord: 1}, left(r.Counts.HeldAny))
	assert.Equal(t, map[albums.Reason]int{albums.NoOfficialPressing: 1, albums.UnconfirmedWord: 1}, left(r.Counts.HeldNew))
	assert.Equal(t, byText{"with": 1, ";": 1}, r.Counts.HeldWords, "of those held by the word first")
}

func TestParseOptions(t *testing.T) {
	opts, err := parseOptions([]string{"--env", "e", "--dump", "d", "--out", "o", "--exclude", "a", "--exclude", "b", "--exclude-releases", "c", "--exclude-albums", "f", "--new-from-year", "2027"})
	require.NoError(t, err)
	assert.Equal(t, options{envFile: "e", dumpDir: "d", outPath: "o", newFromYear: 2027, excludePaths: []string{"a", "b"}, excludeReleasePaths: []string{"c"}, excludeAlbumPaths: []string{"f"}}, opts)
	required := []string{"--env", "e", "--dump", "d", "--out", "o"}
	for _, args := range [][]string{required[2:], required[:4], append(required[:2:2], required[4:]...),
		append(required[:6:6], "--exclude", ""), append(required[:6:6], "stray", "--exclude", "a"), append(required[:6:6], "--new-from-year", "26")} {
		_, err := parseOptions(args)
		assert.Error(t, err, args)
	}
}
