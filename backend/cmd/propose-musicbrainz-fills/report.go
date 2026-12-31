package main

import (
	"io"
	"math/rand/v2"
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
	"Where MusicBrainz has several current links for one field, none is proposed. The artist links job took the first in the order of the live service, which the download does not hold.",
	"A website keeps the http or https that MusicBrainz has. The artist links job stored https for every site.",
	"The city is where the artist began, or else the city of its area, as in the artist location job. began_elsewhere marks those where the two are different cities.",
	"An area that is a municipality, a district, a county or an island gives no place, as the location job does not read those. Neither does Washington, D.C., which MusicBrainz has as a subdivision.",
}

var linkFields = append([]string{website}, platformFields...)

// linkStatuses and placeStatuses are in the order of the printed columns.
var (
	linkStatuses  = []fills.Status{fills.Proposed, fills.Several, fills.EndedOnly, fills.Invalid, fills.InUse, fills.Contradicted, fills.None}
	placeStatuses = []fills.Status{fills.Proposed, fills.Several, fills.Invalid, fills.None, fills.Contradicted, fills.PartlySet, fills.Set}
)

func count(entries []fills.Entry, leftOut []fills.LeftOut) fills.Counts {
	newGroup := func() fills.Group {
		g := fills.Group{ByKind: map[string]int{}, Links: map[string]map[fills.Status]int{}, Places: map[fills.Status]int{}}
		for _, field := range linkFields {
			g.Links[field] = map[fills.Status]int{}
		}
		return g
	}
	c := fills.Counts{WithUpcomingShow: newGroup(), Others: newGroup(), LeftOut: map[string]int{fills.SharedID: 0, fills.UnknownID: 0, fills.MergedID: 0}}
	for _, l := range leftOut {
		c.LeftOut[l.Reason]++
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
		for _, l := range e.Links {
			g.Links[l.Field][l.Status]++
		}
		g.Places[e.Place.Status]++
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
	}
	return c
}

// drawSample takes half of the sample from the artists with an upcoming show and
// half from the others, so each gets an error rate of its own. A group too small
// for its half leaves the rest to the other. The draw does not depend on the
// order of the shows.
func drawSample(entries []fills.Entry, size int) fills.Sample {
	s := fills.Sample{Seed: sampleSeed, Entries: []fills.SampledEntry{}}
	random := rand.New(rand.NewPCG(sampleSeed, 0))
	draw := func(upcoming bool) []fills.Entry {
		var pool []fills.Entry
		for _, e := range entries {
			if e.HasProposal() && (e.NextShow != nil) == upcoming {
				pool = append(pool, e)
			}
		}
		slices.SortFunc(pool, func(a, b fills.Entry) int { return int(a.ArtistID) - int(b.ArtistID) })
		random.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		return pool
	}
	first, second := draw(true), draw(false)
	fromFirst := min(len(first), max(size/2, size-len(second)))
	fromSecond := min(len(second), size-fromFirst)
	for _, e := range slices.Concat(first[:fromFirst], second[:fromSecond]) {
		s.Entries = append(s.Entries, fills.SampledEntry{Entry: e})
	}
	return s
}

func printReport(w io.Writer, r fills.Report) {
	for _, group := range []struct {
		title string
		fills.Group
	}{{"Artists with an upcoming show", r.Counts.WithUpcomingShow}, {"Artists without an upcoming show", r.Counts.Others}} {
		printGroup(w, group.title, group.Group)
	}
	mbtool.Say(w, "Artists with an id that were left out:\n")
	for _, reason := range mbtool.SortedKeys(r.Counts.LeftOut) {
		mbtool.Say(w, "  %-24s %6d\n", reason, r.Counts.LeftOut[reason])
	}
	mbtool.Say(w, "\nUpcoming: %s\n", r.Upcoming)

	mbtool.Say(w, "\nThe first %d artists with a proposal:\n", printedProposals)
	printed := 0
	for _, e := range r.Artists {
		if !e.HasProposal() || printed == printedProposals {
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
			mbtool.Say(w, "      %-10s %s\n", "place", mbtool.Clean(mbtool.Place{City: e.Place.City, State: e.Place.State, Country: e.Place.Country}.String()))
		}
	}
	mbtool.Say(w, "\n")
	for _, rule := range r.Rules {
		mbtool.Say(w, "Note: %s\n", rule)
	}
	mbtool.Say(w, "\nSample for a check by hand: %d artists with a proposal, seed %d\n", len(r.Sample.Entries), r.Sample.Seed)
}

func printGroup(w io.Writer, title string, g fills.Group) {
	mbtool.Say(w, "%s: %d, with a proposal: %d, with another name in MusicBrainz: %d\n", title, g.Artists, g.WithProposal, g.NameDiffers)
	mbtool.Say(w, "  contradicted, nothing proposed: %d", g.Contradicted)
	for _, kind := range mbtool.SortedKeys(g.ByKind) {
		mbtool.Say(w, "  %s %d", kind, g.ByKind[kind])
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
	mbtool.Say(w, "  place:")
	for _, status := range placeStatuses {
		mbtool.Say(w, "  %s %d", status, g.Places[status])
	}
	mbtool.Say(w, "\n  proposed places: %d with a city (%d began in another city than their area), %d with a state only, %d with a country only\n\n",
		g.PlaceCities, g.PlaceBeganElsewhere, g.PlaceStateOnly, g.PlaceCountryOnly)
}
