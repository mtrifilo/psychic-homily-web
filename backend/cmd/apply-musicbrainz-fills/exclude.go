package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/services/mbtool"
)

// Fields an exclusion can name besides a link column.
const (
	placeField = "place"
	// wholeArtist leaves out everything the report proposes for the artist.
	wholeArtist = "all"
)

// exclusion is one proposal that a person found wrong, or could not confirm.
type exclusion struct {
	ArtistID uint `json:"artist_id"`
	// Name must be the report's, so that a wrong id cannot leave out another
	// artist unseen.
	Name  string `json:"name"`
	Field string `json:"field"`
	// Reason says in a word why, such as "wrong" or "dead". Why has the detail.
	Reason string `json:"reason"`
	Why    string `json:"why"`
	// Proposal repeats what was judged. It is optional; what it proposes must be
	// in the report, so that a judgment of another report's link is refused.
	Proposal []fills.Link `json:"proposal"`
}

func (x exclusion) matches(field string) bool { return x.Field == field || x.Field == wholeArtist }

// readExclusions reads a list of exclusions, and refuses one that leaves out
// nothing of the report: it is a typing error, or was made for another report.
func readExclusions(path string, r *fills.Report) ([]exclusion, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var list []exclusion
	if err := mbtool.DecodeStrict(f, &list); err != nil {
		return nil, fmt.Errorf("%s is not a list of exclusions: %w", path, err)
	}
	if list == nil {
		return nil, fmt.Errorf("%s holds no list; write [] to leave nothing out", path)
	}
	entries := map[uint]fills.Entry{}
	for _, e := range r.Artists {
		entries[e.ArtistID] = e
	}
	type key struct {
		artist uint
		field  string
	}
	seen := map[key]bool{}
	for i, x := range list {
		e, inReport := entries[x.ArtistID]
		err := x.check(e, inReport)
		if k := (key{x.ArtistID, x.Field}); err == nil && seen[k] {
			err = errors.New("it is there twice")
		} else {
			seen[k] = true
		}
		if err != nil {
			return nil, fmt.Errorf("%s, entry %d, artist %d, field %q: %w", path, i+1, x.ArtistID, x.Field, err)
		}
	}
	return list, nil
}

func (x exclusion) check(e fills.Entry, inReport bool) error {
	switch {
	case !inReport:
		return errors.New("the report has no such artist")
	case x.Name != e.Name:
		return fmt.Errorf("the report has the artist as %q, not %q", e.Name, x.Name)
	case strings.TrimSpace(x.Reason) == "":
		return errors.New("it gives no reason")
	case x.Field != wholeArtist && x.Field != placeField && !slices.Contains(fills.LinkFields, x.Field):
		return fmt.Errorf("no such field; use a link field, %q or %q", placeField, wholeArtist)
	}
	proposed := map[string]string{}
	for _, l := range e.Links {
		if l.Status == fills.Proposed {
			proposed[l.Field] = l.Value
		}
	}
	found := x.Field == wholeArtist && e.HasProposal() || x.Field == placeField && e.Place.Status == fills.Proposed || proposed[x.Field] != ""
	if !found {
		return errors.New("the report proposes nothing there")
	}
	for _, l := range x.Proposal {
		if l.Value != "" && proposed[l.Field] != l.Value {
			return fmt.Errorf("it was made for %s, which the report does not propose", l.Value)
		}
	}
	return nil
}
