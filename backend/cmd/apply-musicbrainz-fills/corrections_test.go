package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

func TestReadCorrections_Refuses(t *testing.T) {
	good := correction{ArtistID: 1, Name: "Sun", Field: "instagram", Before: ptr("https://instagram.com/moon"), After: "https://instagram.com/sun"}
	with := func(change func(*correction)) []correction {
		c := good
		change(&c)
		return []correction{c}
	}
	_, _, err := readCorrections(writeJSON(t, []correction{good}))
	assert.NoError(t, err)

	for want, list := range map[string][]correction{
		"has no corrections":                 {},
		"names no artist":                    with(func(c *correction) { c.Name = "" }),
		"is empty or has space":              with(func(c *correction) { c.After = "" }),
		"write null for an empty one":        with(func(c *correction) { c.Before = ptr("") }),
		"every value stays the same":         with(func(c *correction) { c.Before = &c.After }),
		"is no link field":                   with(func(c *correction) { c.Field = "name" }),
		"a query or a fragment":              with(func(c *correction) { c.After += "?hl=en" }),
		"is the page of nobody":              with(func(c *correction) { c.After = "https://instagram.com/p/abc" }),
		"Instagram":                          with(func(c *correction) { c.After = "https://example.com/sun" }),
		"too long to store":                  with(func(c *correction) { c.Field, c.After = "state", "Ile-de-France" }),
		`does not have "Atlantis"`:           with(func(c *correction) { c.Field, c.After = "country", "Atlantis" }),
		`"Illinois" as IL`:                   with(func(c *correction) { c.Field, c.After = "state", "Illinois" }),
		`"CA" as "Canada"`:                   with(func(c *correction) { c.Field, c.After = "country", "CA" }),
		"it is there twice":                  {good, good},
		`names the artist "Sun", not "Moon"`: {good, {ArtistID: 1, Name: "Moon", Field: "city", After: "Chicago"}},
		"artist 1 would get the same link":   {good, {ArtistID: 2, Name: "Moon", Field: "instagram", After: "https://www.instagram.com/SUN"}},
	} {
		_, _, err := readCorrections(writeJSON(t, list))
		assert.ErrorContains(t, err, want)
	}
}

func (s *ApplySuite) TestCorrections() {
	insta := func(name string) *string { return ptr("https://www.instagram.com/" + name) }
	link := func(name string) func(*catalogm.Artist) {
		return func(a *catalogm.Artist) { a.Social.Instagram = insta(name) }
	}
	place := func(city, state, country *string) func(*catalogm.Artist) {
		return func(a *catalogm.Artist) { a.City, a.State, a.Country = city, state, country }
	}
	both := s.artist("Both", "", func(a *catalogm.Artist) {
		a.Social.Bandcamp, a.Social.Spotify = ptr("https://wrong.bandcamp.com"), ptr("https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA")
		a.BandcampEmbedURL = ptr("https://wrong.bandcamp.com/album/one")
		a.ImageURL, a.ImageSource = ptr("https://i.scdn.co/image/1"), ptr("spotify")
	})
	moved := s.artist("Moved", "", place(ptr("Chicago"), ptr(" "), ptr("United Kingdom")))
	halfChanged := s.artist("Half Changed", "", place(ptr("Tokyo"), nil, ptr("Germany")))
	edited, renamed := s.artist("Edited", "", link("byhand")), s.artist("New Name", "", link("wrong2"))
	taker, holder := s.artist("Taker", "", link("wrong3")), s.artist("Holder", "", func(a *catalogm.Artist) { a.Social.Instagram = ptr("@TAKEN") })
	done := s.artist("Done", "", link("right"))
	wasEmpty := s.artist("Was Empty", "", link("filledsince"))
	cambridge := s.artist("Cambridge", "", place(ptr("Cambridge"), ptr("MA"), ptr("United States")))
	sharer := s.artist("Sharer", "", func(a *catalogm.Artist) {
		a.Social.Spotify = ptr("https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA")
	})
	bystander := s.artist("Bystander", "", link("bystander"))

	entry := func(artist uint, name, field string, before *string, after string) correction {
		return correction{ArtistID: artist, Name: name, Field: field, Before: before, After: after, Part: "fix"}
	}
	list := []correction{
		entry(both, "Both", "bandcamp", ptr("https://wrong.bandcamp.com"), "https://right.bandcamp.com"),
		entry(both, "Both", "spotify", ptr("https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA"), "https://open.spotify.com/artist/BBBBBBBBBBBBBBBBBBBBBB"),
		entry(moved, "Moved", "state", nil, "IL"),
		entry(moved, "Moved", "country", ptr("United Kingdom"), "United States"),
		entry(halfChanged, "Half Changed", "city", ptr("Tokyo"), "New York"),
		entry(halfChanged, "Half Changed", "state", nil, "NY"),
		entry(halfChanged, "Half Changed", "country", ptr("Japan"), "United States"),
		entry(edited, "Edited", "instagram", insta("wrong1"), *insta("right1")),
		entry(renamed, "Old Name", "instagram", insta("wrong2"), *insta("right2")),
		entry(taker, "Taker", "instagram", insta("wrong3"), *insta("taken")),
		entry(done, "Done", "instagram", insta("wrong4"), *insta("right")),
		entry(wasEmpty, "Was Empty", "instagram", nil, *insta("right5")),
		entry(cambridge, "Cambridge", "country", ptr("United States"), "United Kingdom"),
		entry(999999, "Gone", "instagram", insta("wrong6"), *insta("right6")),
	}
	before := s.all()
	opts := options{correctionsPath: writeJSON(s.T(), list)}
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "correct3-skip8-"), digest)
	for _, want := range []string{
		"our artists: corrections (DRY RUN)", "14 entries, 11 changes with each place as one\n      14  \"fix\"\n", fmt.Sprintf("read the whole below: artists %d, %d\n", moved, cambridge), "To replace: 3 values of 2 artists\n",
		`"Both", bandcamp: "https://wrong.bandcamp.com" -> "https://right.bandcamp.com"`,
		`"Moved", place: "Chicago, United Kingdom" -> "Chicago, IL, United States", metro "" -> "16980"`,
		fmt.Sprintf("(the old link is also at [%d])", sharer), skipOldState + ": 1\n",
		skipNotJudged + ": 3\n", `"Half Changed", place ("Tokyo, Germany")`, `"Edited", instagram ("https://www.instagram.com/byhand")`, `"Was Empty", instagram`,
		skipRenamed + ": 1\n", skipGone + ": 1\n", skipSaved + ": 1\n",
		skipInUse + ": 1\n", fmt.Sprintf(`"Taker", instagram ("https://www.instagram.com/taken": artist %d, "Holder")`, holder),
		"keep an album player, which the page goes on showing: 1\n", `"Both", "https://wrong.bandcamp.com/album/one"`, "keep a photo from Spotify: 1\n",
	} {
		s.Contains(out, want)
	}
	s.NotContains(out, "cleared with its button")
	s.Equal(before, s.all())

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().NoError(err)
	a := s.get(both)
	s.Equal([]string{"https://right.bandcamp.com", "https://open.spotify.com/artist/BBBBBBBBBBBBBBBBBBBBBB"}, []string{*a.Social.Bandcamp, *a.Social.Spotify})
	s.Equal("https://wrong.bandcamp.com/album/one", *a.BandcampEmbedURL)
	s.WithinDuration(time.Now(), a.UpdatedAt, time.Minute)
	a = s.get(moved)
	s.Equal([]string{"Chicago", "IL", "United States", "16980"}, []string{*a.City, *a.State, *a.Country, *a.Metro})
	after := s.all()
	for _, id := range []uint{halfChanged, edited, renamed, taker, holder, done, wasEmpty, bystander, cambridge, sharer} {
		s.Equal(before[id], after[id])
	}
	_, again := s.dryRun(options{correctionsPath: opts.correctionsPath})
	s.True(strings.HasPrefix(again, "correct0-skip11-"), again)

	// The old link may since have gone to the artist it belongs to.
	owner := s.artist("Owner", "", func(a *catalogm.Artist) { a.Social.Bandcamp = ptr("https://wrong.bandcamp.com") })
	undo := options{undoPath: opts.RecordPath}
	out, digest = s.dryRun(undo)
	s.True(strings.HasPrefix(digest, "undo2-skip1-"), digest)
	s.Contains(out, fmt.Sprintf(`"Both", bandcamp ("https://wrong.bandcamp.com": artist %d, "Owner")`, owner))
	s.Contains(out, `"Moved", place: "Chicago, IL, United States" -> "Chicago, United Kingdom"`)
	s.Contains(out, "artists that get a place: 1, of them in a US metro, so on its scene page: 0\n")
	s.Require().NoError(s.db.Exec("DELETE FROM artists WHERE id = ?", owner).Error)
	_, digest = s.dryRun(undo)
	_, err = s.run(s.confirmed(undo, digest))
	s.Require().NoError(err)
	s.Equal(before, s.all(), "every value is as it was stored")
}

func (s *ApplySuite) TestCorrections_OnlyTheExactValue() {
	var list []correction
	for name, stored := range map[string]string{"Slash": "https://sun.example/a/", "Case": "https://sun.example/A", "Space": "https://sun.example/a "} {
		id := s.artist(name, "", func(a *catalogm.Artist) { a.Social.Website = &stored })
		list = append(list, correction{ArtistID: id, Name: name, Field: "website", Before: ptr("https://sun.example/a"), After: "https://" + strings.ToLower(name) + ".example"})
	}
	out, digest := s.dryRun(options{correctionsPath: writeJSON(s.T(), list)})
	s.True(strings.HasPrefix(digest, "correct0-skip3-"), digest)
	s.Contains(out, skipNotJudged+": 3\n")
}

func (s *ApplySuite) TestCorrections_AStateThatStays() {
	durham := s.artist("Durham", "", func(a *catalogm.Artist) {
		a.City, a.State, a.Country = ptr("Durham"), ptr("NC"), ptr("United Kingdom")
	})
	country := correction{ArtistID: durham, Name: "Durham", Field: "country", Before: ptr("United Kingdom"), After: "United States"}
	state := correction{ArtistID: durham, Name: "Durham", Field: "state", Before: ptr("NC"), After: "NC"}
	out, _ := s.dryRun(options{correctionsPath: writeJSON(s.T(), []correction{country})})
	s.Contains(out, skipOldState+": 1\n")

	opts := options{correctionsPath: writeJSON(s.T(), []correction{country, state})}
	_, digest := s.dryRun(opts)
	_, err := s.run(s.confirmed(opts, digest))
	s.Require().NoError(err)
	a := s.get(durham)
	s.Equal([]string{"Durham", "NC", "United States"}, []string{*a.City, *a.State, *a.Country})
	s.NotNil(a.Metro)

	out, _ = s.dryRun(options{correctionsPath: writeJSON(s.T(), []correction{
		{ArtistID: durham, Name: "Durham", Field: "city", Before: ptr("Durham"), After: "Raleigh"},
		{ArtistID: durham, Name: "Durham", Field: "country", Before: ptr("United States"), After: "United States"},
	})})
	s.Contains(out, `"Durham, NC, United States" -> "Raleigh, NC, United States"`, "the country stays, and the state with it")
}

// One run takes the link from the artist that has it wrongly, the next gives it on.
func (s *ApplySuite) TestCorrections_ALinkThatMovesOn() {
	link := func(name string) string { return "https://www.instagram.com/" + name }
	insta := func(stored string) func(*catalogm.Artist) {
		return func(a *catalogm.Artist) { a.Social.Instagram = &stored }
	}
	wrong, right := s.artist("Wrong", "", insta("@x")), s.artist("Right", "", insta(link("w")))
	opts := options{correctionsPath: writeJSON(s.T(), []correction{
		{ArtistID: wrong, Name: "Wrong", Field: "instagram", Before: ptr("@x"), After: link("y")},
		{ArtistID: right, Name: "Right", Field: "instagram", Before: ptr(link("w")), After: link("x")},
	})}
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "correct1-skip1-"), digest)
	s.Contains(out, fmt.Sprintf(`artist %d, "Wrong"; this plan takes it from there, so run the list again afterwards`, wrong))
	_, err := s.run(s.confirmed(opts, digest))
	s.Require().NoError(err)
	_, digest = s.dryRun(opts)
	_, err = s.run(s.confirmed(opts, digest))
	s.Require().NoError(err)
	s.Equal([]string{link("y"), link("x")}, []string{*s.get(wrong).Social.Instagram, *s.get(right).Social.Instagram})

	out, digest = s.dryRun(options{correctionsPath: writeJSON(s.T(), []correction{
		{ArtistID: wrong, Name: "Wrong", Field: "instagram", Before: ptr(link("y")), After: link("x")},
		{ArtistID: right, Name: "Right", Field: "instagram", Before: ptr(link("x")), After: link("y")},
	})})
	s.True(strings.HasPrefix(digest, "correct0-skip2-"), digest)
	s.NotContains(out, "run the list again", "a swap is refused in every run")
}

// What keeps a report from ever replacing a value, whatever the plan says.
func (s *ApplySuite) TestASaveNeverWritesOverAValue() {
	sun := s.artist("Sun", "", func(a *catalogm.Artist) { a.Social.Website = ptr("https://sun.example") })
	c := change{ArtistID: sun, Field: "website", Before: values{"website": ptr("https://sun.example")}, After: values{"website": ptr("https://moon.example")}}
	s.Require().ErrorContains(plan{Kind: mbtool.KindSave, Changes: []change{c}}.Write(s.db), "a save fills only what is empty")
	s.Equal("https://sun.example", *s.get(sun).Social.Website)
	s.Require().NoError(plan{Kind: mbtool.KindCorrect, Changes: []change{c}}.Write(s.db))
	s.Equal("https://moon.example", *s.get(sun).Social.Website)
}
