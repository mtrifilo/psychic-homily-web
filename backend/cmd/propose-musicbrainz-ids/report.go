package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"psychic-homily-backend/internal/services/mbdump"
)

const (
	// sampleSeed is fixed so that the same proposals give the same sample.
	sampleSeed = 1
	sampleSize = 50
	// printedProposals is how many proposals of a tier the summary prints.
	printedProposals = 20
)

// limits are what a reader must know before trusting a tier.
var limits = []string{
	"The origin of a stored link is recorded only when it was accepted from a suggestion. A link that a person or an import copied from a MusicBrainz artist of the same name agrees with that artist by itself, so check tier 1 against something other than MusicBrainz, those with spotify_or_bandcamp_link alone first.",
	"A show in the artist's city can be chance: large cities are the home of many artists and the site of many shows.",
	"Only names equal but for letter case, spacing, '&' and the shape of quotes and hyphens are found.",
}

type report struct {
	DryRun      bool      `json:"dry_run"`
	GeneratedAt time.Time `json:"generated_at"`
	Database    string    `json:"database"`
	Download    struct {
		Directory  string             `json:"directory"`
		ExportedAt time.Time          `json:"exported_at"`
		Rows       []mbdump.TableRows `json:"rows"`
	} `json:"download"`
	// Upcoming says which artists the report covers, Limits what it cannot know.
	Upcoming string   `json:"upcoming_rule"`
	Limits   []string `json:"limits"`
	Counts   counts   `json:"counts"`
	Sample   sample   `json:"sample"`
	// Artists has one entry per artist, the soonest next show first.
	Artists []entry `json:"artists"`
}

type counts struct {
	Artists       int         `json:"artists"`
	Tiers         []tierCount `json:"tiers"`
	Several       int         `json:"several_candidates"`
	OtherNameOnly int         `json:"other_name_only"`
	NoMatch       int         `json:"no_match"`
}

type tierCount struct {
	Tier        int `json:"tier"`
	Artists     int `json:"artists"`
	WithAgainst int `json:"with_evidence_against"`
	// WithRivals counts those picked from several artists of the name.
	WithRivals int `json:"with_others_of_the_name"`
	// For and Against count the artists with each kind of evidence. OnlyFor
	// counts those for whom it is the only kind in favour.
	For     map[string]int `json:"evidence_for"`
	OnlyFor map[string]int `json:"evidence_for_alone"`
	Against map[string]int `json:"evidence_against"`
	// NotCounted is evidence that agrees and proves nothing.
	NotCounted map[string]int `json:"evidence_not_counted"`
}

// sample is for a check by hand, which fills in each verdict.
type sample struct {
	Seed    uint64         `json:"seed"`
	Entries []sampledEntry `json:"entries"`
}

type sampledEntry struct {
	Verdict string `json:"verdict"`
	entry
}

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
	return sortedKeys(set)
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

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
		s.Entries = append(s.Entries, sampledEntry{entry: e})
	}
	return s
}

func printReport(w io.Writer, r report) {
	c := r.Counts
	say(w, "Artists with an upcoming show and no MusicBrainz id: %d\nUpcoming: %s\n\n", c.Artists, r.Upcoming)
	for i, title := range []string{
		"Tier 1, name and stored web link agree",
		"Tier 2, one artist of the name and an independent fact",
		"Tier 3, name only, not applied",
	} {
		t := c.Tiers[i]
		say(w, "%-58s %5d  (with evidence against: %d, with others of the name: %d)\n", title, t.Artists, t.WithAgainst, t.WithRivals)
		for _, kind := range sortedKeys(t.For) {
			say(w, "    for      %-20s %5d  (alone: %d)\n", kind, t.For[kind], t.OnlyFor[kind])
		}
		for _, kind := range sortedKeys(t.Against) {
			say(w, "    against  %-20s %5d\n", kind, t.Against[kind])
		}
		for _, kind := range sortedKeys(t.NotCounted) {
			say(w, "    unproven %-20s %5d  (not counted)\n", kind, t.NotCounted[kind])
		}
	}
	say(w, "%-58s %5d\n", "Several artists may fit, none chosen", c.Several)
	say(w, "%-58s %5d\n", "Known in MusicBrainz only by another name", c.OtherNameOnly)
	say(w, "%-58s %5d\n", "No artist of the name", c.NoMatch)

	for _, tier := range []int{tierLink, tierFact} {
		say(w, "\nTier %d, the first %d by next show:\n", tier, printedProposals)
		printed := 0
		for _, e := range r.Artists {
			if e.Tier != tier || printed == printedProposals {
				continue
			}
			printed++
			p := e.Proposed
			say(w, "  %s  %s (artist %d) -> %s  %s\n", e.NextShow.Format(time.DateOnly), clean(e.Name), e.ArtistID, p.MBID,
				clean(strings.Join(slices.DeleteFunc([]string{p.Name, p.Place, p.Disambiguation}, func(s string) bool { return s == "" }), " | ")))
			for _, f := range p.For {
				say(w, "      for: %s\n", clean(f.Text))
			}
			for _, f := range p.Against {
				say(w, "      AGAINST: %s\n", clean(f.Text))
			}
			if len(e.SameName) > 0 {
				say(w, "      other artists of the name, not chosen: %d\n", len(e.SameName))
			}
		}
	}
	say(w, "\n")
	for _, limit := range r.Limits {
		say(w, "Limit: %s\n", limit)
	}
	say(w, "\nSample for a check by hand: %d proposals of tiers 1 and 2, seed %d\n", len(r.Sample.Entries), r.Sample.Seed)
}

// checkOutPath refuses, before any work, a path that exists or whose directory
// does not.
func checkOutPath(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s already exists; choose a new path", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
		return fmt.Errorf("the directory of %s does not exist", path)
	}
	return nil
}

// writeReport leaves no file behind when it fails, since a rerun refuses a path
// that exists.
func writeReport(path string, r report) (err error) {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the report: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err = errors.Join(err, f.Close()); err != nil {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	_, err = f.WriteString(escapeInvisible(string(raw)) + "\n")
	return err
}

// escapeInvisible writes the characters of a JSON document that a reader cannot
// see, or that reorder the line, as JSON escapes. The data stays the same.
func escapeInvisible(doc string) string {
	var b strings.Builder
	for _, r := range doc {
		if !unicode.Is(unicode.Cf, r) && (r == '\n' || !unicode.IsControl(r)) {
			b.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\u%04x`, unit)
		}
	}
	return b.String()
}

// clean drops characters that could rewrite or reorder what a person reads.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, s)
}

func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
