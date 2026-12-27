package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"psychic-homily-backend/internal/services/mbdump"
)

// Outcomes. Tiers 1 and 2 are proposed, tier 3 is name only, the rest have no tier.
const (
	outcomeProposed      = "proposed"
	outcomeNameOnly      = "name_only"
	outcomeSeveral       = "several_candidates"
	outcomeOtherNameOnly = "other_name_only"
	outcomeNoMatch       = "no_match"
)

const (
	// tierLink: the name and a stored web link agree, and with one artist only.
	tierLink = 1
	// tierFact: one artist has the name, and an independent fact agrees.
	tierFact = 2
	// tierName: one artist has the name, and nothing else is known to agree.
	tierName = 3
)

// Kinds of evidence. A stored link is as independent as its origin, which is
// recorded only for an accepted suggestion. Spotify and Bandcamp links have a
// kind of their own because our searches of MusicBrainz by name save those.
const (
	forLink         = "web_link"
	forStreaming    = "spotify_or_bandcamp_link"
	forStoredPlace  = "stored_place"
	forShowsAtHome  = "show_in_home_city"
	forSharedBill   = "shared_bill"
	forSharedLabel  = "shared_label"
	againstLink     = "other_account"
	againstPlace    = "other_place"
	againstCity     = "other_city"
	againstOther    = "facts_fit_another"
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
	// NotCounted holds what agrees and proves nothing: our value may have come
	// from a MusicBrainz artist of the same name, or several labels share a name.
	NotCounted []evidence `json:"evidence_not_counted"`
	Links      []string   `json:"links"`
}

func (c candidate) hasLink() bool {
	return slices.ContainsFunc(c.For, func(e evidence) bool { return e.Kind == forLink || e.Kind == forStreaming })
}

// entry is what the report says about one of our artists.
type entry struct {
	ArtistID uint      `json:"artist_id"`
	Name     string    `json:"name"`
	NextShow time.Time `json:"next_show"`
	Outcome  string    `json:"outcome"`
	Tier     int       `json:"tier,omitempty"`
	Status   string    `json:"status"`
	// Proposed is set in tier 3 too, where it is not to be applied: go by Tier.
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

// nameKey is the form names are compared in: letter case, the shape of a
// quote or a hyphen, "&" for "and", spacing and invisible characters do not
// matter. Accents and all other punctuation do.
func nameKey(name string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || (unicode.IsControl(r) && !unicode.IsSpace(r)) {
			return -1
		}
		return r
	}, norm.NFKC.String(name))
	s = plainPunctuation.Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(strings.ReplaceAll(s, " & ", " and ")), " ")
}

// noLabel holds names that stand for no label, or for a service that anyone
// can release through.
var noLabel = map[string]bool{
	"n/a": true, "none": true, "no label": true, "not on label": true, "independent": true, "unsigned": true,
	"self-released": true, "self released": true, "self-release": true, "self release": true,
	"distrokid": true, "tunecore": true, "cd baby": true, "cdbaby": true, "bandcamp": true,
}

// weigh gives what our data says for and against n being artist a.
func weigh(a *ourArtist, n *mbdump.Namesake, idsInUse map[string]heldID) candidate {
	c := candidate{MBID: n.MBID, Name: n.Name, Place: describePlaces(n.Places), Disambiguation: n.Disambiguation,
		For: []evidence{}, Against: []evidence{}, NotCounted: []evidence{}, Links: []string{}}
	// support takes the reason why the evidence does not count, or "".
	support := func(discount, kind, format string, args ...any) {
		e := evidence{Kind: kind, Text: fmt.Sprintf(format, args...)}
		if discount != "" {
			e.Text += " (" + discount + ")"
			c.NotCounted = append(c.NotCounted, e)
			return
		}
		c.For = append(c.For, e)
	}
	circular := func(fromMusicBrainz bool, reason string) string {
		if fromMusicBrainz {
			return reason
		}
		return ""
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
			kind := forLink
			if acc.platform == "Spotify" || acc.platform == "Bandcamp" {
				kind = forStreaming
			}
			support(circular(link.FromMusicBrainz, "it was accepted from a MusicBrainz suggestion"), kind, "MusicBrainz has our stored link %s", link.URL)
		} else if acc.platform != "" {
			ours[acc.platform] = link.URL
		}
	}
	for _, platform := range sortedKeys(ours) {
		if len(theirs[platform]) > 0 && !agrees[platform] {
			contradict(againstLink, "%s differs: we have %s, MusicBrainz has %s", platform, ours[platform], strings.Join(theirs[platform], " and "))
		}
	}

	discountHome := circular(a.HomeFromMusicBrainz, "our record names MusicBrainz as its source, so the place may come from there")
	switch compareHome(a.Home, n.Places) {
	case sameCity:
		support(discountHome, forStoredPlace, "our stored place %s and the artist's place in MusicBrainz, %s, are in one city", a.Home, c.Place)
	case sameState:
		support(discountHome, forStoredPlace, "our stored place %s is in the artist's state in MusicBrainz", a.Home)
	case otherCity:
		contradict(againstCity, "our stored place is %s, MusicBrainz has another city, %s", a.Home, c.Place)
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
		support("", forShowsAtHome, "plays a show in the artist's city in MusicBrainz: %s", strings.Join(atHome, "; "))
	}

	for _, peer := range n.Peers {
		if bill, ok := a.Bills[peer.MBID]; ok {
			support("", forSharedBill, "shares a bill on %s with %s (our artist %d), linked to the artist in MusicBrainz: %s",
				bill.Date.UTC().Format(time.DateOnly), bill.PeerName, bill.PeerID, peer.Relation)
		}
	}
	theirLabels := map[string]int{}
	for _, label := range n.Labels {
		theirLabels[nameKey(label.Name)] = label.SameName
	}
	for _, label := range a.Labels {
		// A label named after the artist says no more than the name does, and
		// MusicBrainz writes "[no label]" for a release without one.
		key := nameKey(label.Name)
		sameName := theirLabels[key]
		if sameName == 0 || key == nameKey(a.Name) || strings.HasPrefix(key, "[") || noLabel[key] {
			continue
		}
		discount := circular(label.FromMusicBrainz, "our label came from MusicBrainz")
		if sameName > 1 {
			discount = fmt.Sprintf("%d labels in MusicBrainz have that name", sameName)
		}
		support(discount, forSharedLabel, "the label %s is on the artist here and on a release in MusicBrainz", label.Name)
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
// for one of them, unless a stored web link names exactly one. An artist known
// by the name only as another name fits too once any fact agrees with it.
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
		if c.hasLink() {
			linked = append(linked, i)
		}
	}
	linkElsewhere := slices.ContainsFunc(e.OtherName, candidate.hasLink)
	factElsewhere := slices.ContainsFunc(e.OtherName, func(c candidate) bool { return len(c.For) > 0 })
	propose := func(i, tier int, status string) {
		proposed := e.SameName[i]
		e.Outcome, e.Tier, e.Status, e.Proposed = outcomeProposed, tier, status, &proposed
		if tier == tierName {
			e.Outcome = outcomeNameOnly
		}
		e.SameName = slices.Delete(e.SameName, i, i+1)
		if len(e.SameName) > 0 {
			e.Status += fmt.Sprintf("; other artists of the name: %d", len(e.SameName))
		}
	}
	switch {
	case linkElsewhere && len(e.SameName) > 0:
		e.Outcome, e.Status = outcomeSeveral, "not applied: a stored web link names an artist known by another name"
	case len(linked) == 1:
		propose(linked[0], tierLink, "proposed: name and stored web link agree")
		for _, c := range slices.Concat(e.SameName, e.OtherName) {
			if len(c.For) > 0 {
				e.Proposed.Against = append(e.Proposed.Against, evidence{Kind: againstOther,
					Text: fmt.Sprintf("%s (%s) has the name too, and a fact fits it: %s", c.Name, c.MBID, c.For[0].Text)})
			}
		}
	case len(e.SameName) == 1 && factElsewhere:
		e.Outcome, e.Status = outcomeSeveral, "not applied: a fact fits an artist known by another name"
	case len(e.SameName) == 1 && len(e.SameName[0].For) > 0:
		propose(0, tierFact, "proposed: one artist of the name, and an independent fact agrees")
	case len(e.SameName) == 1:
		propose(0, tierName, "not applied: only the name agrees")
	case len(e.SameName) > 1:
		e.Outcome, e.Status = outcomeSeveral, "not applied: several artists may fit, none chosen"
	case len(e.OtherName) > 0:
		e.Outcome, e.Status = outcomeOtherNameOnly, "not applied: known in MusicBrainz only by another name"
	default:
		e.Outcome, e.Status = outcomeNoMatch, "no artist with this spelling; another spelling was not looked for, and the name may be an event title"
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
