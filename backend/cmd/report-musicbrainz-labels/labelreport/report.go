// Package labelreport counts and lists the album labels MusicBrainz returned
// for our albums. It applies no rule about which labels count: every grouping
// below is a named constant chosen for reading the result, and the report
// keeps every label and every album's pressings so any other cut can be made
// from it. It does no HTTP and touches no database.
package labelreport

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/cases"
)

// Lookup says how an album's pressings were obtained.
type Lookup string

const (
	// LookupArtistBrowse: an artist browse returned at least one pressing of
	// its release group.
	LookupArtistBrowse Lookup = "artist_browse"
	// LookupAlbumBrowse: no artist browse returned the album, and the browse
	// of its release group answered; zero pressings means MusicBrainz
	// returned none.
	LookupAlbumBrowse Lookup = "album_browse"
	// LookupFailed: the browse of its release group failed.
	LookupFailed Lookup = "failed"
	// LookupNotLookedUp: the run stopped before the album was looked up, or
	// its release group id is not a MusicBrainz id.
	LookupNotLookedUp Lookup = "not_looked_up"
)

// The orders the artists can be walked in, as RunStats.ArtistOrder names
// them.
const (
	// OrderByID walks the artists by id.
	OrderByID = "id"
	// OrderByNextShow walks the artists with an upcoming show first, the
	// soonest first; then those with only past shows, the most recent first;
	// then the rest by id. Ties go by id.
	OrderByNextShow = "next-show"
)

// RerunMayWalkOtherArtists reports whether a rerun of the run, with the same
// options, may walk other artists than it did: in OrderByNextShow order with
// a limit, a rerun orders the artists by the shows as they stand when it
// runs.
func RerunMayWalkOtherArtists(run RunStats) bool {
	return run.ArtistOrder == OrderByNextShow && run.ArtistLimit > 0
}

// Groupings and odd-name rules. They shape how the report reads and select
// nothing; the JSON keeps every label regardless of them.
const (
	// TopLabelsByArtists is how many labels the top list holds.
	TopLabelsByArtists = 100
	// OfficialStatus is MusicBrainz's status for an official pressing.
	OfficialStatus = "Official"
	// NoStatus and NoType name an empty status or label type in the counts.
	NoStatus = "(no status)"
	NoType   = "(no type)"
	// OddNamePrintLimit is how many labels per odd-name rule are printed;
	// the JSON lists all of them.
	OddNamePrintLimit = 25
)

// ArtistBand is a range of how many of our artists a label connects. Max 0
// means no upper bound.
type ArtistBand struct {
	Name string `json:"band"`
	Min  int    `json:"min"`
	Max  int    `json:"max,omitempty"`
}

// ArtistBands are the bands labels are counted in by artists connected.
var ArtistBands = []ArtistBand{
	{Name: "1", Min: 1, Max: 1},
	{Name: "2 to 4", Min: 2, Max: 4},
	{Name: "5 to 10", Min: 5, Max: 10},
	{Name: "11 or more", Min: 11},
}

// distributorPlaceholderName is the distributor placeholder shape the ph CLI
// warns about: five or more digits, then "Records", optionally a two-letter
// suffix, on the trimmed name.
var distributorPlaceholderName = regexp.MustCompile(`(?i)^\d{5,}\s+records(?:\s+[a-z]{2})?$`)

// Odd-name rule names, as the report labels them.
const (
	OddEmpty                  = "empty name"
	OddBracketed              = "bracketed placeholder, such as [no label]"
	OddArtistOwnName          = "same name as a credited artist"
	OddDistributorPlaceholder = "distributor placeholder: five or more digits, then Records"
)

// oddNameRules are the odd-name rules in report order. Each hit is given the
// label and its trimmed name.
var oddNameRules = []struct {
	name string
	hit  func(l *labelAgg, name string) bool
}{
	{OddEmpty, func(_ *labelAgg, name string) bool { return name == "" }},
	{OddBracketed, func(_ *labelAgg, name string) bool { return bracketedPlaceholder(name) }},
	{OddArtistOwnName, func(l *labelAgg, _ string) bool { return l.artistOwnName }},
	{OddDistributorPlaceholder, func(_ *labelAgg, name string) bool { return distributorPlaceholderName.MatchString(name) }},
}

// bracketedPlaceholder reports whether a trimmed label name is wrapped in
// square brackets, as MusicBrainz's [no label] is.
func bracketedPlaceholder(name string) bool {
	return len(name) >= 2 && strings.HasPrefix(name, "[") && strings.HasSuffix(name, "]")
}

// OddNameRules lists the odd-name rule names in report order.
var OddNameRules = func() []string {
	names := make([]string, len(oddNameRules))
	for i, r := range oddNameRules {
		names[i] = r.name
	}
	return names
}()

// Artist is one of our artists.
type Artist struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
	MBID string `json:"musicbrainz_artist_id"`
}

// Album is one of our releases that carries a release group id.
type Album struct {
	ReleaseID      uint   `json:"release_id"`
	Title          string `json:"title"`
	ReleaseGroupID string `json:"release_group_id"`
	// ArtistIDs are our artists credited on it that carry a MusicBrainz id.
	ArtistIDs []uint `json:"artist_ids"`
	// ArtistsWithoutMBID counts our artists credited on it with no
	// MusicBrainz id; no artist browse returns a pressing crediting only
	// them.
	ArtistsWithoutMBID int `json:"artists_without_musicbrainz_id"`
	// LabelIDsHere are the labels release_labels gives it here.
	LabelIDsHere []uint `json:"label_ids_here"`
}

// LabelHere is one of our labels.
type LabelHere struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

// Pressing is one MusicBrainz release of an album.
type Pressing struct {
	ReleaseID string          `json:"musicbrainz_release_id"`
	Title     string          `json:"title"`
	Status    string          `json:"status"`
	Country   string          `json:"country,omitempty"`
	Date      string          `json:"date,omitempty"`
	Labels    []PressingLabel `json:"labels"`
	// EntriesWithoutLabel counts label entries holding no label, such as a
	// catalog number alone.
	EntriesWithoutLabel int      `json:"entries_without_label,omitempty"`
	Credits             []Credit `json:"credits"`
}

// PressingLabel is one label entry on a pressing.
type PressingLabel struct {
	LabelID        string `json:"musicbrainz_label_id"`
	Name           string `json:"-"`
	Type           string `json:"-"`
	Disambiguation string `json:"-"`
	CatalogNumber  string `json:"catalog_number,omitempty"`
}

// Credit is one artist in a pressing's MusicBrainz artist credit.
type Credit struct {
	Name       string `json:"name"`
	ArtistID   string `json:"musicbrainz_artist_id"`
	ArtistName string `json:"artist_name"`
}

// AlbumLookup is what the run learned about one album.
type AlbumLookup struct {
	Lookup    Lookup
	Pressings []Pressing
	// ArtistsNotBrowsedWhole, for an album taken from the artist browses,
	// lists its artists whose browse failed, was truncated, was skipped for
	// an invalid id or was never reached.
	ArtistsNotBrowsedWhole []uint
}

// ArtistFailure is one artist browse that failed.
type ArtistFailure struct {
	ArtistID uint   `json:"artist_id"`
	Error    string `json:"error"`
}

// RunStats is what the command did, as it reports it.
type RunStats struct {
	GeneratedAt     time.Time `json:"generated_at"`
	Database        string    `json:"database"`
	MusicBrainzAPI  string    `json:"musicbrainz_api"`
	DurationSeconds float64   `json:"duration_seconds"`

	HTTPRequests   int64 `json:"http_requests"`
	PagesFetched   int   `json:"pages_fetched"`
	PagesFromCache int   `json:"pages_from_cache"`
	Declines       int   `json:"declines"`
	Retries        int   `json:"retries"`
	// PaceSeconds is the least time between the starts of two requests,
	// retries included.
	PaceSeconds float64 `json:"pace_seconds"`
	// FirstTriesSent and RetriesSent split the requests the client sent
	// into each page's first attempt and the attempts made again. Retries
	// also counts an attempt never sent because the run was stopped, or a
	// Retry-After pause began, while it waited.
	// FirstTriesDeclined and RetriesDeclined split Declines the same way.
	FirstTriesSent     int `json:"first_tries_sent"`
	FirstTriesDeclined int `json:"first_tries_declined"`
	RetriesSent        int `json:"retries_sent"`
	RetriesDeclined    int `json:"retries_declined"`

	// ArtistOrder is the order the artists were walked in, OrderByID or
	// OrderByNextShow; --limit takes the first artists in it.
	ArtistOrder string `json:"artist_order"`
	ArtistLimit int    `json:"artist_limit"`
	// ArtistsWithMBID counts our artists credited on an album that carry a
	// MusicBrainz id: the artists a full run browses.
	ArtistsWithMBID int `json:"artists_with_musicbrainz_id"`
	// ArtistsWithUpcomingShow counts, among ArtistsWithMBID, the artists with
	// an upcoming show, and CoveredArtistsWithUpcomingShow those among the
	// covered artists. Both are set only under OrderByNextShow.
	ArtistsWithUpcomingShow        *int `json:"artists_with_upcoming_show,omitempty"`
	CoveredArtistsWithUpcomingShow *int `json:"covered_artists_with_upcoming_show,omitempty"`
	// NextShowRankedAt is the database's time at the read the next-show
	// order ranked against: a show at or after it was upcoming. It is set
	// only under OrderByNextShow.
	NextShowRankedAt *time.Time `json:"next_show_ranked_at,omitempty"`
	// CoveredArtistIDs are the artists this run reached, in walk order; the
	// report's albums are theirs.
	CoveredArtistIDs []uint          `json:"covered_artist_ids"`
	ArtistsDone      int             `json:"artists_done"`
	ArtistsTruncated []uint          `json:"artists_truncated"`
	ArtistsFailed    []ArtistFailure `json:"artists_failed"`
	ArtistsBadMBID   []uint          `json:"artists_with_invalid_musicbrainz_id"`
	// ArtistsRemaining counts the artists within the limit this run did not
	// reach; ArtistsBeyondLimit counts those past --limit.
	ArtistsRemaining   int `json:"artists_remaining"`
	ArtistsBeyondLimit int `json:"artists_beyond_limit"`
	// ArtistsNotInEarlierReport counts, for a run that took its artists from an
	// earlier report, those of ArtistsWithMBID that report did not cover.
	ArtistsNotInEarlierReport int `json:"artists_not_in_earlier_report,omitempty"`
	// ReleasesWithoutReleaseGroup counts releases an artist browse returned
	// with no release group, which no album of ours can be matched to.
	ReleasesWithoutReleaseGroup int `json:"releases_without_release_group"`

	// AlbumBrowsesNeeded counts the release groups browsed one by one;
	// done, failed and the rest (not looked up after a stop) make it up.
	AlbumBrowsesNeeded int `json:"album_browses_needed"`
	AlbumBrowsesDone   int `json:"album_browses_done"`
	AlbumBrowsesFailed int `json:"album_browses_failed"`
	// AlbumBrowsesTruncated lists the release groups whose browse hit the
	// page bound; their albums hold only the pressings walked.
	AlbumBrowsesTruncated []string `json:"album_browses_truncated"`
	// AlbumsWithInvalidReleaseGroupID counts covered albums whose release
	// group id is not a MusicBrainz id; they are not looked up.
	AlbumsWithInvalidReleaseGroupID int `json:"albums_with_invalid_release_group_id"`
	// BrowsesRefetched counts browses whose pages disagreed, so their saved
	// pages were dropped and the browse was sent for again.
	BrowsesRefetched int `json:"browses_refetched"`

	// AlbumsWithoutBrowsableArtist counts our albums with a release group id
	// and no credited artist carrying a MusicBrainz id; no run covers them.
	AlbumsWithoutBrowsableArtist int `json:"albums_without_artist_with_musicbrainz_id"`

	// Download is set when the pressings came from an unpacked MusicBrainz
	// download. Nothing was sent then, so every request count is zero; a
	// "browse" is a look into the download, and one that failed is an id the
	// download does not have.
	Download *Download `json:"musicbrainz_download,omitempty"`

	Stopped    bool   `json:"stopped"`
	StopReason string `json:"stop_reason,omitempty"`
}

// Download says what a run over an unpacked MusicBrainz download read. The
// report's pressings then carry no country and no date.
type Download struct {
	Directory  string    `json:"directory"`
	ExportedAt time.Time `json:"exported_at"`
	// MergedArtistIDs and MergedReleaseGroupIDs count the ids of ours that
	// MusicBrainz has merged into another, which were followed.
	MergedArtistIDs       int `json:"merged_artist_ids_followed"`
	MergedReleaseGroupIDs int `json:"merged_release_group_ids_followed"`
	// Rows is how many rows each table had, in reading order.
	Rows []NamedCount `json:"rows"`
}

// Input is everything the report is computed from.
type Input struct {
	Run RunStats
	// Artists are the covered artists.
	Artists []Artist
	// ArtistNames names our artists with a MusicBrainz id credited on an
	// album, covered or not, for the odd-name rule on artists' own names.
	ArtistNames map[uint]string
	// Albums are the covered artists' albums.
	Albums  []Album
	Labels  []LabelHere
	Lookups map[uint]AlbumLookup
}

// Report is the computed report, printed and written as JSON.
type Report struct {
	// Partial is set when the run did not reach every artist.
	Partial bool `json:"partial"`
	// LookupsFailed is set when an artist browse or an album browse failed;
	// a rerun with the same cache sends for those again, unless Run.Download is
	// set: the download lacks their ids.
	LookupsFailed bool        `json:"lookups_failed"`
	Definitions   Definitions `json:"definitions"`
	Run           RunStats    `json:"run"`

	Albums                           AlbumCounts    `json:"albums"`
	DistinctLabels                   int            `json:"distinct_musicbrainz_labels"`
	LabelsByType                     []NamedCount   `json:"labels_by_type"`
	LabelsByArtistBand               []NamedCount   `json:"labels_by_artists_connected"`
	TopLabels                        []LabelSummary `json:"top_labels_by_artists_connected"`
	LabelsHere                       NameMatches    `json:"labels_here"`
	OddNames                         []OddNameGroup `json:"odd_names"`
	PressingsDisagree                Disagreement   `json:"pressings_disagree"`
	PressingsByStatus                []NamedCount   `json:"pressings_by_status"`
	AlbumsLosingLabelsIfOfficialOnly int            `json:"albums_losing_every_label_if_only_official_pressings_counted"`
	AlbumsWithJointCredits           int            `json:"albums_credited_to_more_than_one_artist"`

	Labels      []LabelDetail `json:"labels"`
	Artists     []Artist      `json:"artists"`
	AlbumDetail []AlbumDetail `json:"album_details"`
}

// Definitions records the groupings and rules the report used.
type Definitions struct {
	ArtistBands        []ArtistBand `json:"artist_bands"`
	TopLabelsByArtists int          `json:"top_labels_by_artists"`
	OddNameRules       []string     `json:"odd_name_rules"`
	NameMatch          string       `json:"name_match"`
	Disagreement       string       `json:"disagreement"`
	MajorityLabel      string       `json:"majority_label"`
	OfficialStatus     string       `json:"official_status"`
	JointCredit        string       `json:"joint_credit"`
	ArtistsConnected   string       `json:"artists_connected"`
	OnlyBracketed      string       `json:"only_bracketed_placeholder_labels"`
}

// definitions describes, in words, what each count means.
var definitions = Definitions{
	ArtistBands:        ArtistBands,
	TopLabelsByArtists: TopLabelsByArtists,
	OddNameRules:       OddNameRules,
	NameMatch:          "case-folded, whitespace-trimmed equality of names; no other matching",
	Disagreement:       "an album with two or more pressings carrying a label whose sets of label ids are not all the same; pressings without a label are left out",
	MajorityLabel:      "one label id on more than half of the album's pressings that carry a label; it selects nothing",
	OfficialStatus:     OfficialStatus,
	JointCredit:        "an album with at least one pressing whose MusicBrainz artist credit names more than one artist",
	ArtistsConnected:   "our artists this run covered, credited in any role on an album with at least one pressing carrying the label",
	OnlyBracketed:      "an album with a label whose every label name, on every pressing, is a bracketed placeholder such as [no label]",
}

// AlbumCounts counts the covered albums by what their lookup found.
type AlbumCounts struct {
	Covered   int `json:"covered"`
	WithLabel int `json:"with_at_least_one_label"`
	// WithOnlyBracketedLabels counts, among WithLabel, the albums whose only
	// label names are bracketed placeholders such as [no label].
	WithOnlyBracketedLabels int `json:"with_only_bracketed_placeholder_labels"`
	WithoutLabel            int `json:"found_with_no_label"`
	NotFound                int `json:"not_found_at_musicbrainz"`
	Failed                  int `json:"lookup_failed"`
	NotLookedUp             int `json:"not_looked_up"`
	FoundByArtistBrowse     int `json:"found_by_artist_browse"`
	// FoundByArtistBrowseThatMayLackPressings counts albums taken from the
	// artist browses that may lack pressings crediting only another of their
	// artists: one whose browse was not whole
	// (FoundByArtistBrowseWithArtistNotBrowsedWhole), or one with no
	// MusicBrainz id (FoundByArtistBrowseCreditingArtistWithoutMBID). An
	// album in both is counted once here. None gets its own browse.
	FoundByArtistBrowseThatMayLackPressings       int `json:"found_by_artist_browse_that_may_lack_pressings"`
	FoundByArtistBrowseWithArtistNotBrowsedWhole  int `json:"found_by_artist_browse_with_artist_not_browsed_whole"`
	FoundByArtistBrowseCreditingArtistWithoutMBID int `json:"found_by_artist_browse_crediting_artist_without_musicbrainz_id"`
	FoundByAlbumBrowse                            int `json:"found_by_album_browse"`
	AlreadyLabelledHere                           int `json:"already_carrying_a_label_here"`
}

// NamedCount is one row of a count by name.
type NamedCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// LabelSummary is one label with its reach among our artists and albums.
type LabelSummary struct {
	ID      string `json:"musicbrainz_label_id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Artists int    `json:"artists"`
	Albums  int    `json:"albums"`
}

// NameMatches compares our label names with the names of the labels found.
type NameMatches struct {
	Matches []NameMatch `json:"matches"`
	// Unmatched are our labels whose name no MusicBrainz label found has.
	Unmatched []LabelHere `json:"unmatched"`
	// MusicBrainzLabelsUnmatched counts labels found whose name none of
	// ours has.
	MusicBrainzLabelsUnmatched int `json:"musicbrainz_labels_matching_none_of_ours"`
}

// NameMatch is one of our labels and the labels found with its name.
type NameMatch struct {
	Here        LabelHere      `json:"label_here"`
	MusicBrainz []LabelSummary `json:"musicbrainz_labels"`
}

// OddNameGroup is the labels one odd-name rule finds.
type OddNameGroup struct {
	Rule   string         `json:"rule"`
	Labels []LabelSummary `json:"labels"`
}

// Disagreement counts the albums whose labelled pressings name different
// labels.
type Disagreement struct {
	Albums                 int `json:"albums"`
	WithOneLabelOnMajority int `json:"with_one_label_on_more_than_half"`
}

// LabelDetail is every label found, with the artists and albums of ours it
// touches.
type LabelDetail struct {
	ID             string `json:"musicbrainz_label_id"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	Disambiguation string `json:"disambiguation,omitempty"`
	ArtistIDs      []uint `json:"artist_ids"`
	AlbumIDs       []uint `json:"album_release_ids"`
	Pressings      int    `json:"pressings"`
}

// AlbumDetail is one covered album with what MusicBrainz returned for it.
type AlbumDetail struct {
	Album
	Lookup                 Lookup     `json:"lookup"`
	Pressings              []Pressing `json:"pressings"`
	ArtistsNotBrowsedWhole []uint     `json:"artists_not_browsed_whole"`
}

// labelAgg gathers one label's reach while the albums are walked.
type labelAgg struct {
	id, name, typ, disambiguation string
	// key is nameKey(name).
	key     string
	artists map[uint]bool
	albums  map[uint]bool
	// pressings holds the MusicBrainz release ids carrying the label, so a
	// pressing shared by two albums of one release group counts once.
	pressings     map[string]bool
	artistOwnName bool
}

func (l *labelAgg) summary() LabelSummary {
	return LabelSummary{ID: l.id, Name: l.name, Type: l.typ, Artists: len(l.artists), Albums: len(l.albums)}
}

// nameKey is the form names are compared in: trimmed and case-folded.
func nameKey(s string) string {
	return cases.Fold().String(strings.TrimSpace(s))
}

// Build computes the report from in.
func Build(in Input) Report {
	r := Report{
		Partial:       in.Run.Stopped || in.Run.ArtistsRemaining > 0 || in.Run.ArtistsBeyondLimit > 0 || in.Run.ArtistsNotInEarlierReport > 0,
		LookupsFailed: len(in.Run.ArtistsFailed) > 0 || in.Run.AlbumBrowsesFailed > 0,
		Definitions:   definitions,
		Run:           in.Run,
		Artists:       append([]Artist{}, in.Artists...),
		TopLabels:     []LabelSummary{},
		Labels:        []LabelDetail{},
		AlbumDetail:   []AlbumDetail{},
	}
	covered := make(map[uint]bool, len(in.Artists))
	for _, a := range in.Artists {
		covered[a.ID] = true
	}
	labels := map[string]*labelAgg{}
	// statuses counts each MusicBrainz release once, however many of our
	// albums share its release group.
	statuses := map[string]int{}
	statusCounted := map[string]bool{}
	for _, album := range in.Albums {
		lookup := in.Lookups[album.ReleaseID]
		if lookup.Lookup == "" {
			lookup.Lookup = LookupNotLookedUp
		}
		if lookup.Pressings == nil {
			lookup.Pressings = []Pressing{}
		}
		if lookup.ArtistsNotBrowsedWhole == nil {
			lookup.ArtistsNotBrowsedWhole = []uint{}
		}
		if album.LabelIDsHere == nil {
			album.LabelIDsHere = []uint{}
		}
		r.AlbumDetail = append(r.AlbumDetail, AlbumDetail{Album: album, Lookup: lookup.Lookup, Pressings: lookup.Pressings, ArtistsNotBrowsedWhole: lookup.ArtistsNotBrowsedWhole})
		r.Albums.Covered++
		if len(album.LabelIDsHere) > 0 {
			r.Albums.AlreadyLabelledHere++
		}
		switch lookup.Lookup {
		case LookupFailed:
			r.Albums.Failed++
			continue
		case LookupNotLookedUp:
			r.Albums.NotLookedUp++
			continue
		case LookupArtistBrowse:
			r.Albums.FoundByArtistBrowse++
			notWhole, withoutMBID := len(lookup.ArtistsNotBrowsedWhole) > 0, album.ArtistsWithoutMBID > 0
			if notWhole {
				r.Albums.FoundByArtistBrowseWithArtistNotBrowsedWhole++
			}
			if withoutMBID {
				r.Albums.FoundByArtistBrowseCreditingArtistWithoutMBID++
			}
			if notWhole || withoutMBID {
				r.Albums.FoundByArtistBrowseThatMayLackPressings++
			}
		case LookupAlbumBrowse:
			if len(lookup.Pressings) == 0 {
				r.Albums.NotFound++
				continue
			}
			r.Albums.FoundByAlbumBrowse++
		}

		ourNames := map[string]bool{}
		for _, id := range album.ArtistIDs {
			if n := in.ArtistNames[id]; n != "" {
				ourNames[nameKey(n)] = true
			}
		}
		labelled, labelledOfficial, jointCredit, onlyBracketed := false, false, false, true
		var labelSets []map[string]bool
		for _, p := range lookup.Pressings {
			if !statusCounted[p.ReleaseID] {
				statusCounted[p.ReleaseID] = true
				statuses[statusName(p.Status)]++
			}
			if len(p.Credits) > 1 {
				jointCredit = true
			}
			if len(p.Labels) == 0 {
				continue
			}
			creditNames := creditKeys(p.Credits)
			labelled = true
			if p.Status == OfficialStatus {
				labelledOfficial = true
			}
			set := map[string]bool{}
			for _, pl := range p.Labels {
				if set[pl.LabelID] {
					continue
				}
				set[pl.LabelID] = true
				if !bracketedPlaceholder(strings.TrimSpace(pl.Name)) {
					onlyBracketed = false
				}
				agg := labels[pl.LabelID]
				if agg == nil {
					agg = &labelAgg{id: pl.LabelID, name: pl.Name, key: nameKey(pl.Name), typ: pl.Type, disambiguation: pl.Disambiguation,
						artists: map[uint]bool{}, albums: map[uint]bool{}, pressings: map[string]bool{}}
					labels[pl.LabelID] = agg
				}
				agg.pressings[p.ReleaseID] = true
				agg.albums[album.ReleaseID] = true
				for _, id := range album.ArtistIDs {
					if covered[id] {
						agg.artists[id] = true
					}
				}
				if key := nameKey(pl.Name); key != "" && (ourNames[key] || creditNames[key]) {
					agg.artistOwnName = true
				}
			}
			labelSets = append(labelSets, set)
		}
		if labelled {
			r.Albums.WithLabel++
			if onlyBracketed {
				r.Albums.WithOnlyBracketedLabels++
			}
			if !labelledOfficial {
				r.AlbumsLosingLabelsIfOfficialOnly++
			}
		} else {
			r.Albums.WithoutLabel++
		}
		if jointCredit {
			r.AlbumsWithJointCredits++
		}
		if setsDisagree(labelSets) {
			r.PressingsDisagree.Albums++
			if hasMajorityLabel(labelSets) {
				r.PressingsDisagree.WithOneLabelOnMajority++
			}
		}
	}

	aggs := sortedLabels(labels)
	r.DistinctLabels = len(aggs)
	r.LabelsByType = countBy(aggs, func(l *labelAgg) string { return typeName(l.typ) })
	r.LabelsByArtistBand = bandCounts(aggs)
	for i, l := range aggs {
		if i == TopLabelsByArtists {
			break
		}
		r.TopLabels = append(r.TopLabels, l.summary())
	}
	r.LabelsHere = matchNames(in.Labels, aggs)
	r.OddNames = oddNames(aggs)
	r.PressingsByStatus = sortedCounts(statuses)
	for _, l := range aggs {
		r.Labels = append(r.Labels, LabelDetail{
			ID: l.id, Name: l.name, Type: l.typ, Disambiguation: l.disambiguation,
			ArtistIDs: sortedIDs(l.artists), AlbumIDs: sortedIDs(l.albums), Pressings: len(l.pressings),
		})
	}
	return r
}

// creditKeys holds the name keys of a pressing's credit: each name as
// credited and each artist's MusicBrainz name. A label counts as an artist's
// own name when its key is here or among our credited artists' names.
func creditKeys(credits []Credit) map[string]bool {
	keys := make(map[string]bool, 2*len(credits))
	for _, c := range credits {
		keys[nameKey(c.Name)] = true
		keys[nameKey(c.ArtistName)] = true
	}
	return keys
}

// setsDisagree reports whether the label sets are not all equal.
func setsDisagree(sets []map[string]bool) bool {
	for _, s := range sets {
		if !sameSet(sets[0], s) {
			return true
		}
	}
	return false
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// hasMajorityLabel reports whether one label id is in more than half of sets.
func hasMajorityLabel(sets []map[string]bool) bool {
	counts := map[string]int{}
	for _, s := range sets {
		for id := range s {
			counts[id]++
			if counts[id]*2 > len(sets) {
				return true
			}
		}
	}
	return false
}

// sortedLabels orders labels by artists connected, then albums, then name,
// then id, all descending in reach and ascending in name.
func sortedLabels(m map[string]*labelAgg) []*labelAgg {
	out := make([]*labelAgg, 0, len(m))
	for _, l := range m {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if len(a.artists) != len(b.artists) {
			return len(a.artists) > len(b.artists)
		}
		if len(a.albums) != len(b.albums) {
			return len(a.albums) > len(b.albums)
		}
		if a.key != b.key {
			return a.key < b.key
		}
		return a.id < b.id
	})
	return out
}

func bandCounts(aggs []*labelAgg) []NamedCount {
	out := make([]NamedCount, len(ArtistBands))
	for i, b := range ArtistBands {
		out[i].Name = b.Name
	}
	for _, l := range aggs {
		n := len(l.artists)
		for i, b := range ArtistBands {
			if n >= b.Min && (b.Max == 0 || n <= b.Max) {
				out[i].Count++
				break
			}
		}
	}
	return out
}

func matchNames(here []LabelHere, aggs []*labelAgg) NameMatches {
	byName := map[string][]*labelAgg{}
	for _, l := range aggs {
		byName[l.key] = append(byName[l.key], l)
	}
	ours := map[string]bool{}
	m := NameMatches{Matches: []NameMatch{}, Unmatched: []LabelHere{}}
	sorted := append([]LabelHere(nil), here...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, h := range sorted {
		key := nameKey(h.Name)
		found := byName[key]
		if key == "" || len(found) == 0 {
			m.Unmatched = append(m.Unmatched, h)
			continue
		}
		ours[key] = true
		match := NameMatch{Here: h}
		for _, l := range found {
			match.MusicBrainz = append(match.MusicBrainz, l.summary())
		}
		m.Matches = append(m.Matches, match)
	}
	for _, l := range aggs {
		if !ours[l.key] {
			m.MusicBrainzLabelsUnmatched++
		}
	}
	return m
}

func oddNames(aggs []*labelAgg) []OddNameGroup {
	groups := make([]OddNameGroup, len(oddNameRules))
	for i, rule := range oddNameRules {
		groups[i] = OddNameGroup{Rule: rule.name, Labels: []LabelSummary{}}
		for _, l := range aggs {
			if rule.hit(l, strings.TrimSpace(l.name)) {
				groups[i].Labels = append(groups[i].Labels, l.summary())
			}
		}
	}
	return groups
}

func countBy(aggs []*labelAgg, key func(*labelAgg) string) []NamedCount {
	m := map[string]int{}
	for _, l := range aggs {
		m[key(l)]++
	}
	return sortedCounts(m)
}

// sortedCounts orders counts largest first, then by name.
func sortedCounts(m map[string]int) []NamedCount {
	out := make([]NamedCount, 0, len(m))
	for name, n := range m {
		out = append(out, NamedCount{Name: name, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func sortedIDs(m map[uint]bool) []uint {
	out := make([]uint, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func statusName(s string) string {
	if strings.TrimSpace(s) == "" {
		return NoStatus
	}
	return s
}

func typeName(s string) string {
	if strings.TrimSpace(s) == "" {
		return NoType
	}
	return s
}
