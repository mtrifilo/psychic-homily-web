package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	wholeArtist = "*"
)

// exclusion is one proposal that a person found wrong, or could not confirm.
type exclusion struct {
	ArtistID uint `json:"artist_id"`
	// Name must be the report's, so that a wrong id cannot leave out another
	// artist unseen.
	Name  string `json:"name"`
	Field string `json:"field"`
	// Reason says in a few words why, such as "dead"; the output counts by it. Why
	// has the detail.
	Reason string `json:"reason"`
	Why    string `json:"why"`
	// Proposal repeats what was judged. It is optional; what it proposes must be
	// in the report, so that a judgment of another report's link is refused.
	Proposal []fills.Link `json:"proposal"`
}

func (x exclusion) matches(field string) bool { return x.Field == field || x.Field == wholeArtist }

// exclusionList is what a run leaves out by a person's word.
type exclusionList struct {
	entries []exclusion
	// digest names the content of the file.
	digest string
}

// readExclusions reads a list of exclusions. It refuses an entry that names an
// artist the report does not have, or a field it proposes nothing for while it
// does propose others: that is a typing error, or was made for another report.
// For an artist without any proposal, an entry has nothing to leave out.
func readExclusions(path string, r *fills.Report) (exclusionList, error) {
	fail := func(err error) (exclusionList, error) { return exclusionList{}, err }
	raw, err := os.ReadFile(path)
	if err != nil {
		return fail(err)
	}
	var list []exclusion
	if err := mbtool.DecodeStrict(bytes.NewReader(raw), &list); err != nil {
		return fail(fmt.Errorf("%s is not a list of exclusions: %w", path, err))
	}
	if list == nil {
		return fail(fmt.Errorf("%s holds no list; write [] to leave nothing out", path))
	}
	entries := map[uint]fills.Entry{}
	for _, l := range r.LeftOut {
		entries[l.ArtistID] = fills.Entry{ArtistID: l.ArtistID, Name: l.Name}
	}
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
			return fail(fmt.Errorf("%s, entry %d, artist %d, field %q: %w", path, i+1, x.ArtistID, x.Field, err))
		}
	}
	sum := sha256.Sum256(raw)
	return exclusionList{entries: list, digest: hex.EncodeToString(sum[:8])}, nil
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
	if !e.HasProposal() {
		return nil
	}
	proposed := map[string]string{}
	for _, l := range e.Links {
		if l.Status == fills.Proposed {
			proposed[l.Field] = l.Value
		}
	}
	found := x.Field == wholeArtist || x.Field == placeField && e.Place.Status == fills.Proposed || proposed[x.Field] != ""
	if !found {
		return errors.New("the report proposes nothing there")
	}
	for _, l := range x.Proposal {
		if l.Value != "" && proposed[l.Field] != l.Value {
			return fmt.Errorf("it was made for %q, which the report does not propose", l.Value)
		}
	}
	return nil
}
