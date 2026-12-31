package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
	"psychic-homily-backend/internal/services/mbdump"
)

// catalog is our side and theirs. An artist's MusicBrainz id is its name in
// lower case unless a test says otherwise.
type catalog struct {
	artists  []*ourArtist
	albums   []*ourAlbum
	theirs   *mbdump.AlbumCredits
	excluded exclusions
}

func newCatalog() *catalog {
	return &catalog{theirs: &mbdump.AlbumCredits{Albums: map[string]*mbdump.AlbumCredit{}, Artists: map[string]string{}}, excluded: exclusions{artists: map[uint][]string{}, releases: map[uint][]string{}}}
}

func (c *catalog) artist(id uint, name, mbid string) *ourArtist {
	a := &credits.Artist{ArtistID: id, Name: name, MBID: mbid}
	c.artists = append(c.artists, a)
	if mbid != "" {
		c.theirs.Artists[mbid] = mbid
	}
	return a
}

// album adds one of ours, credited to by, that MusicBrainz gives to names, a
// list of name, joining text, name and so on.
func (c *catalog) album(id uint, by []*ourArtist, names ...string) *mbdump.AlbumCredit {
	group := fmt.Sprint("group-", id)
	album := &ourAlbum{Album: credits.Album{ReleaseID: id, Title: "Album", Type: "lp", ReleaseGroupID: group}}
	for _, a := range by {
		album.credited = append(album.credited, ourCredit{artist: a, roles: []string{"main"}})
	}
	their := &mbdump.AlbumCredit{MBID: group, Title: "Album"}
	for i := 0; i < len(names); i += 2 {
		credited := mbdump.CreditedArtist{MBID: strings.ToLower(names[i]), Name: names[i], CreditedAs: names[i]}
		if i+1 < len(names) {
			credited.JoinPhrase = names[i+1]
		}
		their.Credits = append(their.Credits, credited)
	}
	c.albums = append(c.albums, album)
	c.theirs.Albums[group] = their
	return their
}

func (c *catalog) decide() credits.Report {
	var r credits.Report
	if err := decideAll(&r, c.artists, c.albums, c.theirs, c.excluded); err != nil {
		panic(err)
	}
	credits.Count(&r)
	return r
}

// lines writes credits as "artist on album: role", with the reasons if any.
func lines(found []credits.Credit) []string {
	out := []string{}
	for _, c := range found {
		line := fmt.Sprintf("%d on %d: %s", c.Artist.ArtistID, c.Album.ReleaseID, c.Role)
		if len(c.Reasons) > 0 {
			line += fmt.Sprint(" ", c.Reasons)
		}
		out = append(out, line)
	}
	return out
}

func TestDecide_ProposesWhoIsMissing(t *testing.T) {
	c := newCatalog()
	sun, moon, star := c.artist(1, "Sun", "sun"), c.artist(2, "Moon", "moon"), c.artist(3, "Star", "star")
	c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon", " feat. ", "Star", ", ", "Stranger")
	c.album(11, []*ourArtist{moon}, "Sun", " / ", "Moon")
	c.album(12, []*ourArtist{sun, moon, star}, "Sun", " & ", "Moon", " & ", "Star")
	c.album(13, []*ourArtist{sun}, "Star", ", ", "Sun")
	r := c.decide()

	assert.Equal(t, []string{"1 on 11: main", "2 on 10: main", "3 on 10: featured", "3 on 13: main"}, lines(r.Proposed), "by artist, then by album")
	assert.Empty(t, r.Held)
	assert.Equal(t, credits.Credit{
		Album: credits.Album{ReleaseID: 10, Title: "Album", Type: "lp", ReleaseGroupID: "group-10"}, Artist: credits.Artist{ArtistID: 3, Name: "Star", MBID: "star"},
		Role: "featured", Word: "feat.",
		MusicBrainz: credits.MusicBrainz{ReleaseGroupID: "group-10", Title: "Album", SecondaryTypes: []string{}, Credit: "Sun & Moon feat. Star, Stranger", Position: 2,
			ArtistID: "star", Name: "Star", CreditedAs: "Star"},
		CreditedNow: []credits.CreditedNow{{ArtistID: 1, Name: "Sun", MBID: "sun", Roles: []string{"main"}, InCredit: true}},
	}, r.Proposed[2])
	assert.Equal(t, 1, r.Counts.NotOurs)
	assert.Equal(t, 6, r.Counts.AlreadyCredited)
	assert.Equal(t, 4, r.Counts.AlbumsBySeveral)
	assert.Equal(t, map[string]int{"main": 3, "featured": 1}, r.Counts.Proposed.ByRole)
	assert.Equal(t, map[string]int{"/": 1, "&": 1, "feat.": 1, ",": 1}, r.Counts.Proposed.ByWord)
	assert.Equal(t, []int{4, 3, 3}, []int{r.Counts.Proposed.Credits, r.Counts.Proposed.Artists, r.Counts.Proposed.Albums})
}

func TestDecide_ABarJoinsEquals(t *testing.T) {
	c := newCatalog()
	c.artist(2, "Moon", "moon")
	c.album(10, []*ourArtist{c.artist(1, "Sun", "sun")}, "Sun", " | ", "Moon")
	assert.Equal(t, []string{"2 on 10: main"}, lines(c.decide().Proposed))
}

func TestDecide_FollowsMergedIDs(t *testing.T) {
	c := newCatalog()
	sun, _ := c.artist(1, "Sun", "sun"), c.artist(2, "Moon", "old-moon")
	c.theirs.Artists["old-moon"] = "moon"
	c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon").MBID = "group-now"
	r := c.decide()
	assert.Equal(t, []string{"2 on 10: main"}, lines(r.Proposed))
	assert.Equal(t, "moon", r.Proposed[0].MusicBrainz.ArtistID)
	assert.Equal(t, "group-now", r.Proposed[0].MusicBrainz.ReleaseGroupID)
	assert.Equal(t, 1, r.Counts.AlbumsWithOldID)

	c.artist(3, "Moon!", "moon")
	assert.Equal(t, []string{"2 on 10: main [id_on_several_artists]", "3 on 10: main [id_on_several_artists another_artist_has_the_name]"}, lines(c.decide().Held),
		"an old id and the current one are one id")
}

func TestDecide_HoldsBack(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(c *catalog, sun *ourArtist)
		want []string
	}{
		"an excluded artist": {func(c *catalog, sun *ourArtist) {
			c.excluded.artists[2] = []string{"wrong act"}
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon")
		}, []string{"2 on 10: main [artist_excluded]"}},
		"everybody on an excluded album": {func(c *catalog, sun *ourArtist) {
			c.excluded.releases[10] = []string{"from a wrong match"}
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon")
		}, []string{"2 on 10: main [album_excluded]"}},
		"all else on an album of an excluded artist": {func(c *catalog, sun *ourArtist) {
			c.excluded.artists[1] = nil
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon")
		}, []string{"2 on 10: main [album_credits_an_unsafe_artist]"}},
		"all else on an album of an artist with a shared id": {func(c *catalog, sun *ourArtist) {
			c.artist(3, "Sun!", "sun")
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon")
		}, []string{"2 on 10: main [album_credits_an_unsafe_artist]", "3 on 10: main [id_on_several_artists credited_under_the_same_name another_artist_has_the_name album_credits_an_unsafe_artist]"}},
		"an album whose artist MusicBrainz does not credit": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun}, "Moon", " & ", "Star")
		}, []string{"2 on 10: main [album_artists_not_confirmed]"}},
		"an album whose artist has the name and another id": {func(c *catalog, _ *ourArtist) {
			c.album(10, []*ourArtist{c.artist(3, "Star", "other-star")}, "Moon", " & ", "Star")
		}, []string{"2 on 10: main [album_artists_not_confirmed]"}},
		"an album known by a name alone": {func(c *catalog, _ *ourArtist) {
			c.album(10, []*ourArtist{c.artist(3, "The Star", "")}, "the star", " & ", "Moon")
		}, []string{"2 on 10: main [album_artists_not_confirmed]"}},
		"an album with another artist besides": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun, c.artist(3, "Moon Trio", "")}, "Sun", " & ", "Moon")
		}, []string{"2 on 10: main [album_artists_not_confirmed]"}},
		"one whose id an excluded artist on the album has": {func(c *catalog, sun *ourArtist) {
			c.artist(3, "Star", "")
			c.excluded.artists[4] = []string{"the id is another act's"}
			c.album(10, []*ourArtist{sun, c.artist(4, "Stern", "star")}, "Sun", " & ", "Star")
		}, []string{"3 on 10: main [our_artist_has_no_id album_credits_an_unsafe_artist]"}},
		"one whose id another artist on the album has too": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun, c.artist(4, "Mond", "moon")}, "Sun", " & ", "Moon")
		}, []string{"2 on 10: main [id_on_several_artists album_credits_an_unsafe_artist]"}},
		"one with another name than the credit and a namesake": {func(c *catalog, sun *ourArtist) {
			c.artist(3, "Star & Friends", "star")
			c.artist(4, "Star", "")
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Star")
		}, []string{"3 on 10: main [another_artist_has_the_name]"}},
		"all on an album that credits one with another name than the credit": {func(c *catalog, _ *ourArtist) {
			c.artist(4, "Star", "")
			c.album(10, []*ourArtist{c.artist(3, "Star & Friends", "star")}, "Star", " & ", "Moon")
		}, []string{"2 on 10: main [album_credits_an_unsafe_artist]", "4 on 10: main [our_artist_has_no_id album_credits_an_unsafe_artist]"}},
		"an album whose joint name has an id that the download lacks": {func(c *catalog, _ *ourArtist) {
			duo := c.artist(3, "Star & Moon", "new-duo")
			delete(c.theirs.Artists, "new-duo")
			c.album(10, []*ourArtist{duo}, "Star", " & ", "Moon")
		}, []string{"2 on 10: main [album_artists_not_confirmed]"}},
		"an album whose joint name is an act with an id": {func(c *catalog, _ *ourArtist) {
			c.album(10, []*ourArtist{c.artist(3, "Star & Moon", "duo")}, "Star", " & ", "Moon")
		}, []string{"2 on 10: main [album_artists_not_confirmed]"}},
		"an album that credits nobody": {func(c *catalog, _ *ourArtist) {
			c.album(10, nil, "Moon")
		}, []string{"2 on 10: main [album_artists_not_confirmed]"}},
		"an excluded artist with the id of another act": {func(c *catalog, sun *ourArtist) {
			c.artist(3, "Star", "other-star")
			c.excluded.artists[3] = []string{"wrong act"}
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Star")
		}, []string{"3 on 10: main [artist_excluded]"}},
		"an artist with an id that the download lacks": {func(c *catalog, sun *ourArtist) {
			c.artist(3, "Star", "gone-star")
			delete(c.theirs.Artists, "gone-star")
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Star")
		}, []string{"3 on 10: main [artist_id_not_in_download]"}},
		"one whose namesake the album credits": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun, c.artist(3, "MOON", "")}, "Sun", " & ", "Moon")
		}, []string{"2 on 10: main [credited_under_the_same_name album_artists_not_confirmed]"}},
		"one whose namesake there is spelled otherwise": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun, c.artist(3, "M.O.O.N.", "")}, "Sun", " & ", "Moon")
		}, []string{"2 on 10: main [credited_under_the_same_name album_artists_not_confirmed]"}},
		"one whose namesake there lacks the accent": {func(c *catalog, sun *ourArtist) {
			c.artist(4, "Björk", "björk")
			c.album(10, []*ourArtist{sun, c.artist(3, "Bjork", "")}, "Sun", " & ", "Björk")
		}, []string{"4 on 10: main [credited_under_the_same_name album_artists_not_confirmed]"}},
		"an artist without an id": {func(c *catalog, sun *ourArtist) {
			c.artist(3, "Star", "")
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Star")
		}, []string{"3 on 10: main [our_artist_has_no_id]"}},
		"a compilation of MusicBrainz": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon").SecondaryTypes = []string{"Compilation", "Live"}
		}, []string{"2 on 10: main [compilation]"}},
		"a compilation of ours": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon")
			c.albums[0].Type = "compilation"
		}, []string{"2 on 10: main [compilation]"}},
		"an unclear word anywhere": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon", " with ", "Stranger")
		}, []string{"2 on 10:  [unclear_joining_word]"}},
		"a word outside the rule": {func(c *catalog, sun *ourArtist) {
			c.album(10, []*ourArtist{sun}, "Sun", "; ", "Moon")
		}, []string{"2 on 10: main [unconfirmed_joining_word]"}},
		"with every reason, the first first": {func(c *catalog, sun *ourArtist) {
			c.excluded.artists[2] = []string{"wrong act"}
			c.album(10, []*ourArtist{sun}, "Moon", " with ", "Star").SecondaryTypes = []string{"Compilation"}
		}, []string{"2 on 10:  [artist_excluded album_artists_not_confirmed compilation unclear_joining_word]"}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCatalog()
			sun := c.artist(1, "Sun", "sun")
			c.artist(2, "Moon", "moon")
			tc.set(c, sun)
			r := c.decide()
			assert.Empty(t, r.Proposed)
			assert.Equal(t, tc.want, lines(r.Held))
			assert.Equal(t, r.Held[0].Artist.MBID != r.Held[0].MusicBrainz.ArtistID, r.Held[0].MusicBrainz.ByNameOnly)
			require.Len(t, r.Held[0].Why, len(r.Held[0].Reasons))
			assert.Equal(t, 1, r.Counts.Held[r.Held[0].Reasons[0]])
		})
	}
}

func TestDecide_NamesASecondEntryBesideTheProposal(t *testing.T) {
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	c.artist(2, "Moon", "moon")
	c.artist(3, "MOON", "")
	c.artist(4, "Moon", "another-moon")
	c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon")
	r := c.decide()
	assert.Equal(t, []string{"2 on 10: main"}, lines(r.Proposed))
	assert.Equal(t, []credits.Namesake{{ArtistID: 3, Name: "MOON"}}, r.Proposed[0].Namesakes, "one with the id of another act is another act")
	assert.Equal(t, 1, r.Counts.Proposed.WithNamesake)
	assert.False(t, r.Proposed[0].MusicBrainz.ByNameOnly)
	assert.Empty(t, r.Held)
}

func TestDecide_AHeldWordIsNotTheOneThatGivesTheRole(t *testing.T) {
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	c.artist(2, "Moon", "moon")
	c.album(10, []*ourArtist{sun}, "Sun", "; ", "Star", " feat. ", "Moon")
	r := c.decide()
	assert.Equal(t, []string{"2 on 10: featured [unconfirmed_joining_word]"}, lines(r.Held))
	assert.Equal(t, []string{"feat.", ";"}, []string{r.Held[0].Word, r.Held[0].HeldWord})
	assert.Equal(t, map[string]int{";": 1}, r.Counts.HeldWords[credits.UnconfirmedWord])
}

func TestDecide_JointEntry(t *testing.T) {
	c := newCatalog()
	joint := c.artist(1, "Sun and Moon", "")
	c.artist(2, "Sun", "sun")
	c.artist(3, "Moon", "moon")
	c.album(10, []*ourArtist{joint}, "Sun", " & ", "Moon")
	c.artist(4, "Star", "star")
	c.album(11, []*ourArtist{joint}, "Sun and Moon")
	c.album(12, []*ourArtist{joint}, "Sun", " & ", "Moon", " feat. ", "Star")
	r := c.decide()
	assert.Equal(t, []string{"2 on 10: main", "2 on 12: main", "3 on 10: main", "3 on 12: main", "4 on 12: featured"}, lines(r.Proposed), "the real artists and the guest")
	require.Len(t, r.JointEntries, 1)
	assert.Equal(t, uint(1), r.JointEntries[0].ArtistID)
	assert.Len(t, r.JointEntries[0].Albums, 2, "a band with such a name is no joint entry")
	assert.Equal(t, 2, r.Counts.AlbumsOfJointEntry)
}

func TestIsJointEntry(t *testing.T) {
	album := newCatalog().album(10, nil, "Sun", " & ", "Sun Moon", " feat. ", "東京")
	for name, want := range map[string]bool{
		"Sun & Sun Moon & 東京": true, "Sun Moon, Sun feat. 東京": true, "Sun Moon with Sun/東京": true,
		"Sun & Sun Moon": true, "Sun, Sun Moon, & 東京": true, "Sun vs Sun Moon": true, "Sun": false, "Sun Moon": false, "Sun & Moon": false, "Sun & Sun Moon & 東京 Trio": false, "Sun Sun Moon 東京": false, "The Sun & Sun Moon & 東京": false,
	} {
		assert.Equal(t, want, isJointEntry(&credits.Artist{Name: name}, album), name)
	}
}

// The other artist's name has no Latin letter, so a form of the credit that
// keeps only those reads like the first artist alone.
func TestDecide_AnAlbumWithANameOutsideLatinIsNotOneArtists(t *testing.T) {
	c := newCatalog()
	trha := c.artist(1, "Trhä", "trhä")
	c.artist(2, "Μνήμα", "μνήμα")
	c.artist(3, "Trh", "")
	c.album(10, []*ourArtist{trha}, "Trhä", " // ", "Μνήμα")
	c.album(11, []*ourArtist{trha}, "Trhä", " / ", "Μνήμα")
	r := c.decide()
	assert.Empty(t, r.JointEntries)
	assert.Equal(t, []string{"2 on 11: main"}, lines(r.Proposed))
	assert.Equal(t, []string{"2 on 10:  [unclear_joining_word]"}, lines(r.Held))
}

func TestIsJointEntry_ByCreditedNamesOfAnotherLength(t *testing.T) {
	album := newCatalog().album(10, nil, "Sun Moon", " & ", "Sun Ra Arkestra")
	album.Credits[1].CreditedAs = "Sun"
	for _, name := range []string{"Sun Moon & Sun", "Sun Moon and Sun Ra Arkestra"} {
		assert.True(t, isJointEntry(&credits.Artist{Name: name}, album), name)
	}
}

func TestIsJointEntry_WithAGuestNamedLikeAJoiningWord(t *testing.T) {
	album := newCatalog().album(10, nil, "Sun", " x ", "Moon", " feat. ", "X")
	assert.True(t, isJointEntry(&credits.Artist{Name: "Sun x Moon"}, album))
	album = newCatalog().album(10, nil, "Sun & Moon", " with ", "Sun", " & ", "Moon")
	assert.False(t, isJointEntry(&credits.Artist{Name: "Sun & Moon"}, album), "the band itself is credited")
}

func TestDecide_AnArtistWithoutAnIDNeedsTheSameName(t *testing.T) {
	c := newCatalog()
	c.artist(1, "Ni/Co", "")
	c.artist(2, "Trio", "")
	c.album(10, []*ourArtist{c.artist(3, "Sun", "sun")}, "Nico", " & ", "Trio 東京")
	r := c.decide()
	assert.Empty(t, r.Held)
	assert.Equal(t, 2, r.Counts.NotOurs)
}

func TestDecide_PassesOverSpecialPurposeArtists(t *testing.T) {
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	c.artist(2, "Moon", "moon")
	c.artist(3, "Anon", "anon")
	c.album(10, []*ourArtist{sun}, "Sun", " & ", "Anon", " & ", "Moon").Credits[1].Disambiguation = "special purpose artist"
	r := c.decide()
	assert.Equal(t, []string{"2 on 10: main"}, lines(r.Proposed))
	assert.Empty(t, r.Held)
	assert.Equal(t, 1, r.Counts.AlbumsByVarious)
}

func TestDecide_AnExistingCreditKeepsItsRole(t *testing.T) {
	c := newCatalog()
	sun, moon := c.artist(1, "Sun", "sun"), c.artist(2, "Moon", "moon")
	c.album(10, []*ourArtist{sun, moon}, "Sun", " feat. ", "Moon")
	c.album(11, []*ourArtist{sun, moon}, "Sun", " with ", "Moon")
	c.album(12, []*ourArtist{sun, moon}, "Sun", " feat. ", "Moon")
	c.albums[2].credited[1].roles = []string{"featured", "producer"}
	r := c.decide()
	assert.Empty(t, r.Proposed)
	assert.Empty(t, r.Held)
	assert.Equal(t, map[string]int{"main, featured": 1}, r.Counts.RolesDiffer)
}

func TestDecide_AnArtistCreditedTwiceIsProposedOnce(t *testing.T) {
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	c.artist(2, "Moon", "moon")
	c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon", " feat. ", "Moon")
	assert.Equal(t, []string{"2 on 10: main"}, lines(c.decide().Proposed))
}

func TestDecide_CountsWhatCannotBeRead(t *testing.T) {
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	delete(c.theirs.Artists, "sun")
	c.excluded.artists[1] = nil
	c.excluded.releases[10], c.excluded.releases[77] = nil, nil
	c.album(10, []*ourArtist{sun}, "Sun")
	delete(c.theirs.Albums, "group-10")
	r := c.decide()
	assert.Equal(t, []uint{77}, r.ExcludedReleasesUnread)
	assert.Equal(t, 1, r.Counts.ArtistIDsUnknown)
	assert.Equal(t, 1, r.Counts.AlbumsNotInDownload)
	assert.Equal(t, []credits.Album{c.albums[0].Album}, r.NotInDownload)
}

func TestDrawSample_TakesHalfFromEachRoleAndRepeats(t *testing.T) {
	proposed := []credits.Credit{}
	for i := range 40 {
		role := "main"
		if i%4 == 0 {
			role = "featured"
		}
		proposed = append(proposed, credits.Credit{Artist: credits.Artist{ArtistID: 7}, Album: credits.Album{ReleaseID: uint(i)}, Role: role})
	}
	s := credits.DrawSample(proposed, 10)
	featured := slices.DeleteFunc(slices.Clone(s.Credits), func(c credits.SampledCredit) bool { return c.Role == "main" })
	assert.Len(t, s.Credits, 10)
	assert.Len(t, featured, 5)
	assert.Equal(t, s, credits.DrawSample(proposed, 10))
}

func TestCount_TellsUpcomingShowsApart(t *testing.T) {
	show := time.Now()
	r := credits.Report{
		Proposed: []credits.Credit{{Artist: credits.Artist{ArtistID: 1, NextShow: &show}, Role: "main"}, {Artist: credits.Artist{ArtistID: 2}, Role: "main"}},
		Held: []credits.Credit{{Artist: credits.Artist{ArtistID: 1, NextShow: &show}, HeldWord: "with", Reasons: []credits.Reason{credits.UnclearWord}},
			{HeldWord: "with", Reasons: []credits.Reason{credits.Excluded, credits.UnclearWord}}},
	}
	credits.Count(&r)
	assert.Equal(t, 2, r.Counts.Proposed.Credits)
	assert.Equal(t, 1, r.Counts.ProposedUpcoming.Credits)
	assert.Equal(t, 1, r.Counts.Held[credits.UnclearWord])
	assert.Equal(t, 2, r.Counts.HeldAny[credits.UnclearWord])
	assert.Equal(t, 1, r.Counts.HeldUpcoming[credits.UnclearWord])
	assert.Equal(t, map[string]int{"with": 1}, r.Counts.HeldWords[credits.UnclearWord])
}

func TestParseOptions(t *testing.T) {
	opts, err := parseOptions([]string{"--env", "e", "--dump", "d", "--out", "o", "--exclude", "a", "--exclude", "b", "--exclude-releases", "c"})
	require.NoError(t, err)
	assert.Equal(t, options{envFile: "e", dumpDir: "d", outPath: "o", excludePaths: []string{"a", "b"}, excludeReleasePaths: []string{"c"}}, opts)
	for _, args := range [][]string{
		{"--dump", "d", "--out", "o"}, {"--env", "e", "--out", "o"}, {"--env", "e", "--dump", "d"},
		{"--env", "e", "--dump", "d", "--out", "o", "--exclude", ""}, {"--env", "e", "--dump", "d", "--out", "o", "stray", "--exclude", "a"},
	} {
		_, err := parseOptions(args)
		assert.Error(t, err, args)
	}
}

func TestDecideAll_RefusesAReasonOutsideTheList(t *testing.T) {
	all := credits.Reasons
	defer func() { credits.Reasons = all }()
	credits.Reasons = slices.DeleteFunc(slices.Clone(all), func(r credits.Reason) bool { return r == credits.NoID })
	c := newCatalog()
	sun := c.artist(1, "Sun", "sun")
	c.artist(2, "Moon", "")
	c.album(10, []*ourArtist{sun}, "Sun", " & ", "Moon")
	var r credits.Report
	assert.ErrorContains(t, decideAll(&r, c.artists, c.albums, c.theirs, c.excluded), "artist 2 on release 10")
}
