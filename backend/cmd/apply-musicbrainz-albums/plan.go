package main

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// change is one release, created by a save and deleted by its undo.
type change struct {
	// ReleaseID is 0 in the plan of a save; a confirmed run fills it in.
	ReleaseID      uint             `json:"release_id"`
	ReleaseGroupID string           `json:"release_group_id"`
	Title          string           `json:"title"`
	Type           string           `json:"type"`
	ReleaseDate    *string          `json:"release_date"`
	ReleaseYear    *int             `json:"release_year"`
	Artists        []credit         `json:"artists"`
	Label          *albums.OurLabel `json:"label"`
	// Roundup is whether the album goes in the weekly roundup of the artists'
	// followers.
	Roundup bool `json:"roundup"`
	// LabelRoundup is whether it goes in that of the label's followers.
	LabelRoundup bool `json:"label_roundup,omitempty"`
	// OtherArtists is whether MusicBrainz credits artists whom we lack too.
	OtherArtists bool `json:"other_artists,omitempty"`
}

type credit struct {
	ArtistID uint   `json:"artist_id"`
	Name     string `json:"name"`
	Role     string `json:"role"`
}

func (c change) String() string {
	when := "no date"
	switch {
	case c.ReleaseDate != nil:
		when = *c.ReleaseDate
	case c.ReleaseYear != nil:
		when = fmt.Sprintf("%d, no day", *c.ReleaseYear)
	}
	var by []string
	for _, a := range c.Artists {
		by = append(by, fmt.Sprintf("artist %d %q %s", a.ArtistID, a.Name, a.Role))
	}
	out := fmt.Sprintf("%s %q (%s, %s) by %s", c.ReleaseGroupID, c.Title, c.Type, when, strings.Join(by, ", "))
	if c.ReleaseID != 0 {
		out = fmt.Sprintf("release %d, ", c.ReleaseID) + out
	}
	if c.Label != nil {
		out += fmt.Sprintf(", label %d %q", c.Label.LabelID, c.Label.Name)
	}
	if c.Roundup {
		out += ", in the roundup"
	}
	if c.LabelRoundup {
		out += ", in the label roundup"
	}
	return out
}

// skip is an album the source names that is left as it is.
type skip struct {
	ReleaseGroupID string
	Title          string
	Reason         string
}

// plan is everything a confirmed run writes, and what it leaves out.
type plan struct {
	Kind    string
	Changes []change
	Skips   []skip
	// Here counts the albums that we have by now, and Later those that --limit
	// leaves for another run.
	Here, Later int
	// ExcludedGone, of a save, are the excluded artists that we do not have.
	ExcludedGone []mbtool.GoneArtist
	// Records counts the records of earlier runs that a save was given, and
	// Unrecorded those of Here that are in none of them.
	Records, Unrecorded int
}

func (p plan) PlanKind() string      { return p.Kind }
func (p plan) PlanChanges() []change { return p.Changes }

func (p plan) Digest(target string) (string, error) {
	return mbtool.DigestOf(fmt.Sprintf("%s%d-skip%d", p.Kind, len(p.Changes), len(p.Skips)), target, p)
}

// Write makes exactly the plan's changes, or returns an error for the caller to
// roll back on.
func (p plan) Write(tx *gorm.DB) error {
	if p.Kind == mbtool.KindUndo {
		return catalog.DeleteUnreferencedReleases(tx, releaseIDs(p.Changes))
	}
	return p.create(tx)
}

func releaseIDs(changes []change) []uint {
	ids := make([]uint, len(changes))
	for i, c := range changes {
		ids[i] = c.ReleaseID
	}
	return ids
}

// checkRecord refuses a record that this command cannot have written.
func checkRecord(r mbtool.Record[change]) error {
	if r.Kind != mbtool.KindSave && r.Kind != mbtool.KindUndo {
		return fmt.Errorf("it records %q, neither a save nor an undo", r.Kind)
	}
	releases, groups := map[uint]bool{}, map[string]bool{}
	for _, c := range r.Changes {
		switch {
		case c.ReleaseID == 0:
			return fmt.Errorf("album %q has no release id", c.ReleaseGroupID)
		case !utils.IsValidMBID(c.ReleaseGroupID) || c.ReleaseGroupID != mbdump.IDKey(c.ReleaseGroupID):
			return fmt.Errorf("release %d has no well-formed MusicBrainz id", c.ReleaseID)
		case c.Title == "" || c.Type == "" || len(c.Artists) == 0:
			return fmt.Errorf("release %d has no title, type or artist", c.ReleaseID)
		case releases[c.ReleaseID] || groups[c.ReleaseGroupID]:
			return fmt.Errorf("release %d or its MusicBrainz id is there twice", c.ReleaseID)
		}
		releases[c.ReleaseID], groups[c.ReleaseGroupID] = true, true
	}
	return nil
}
