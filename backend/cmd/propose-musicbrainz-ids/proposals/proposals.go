// Package proposals is the file propose-musicbrainz-ids writes and
// apply-musicbrainz-ids reads: its shape, and the check a reader makes before
// it trusts one.
package proposals

import (
	"slices"
	"strings"
	"time"

	"psychic-homily-backend/internal/services/mbdump"
)

// Outcomes. Tiers 1 and 2 are proposed, tier 3 is name only, the rest have no tier.
const (
	OutcomeProposed      = "proposed"
	OutcomeNameOnly      = "name_only"
	OutcomeSeveral       = "several_candidates"
	OutcomeOtherNameOnly = "other_name_only"
	OutcomeNoMatch       = "no_match"
)

const (
	// TierLink: the name and a stored web link agree, and with one artist only.
	TierLink = 1
	// TierFact: one artist has the name, and an independent fact agrees.
	TierFact = 2
	// TierName: one artist has the name, and nothing else is known to agree.
	TierName = 3
)

// Kinds of evidence. A stored link is as independent as its origin, which is
// recorded only for an accepted suggestion. Spotify and Bandcamp links have a
// kind of their own because our searches of MusicBrainz by name save those.
const (
	ForLink         = "web_link"
	ForStreaming    = "spotify_or_bandcamp_link"
	ForStoredPlace  = "stored_place"
	ForShowsAtHome  = "show_in_home_city"
	ForSharedBill   = "shared_bill"
	ForSharedLabel  = "shared_label"
	AgainstLink     = "other_account"
	AgainstPlace    = "other_place"
	AgainstCity     = "other_city"
	AgainstOther    = "facts_fit_another"
	AgainstEnded    = "ended"
	AgainstIDInUse  = "id_already_ours"
	AgainstProposed = "id_proposed_twice"
)

type Evidence struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Candidate is one MusicBrainz artist weighed against one of ours.
type Candidate struct {
	MBID           string     `json:"musicbrainz_id"`
	Name           string     `json:"name"`
	Place          string     `json:"place"`
	Disambiguation string     `json:"disambiguation"`
	For            []Evidence `json:"evidence_for"`
	Against        []Evidence `json:"evidence_against"`
	// NotCounted holds what agrees and proves nothing: our value may have come
	// from a MusicBrainz artist of the same name, or several labels share a name.
	NotCounted []Evidence `json:"evidence_not_counted"`
	Links      []string   `json:"links"`
}

// HasLink reports whether a stored web link of ours agrees.
func (c Candidate) HasLink() bool {
	return slices.ContainsFunc(c.For, func(e Evidence) bool { return e.Kind == ForLink || e.Kind == ForStreaming })
}

// Entry is what the report says about one of our artists.
type Entry struct {
	ArtistID uint      `json:"artist_id"`
	Name     string    `json:"name"`
	NextShow time.Time `json:"next_show"`
	Outcome  string    `json:"outcome"`
	Tier     int       `json:"tier,omitempty"`
	Status   string    `json:"status"`
	// Proposed is set in tier 3 too, where it is not to be applied: go by Tier.
	Proposed *Candidate `json:"proposed"`
	// SameName holds the artists of the same name that are not proposed.
	SameName []Candidate `json:"same_name_not_chosen"`
	// OtherName holds artists that have the name only as another name.
	OtherName []Candidate `json:"known_by_another_name"`
}

type Report struct {
	DryRun      bool      `json:"dry_run"`
	GeneratedAt time.Time `json:"generated_at"`
	// Database is what Target gave for the database that was read.
	Database string `json:"database"`
	Download struct {
		Directory  string             `json:"directory"`
		ExportedAt time.Time          `json:"exported_at"`
		Rows       []mbdump.TableRows `json:"rows"`
	} `json:"download"`
	// Upcoming says which artists the report covers, Limits what it cannot know.
	Upcoming string   `json:"upcoming_rule"`
	Limits   []string `json:"limits"`
	Counts   Counts   `json:"counts"`
	Sample   Sample   `json:"sample"`
	// Artists has one entry per artist, the soonest next show first.
	Artists []Entry `json:"artists"`
}

type Counts struct {
	Artists       int         `json:"artists"`
	Tiers         []TierCount `json:"tiers"`
	Several       int         `json:"several_candidates"`
	OtherNameOnly int         `json:"other_name_only"`
	NoMatch       int         `json:"no_match"`
}

type TierCount struct {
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

// SampleSize is how many proposals of tiers 1 and 2 the sample holds, or all of
// them when there are fewer.
const SampleSize = 50

// Sample is for a check by hand, which fills in each verdict in a copy:
// apply-musicbrainz-ids refuses a report with a verdict in it.
type Sample struct {
	Seed    uint64         `json:"seed"`
	Entries []SampledEntry `json:"entries"`
}

type SampledEntry struct {
	Verdict string `json:"verdict"`
	Entry
}

// IDKey is the form MusicBrainz ids are compared in.
func IDKey(id string) string { return strings.ToLower(strings.TrimSpace(id)) }
