// Package albumlabels holds the JSON report of propose-musicbrainz-labels and the
// file that says which MusicBrainz labels are ours.
package albumlabels

import (
	"time"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// Mapping is one entry of the file that says which MusicBrainz labels one of our
// labels is, a JSON list:
//
//	[{"label_id": 5, "name": "Warp Records", "musicbrainz_label_ids": ["46f0f4cd-8aab-4b33-b698-f459faf64190"]}]
//
// One of ours can be several of theirs, and an empty list says that it is none.
type Mapping struct {
	LabelID uint `json:"label_id"`
	// Name must be ours, so that a wrong id does not map another label unseen.
	Name string   `json:"name"`
	IDs  []string `json:"musicbrainz_label_ids"`
}

// Decision says how the MusicBrainz labels of one of ours were decided.
type Decision string

const (
	// FromFile: the mapping file names them, or says that there is none. Only this
	// one can be the word of a person.
	FromFile Decision = "from_file"
	// OnlyCandidate: one record label has the name, or nearly, and of the albums and
	// artists that we can compare at least three, or both of two, and one in ten are on
	// it. No company with the name has more.
	OnlyCandidate Decision = "only_candidate"
	// ByEvidence: several have the name, and one of them has at least three, one in ten
	// and five times those of any other. No company with the name has more.
	ByEvidence Decision = "by_evidence"
	// NameAlone: one record label has the name, or nearly, and we have too little on
	// the label to tell whether it is ours. Nothing is proposed until the mapping file names it.
	NameAlone Decision = "name_alone"
	// Shared: the rule or the file gives its MusicBrainz label to another of ours too.
	Shared Decision = "claimed_by_several_of_ours"
	// Undecided: there are candidates and none is a clear winner.
	Undecided Decision = "undecided"
	// NoCandidate: no MusicBrainz label has the name.
	NoCandidate Decision = "no_candidate"
)

// Position says when, among the dated pressings that count, our label first put
// the album out.
type Position string

const (
	// First: on the earliest dated pressing, or on every pressing.
	First Position = "earliest_pressing"
	// Later: only on pressings that are later than the earliest one.
	Later Position = "later_pressing"
	// Unclear: a missing or a partial date, or a first pressing that names no label,
	// does not show which.
	Unclear Position = "unclear"
)

// Reason says why a missing label is held back.
type Reason string

const (
	// ReleaseExcluded: a file excludes our release.
	ReleaseExcluded Reason = "release_excluded"
	// AlbumExcluded: a file says that the album is not that of an artist it has here.
	AlbumExcluded Reason = "album_excluded_for_the_artist"
	// ArtistExcluded: a file excludes an artist that the album has here.
	ArtistExcluded Reason = "artist_excluded"
	// NoSafeArtist: no artist that the album has here has a MusicBrainz id that is
	// safe to act on.
	NoSafeArtist Reason = "no_artist_with_a_safe_id"
	// NotCredited: MusicBrainz credits none of the safe artists that the album has
	// here, so its id can be that of another album.
	NotCredited Reason = "safe_artists_not_in_the_credit"
)

// Reasons are all of them, the first being the one a held row counts for.
var Reasons = []Reason{ReleaseExcluded, AlbumExcluded, ArtistExcluded, NoSafeArtist, NotCredited}

// Report is the file the command writes.
type Report struct {
	DryRun      bool      `json:"dry_run"`
	GeneratedAt time.Time `json:"generated_at"`
	// Database names the environment, the database and its server.
	Database string `json:"database"`
	Download struct {
		Directory  string             `json:"directory"`
		ExportedAt time.Time          `json:"exported_at"`
		Rows       []mbdump.TableRows `json:"rows"`
	} `json:"download"`
	NewFromYear           int      `json:"new_from_year"`
	MappingFile           string   `json:"mapping_file"`
	ExclusionFiles        []string `json:"exclusion_files"`
	ReleaseExclusionFiles []string `json:"release_exclusion_files"`
	AlbumExclusionFiles   []string `json:"album_exclusion_files"`
	// FieldExclusions counts the entries on one field of an artist, which hold back
	// nothing here.
	FieldExclusions      int                 `json:"exclusions_on_one_field"`
	ExcludedGone         []mbtool.GoneArtist `json:"excluded_artists_not_in_database"`
	ExcludedAlbumsGone   []mbtool.GoneArtist `json:"artists_with_excluded_albums_not_in_database"`
	ExcludedReleasesGone []uint              `json:"excluded_releases_not_in_database"`
	Rules                []string            `json:"rules"`
	Counts               Counts              `json:"counts"`
	// Labels are ours, by id.
	Labels []Label `json:"labels"`
	// Mapping has what the mapping file said, by current ids. ToConfirm has what the
	// rule chose, in the same form: it is a guess until a person has confirmed it, and
	// a file of it would pass as their word.
	Mapping   []Mapping `json:"mapping"`
	ToConfirm []Mapping `json:"mapping_to_confirm"`
	Sample    Sample    `json:"sample"`

	// The lists of missing labels are by label, then the newest album first.
	Proposed []Missing `json:"proposed"`
	// Reissues are on our label only through a later pressing, and Unclear may be.
	Reissues []Missing `json:"later_pressing_only"`
	Unclear  []Missing `json:"order_unclear"`
	Held     []Missing `json:"held"`
	// Unsupported are the labels stored on an album that the copy does not have on it.
	Unsupported []Unsupported `json:"stored_and_not_in_download"`
}

type OurLabel struct {
	LabelID uint   `json:"label_id"`
	Name    string `json:"name"`
}

// Label is one of ours, with the MusicBrainz labels it is or could be.
type Label struct {
	OurLabel
	Place    string   `json:"place"`
	Founded  *int     `json:"founded_year"`
	Decision Decision `json:"decision"`
	// Theirs are the ids decided on. It is empty for a label that is not decided.
	Theirs []string `json:"musicbrainz_label_ids"`
	// Candidates are the strongest first.
	Candidates []Candidate `json:"candidates"`
	// Roster counts our artists on the label whose MusicBrainz id is safe.
	Roster int `json:"roster_artists_with_a_safe_id"`
	// Stored counts our albums with the label that can be looked up and are not held
	// back, by a source that is not known to be MusicBrainz.
	Stored int         `json:"albums_with_the_label_to_compare"`
	Counts LabelCounts `json:"counts"`
}

// Candidate is a MusicBrainz label that has the name of one of ours, or nearly, or
// that the mapping file names. Only official and promotional pressings count.
type Candidate struct {
	MBID           string `json:"musicbrainz_label_id"`
	Name           string `json:"musicbrainz_name"`
	Type           string `json:"musicbrainz_type"`
	Disambiguation string `json:"disambiguation"`
	Area           string `json:"area"`
	BeginYear      int    `json:"begin_year,omitempty"`
	EndYear        int    `json:"end_year,omitempty"`
	Ended          bool   `json:"ended"`
	// SameName is set when the whole name is ours, not only nearly.
	SameName bool `json:"same_name"`
	// RecordLabel is unset for a distributor, publisher or other company, which is
	// never chosen by the rule.
	RecordLabel bool `json:"record_label"`
	// AlbumsAgree counts the albums of Label.Stored that are on it, and Roster the artists of Label.Roster with a pressing.
	AlbumsAgree int `json:"albums_with_our_label_here"`
	Roster      int `json:"roster_artists_with_a_pressing"`
	// AlbumsHere counts all our albums on it that are not held back, AlbumsOnlyHere those of them that no
	// candidate before it has, and Albums all in the download.
	AlbumsHere     int `json:"our_albums"`
	AlbumsOnlyHere int `json:"our_albums_on_no_stronger_candidate"`
	Albums         int `json:"albums_in_download"`
}

// Evidence is what on our side speaks for the candidate.
func (c Candidate) Evidence() int { return c.AlbumsAgree + c.Roster }

// LabelLookedAt counts what the report does not list, so Report.Count keeps it.
type LabelLookedAt struct {
	// Today counts the albums that have the label, and the next three are parts of
	// it. Unchecked have no id to look up or are held back, or the label is not decided.
	Today       int `json:"albums_today"`
	Supported   int `json:"today_and_in_download"`
	Unsupported int `json:"today_and_not_in_download"`
	Unchecked   int `json:"today_and_not_checked"`
}

// LabelCounts counts albums, by our releases.
type LabelCounts struct {
	LabelLookedAt
	Proposed int `json:"proposed"`
	// New, Oldest and Newest are of the proposed ones, by Missing.Year.
	New    int  `json:"proposed_new"`
	Oldest *int `json:"proposed_oldest_year"`
	Newest *int `json:"proposed_newest_year"`
	// SameYear are those of Reissues whose first pressing on our label is from the
	// year of the earliest one, such as an edition for another country.
	Reissues int `json:"later_pressing_only"`
	SameYear int `json:"later_pressing_same_year"`
	Unclear  int `json:"order_unclear"`
	// UnclearSameYear are those of Unclear that our label has a pressing of in the
	// year of the earliest one.
	UnclearSameYear int `json:"order_unclear_same_year"`
	Held            int `json:"held"`
	// Several counts the proposed ones that name another label of ours too.
	Several int `json:"proposed_with_another_of_ours"`
	// TitleDiffers and Undated count the proposed ones by their Evidence.
	TitleDiffers int `json:"proposed_title_differs"`
	Undated      int `json:"proposed_with_an_undated_other_pressing"`
}

// Missing is one of our labels that the download has on an album of ours, and that
// the album lacks here.
type Missing struct {
	Release
	Label OurLabel `json:"label"`
	// Decision is that of the label.
	Decision Decision `json:"label_decision"`
	// Year is ours, or that of Evidence.Earliest when we have none.
	Year     *int     `json:"year"`
	Position Position `json:"position"`
	// AlsoOn are our other labels that the download has on it, whatever the
	// position, or that it has here.
	AlsoOn   []OurLabel `json:"also_on_our_labels,omitempty"`
	Evidence Evidence   `json:"evidence"`
	// Reasons say why it is held back, and Why explains each of them.
	Reasons []Reason `json:"reasons,omitempty"`
	Why     []string `json:"why,omitempty"`
}

// Release is one of ours.
type Release struct {
	ReleaseID uint     `json:"release_id"`
	Title     string   `json:"title"`
	Slug      string   `json:"slug"`
	Type      string   `json:"type"`
	Artists   []string `json:"artists" gorm:"-"`
	// CreditedHere are the same artists by id. A missing label is held back or not by
	// them, so it holds only as long as the album has them with these ids.
	CreditedHere []CreditedArtist `json:"credited_here" gorm:"-"`
	// ReleaseGroupID is the stored id, which can be an old one. A proposal holds only
	// as long as the album has it.
	ReleaseGroupID string `json:"release_group_id"`
}

// CreditedArtist is an artist that an album has here, with the stored MusicBrainz
// id or none.
type CreditedArtist struct {
	ArtistID uint   `json:"artist_id"`
	MBID     string `json:"musicbrainz_artist_id"`
}

// Evidence is what the pressings say.
type Evidence struct {
	ReleaseGroupID string `json:"musicbrainz_release_group_id"`
	Title          string `json:"musicbrainz_title"`
	Credit         string `json:"musicbrainz_credit"`
	TitleDiffers   bool   `json:"title_differs"`
	// Labels are the ids of the MusicBrainz labels that are ours and on it.
	Labels []string `json:"musicbrainz_label_ids"`
	// Pressings counts those that count, and OnLabel those of them on our label.
	Pressings int `json:"pressings"`
	OnLabel   int `json:"pressings_on_label"`
	// UndatedOthers counts the pressings without a date that are not on our label. One
	// of them can be older than Earliest.
	UndatedOthers int `json:"undated_pressings_not_on_label"`
	// Earliest is the date of the first pressing, and OnLabelFrom that of the first
	// one on our label: a day, a month, a year, or empty.
	Earliest    string `json:"earliest_date"`
	OnLabelFrom string `json:"on_label_from"`
	// EarliestLabels are the labels of the earliest pressings.
	EarliestLabels []string `json:"earliest_pressing_labels"`
	// PressingID and CatalogNumber are of the first pressing on our label.
	PressingID    string `json:"musicbrainz_release_id"`
	CatalogNumber string `json:"catalog_number"`
}

// Unsupported is a label stored on an album that no pressing that counts has.
type Unsupported struct {
	Release
	Label OurLabel `json:"label"`
	// Sources are who says so here.
	Sources []string `json:"sources"`
	// Theirs are the names of the labels the download has on it.
	Theirs []string `json:"musicbrainz_labels"`
	// OtherCandidates are the ids of those with the name of our label that were not
	// chosen. They hint at an id that the mapping lacks.
	OtherCandidates []string `json:"on_candidates_not_chosen,omitempty"`
}

// Sample is a random part of Proposed to check by hand.
type Sample struct {
	Seed uint64           `json:"seed"`
	Rows []SampledMissing `json:"rows"`
}

// SampledMissing leaves room for the outcome of the check.
type SampledMissing struct {
	Missing
	Verdict string `json:"verdict"`
}

// LookedAt counts what the report does not list, so Report.Count keeps it.
type LookedAt struct {
	Releases int `json:"our_releases"`
	// WithoutID and UnknownID are not looked at.
	WithoutID int `json:"our_releases_without_a_release_group_id"`
	UnknownID int `json:"our_releases_with_an_id_not_in_download"`
	// ExcludedAlbumsUnknown counts the excluded albums that the download lacks.
	ExcludedAlbumsUnknown int `json:"excluded_albums_not_in_download"`
	// OtherStatus counts the missing labels that only pressings of another status
	// have, such as withdrawn ones or bootlegs. They are in no list.
	OtherStatus int `json:"only_on_pressings_that_do_not_count"`
}

type Counts struct {
	LookedAt

	// The next ones count rows, one for each album and label, and Albums the
	// different albums among the proposed.
	Proposed        int `json:"proposed"`
	Albums          int `json:"proposed_albums"`
	New             int `json:"proposed_new_albums"`
	SeveralOurs     int `json:"proposed_albums_with_several_of_ours"`
	TitleDiffers    int `json:"proposed_title_differs"`
	Undated         int `json:"proposed_with_an_undated_other_pressing"`
	Reissues        int `json:"later_pressing_only"`
	SameYear        int `json:"later_pressing_same_year"`
	Unclear         int `json:"order_unclear"`
	UnclearSameYear int `json:"order_unclear_same_year"`
	Unsupported     int `json:"stored_and_not_in_download"`
	// OnOtherCandidate counts those of Unsupported with OtherCandidates.
	OnOtherCandidate int `json:"stored_and_on_a_candidate_not_chosen"`
	// Held counts by the first reason, and HeldAny by every reason.
	Held    map[Reason]int `json:"held"`
	HeldAny map[Reason]int `json:"held_by_any_reason"`
}
