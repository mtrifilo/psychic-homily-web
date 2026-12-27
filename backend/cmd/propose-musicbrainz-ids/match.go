package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"psychic-homily-backend/internal/services/mbdump"
)

// Outcomes of an artist without a proposal. One with a proposal has a tier.
const (
	outcomeProposed      = "proposed"
	outcomeSeveral       = "several_candidates"
	outcomeOtherNameOnly = "other_name_only"
	outcomeNoMatch       = "no_match"
)

const (
	tierNone = 0
	// tierLink: the name and a stored web link agree, and with one artist only.
	tierLink = 1
	// tierFact: one artist has the name, and an independent fact agrees.
	tierFact = 2
	// tierName: one artist has the name, and nothing else is known to agree.
	tierName = 3
)

// Kinds of evidence. Every kind under "for" is a fact independent of the name.
const (
	forLink         = "web_link"
	forStoredPlace  = "stored_place"
	forShowsAtHome  = "show_in_home_city"
	forSharedBill   = "shared_bill"
	forSharedLabel  = "shared_label"
	againstLink     = "other_account"
	againstPlace    = "other_place"
	againstEnded    = "ended"
	againstIDInUse  = "id_already_ours"
	againstProposed = "id_proposed_twice"
)

type evidence struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// candidate is one MusicBrainz artist weighed against one of ours.
type candidate struct {
	MBID           string     `json:"musicbrainz_id"`
	Name           string     `json:"name"`
	Place          string     `json:"place"`
	Disambiguation string     `json:"disambiguation"`
	For            []evidence `json:"evidence_for"`
	Against        []evidence `json:"evidence_against"`
	// NotCounted holds what agrees only because our value came from a
	// MusicBrainz artist of the same name in the first place.
	NotCounted []evidence `json:"evidence_not_counted"`
	Links      []string   `json:"links"`
}

// has reports whether evidence of kind speaks for c.
func (c candidate) has(kind string) bool {
	return slices.ContainsFunc(c.For, func(e evidence) bool { return e.Kind == kind })
}

// entry is what the report says about one of our artists.
type entry struct {
	ArtistID uint      `json:"artist_id"`
	Name     string    `json:"name"`
	NextShow time.Time `json:"next_show"`
	Outcome  string    `json:"outcome"`
	Tier     int       `json:"tier,omitempty"`
	Status   string    `json:"status"`
	// Proposed is set only when Outcome is outcomeProposed.
	Proposed *candidate `json:"proposed"`
	// SameName holds the artists of the same name that are not proposed.
	SameName []candidate `json:"same_name_not_chosen"`
	// OtherName holds artists that have the name only as another name.
	OtherName []candidate `json:"known_by_another_name"`
}

// plainPunctuation writes the typographic marks MusicBrainz prefers as the ones
// on a keyboard.
var plainPunctuation = strings.NewReplacer(
	"\u2010", "-", "\u2011", "-", "\u2012", "-", "\u2013", "-", "\u2014", "-", "\u2015", "-", "\u2212", "-",
	"\u2018", "'", "\u2019", "'", "\u02bc", "'", "\u201c", `"`, "\u201d", `"`)

// nameKey is the form names are compared in: letter case, the shape of an
// quote or a hyphen, "&" for "and", and spacing do not matter. Accents and all
// other punctuation do.
func nameKey(name string) string {
	s := plainPunctuation.Replace(strings.ToLower(norm.NFKC.String(name)))
	return strings.Join(strings.Fields(strings.ReplaceAll(s, " & ", " and ")), " ")
}

// weigh gives what our data says for and against n being artist a.
func weigh(a *ourArtist, n *mbdump.Namesake, idsInUse map[string]heldID) candidate {
	c := candidate{MBID: n.MBID, Name: n.Name, Place: describePlaces(n.Places), Disambiguation: n.Disambiguation,
		For: []evidence{}, Against: []evidence{}, NotCounted: []evidence{}, Links: []string{}}
	support := func(circular bool, kind, format string, args ...any) {
		e := evidence{Kind: kind, Text: fmt.Sprintf(format, args...)}
		if circular {
			e.Text += " (our value came from MusicBrainz)"
			c.NotCounted = append(c.NotCounted, e)
			return
		}
		c.For = append(c.For, e)
	}
	contradict := func(kind, format string, args ...any) {
		c.Against = append(c.Against, evidence{Kind: kind, Text: fmt.Sprintf(format, args...)})
	}

	// theirs holds MusicBrainz's current links by platform.
	theirs := map[string][]string{}
	known := map[account]bool{}
	for _, u := range n.URLs {
		c.Links = append(c.Links, u.URL)
		if acc, ok := accountOf(u.URL); ok {
			known[acc] = true
			if !u.Ended && acc.platform != "" {
				theirs[acc.platform] = append(theirs[acc.platform], u.URL)
			}
		}
	}
	agrees := map[string]bool{}
	ours := map[string]string{}
	for _, link := range a.Links {
		acc, ok := accountOf(link.URL)
		if !ok {
			continue
		}
		if known[acc] {
			agrees[acc.platform] = true
			support(link.FromMusicBrainz, forLink, "MusicBrainz has our stored link %s", link.URL)
		} else if acc.platform != "" {
			ours[acc.platform] = link.URL
		}
	}
	for _, platform := range sortedKeys(ours) {
		if len(theirs[platform]) > 0 && !agrees[platform] {
			contradict(againstLink, "%s differs: we have %s, MusicBrainz has %s", platform, ours[platform], strings.Join(theirs[platform], " and "))
		}
	}

	switch compareHome(a.Home, n.Places) {
	case sameCity:
		support(a.HomeFromMusicBrainz, forStoredPlace, "our stored place %s is the artist's city in MusicBrainz", a.Home)
	case sameState:
		support(a.HomeFromMusicBrainz, forStoredPlace, "our stored place %s is in the artist's state in MusicBrainz", a.Home)
	case placeDiffers:
		contradict(againstPlace, "our stored place is %s, MusicBrainz has %s", a.Home, c.Place)
	}
	// Artists tour, so a show elsewhere is no evidence against, and one merely
	// in the home state is too common to count.
	var atHome []string
	for _, p := range a.ShowPlaces {
		if compareHome(p, n.Places) == sameCity {
			atHome = append(atHome, p.String())
		}
	}
	if len(atHome) > 0 {
		support(false, forShowsAtHome, "plays a show in the artist's city in MusicBrainz: %s", strings.Join(atHome, "; "))
	}

	for _, peer := range n.Peers {
		if bill, ok := a.Bills[peer.MBID]; ok {
			support(false, forSharedBill, "shares a bill on %s with %s (our artist %d), linked to the artist in MusicBrainz: %s",
				bill.Date.UTC().Format(time.DateOnly), bill.PeerName, bill.PeerID, peer.Relation)
		}
	}
	theirLabels := map[string]bool{}
	for _, label := range n.Labels {
		theirLabels[nameKey(label)] = true
	}
	for _, label := range a.Labels {
		// A label named after the artist says no more than the name does, and
		// MusicBrainz writes "[no label]" for a release without one.
		if key := nameKey(label.Name); key != nameKey(a.Name) && !strings.HasPrefix(key, "[") && theirLabels[key] {
			support(label.FromMusicBrainz, forSharedLabel, "the label %s is on the artist here and on a release in MusicBrainz", label.Name)
		}
	}

	if n.Ended {
		year := ""
		if n.EndYear != 0 {
			year = fmt.Sprintf(" in %d", n.EndYear)
		}
		contradict(againstEnded, "MusicBrainz says the artist ended%s", year)
	}
	for _, id := range append([]string{n.MBID}, n.MergedIDs...) {
		if held, ok := idsInUse[id]; ok {
			contradict(againstIDInUse, "our artist %d, %s, already has this id", held.ArtistID, held.Name)
		}
	}
	return c
}

// decide weighs every candidate for one artist and gives its entry. An artist
// that several MusicBrainz artists fit gets no proposal, whatever the evidence
// for one of them, unless a stored web link names exactly one. A link that names
// an artist known by the name only as another name speaks against the one whose
// own name it is, so then nobody is proposed either.
func decide(a *ourArtist, found *mbdump.Namesakes, idsInUse map[string]heldID) entry {
	e := entry{ArtistID: a.ID, Name: a.Name, NextShow: a.NextShow.UTC(), SameName: []candidate{}, OtherName: []candidate{}}
	key := nameKey(a.Name)
	for _, n := range found.ByName[key] {
		e.SameName = append(e.SameName, weigh(a, n, idsInUse))
	}
	for _, n := range found.ByOtherName[key] {
		e.OtherName = append(e.OtherName, weigh(a, n, idsInUse))
	}

	var linked []int
	for i, c := range e.SameName {
		if c.has(forLink) {
			linked = append(linked, i)
		}
	}
	linkElsewhere := slices.ContainsFunc(e.OtherName, func(c candidate) bool { return c.has(forLink) })
	propose := func(i, tier int, status string) {
		proposed := e.SameName[i]
		e.Outcome, e.Tier, e.Status, e.Proposed = outcomeProposed, tier, status, &proposed
		e.SameName = slices.Delete(e.SameName, i, i+1)
	}
	switch {
	case linkElsewhere && len(e.SameName) > 0:
		e.Outcome, e.Status = outcomeSeveral, "not applied: a stored web link names an artist known by another name"
	case len(linked) == 1:
		propose(linked[0], tierLink, "proposed: name and stored web link agree")
	case len(e.SameName) == 1 && len(e.SameName[0].For) > 0:
		propose(0, tierFact, "proposed: one artist of the name, and an independent fact agrees")
	case len(e.SameName) == 1:
		propose(0, tierName, "not applied: only the name agrees")
	case len(e.SameName) > 1:
		e.Outcome, e.Status = outcomeSeveral, "not applied: several artists may fit, none chosen"
	case len(e.OtherName) > 0:
		e.Outcome, e.Status = outcomeOtherNameOnly, "not applied: known in MusicBrainz only by another name"
	default:
		e.Outcome, e.Status = outcomeNoMatch, "no artist of the name; it may be no artist's name, such as an event title"
	}
	return e
}

// decideAll gives one entry per artist, in the order given, and marks every id
// proposed for more than one of them.
func decideAll(ours *snapshot, found *mbdump.Namesakes) []entry {
	entries := make([]entry, 0, len(ours.Artists))
	proposedFor := map[string][]int{}
	for i, a := range ours.Artists {
		e := decide(a, found, ours.IDsInUse)
		if e.Proposed != nil {
			proposedFor[e.Proposed.MBID] = append(proposedFor[e.Proposed.MBID], i)
		}
		entries = append(entries, e)
	}
	for _, same := range proposedFor {
		for _, i := range same {
			for _, j := range same {
				if i != j {
					entries[i].Proposed.Against = append(entries[i].Proposed.Against, evidence{Kind: againstProposed,
						Text: fmt.Sprintf("the same id is proposed for our artist %d, %s", entries[j].ArtistID, entries[j].Name)})
				}
			}
		}
	}
	return entries
}
