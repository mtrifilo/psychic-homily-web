// Package albums is what propose-musicbrainz-albums and apply-musicbrainz-albums
// share: the report of the albums and EPs by artists of ours that the MusicBrainz
// download has and we lack, its reader, and the rules by which a title is one that
// we have.
package albums

import (
	"time"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// Reason says why an album is held back and not proposed.
type Reason string

const (
	// ArtistBlocked: a file of excluded albums names it together with an artist of
	// ours whom it credits.
	ArtistBlocked Reason = "album_excluded_for_the_artist"
	// PossibleMatch: we have an album without a MusicBrainz id, or with one that the
	// download lacks, by the same artist and with the same or nearly the same title,
	// or by nobody and with the same.
	PossibleMatch Reason = "possible_match"
	// SameAlbumHere: we have an album with the title and type under another id, by
	// the artist or by another of ours with nearly the name, so MusicBrainz may have
	// the one album twice. The year does not
	// matter: the second entry can be dated by a reissue.
	SameAlbumHere Reason = "same_title_and_type_here"
	// SameAlbumListed: the same of another album in this report. All of them are
	// held back.
	SameAlbumListed Reason = "same_title_and_type_in_this_report"
	// OnExcludedRelease: a release of ours has the album's id, and a file of
	// excluded releases names it, so it may be there for the wrong artist.
	OnExcludedRelease Reason = "here_on_an_excluded_release"
	// NoID, SharedID, UnknownID and Excluded are about another artist of ours whom
	// the credit names: saved without that artist, the album would lack a credit.
	NoID      = Reason(mbtool.NoID)
	SharedID  = Reason(mbtool.SharedID)
	UnknownID = Reason(mbtool.UnknownID)
	Excluded  = Reason(mbtool.Excluded)
	// OtherHasName: the artist of ours with the MusicBrainz id does not have the
	// credited name, and another of ours does, so the id may be on the wrong one.
	OtherHasName Reason = "another_artist_has_the_name"
	// OnlyFeatured: every artist of ours on it is a guest, also those in doubt.
	OnlyFeatured Reason = "our_artists_are_only_guests"
	// NoOfficialPressing: it has pressings that are not bootlegs, and none of them
	// is official, such as one that was cancelled.
	NoOfficialPressing Reason = "no_official_pressing"
	// UncertainDate: a pressing of another status is from an earlier year than its
	// first official date. For the era New an official pressing without a date is
	// enough, since the album would count as new.
	UncertainDate Reason = "may_be_older_than_its_date"
	// UnclearWord: a joining word of the credit says nothing certain of the roles.
	UnclearWord Reason = "unclear_joining_word"
	// UnconfirmedWord: a joining word looks like one that joins equals, but is not
	// part of the decided rule.
	UnconfirmedWord Reason = "unconfirmed_joining_word"
)

// Reasons are in the order in which the first one of an album is chosen.
var Reasons = []Reason{ArtistBlocked, PossibleMatch, SameAlbumHere, SameAlbumListed, OnExcludedRelease, NoID, UnknownID, SharedID, Excluded, OtherHasName, OnlyFeatured, NoOfficialPressing, UncertainDate, UnclearWord, UnconfirmedWord}

// Era is the part of the list an album is in.
type Era string

const (
	New     Era = "new"
	Older   Era = "older"
	Undated Era = "undated"
)

// Eras are in the order of the list.
var Eras = []Era{New, Older, Undated}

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
	// NewFromYear is the first year of the era New.
	NewFromYear           int      `json:"new_from_year"`
	ExclusionFiles        []string `json:"exclusion_files"`
	ReleaseExclusionFiles []string `json:"release_exclusion_files"`
	AlbumExclusionFiles   []string `json:"album_exclusion_files"`
	// FieldExclusions counts the entries on one field of an artist, which count for
	// nothing here.
	FieldExclusions int `json:"exclusions_on_one_field"`
	// ExcludedGone are the excluded artists that this database does not have,
	// ExcludedAlbumsGone those with an excluded album, and ExcludedReleasesGone the
	// excluded releases.
	ExcludedGone         []mbtool.GoneArtist `json:"excluded_artists_not_in_database"`
	ExcludedAlbumsGone   []mbtool.GoneArtist `json:"artists_with_excluded_albums_not_in_database"`
	ExcludedReleasesGone []uint              `json:"excluded_releases_not_in_database"`
	Upcoming             string              `json:"upcoming_rule"`
	Rules                []string            `json:"rules"`
	Counts               Counts              `json:"counts"`
	// Labels has a row for each MusicBrainz label with a name like one of ours.
	Labels []LabelRow `json:"labels"`
	// LabelsUnmatched are ours without a row: no MusicBrainz label is named like
	// them, or it is certain to be another one of ours.
	LabelsUnmatched []OurLabel `json:"our_labels_without_a_match"`
	Sample          Sample     `json:"sample"`
	// Proposed and Held are in one order: by era; then the artists with an upcoming
	// show, the soonest first, then the others by id; then by date, and by title.
	// An album by several artists of ours stands with the first of them.
	Proposed []Album `json:"proposed"`
	Held     []Album `json:"held"`
	// ByStrangers are the albums of the era New on a label like one of ours, of
	// whose artists we have none.
	ByStrangers []StrangerAlbum `json:"new_albums_by_artists_we_lack"`
}

// Album is one album or EP that no release of ours has the id of.
type Album struct {
	// ReleaseGroupID is the current MusicBrainz id.
	ReleaseGroupID string `json:"release_group_id"`
	Title          string `json:"title"`
	// Type is what would be stored: "lp" or "ep".
	Type string `json:"type"`
	Era  Era    `json:"era"`
	Date Date   `json:"date"`
	// Credit is the whole credit as it is printed.
	Credit string `json:"credit"`
	// Artists are the credited artists of ours with a safe id, in the order of the
	// credit, and InDoubt those whose id or name leaves a doubt, who hold it back.
	Artists []Artist  `json:"artists"`
	InDoubt []Doubted `json:"artists_of_ours_in_doubt,omitempty"`
	// NotOurs are the credited artists we do not have. None is proposed.
	NotOurs []Stranger `json:"artists_we_lack"`
	// HeldWord is the word of the credit behind UnclearWord or UnconfirmedWord.
	HeldWord  string    `json:"held_word,omitempty"`
	Pressings Pressings `json:"pressings"`
	Label     Label     `json:"label"`
	// DateDoubt says why the album can be older than Date, or is empty.
	DateDoubt string `json:"may_be_older_because,omitempty"`
	// Announceable is whether catalog.ReleaseAnnounceable would call the album new
	// at the time of the report, stored as Date says. NotAnnounceable is its reason
	// for a no.
	Announceable    bool   `json:"announceable"`
	NotAnnounceable string `json:"not_announceable_reason,omitempty"`
	// SameTitle are releases of ours by one of the artists that have the title and
	// the id of another album, such as an EP named like the LP.
	SameTitle []Release `json:"same_title_here,omitempty"`
	// SameTitleListed are the ids of the other albums in this report by one of the
	// artists and with the title: an EP and an LP, or one album twice in MusicBrainz.
	SameTitleListed []string `json:"same_title_in_this_report,omitempty"`
	// PossibleMatches are the releases behind PossibleMatch.
	PossibleMatches []Release `json:"possible_matches,omitempty"`
	// Reasons are why it is held back, in the order of Reasons, and Why says more
	// in words. Both are empty for a proposal.
	Reasons []Reason `json:"reasons,omitempty"`
	Why     []string `json:"why,omitempty"`
}

// Date is the earliest date of the official pressings, as far as it is known.
type Date struct {
	// Value is "2026-03-14", "2026-03", "2026" or empty, and Precision "full",
	// "month", "year" or "none".
	Value     string `json:"value"`
	Precision string `json:"precision"`
	// ReleaseDate and ReleaseYear are what could be stored: the column for the date
	// takes whole days only, so a month is lost there and never made into a day.
	ReleaseDate *string `json:"release_date"`
	ReleaseYear *int    `json:"release_year"`
}

type Artist struct {
	mbtool.OurArtist
	// Role is what would be stored: "main" or "featured". It is empty where the
	// joining words give none.
	Role string `json:"role,omitempty"`
	// Position is the place in the credit, from 0.
	Position   int    `json:"position_in_credit"`
	CreditedAs string `json:"credited_as"`
	// TheirID, TheirName and Disambiguation are of MusicBrainz's artist now.
	TheirID        string `json:"musicbrainz_current_id"`
	TheirName      string `json:"musicbrainz_name"`
	Disambiguation string `json:"disambiguation"`
	// NameDiffers is set when Name is not TheirName, whatever the credit says.
	NameDiffers bool `json:"name_differs"`
}

// Doubted is an artist of ours who may be the credited one.
type Doubted struct {
	ArtistID   uint             `json:"artist_id"`
	Name       string           `json:"name"`
	CreditedAs string           `json:"credited_as"`
	Role       string           `json:"role,omitempty"`
	Position   int              `json:"position_in_credit"`
	Doubts     []mbtool.IDDoubt `json:"doubts"`
}

type Stranger struct {
	MBID           string `json:"musicbrainz_id"`
	Name           string `json:"name"`
	CreditedAs     string `json:"credited_as"`
	Role           string `json:"role,omitempty"`
	Position       int    `json:"position_in_credit"`
	Disambiguation string `json:"disambiguation"`
}

// Pressings counts MusicBrainz's releases of the album.
type Pressings struct {
	Official int `json:"official"`
	// OfficialUndated counts the official ones without a date.
	OfficialUndated int `json:"official_without_a_date"`
	// Other counts the rest by status, "none" being no status.
	Other map[string]int `json:"other,omitempty"`
	// EarliestOther is the first date of the rest, bootlegs left out.
	EarliestOther string `json:"earliest_other_date,omitempty"`
}

// LabelState says what the pressings say of the album's label.
type LabelState string

const (
	// NoLabelOfOurs: none of the labels is named like one of ours.
	NoLabelOfOurs LabelState = "none_of_ours"
	// OneLabel: exactly one is ours for certain, and it is proposed.
	OneLabel LabelState = "one"
	// SeveralLabels: more than one could be ours. Which one an album shows is not
	// decided.
	SeveralLabels LabelState = "several"
	// UncertainLabel: one could be ours, by a name that does not show it.
	UncertainLabel LabelState = "uncertain"
)

// Label is what the album's pressings, bootlegs left out, say of its label.
type Label struct {
	State LabelState `json:"state"`
	// Proposed is set for OneLabel only.
	Proposed *OurLabel `json:"proposed"`
	// Candidates are the labels named like one of ours.
	Candidates []LabelMatch `json:"candidates,omitempty"`
	// WithoutPage are the names of the real labels that are not like one of ours.
	WithoutPage []string `json:"real_labels_without_a_page,omitempty"`
}

type OurLabel struct {
	LabelID uint   `json:"label_id"`
	Name    string `json:"name"`
}

// Likeness says how the name of a MusicBrainz label is like one of ours.
type Likeness string

const (
	// SameName: they are the same, and no other label on either side has it.
	SameName Likeness = "same_name"
	// OtherKind: they are the same, and no other label has it, but MusicBrainz's is
	// a distributor, publisher or other company, or stands for no label.
	OtherKind Likeness = "other_kind"
	// NameTwin: they are the same, and another label has the name too.
	NameTwin Likeness = "name_twin"
	// NearName: they are the same without words such as "Records" at the end, and
	// no label has the whole name alone.
	NearName Likeness = "near_name"
)

// LabelMatch is a MusicBrainz label that is, or could be, one of ours.
type LabelMatch struct {
	OurLabel
	MBID     string   `json:"musicbrainz_label_id"`
	Name     string   `json:"musicbrainz_name"`
	Likeness Likeness `json:"likeness"`
}

// LabelRow counts the albums on one LabelMatch. An album on several labels counts
// for each.
type LabelRow struct {
	LabelMatch
	Type           string `json:"musicbrainz_type"`
	Disambiguation string `json:"disambiguation"`
	// New counts all albums and EPs of the era New on the label. The next ones are
	// parts of it, which with Proposed add up to it: those we have, those in Held,
	// those of ByStrangers, those of artists of ours of whom none has a safe id, and
	// those that credit nobody in particular, such as Various Artists.
	New            int `json:"new_albums"`
	NewHere        int `json:"new_albums_we_have"`
	NewHeld        int `json:"new_albums_held"`
	NewByStrangers int `json:"new_albums_by_artists_we_lack"`
	NewByDoubted   int `json:"new_albums_by_artists_without_a_safe_id"`
	NewByNobody    int `json:"new_albums_by_nobody_in_particular"`
	// Proposed counts proposals by era.
	Proposed map[Era]int `json:"proposed"`
}

type StrangerAlbum struct {
	ReleaseGroupID string       `json:"release_group_id"`
	Title          string       `json:"title"`
	Type           string       `json:"type"`
	Date           Date         `json:"date"`
	Credit         string       `json:"credit"`
	Labels         []LabelMatch `json:"labels"`
	// DateDoubt is that of Album.
	DateDoubt string `json:"may_be_older_because,omitempty"`
}

// Release is one of ours.
type Release struct {
	ReleaseID uint   `json:"release_id"`
	Title     string `json:"title"`
	Slug      string `json:"slug"`
	Type      string `json:"type"`
	Year      *int   `json:"year"`
	// Artists are the names of its artists here. Releases are also looked up by
	// name, so none of them has to be an artist of the album.
	Artists []string `json:"artists" gorm:"-"`
	// ReleaseGroupID is the stored id, which can be an old one, or empty.
	ReleaseGroupID string `json:"release_group_id"`
}

type Counts struct {
	Artists int `json:"our_artists"`
	// ArtistsSafe counts those whose albums are looked at, and ArtistsDoubted the
	// others by each doubt they have.
	ArtistsSafe    int                    `json:"artists_with_a_safe_id"`
	ArtistsDoubted map[mbtool.IDDoubt]int `json:"artists_passed_over"`
	// Releases counts ours, and the next two parts of them.
	Releases          int `json:"our_releases"`
	ReleasesWithoutID int `json:"our_releases_without_a_release_group_id"`
	ReleasesUnknownID int `json:"our_releases_with_an_id_not_in_download"`
	// ExcludedAlbumsUnknown counts the excluded albums that the download lacks.
	ExcludedAlbumsUnknown int `json:"excluded_albums_not_in_download"`
	// Credited counts the release groups that credit an artist with a safe id. The
	// next ones, up to NothingButBootlegs, are left out of it one after the other,
	// and what remains is Proposed and Held.
	Credited int `json:"release_groups"`
	// OtherTypes counts those that are neither album nor EP, by type.
	OtherTypes    map[string]int `json:"left_out_by_primary_type"`
	SecondaryType int            `json:"left_out_with_a_secondary_type"`
	Had           int            `json:"left_out_we_have_it"`
	NoPressing    int            `json:"left_out_without_a_pressing"`
	// NothingButBootlegs counts those with bootlegs and pseudo-releases alone.
	NothingButBootlegs int `json:"left_out_only_bootlegs"`

	Proposed map[Era]Group `json:"proposed"`
	ByYear   []Year        `json:"proposed_by_year"`
	// ByLabel counts the proposals with a proposed label. Each has one.
	ByLabel []LabelCount `json:"proposed_by_label"`
	// Held counts held albums by their first reason, so they add up. HeldAny
	// counts them by each reason they have, and HeldNew those of the era New by
	// the first.
	Held    map[Reason]int `json:"held"`
	HeldAny map[Reason]int `json:"held_by_any_reason"`
	HeldNew map[Reason]int `json:"held_new"`
	// HeldWords counts the albums held by UnclearWord or UnconfirmedWord first.
	HeldWords map[string]int `json:"held_joining_words"`
}

// Group counts proposed albums.
type Group struct {
	Albums int `json:"albums"`
	// Upcoming counts those of an artist with an upcoming show.
	Upcoming        int `json:"albums_with_upcoming_show"`
	Artists         int `json:"artists"`
	ArtistsUpcoming int `json:"artists_with_upcoming_show"`
	// Announceable counts those that would be called new, and NotAnnounceable the
	// others by the reason.
	Announceable    int            `json:"announceable"`
	NotAnnounceable map[string]int `json:"not_announceable"`
	ByType          map[string]int `json:"by_type"`
	ByPrecision     map[string]int `json:"by_date_precision"`
	// AnnounceableBy counts Announceable by the precision of the date.
	AnnounceableBy map[string]int     `json:"announceable_by_date_precision"`
	ByLabel        map[LabelState]int `json:"by_label"`
	// WithoutPage counts those with a real label and none named like one of ours.
	WithoutPage int `json:"with_a_real_label_and_none_of_ours"`
	// WithStranger counts those that also credit an artist we lack.
	WithStranger int `json:"with_an_artist_we_lack"`
	SeveralOfUs  int `json:"with_several_artists_of_ours"`
	NameDiffers  int `json:"with_an_artist_of_another_name"`
	DateDoubted  int `json:"with_a_doubt_about_the_date"`
	SameTitle    int `json:"with_the_title_of_another_album_here"`
	// SameTitleListed counts those that have Album.SameTitleListed.
	SameTitleListed int `json:"with_the_title_of_another_in_this_report"`
}

// Year counts the proposals of one year, 0 being no date.
type Year struct {
	Year int `json:"year"`
	// Upcoming counts those of an artist with an upcoming show, Others the rest.
	Upcoming int `json:"with_upcoming_show"`
	Others   int `json:"others"`
}

// LabelCount counts the proposals that would get one label of ours.
type LabelCount struct {
	OurLabel
	Albums map[Era]int `json:"albums"`
}

// Sample is drawn from the proposals, half from the era New.
type Sample struct {
	Seed   uint64         `json:"seed"`
	Albums []SampledAlbum `json:"albums"`
}

// SampledAlbum has a Verdict for a person to fill in.
type SampledAlbum struct {
	Album
	Verdict string `json:"verdict"`
}
