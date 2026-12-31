// Package credits is the file propose-musicbrainz-credits writes: which artists
// of ours the MusicBrainz download credits on an album of ours that lacks them.
// apply-musicbrainz-credits reads it.
package credits

import (
	"time"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// Reason says why a missing credit is held back and not proposed.
type Reason string

const (
	// NoID: an artist of ours has the name, and no MusicBrainz id to show that it
	// is the same act.
	NoID = Reason(mbtool.NoID)
	// SharedID: several of our artists have the id.
	SharedID = Reason(mbtool.SharedID)
	// UnknownID: the download lacks the id that our artist with the name has.
	UnknownID = Reason(mbtool.UnknownID)
	// Excluded: an exclusion file names the artist.
	Excluded = Reason(mbtool.Excluded)
	// SameName: the album already credits another entry of ours with that name, or
	// with one that differs only in accents, spaces or punctuation.
	SameName Reason = "credited_under_the_same_name"
	// AlbumExcluded: a file of excluded releases names the album.
	AlbumExcluded Reason = "album_excluded"
	// AlbumUnsafe: an artist credited on the album now is SharedID, Excluded or
	// OtherHasName, so the album itself may be the wrong act's.
	AlbumUnsafe Reason = "album_credits_an_unsafe_artist"
	// OtherHasName: another artist of ours has the credited name, and the one with
	// the id does not, so the id may be on the wrong one.
	OtherHasName Reason = "another_artist_has_the_name"
	// AlbumUnconfirmed: the album has no artist, or one that MusicBrainz credits
	// neither by id nor as a part of a joint entry. The album may be the wrong
	// act's, or that artist a second entry for the missing one.
	AlbumUnconfirmed Reason = "album_artists_not_confirmed"
	// Compilation: MusicBrainz or we call the album a compilation.
	Compilation Reason = "compilation"
	// UnclearWord: a joining word of the credit says nothing certain of the roles.
	UnclearWord Reason = "unclear_joining_word"
	// UnconfirmedWord: a joining word looks like one that joins equals, but is not
	// part of the decided rule.
	UnconfirmedWord Reason = "unconfirmed_joining_word"
)

// Reasons are in the order in which the first one of a credit is chosen.
var Reasons = []Reason{NoID, UnknownID, SharedID, Excluded, SameName, OtherHasName, AlbumExcluded, AlbumUnsafe, AlbumUnconfirmed, Compilation, UnclearWord, UnconfirmedWord}

// CompilationType is what MusicBrainz calls a compilation.
const CompilationType = "Compilation"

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
	// ExclusionFiles and ReleaseExclusionFiles are the paths given with --exclude
	// and --exclude-releases.
	ExclusionFiles        []string `json:"exclusion_files"`
	ReleaseExclusionFiles []string `json:"release_exclusion_files"`
	// FieldExclusions counts the entries on one field, which hold back nothing here.
	FieldExclusions int `json:"exclusions_on_one_field"`
	// ExcludedGone are the excluded artists that this database does not have, such
	// as one joined into its duplicate, and whom of ours the exclusion counts for
	// instead. ExcludedReleasesUnread are the excluded releases that were not looked
	// at: gone, or without a release group id.
	ExcludedGone           []mbtool.GoneArtist `json:"excluded_artists_not_in_database"`
	ExcludedReleasesUnread []uint              `json:"excluded_releases_not_looked_at"`
	Upcoming               string              `json:"upcoming_rule"`
	Rules                  []string            `json:"rules"`
	Counts                 Counts              `json:"counts"`
	Sample                 Sample              `json:"sample"`
	// Proposed and Held are in one order: the artists with an upcoming show, the
	// soonest first, then the others by id; the albums of one artist by id.
	Proposed []Credit `json:"proposed"`
	Held     []Credit `json:"held"`
	// JointEntries are artists of ours without a MusicBrainz id that stand for two
	// or more of the artists of an album under one name.
	JointEntries []JointEntry `json:"joint_entries"`
	// NotInDownload are the albums whose release group id the download lacks.
	NotInDownload []Album `json:"not_in_download"`
}

type Album struct {
	ReleaseID uint   `json:"release_id"`
	Title     string `json:"title"`
	Slug      string `json:"slug"`
	Type      string `json:"type"`
	// ReleaseGroupID is the stored id, which can be an old one.
	ReleaseGroupID string `json:"release_group_id"`
}

type Artist = mbtool.OurArtist

// Credit is one artist of ours that an album of ours lacks.
type Credit struct {
	Album  Album  `json:"album"`
	Artist Artist `json:"artist"`
	// Role is what would be stored: "main" or "featured". It is empty where the
	// joining words give none.
	Role string `json:"role,omitempty"`
	// Word is the joining word that decided the role.
	Word string `json:"joining_word"`
	// HeldWord is the word of the credit behind UnclearWord or UnconfirmedWord. It
	// can stand between two other names.
	HeldWord    string      `json:"held_word"`
	MusicBrainz MusicBrainz `json:"musicbrainz"`
	// Namesakes are our other artists with the name and no MusicBrainz id to
	// trust: perhaps second entries for the same act.
	Namesakes []Namesake `json:"namesakes,omitempty"`
	// CreditedNow are the artists the album has.
	CreditedNow []CreditedNow `json:"credited_now"`
	// Reasons are why it is held back, in the order of Reasons, and Why says more
	// in words. Both are empty for a proposal.
	Reasons []Reason `json:"reasons,omitempty"`
	Why     []string `json:"why,omitempty"`
}

// MusicBrainz is what the download has for a Credit.
type MusicBrainz struct {
	// ReleaseGroupID and ArtistID are current ids.
	ReleaseGroupID string   `json:"release_group_id"`
	Title          string   `json:"title"`
	TitleDiffers   bool     `json:"title_differs"`
	SecondaryTypes []string `json:"secondary_types"`
	// Credit is the whole credit as it is printed.
	Credit string `json:"credit"`
	// Position is the artist's place in Credit, from 0. It is no place among the
	// artists that our album has.
	Position   int    `json:"position_in_credit"`
	ArtistID   string `json:"artist_id"`
	Name       string `json:"name"`
	CreditedAs string `json:"credited_as"`
	// NameDiffers is set when our artist has neither Name nor CreditedAs. In the
	// report of propose-musicbrainz-albums, Name alone counts.
	NameDiffers bool `json:"name_differs"`
	// ByNameOnly is set when our artist does not have ArtistID, only the name.
	ByNameOnly     bool   `json:"matched_by_name_only"`
	Disambiguation string `json:"disambiguation"`
}

type Namesake struct {
	ArtistID uint   `json:"artist_id"`
	Name     string `json:"name"`
}

type CreditedNow struct {
	ArtistID uint   `json:"artist_id"`
	Name     string `json:"name"`
	// MBID is the stored MusicBrainz id, as Artist has it.
	MBID  string   `json:"musicbrainz_id"`
	Roles []string `json:"roles"`
	// InCredit is set when MusicBrainz credits the artist's id on the album.
	InCredit bool `json:"in_musicbrainz_credit"`
}

type JointEntry struct {
	ArtistID uint    `json:"artist_id"`
	Name     string  `json:"name"`
	Albums   []Album `json:"albums"`
}

type Counts struct {
	// Albums counts our releases with a release group id, and the next ones
	// parts of them.
	Albums              int `json:"albums"`
	AlbumsNotInDownload int `json:"albums_not_in_download"`
	AlbumsWithOldID     int `json:"albums_with_an_old_release_group_id"`
	AlbumsByVarious     int `json:"albums_with_a_special_purpose_artist"`
	AlbumsBySeveral     int `json:"albums_with_several_artists"`
	// AlbumsOfJointEntry counts those that one of JointEntries holds.
	AlbumsOfJointEntry int `json:"albums_of_a_joint_entry"`
	ArtistIDsUnknown   int `json:"our_artist_ids_not_in_download"`
	// AlreadyCredited counts credits of MusicBrainz that the album has: by an artist
	// with the id or the name and nothing known against it, or by one with something
	// against it when no other artist of ours could be meant.
	AlreadyCredited int `json:"already_credited"`
	// NotOurs counts credits of MusicBrainz for artists we do not have, by id or,
	// where our artist has no id to trust, by name.
	NotOurs int `json:"not_our_artists"`
	// RolesDiffer counts credits the album has in another role than the joining
	// word gives, as "ours, theirs". They are left as they are.
	RolesDiffer map[string]int `json:"roles_differ"`

	Proposed         Group `json:"proposed"`
	ProposedUpcoming Group `json:"proposed_with_upcoming_show"`
	// Held counts held credits by their first reason, so they add up. HeldAny
	// counts them by each reason they have.
	Held         map[Reason]int `json:"held"`
	HeldAny      map[Reason]int `json:"held_by_any_reason"`
	HeldUpcoming map[Reason]int `json:"held_with_upcoming_show"`
	// HeldWords counts the credits held by UnclearWord or UnconfirmedWord first,
	// by the word.
	HeldWords map[Reason]map[string]int `json:"held_joining_words"`
}

// Group counts proposed credits.
type Group struct {
	Credits int            `json:"credits"`
	Artists int            `json:"artists"`
	Albums  int            `json:"albums"`
	ByRole  map[string]int `json:"by_role"`
	// ByWord has the joining word that decided, "" for an album by one artist.
	ByWord       map[string]int `json:"by_joining_word"`
	NameDiffers  int            `json:"name_differs"`
	TitleDiffers int            `json:"title_differs"`
	// WithNamesake counts the credits that have Namesakes.
	WithNamesake int `json:"with_namesake"`
}

// Sample is drawn from the proposals, half from each role. It is for a check by
// hand, which fills in each verdict in a copy: apply-musicbrainz-credits refuses a
// report with a verdict in it.
type Sample struct {
	Seed    uint64          `json:"seed"`
	Credits []SampledCredit `json:"credits"`
}

type SampledCredit struct {
	Credit
	Verdict string `json:"verdict"`
}
