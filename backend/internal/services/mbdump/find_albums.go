package mbdump

import (
	"context"
	"slices"
	"strings"
)

// FoundAlbum is one release group FindAlbums came upon.
type FoundAlbum struct {
	// MBID is the current id.
	MBID string
	// PrimaryType is "Album", "EP", "Single" and so on, or empty when MusicBrainz
	// has none.
	PrimaryType string
	// ByArtist is set when it credits one of the artists, and ByLabel when one of
	// its pressings has one of the labels.
	ByArtist, ByLabel bool
}

// Label is one MusicBrainz label. Its fields are those of PressingLabel.
type Label struct {
	MBID, Name, Type, Disambiguation string
}

// FoundAlbums is the answer of FindAlbums.
type FoundAlbums struct {
	// Albums are in the order of their ids.
	Albums []FoundAlbum
	// Labels are all those accepted by name, with an album or without, in the
	// order of their ids.
	Labels []Label
	// Rows says how many rows each table had, in reading order. A table that is
	// read twice is there twice.
	Rows []TableRows
}

// FindAlbums finds the release groups that credit one of artists, a merged
// artist counting as the one it was merged into, and those with a pressing on a
// label whose name isLabel accepts.
//
// It looks at the references between tables only as far as it needs them:
// LoadAlbumCredits and LoadAlbumPressings, which take the ids found, check that
// their tables are whole.
func (d *Dump) FindAlbums(ctx context.Context, artists []string, isLabel func(name string) bool) (*FoundAlbums, error) {
	if err := d.requireTables(artistRedirectTable, artistTable, artistCreditNameTable, labelTypeTable, labelTable, releaseLabelTable, releaseTable,
		releaseGroupPrimaryTypeTable, releaseGroupTable); err != nil {
		return nil, err
	}
	out := &FoundAlbums{Albums: []FoundAlbum{}, Labels: []Label{}}
	read := func(t table, row func([][]byte) error) error {
		n, err := d.read(ctx, t, row)
		out.Rows = append(out.Rows, TableRows{Table: t.name, Rows: n})
		return err
	}
	credits, err := creditsNaming(read, artists)
	if err != nil {
		return nil, err
	}
	onLabel, err := releaseGroupsOn(read, isLabel, &out.Labels)
	if err != nil {
		return nil, err
	}
	types, err := readKinds(read, releaseGroupPrimaryTypeTable)
	if err != nil {
		return nil, err
	}
	if err := read(releaseGroupTable, func(f [][]byte) error {
		id, err := parseID(f[releaseGroupID])
		if err != nil {
			return err
		}
		credit, err := parseID(f[releaseGroupArtistCredit])
		if err != nil {
			return err
		}
		found := FoundAlbum{ByArtist: credits.has(credit), ByLabel: onLabel.has(id)}
		if !found.ByArtist && !found.ByLabel {
			return nil
		}
		if found.MBID, err = parseGID(f[releaseGroupGID]); err != nil {
			return err
		}
		kind, err := parseOptionalID(f[releaseGroupPrimaryType])
		if err != nil {
			return err
		}
		name, ok := types[kind]
		if !ok && kind != 0 {
			return missingFrom(releaseGroupPrimaryTypeTable, kind)
		}
		found.PrimaryType = name
		out.Albums = append(out.Albums, found)
		return nil
	}); err != nil {
		return nil, err
	}
	slices.SortFunc(out.Albums, func(a, b FoundAlbum) int { return strings.Compare(a.MBID, b.MBID) })
	slices.SortFunc(out.Labels, func(a, b Label) int { return strings.Compare(a.MBID, b.MBID) })
	return out, nil
}

// creditsNaming finds the credits that name one of artists.
func creditsNaming(read tableReader, artists []string) (idSet, error) {
	asked := askFor(artists)
	replaced, _, err := readOldIDs(read, artistRedirectTable, artistRedirectGID, artistRedirectNewID, asked)
	if err != nil {
		return nil, err
	}
	var rows, credits idSet
	if err := read(artistTable, func(f [][]byte) error {
		id, err := parseID(f[artistID])
		if err != nil {
			return err
		}
		gid, err := parseGID(f[artistGID])
		if err != nil {
			return err
		}
		if asked.found(gid, id) || len(replaced[id]) > 0 {
			rows.add(id)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	err = read(artistCreditNameTable, func(f [][]byte) error {
		credit, err := parseID(f[artistCreditNameCredit])
		if err != nil {
			return err
		}
		artist, err := parseID(f[artistCreditNameArtist])
		if err != nil {
			return err
		}
		if rows.has(artist) {
			credits.add(credit)
		}
		return nil
	})
	return credits, err
}

// releaseGroupsOn finds the release groups with a pressing on a label whose name
// isLabel accepts, and adds each such label to labels.
func releaseGroupsOn(read tableReader, isLabel func(name string) bool, labels *[]Label) (idSet, error) {
	types, err := readKinds(read, labelTypeTable)
	if err != nil {
		return nil, err
	}
	var wanted, releases, groups idSet
	if err := read(labelTable, func(f [][]byte) error {
		name := parseText(f[labelName])
		if !isLabel(name) {
			return nil
		}
		id, err := parseID(f[labelID])
		if err != nil {
			return err
		}
		gid, err := parseGID(f[labelGID])
		if err != nil {
			return err
		}
		kind, err := parseOptionalID(f[labelType])
		if err != nil {
			return err
		}
		if _, ok := types[kind]; !ok && kind != 0 {
			return missingFrom(labelTypeTable, kind)
		}
		wanted.add(id)
		*labels = append(*labels, Label{MBID: gid, Name: name, Type: types[kind], Disambiguation: parseText(f[labelComment])})
		return nil
	}); err != nil {
		return nil, err
	}
	if err := read(releaseLabelTable, func(f [][]byte) error {
		label, err := parseOptionalID(f[releaseLabelLabel])
		if err != nil {
			return err
		}
		release, err := parseID(f[releaseLabelRelease])
		if err != nil {
			return err
		}
		if wanted.has(label) {
			releases.add(release)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	err = read(releaseTable, func(f [][]byte) error {
		id, err := parseID(f[releaseID])
		if err != nil {
			return err
		}
		group, err := parseID(f[releaseReleaseGroup])
		if err != nil {
			return err
		}
		if releases.has(id) {
			groups.add(group)
		}
		return nil
	})
	return groups, err
}
