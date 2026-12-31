// Package fills is the file propose-musicbrainz-fills writes: which empty links
// and places of our artists the MusicBrainz download could fill.
package fills

import (
	"time"

	"psychic-homily-backend/internal/services/mbdump"
)

// Status says what the report does with one empty link field, or with a place.
type Status string

const (
	Proposed Status = "proposed"
	// None: MusicBrainz has nothing for it.
	None Status = "none"
	// Several: MusicBrainz has more than one that may fit, and none is chosen.
	Several Status = "several"
	// EndedOnly: MusicBrainz has only links that it marks as ended.
	EndedOnly Status = "ended_only"
	// Invalid: MusicBrainz has something that we would not store as it is.
	Invalid Status = "invalid"
	// OtherKind: MusicBrainz has only links of a kind that does not say they are
	// the artist's own page, such as "fanpage".
	OtherKind Status = "other_kind"
	// Shared: MusicBrainz has the link at another of its artists as well.
	Shared Status = "shared"
	// UnreadArea: MusicBrainz has an area that is no city, US state or country,
	// such as a district or a region.
	UnreadArea Status = "unread_area"
	// InUse: another of our artists has the link, or would get it.
	InUse Status = "in_use"
	// Contradicted: nothing is proposed for the artist, see Entry.Contradictions.
	Contradicted Status = "contradicted"
	// PartlySet is a place of which we lack a part, and MusicBrainz has that part
	// or an area that gives no proposal.
	PartlySet Status = "partly_set"
	// Set is a place to which MusicBrainz adds nothing.
	Set Status = "set"
)

// Reasons an artist with a MusicBrainz id is left out.
const (
	SharedID  = "id_on_several_artists"
	UnknownID = "id_not_in_download"
	MergedID  = "id_merged_into_another"
)

// Kinds of contradiction besides a link field's name.
const CountryContradiction = "country"

type Report struct {
	DryRun      bool      `json:"dry_run"`
	GeneratedAt time.Time `json:"generated_at"`
	// Database is what mbtool.Target gave for the database that was read.
	Database string `json:"database"`
	Download struct {
		Directory  string             `json:"directory"`
		ExportedAt time.Time          `json:"exported_at"`
		Rows       []mbdump.TableRows `json:"rows"`
	} `json:"download"`
	// Upcoming says which shows count, Rules how a value was chosen.
	Upcoming string   `json:"upcoming_rule"`
	Rules    []string `json:"rules"`
	Counts   Counts   `json:"counts"`
	Sample   Sample   `json:"sample"`
	// Artists holds every artist considered: those with an upcoming show, the
	// soonest first, then the others by id.
	Artists []Entry   `json:"artists"`
	LeftOut []LeftOut `json:"left_out"`
}

// Entry is what the report says about one of our artists.
type Entry struct {
	ArtistID    uint        `json:"artist_id"`
	Name        string      `json:"name"`
	Slug        string      `json:"slug"`
	NextShow    *time.Time  `json:"next_show"`
	OurPlace    string      `json:"our_place"`
	MusicBrainz MusicBrainz `json:"musicbrainz"`
	// Contradictions are what of ours MusicBrainz has otherwise. With any, the
	// stored id may be wrong and nothing is proposed.
	Contradictions []Contradiction `json:"contradictions"`
	// Agrees names the link fields where MusicBrainz has our stored link.
	Agrees []string `json:"agrees"`
	// NotCompared names the fields, or CountryContradiction, where both sides have
	// something that could not be read or compared. The id is less certain.
	NotCompared []string `json:"not_compared"`
	// Links has one entry for each link field of ours that is empty.
	Links []Link `json:"empty_links"`
	Place Place  `json:"place"`
}

// HasProposal reports whether anything is proposed for the artist.
func (e Entry) HasProposal() bool {
	for _, l := range e.Links {
		if l.Status == Proposed {
			return true
		}
	}
	return e.Place.Status == Proposed
}

// MusicBrainz is the artist that our stored id names.
type MusicBrainz struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	NameDiffers    bool   `json:"name_differs"`
	Disambiguation string `json:"disambiguation"`
	Place          string `json:"place"`
}

type Contradiction struct {
	// Kind is a link field, or CountryContradiction.
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type Link struct {
	Field  string `json:"field"`
	Status Status `json:"status"`
	// Value is what would be stored. It is empty unless the link is proposed.
	Value string `json:"value,omitempty"`
	// Found are the links of MusicBrainz that decided the status, as it has them.
	// Several of a proposed link are spellings of one page.
	Found []string `json:"found,omitempty"`
	Why   string   `json:"why,omitempty"`
}

type Place struct {
	Status Status `json:"status"`
	// City, State and Country are what would be stored. They are empty unless
	// the place is proposed.
	City    string `json:"city,omitempty"`
	State   string `json:"state,omitempty"`
	Country string `json:"country,omitempty"`
	// BeganElsewhere is set when City is where the artist began and MusicBrainz
	// has an area for it that neither holds that city nor lies in it.
	BeganElsewhere bool `json:"began_elsewhere,omitempty"`
	// Birthplace is set when MusicBrainz has the place only as where a person was
	// born.
	Birthplace bool   `json:"birthplace,omitempty"`
	Why        string `json:"why,omitempty"`
}

// LeftOut is an artist with an id that says nothing certain.
type LeftOut struct {
	ArtistID uint       `json:"artist_id"`
	Name     string     `json:"name"`
	ID       string     `json:"musicbrainz_id"`
	NextShow *time.Time `json:"next_show"`
	Reason   string     `json:"reason"`
	// Also names the other artists of ours with a shared id, or the current id
	// of a merged one.
	Also string `json:"also,omitempty"`
}

type Counts struct {
	WithUpcomingShow Group `json:"with_upcoming_show"`
	Others           Group `json:"others"`
	// LeftOut counts artists by reason.
	LeftOut map[string]int `json:"left_out"`
	// LeftOutUpcoming counts those of them with an upcoming show.
	LeftOutUpcoming map[string]int `json:"left_out_with_upcoming_show"`
}

// Group counts the artists considered of one kind.
type Group struct {
	Artists      int `json:"artists"`
	WithProposal int `json:"with_a_proposal"`
	NameDiffers  int `json:"name_differs"`
	// Contradicted counts artists, and ByKind them by kind; one can have several.
	Contradicted int            `json:"contradicted"`
	ByKind       map[string]int `json:"contradicted_by_kind"`
	// NotCompared counts, by field, what could not be compared.
	NotCompared map[string]int `json:"not_compared_by_kind"`
	// Links counts, by field, the empty ones by what became of them.
	Links map[string]map[Status]int `json:"empty_links"`
	// Places counts every artist once, PlacesEmpty those without any place.
	Places      map[Status]int `json:"places"`
	PlacesEmpty int            `json:"places_empty"`
	// The proposed places by how much they say.
	PlaceCities         int `json:"places_with_a_city"`
	PlaceStateOnly      int `json:"places_state_only"`
	PlaceCountryOnly    int `json:"places_country_only"`
	PlaceBeganElsewhere int `json:"places_began_elsewhere"`
	PlaceBirthplaces    int `json:"places_birthplace_only"`
}

// SampleSize is how many artists a sample has, or all there are if fewer.
const SampleSize = 50

// Sample is for a check by hand, which fills in each verdict in a copy.
type Sample struct {
	Seed    uint64         `json:"seed"`
	Entries []SampledEntry `json:"entries"`
}

type SampledEntry struct {
	Verdict string `json:"verdict"`
	Entry
}
