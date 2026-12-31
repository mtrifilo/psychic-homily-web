package main

import (
	"io"
	"slices"
	"strings"
	"time"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/mbtool"
)

const (
	// sampleSeed is fixed so that the same proposals give the same sample.
	sampleSeed = 1
	sampleSize = 50
	// printedProposals is how many artists the summary prints.
	printedProposals = 20
)

// rules are what a reader must know before trusting a proposal.
var rules = []string{
	"Every proposal is as right as the stored MusicBrainz id. An artist whose links or country contradict MusicBrainz gets none.",
	"No link was opened: a site may be gone, or a page may have changed hands since MusicBrainz recorded it.",
	"Where MusicBrainz has several current links for one field, none is proposed, also when only one of them can be read. The artist links job took the first in the order of the live service, which the download does not hold.",
	"other_kind: MusicBrainz has a link to the platform, but its kind does not say that it is the artist's own page, or it is a YouTube Music channel. The artist links job took a Spotify or Bandcamp link of any kind.",
	"shared: MusicBrainz has the same address at another of its artists as well, so it may be the page of a label, a side project or a namesake. Other spellings of one address are not noticed.",
	"A website keeps the http or https that MusicBrainz has, and https where it has both. The artist links job stored https for every site.",
	"The city is where the artist began, or else the city of its area, as in the artist location job. began_elsewhere marks a city where the artist began and that lies apart from its area. For a person that is where they were born: birthplace marks a place that MusicBrainz has for no other reason.",
	"unread_area: the area is no city, US state or country. It is a municipality, a district, a county, an island, a region outside the US (which is how MusicBrainz has Tokyo and Berlin), or Washington, D.C. The location job would store its state or country alone. Here nothing is proposed, since more is known.",
	"not_compared: we have a link or a country, and MusicBrainz too, but one of the two could not be read, or their forms do not show whether they are the same, such as a YouTube handle and a channel id. The id is less certain.",
}

var linkFields = append([]string{website}, platformFields...)

// linkStatuses and placeStatuses are in the order of the printed columns.
var (
	linkStatuses  = []fills.Status{fills.Proposed, fills.Several, fills.EndedOnly, fills.Invalid, fills.OtherKind, fills.Shared, fills.InUse, fills.Contradicted, fills.None}
	placeStatuses = []fills.Status{fills.Proposed, fills.Several, fills.Invalid, fills.UnreadArea, fills.None, fills.Contradicted, fills.PartlySet, fills.Set}
)

func count(entries []fills.Entry, leftOut []fills.LeftOut) fills.Counts {
	newGroup := func() fills.Group {
		g := fills.Group{ByKind: map[string]int{}, NotCompared: map[string]int{}, Links: map[string]map[fills.Status]int{}, Places: map[fills.Status]int{}}
		for _, field := range linkFields {
			g.Links[field] = map[fills.Status]int{}
		}
		return g
	}
	c := fills.Counts{WithUpcomingShow: newGroup(), Others: newGroup(), LeftOut: map[string]int{fills.SharedID: 0, fills.UnknownID: 0, fills.MergedID: 0}, LeftOutUpcoming: map[string]int{}}
	for _, l := range leftOut {
		c.LeftOut[l.Reason]++
		if l.NextShow != nil {
			c.LeftOutUpcoming[l.Reason]++
		}
	}
	for _, e := range entries {
		g := &c.Others
		if e.NextShow != nil {
			g = &c.WithUpcomingShow
		}
		g.Artists++
		if e.HasProposal() {
			g.WithProposal++
		}
		if e.MusicBrainz.NameDiffers {
			g.NameDiffers++
		}
		if len(e.Contradictions) > 0 {
			g.Contradicted++
		}
		for _, contradiction := range e.Contradictions {
			g.ByKind[contradiction.Kind]++
		}
		for _, field := range e.NotCompared {
			g.NotCompared[field]++
		}
		for _, l := range e.Links {
			g.Links[l.Field][l.Status]++
		}
		g.Places[e.Place.Status]++
		if e.OurPlace == "" {
			g.PlacesEmpty++
		}
		if e.Place.Status != fills.Proposed {
			continue
		}
		switch {
		case e.Place.City != "":
			g.PlaceCities++
		case e.Place.State != "":
			g.PlaceStateOnly++
		default:
			g.PlaceCountryOnly++
		}
		if e.Place.BeganElsewhere {
			g.PlaceBeganElsewhere++
		}
		if e.Place.Birthplace {
			g.PlaceBirthplaces++
		}
	}
	return c
}

// drawSample takes half of the sample from the artists with an upcoming show and
// half from the others.
func drawSample(entries []fills.Entry, size int) fills.Sample {
	proposed := func(upcoming bool) []fills.Entry {
		return slices.DeleteFunc(slices.Clone(entries), func(e fills.Entry) bool {
			return !e.HasProposal() || (e.NextShow != nil) != upcoming
		})
	}
	s := fills.Sample{Seed: sampleSeed, Entries: []fills.SampledEntry{}}
	for _, e := range mbtool.DrawSample(proposed(true), proposed(false), func(e fills.Entry) uint { return e.ArtistID }, sampleSeed, size) {
		s.Entries = append(s.Entries, fills.SampledEntry{Entry: e})
	}
	return s
}

func printReport(w io.Writer, r fills.Report) {
	printGroup(w, "Artists with an upcoming show", r.Counts.WithUpcomingShow)
	printGroup(w, "Artists without an upcoming show", r.Counts.Others)
	mbtool.Say(w, "Artists with an id that were left out:\n")
	for _, reason := range mbtool.SortedKeys(r.Counts.LeftOut) {
		mbtool.Say(w, "  %-24s %6d, with an upcoming show %d\n", reason, r.Counts.LeftOut[reason], r.Counts.LeftOutUpcoming[reason])
	}
	mbtool.Say(w, "\nUpcoming: %s\n", r.Upcoming)

	mbtool.Say(w, "\nThe first %d artists with a proposal:\n", printedProposals)
	printed := 0
	for _, e := range r.Artists {
		if printed == printedProposals {
			break
		}
		if !e.HasProposal() {
			continue
		}
		printed++
		next := "no show"
		if e.NextShow != nil {
			next = e.NextShow.Format(time.DateOnly)
		}
		mbtool.Say(w, "  %s  %s (artist %d) = %s  %s\n", next, mbtool.Clean(e.Name), e.ArtistID, e.MusicBrainz.ID,
			mbtool.Clean(strings.Join(slices.DeleteFunc([]string{e.MusicBrainz.Name, e.MusicBrainz.Place, e.MusicBrainz.Disambiguation}, func(s string) bool { return s == "" }), " | ")))
		for _, l := range e.Links {
			if l.Status == fills.Proposed {
				mbtool.Say(w, "      %-10s %s\n", l.Field, mbtool.Clean(l.Value))
			}
		}
		if e.Place.Status == fills.Proposed {
			place := mbtool.Clean(mbtool.Place{City: e.Place.City, State: e.Place.State, Country: e.Place.Country}.String())
			if e.Place.Birthplace {
				place += " (birthplace)"
			}
			mbtool.Say(w, "      %-10s %s\n", "place", place)
		}
	}
	mbtool.Say(w, "\n")
	for _, rule := range r.Rules {
		mbtool.Say(w, "Note: %s\n", rule)
	}
	mbtool.Say(w, "Note: a copy of the download that lacks rows can make one of two links look like the only one. Rows read:")
	for _, t := range r.Download.Rows {
		mbtool.Say(w, " %s %d", t.Table, t.Rows)
	}
	mbtool.Say(w, "\n")
	mbtool.Say(w, "\nSample for a check by hand: %d artists with a proposal, seed %d\n", len(r.Sample.Entries), r.Sample.Seed)
}

func printGroup(w io.Writer, title string, g fills.Group) {
	mbtool.Say(w, "%s: %d, with a proposal: %d, with another name in MusicBrainz: %d\n", title, g.Artists, g.WithProposal, g.NameDiffers)
	mbtool.Say(w, "  contradicted, nothing proposed: %d", g.Contradicted)
	for _, kind := range mbtool.SortedKeys(g.ByKind) {
		mbtool.Say(w, "  %s %d", kind, g.ByKind[kind])
	}
	mbtool.Say(w, "\n  not compared:")
	for _, kind := range mbtool.SortedKeys(g.NotCompared) {
		mbtool.Say(w, "  %s %d", kind, g.NotCompared[kind])
	}
	mbtool.Say(w, "\n  %-11s %7s", "link", "empty")
	for _, status := range linkStatuses {
		mbtool.Say(w, " %12s", status)
	}
	mbtool.Say(w, "\n")
	for _, field := range linkFields {
		empty := 0
		for _, n := range g.Links[field] {
			empty += n
		}
		mbtool.Say(w, "  %-11s %7d", field, empty)
		for _, status := range linkStatuses {
			mbtool.Say(w, " %12d", g.Links[field][status])
		}
		mbtool.Say(w, "\n")
	}
	mbtool.Say(w, "  artists without any place: %d\n  place:", g.PlacesEmpty)
	for _, status := range placeStatuses {
		mbtool.Say(w, "  %s %d", status, g.Places[status])
	}
	mbtool.Say(w, "\n  proposed places: %d with a city (%d began apart from their area), %d with a state only, %d with a country only; %d are only the birthplace of a person\n\n",
		g.PlaceCities, g.PlaceBeganElsewhere, g.PlaceStateOnly, g.PlaceCountryOnly, g.PlaceBirthplaces)
}
