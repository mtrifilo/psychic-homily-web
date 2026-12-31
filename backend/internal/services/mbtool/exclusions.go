package mbtool

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
)

// WholeArtist is the field of an Exclusion that covers everything of the artist.
const WholeArtist = "*"

// Exclusion is one entry of an exclusion file, which is a JSON list of them:
//
//	[{"artist_id": 12, "field": "*", "reason": "the id is another act's"}]
//
// Field is WholeArtist, or a link field when only that link of MusicBrainz is
// wrong. Other keys are ignored.
type Exclusion struct {
	ArtistID uint   `json:"artist_id"`
	Field    string `json:"field"`
	Reason   string `json:"reason"`
}

// Exclusions are the entries of one or more files.
type Exclusions struct {
	// Artists gives the reasons by artist, each once, for the entries on a whole
	// artist.
	Artists map[uint][]string
	// LinkEntries counts the entries on one link, which say nothing about the id.
	LinkEntries int
}

// ReadExclusions reads exclusion files. An entry without an artist or a field is
// refused: it is likely from a file of another shape, whose artists would be
// dropped without a word.
func ReadExclusions(paths []string) (Exclusions, error) {
	out := Exclusions{Artists: map[uint][]string{}}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return Exclusions{}, fmt.Errorf("reading the exclusions: %w", err)
		}
		var entries []Exclusion
		if err := json.Unmarshal(raw, &entries); err != nil {
			return Exclusions{}, fmt.Errorf("%s is no list of exclusions: %w", path, err)
		}
		if len(entries) == 0 {
			return Exclusions{}, fmt.Errorf("%s excludes nothing", path)
		}
		for i, e := range entries {
			switch {
			case e.ArtistID == 0 || e.Field == "":
				return Exclusions{}, fmt.Errorf("%s, entry %d: an exclusion needs an artist_id and a field, %q for the whole artist", path, i+1, WholeArtist)
			case e.Field != WholeArtist:
				out.LinkEntries++
			case !slices.Contains(out.Artists[e.ArtistID], e.Reason):
				out.Artists[e.ArtistID] = append(out.Artists[e.ArtistID], e.Reason)
			}
		}
	}
	return out, nil
}
