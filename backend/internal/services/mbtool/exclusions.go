package mbtool

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/google/uuid"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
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
	// Name is optional. CheckNames compares it with ours, so that a wrong id does
	// not exclude another artist unseen.
	Name string `json:"name"`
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
	// Names has the names that the entries give, by artist.
	Names map[uint][]string
	// FieldEntries counts the entries on one field, which say nothing about the id.
	FieldEntries int
}

// ReadExclusions reads files of Exclusion. An entry without an artist or with an
// unknown field is refused, since the artist somebody meant to exclude would be
// trusted without a word.
func ReadExclusions(paths []string) (Exclusions, error) {
	out := Exclusions{Artists: map[uint][]string{}, Names: map[uint][]string{}}
	err := readLists(paths, func(e Exclusion) error {
		if e.ArtistID == 0 || !slices.Contains(excludable, e.Field) {
			return fmt.Errorf("an exclusion needs an artist_id, and a field that is one of %q", excludable)
		}
		if e.Name != "" {
			addOnce(out.Names, e.ArtistID, e.Name)
		}
		if e.Field == WholeArtist {
			addOnce(out.Artists, e.ArtistID, e.Reason)
		} else {
			out.FieldEntries++
		}
		return nil
	})
	return out, err
}

// CheckNames refuses exclusions that name one of our artists otherwise than ours
// does, which gives our names by id. An id that ours lacks is passed over.
func (e Exclusions) CheckNames(ours map[uint]string) error { return checkNames(e.Names, ours) }

func checkNames(names map[uint][]string, ours map[uint]string) error {
	for _, id := range slices.Sorted(maps.Keys(names)) {
		for _, name := range names[id] {
			if our, ok := ours[id]; ok && NameKey(our) != NameKey(name) {
				return fmt.Errorf("an exclusion has artist %d as %q, and we have it as %q", id, Clean(name), Clean(our))
			}
		}
	}
	return nil
}

// GoneArtist is an artist whom an exclusion names and this database does not have,
// for instance because the entry was joined into another.
type GoneArtist struct {
	ArtistID uint     `json:"artist_id"`
	Names    []string `json:"names"`
	// AppliesTo are ours with one of the names, who get the exclusion instead.
	AppliesTo []uint `json:"applies_to"`
}

// ForArtists is Artists, with the reasons of each artist who is gone added to those
// of ours who have the name: the entry it was joined into can have the id that is
// not to be trusted. Taking the gone artist out of the file ends that.
func (e Exclusions) ForArtists(ours []*OurArtist) (map[uint][]string, []GoneArtist) {
	out := maps.Clone(e.Artists)
	gone := goneArtists(slices.Collect(maps.Keys(e.Artists)), e.Names, ours)
	for _, g := range gone {
		for _, id := range g.AppliesTo {
			out[id] = append(slices.Clone(out[id]), fmt.Sprintf("artist %d, who had the name and is gone, is excluded: %s", g.ArtistID, strings.Join(e.Artists[g.ArtistID], "; ")))
		}
	}
	return out, gone
}

// goneArtists are those of ids that ours lacks, in order. Names are compared by
// LooseKey.
func goneArtists(ids []uint, names map[uint][]string, ours []*OurArtist) []GoneArtist {
	here, byName := map[uint]bool{}, map[string][]uint{}
	for _, a := range ours {
		here[a.ArtistID] = true
		byName[LooseKey(a.Name)] = append(byName[LooseKey(a.Name)], a.ArtistID)
	}
	slices.Sort(ids)
	out := []GoneArtist{}
	for _, id := range slices.Compact(ids) {
		if here[id] {
			continue
		}
		g := GoneArtist{ArtistID: id, Names: append([]string{}, names[id]...), AppliesTo: []uint{}}
		for _, name := range g.Names {
			g.AppliesTo = append(g.AppliesTo, byName[LooseKey(name)]...)
		}
		slices.Sort(g.AppliesTo)
		g.AppliesTo = slices.Compact(g.AppliesTo)
		out = append(out, g)
	}
	return out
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
		addOnce(out, e.ReleaseID, e.Reason)
		return nil
	})
	return out, err
}

// AlbumExclusion is one entry of a file of albums that one artist of ours must
// not be credited on, a JSON list too:
//
//	[{"artist_id": 12, "release_group_mbid": "1a1ad42d-7369-4371-99cf-a9bde5a4744e"}]
//
// It says nothing about any other artist, such as the act whose album it is. Name
// is that of the artist and optional, as in Exclusion.
type AlbumExclusion struct {
	ArtistID       uint   `json:"artist_id"`
	ReleaseGroupID string `json:"release_group_mbid"`
	Name           string `json:"name"`
}

// AlbumExclusions are the entries of one or more files.
type AlbumExclusions []AlbumExclusion

// ReadAlbumExclusions reads files of AlbumExclusion. The ids come as the files
// have them, in the form of mbdump.IDKey, so one of them can be a merged one.
func ReadAlbumExclusions(paths []string) (AlbumExclusions, error) {
	out := AlbumExclusions{}
	err := readLists(paths, func(e AlbumExclusion) error {
		id, err := uuid.Parse(e.ReleaseGroupID)
		if err != nil || e.ArtistID == 0 {
			return errors.New("an excluded album needs an artist_id and a release_group_mbid")
		}
		e.ReleaseGroupID = mbdump.IDKey(id.String())
		out = append(out, e)
		return nil
	})
	return out, err
}

// CheckNames is Exclusions.CheckNames for these.
func (e AlbumExclusions) CheckNames(ours map[uint]string) error { return checkNames(e.names(), ours) }

// ForArtists is e, with the albums of each artist who is gone also excluded for
// those of ours who have the name, as in Exclusions.ForArtists.
func (e AlbumExclusions) ForArtists(ours []*OurArtist) (AlbumExclusions, []GoneArtist) {
	var ids []uint
	for _, album := range e {
		ids = append(ids, album.ArtistID)
	}
	out, gone := slices.Clone(e), goneArtists(ids, e.names(), ours)
	for _, g := range gone {
		for _, album := range e {
			for _, id := range g.AppliesTo {
				if album.ArtistID == g.ArtistID {
					out = append(out, AlbumExclusion{ArtistID: id, ReleaseGroupID: album.ReleaseGroupID})
				}
			}
		}
	}
	return out, gone
}

func (e AlbumExclusions) names() map[uint][]string {
	names := map[uint][]string{}
	for _, album := range e {
		if album.Name != "" {
			addOnce(names, album.ArtistID, album.Name)
		}
	}
	return names
}

func addOnce(to map[uint][]string, id uint, text string) {
	if !slices.Contains(to[id], text) {
		to[id] = append(to[id], text)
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

// FilesFlag adds a flag that names one file and can be given several times.
func FilesFlag(flags *flag.FlagSet, into *[]string, name, usage string) {
	flags.Func(name, usage+"; can be given several times", func(path string) error {
		if path == "" {
			return errors.New("it needs a file")
		}
		*into = append(*into, path)
		return nil
	})
}
