package mbtool

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// WholeArtist is the field of an Exclusion that covers everything of the artist.
const WholeArtist = "*"

// Exclusion is one entry of an exclusion file, which is a JSON list of them:
//
//	[{"artist_id": 12, "field": "*", "reason": "the id is another act's"}]
//
// Field is WholeArtist, or a link field or "place" when only that is wrong in
// MusicBrainz. Other keys are ignored.
type Exclusion struct {
	ArtistID uint   `json:"artist_id"`
	Field    string `json:"field"`
	Reason   string `json:"reason"`
}

// excludable are the values of Exclusion.Field.
var excludable = func() []string {
	fields := []string{WholeArtist, "place"}
	for _, link := range LinkColumns(catalogm.Social{}) {
		fields = append(fields, link.Field)
	}
	return fields
}()

// Exclusions are the entries of one or more files.
type Exclusions struct {
	// Artists gives the reasons by artist, each once, for the entries on a whole
	// artist.
	Artists map[uint][]string
	// FieldEntries counts the entries on one field, which say nothing about the id.
	FieldEntries int
}

// ReadExclusions reads files of Exclusion. An entry without an artist or with an
// unknown field is refused, since the artist somebody meant to exclude would be
// trusted without a word.
func ReadExclusions(paths []string) (Exclusions, error) {
	out := Exclusions{Artists: map[uint][]string{}}
	err := readLists(paths, func(e Exclusion) error {
		switch {
		case e.ArtistID == 0 || !slices.Contains(excludable, e.Field):
			return fmt.Errorf("an exclusion needs an artist_id, and a field that is one of %q", excludable)
		case e.Field != WholeArtist:
			out.FieldEntries++
		default:
			addReason(out.Artists, e.ArtistID, e.Reason)
		}
		return nil
	})
	return out, err
}

// ReleaseExclusion is one entry of a file of excluded releases, a JSON list too:
//
//	[{"release_id": 34, "reason": "it is another act's album"}]
type ReleaseExclusion struct {
	ReleaseID uint   `json:"release_id"`
	Reason    string `json:"reason"`
}

// ReadReleaseExclusions reads files of ReleaseExclusion and gives the reasons by
// release, each once.
func ReadReleaseExclusions(paths []string) (map[uint][]string, error) {
	out := map[uint][]string{}
	err := readLists(paths, func(e ReleaseExclusion) error {
		if e.ReleaseID == 0 {
			return errors.New("an exclusion needs a release_id")
		}
		addReason(out, e.ReleaseID, e.Reason)
		return nil
	})
	return out, err
}

func addReason(reasons map[uint][]string, id uint, reason string) {
	if !slices.Contains(reasons[id], reason) {
		reasons[id] = append(reasons[id], reason)
	}
}

// readLists calls add for each entry of files that hold a JSON list.
func readLists[T any](paths []string, add func(T) error) error {
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading the exclusions: %w", err)
		}
		var entries []T
		if err := json.Unmarshal(raw, &entries); err != nil {
			return fmt.Errorf("%s is no list of exclusions: %w", path, err)
		}
		if len(entries) == 0 {
			return fmt.Errorf("%s excludes nothing", path)
		}
		for i, e := range entries {
			if err := add(e); err != nil {
				return fmt.Errorf("%s, entry %d: %w", path, i+1, err)
			}
		}
	}
	return nil
}
