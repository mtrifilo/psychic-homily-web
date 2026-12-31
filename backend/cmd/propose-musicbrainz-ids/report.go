package main

import (
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"psychic-homily-backend/cmd/propose-musicbrainz-ids/proposals"
	"psychic-homily-backend/internal/services/mbtool"
)

const (
	// sampleSeed is fixed so that the same proposals give the same sample.
	sampleSeed = 1
	sampleSize = proposals.SampleSize
	// printedProposals is how many proposals of a tier the summary prints.
	printedProposals = 20
)

// limits are what a reader must know before trusting a tier.
var limits = []string{
	"The origin of a stored link is recorded only when it was accepted from a suggestion. A link that a person or an import copied from a MusicBrainz artist of the same name agrees with that artist by itself, so check tier 1 against something other than MusicBrainz, those with spotify_or_bandcamp_link alone first.",
	"A show in the artist's city can be chance: large cities are the home of many artists and the site of many shows.",
	"Only names equal but for letter case, spacing, '&' and the shape of quotes and hyphens are found.",
}

type (
	report       = proposals.Report
	counts       = proposals.Counts
	tierCount    = proposals.TierCount
	sample       = proposals.Sample
	sampledEntry = proposals.SampledEntry
)

func count(entries []entry) counts {
	c := counts{Artists: len(entries)}
	for tier := tierLink; tier <= tierName; tier++ {
		c.Tiers = append(c.Tiers, tierCount{Tier: tier, For: map[string]int{}, OnlyFor: map[string]int{}, Against: map[string]int{}, NotCounted: map[string]int{}})
	}
	for _, e := range entries {
		switch e.Outcome {
		case outcomeProposed, outcomeNameOnly:
			t := &c.Tiers[e.Tier-tierLink]
			t.Artists++
			if len(e.Proposed.Against) > 0 {
				t.WithAgainst++
			}
			if len(e.SameName) > 0 {
				t.WithRivals++
			}
			inFavour := kinds(e.Proposed.For)
			for _, kind := range inFavour {
				t.For[kind]++
			}
			if len(inFavour) == 1 {
				t.OnlyFor[inFavour[0]]++
			}
			for _, kind := range kinds(e.Proposed.Against) {
				t.Against[kind]++
			}
			for _, kind := range kinds(e.Proposed.NotCounted) {
				t.NotCounted[kind]++
			}
		case outcomeSeveral:
			c.Several++
		case outcomeOtherNameOnly:
			c.OtherNameOnly++
		case outcomeNoMatch:
			c.NoMatch++
		}
	}
	return c
}

// kinds lists the kinds in es, each once.
func kinds(es []evidence) []string {
	set := map[string]bool{}
	for _, e := range es {
		set[e.Kind] = true
	}
	return mbtool.SortedKeys(set)
}

// drawSample takes half of the sample from tier 1 and half from tier 2, so each
// gets an error rate of its own. A tier too small for its half leaves the rest
// to the other. The draw does not depend on the order of the shows.
func drawSample(entries []entry, size int) sample {
	s := sample{Seed: sampleSeed, Entries: []sampledEntry{}}
	random := rand.New(rand.NewPCG(sampleSeed, 0))
	draw := func(tier int) []entry {
		var pool []entry
		for _, e := range entries {
			if e.Tier == tier {
				pool = append(pool, e)
			}
		}
		slices.SortFunc(pool, func(a, b entry) int { return int(a.ArtistID) - int(b.ArtistID) })
		random.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		return pool
	}
	first, second := draw(tierLink), draw(tierFact)
	fromFirst := min(len(first), max(size/2, size-len(second)))
	fromSecond := min(len(second), size-fromFirst)
	for _, e := range slices.Concat(first[:fromFirst], second[:fromSecond]) {
		s.Entries = append(s.Entries, sampledEntry{Entry: e})
	}
	return s
}

func printReport(w io.Writer, r report) {
	c := r.Counts
	mbtool.Say(w, "Artists with an upcoming show and no MusicBrainz id: %d\nUpcoming: %s\n\n", c.Artists, r.Upcoming)
	for i, title := range []string{
		"Tier 1, name and stored web link agree",
		"Tier 2, one artist of the name and an independent fact",
		"Tier 3, name only, not applied",
	} {
		t := c.Tiers[i]
		mbtool.Say(w, "%-58s %5d  (with evidence against: %d, with others of the name: %d)\n", title, t.Artists, t.WithAgainst, t.WithRivals)
		for _, kind := range mbtool.SortedKeys(t.For) {
			mbtool.Say(w, "    for      %-20s %5d  (alone: %d)\n", kind, t.For[kind], t.OnlyFor[kind])
		}
		for _, kind := range mbtool.SortedKeys(t.Against) {
			mbtool.Say(w, "    against  %-20s %5d\n", kind, t.Against[kind])
		}
		for _, kind := range mbtool.SortedKeys(t.NotCounted) {
			mbtool.Say(w, "    unproven %-20s %5d  (not counted)\n", kind, t.NotCounted[kind])
		}
	}
	mbtool.Say(w, "%-58s %5d\n", "Several artists may fit, none chosen", c.Several)
	mbtool.Say(w, "%-58s %5d\n", "Known in MusicBrainz only by another name", c.OtherNameOnly)
	mbtool.Say(w, "%-58s %5d\n", "No artist of the name", c.NoMatch)

	for _, tier := range []int{tierLink, tierFact} {
		mbtool.Say(w, "\nTier %d, the first %d by next show:\n", tier, printedProposals)
		printed := 0
		for _, e := range r.Artists {
			if e.Tier != tier || printed == printedProposals {
				continue
			}
			printed++
			p := e.Proposed
			mbtool.Say(w, "  %s  %s (artist %d) -> %s  %s\n", e.NextShow.Format(time.DateOnly), mbtool.Clean(e.Name), e.ArtistID, p.MBID,
				mbtool.Clean(strings.Join(slices.DeleteFunc([]string{p.Name, p.Place, p.Disambiguation}, func(s string) bool { return s == "" }), " | ")))
			for _, f := range p.For {
				mbtool.Say(w, "      for: %s\n", mbtool.Clean(f.Text))
			}
			for _, f := range p.Against {
				mbtool.Say(w, "      AGAINST: %s\n", mbtool.Clean(f.Text))
			}
			if len(e.SameName) > 0 {
				mbtool.Say(w, "      other artists of the name, not chosen: %d\n", len(e.SameName))
			}
		}
	}
	mbtool.Say(w, "\n")
	for _, limit := range r.Limits {
		mbtool.Say(w, "Limit: %s\n", limit)
	}
	mbtool.Say(w, "\nSample for a check by hand: %d proposals of tiers 1 and 2, seed %d\n", len(r.Sample.Entries), r.Sample.Seed)
}
