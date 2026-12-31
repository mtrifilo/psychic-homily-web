package mbdump

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// CreditedArtist is one artist of a credit, in the credit's order.
type CreditedArtist struct {
	// CreditedAs is the name in the credit; Name is the artist's own.
	MBID, CreditedAs, Name string
	Disambiguation         string
	// JoinPhrase is the text between this name and the next one, spaces
	// included, such as " & ". After the last name it is empty, or closes the
	// credit.
	JoinPhrase string
}

const variousArtists = "89ad4ac3-39f7-470e-963a-56509c546377"

// IsSpecialPurpose reports whether the artist stands for no act: Various
// Artists, or one of those such as [unknown], which MusicBrainz marks in the
// disambiguation alone.
func (c CreditedArtist) IsSpecialPurpose() bool {
	return c.MBID == variousArtists || strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Disambiguation)), "special purpose artist")
}

// CreditText is a credit as it is printed.
func CreditText(credits []CreditedArtist) string {
	var b strings.Builder
	for _, c := range credits {
		b.WriteString(c.CreditedAs + c.JoinPhrase)
	}
	return b.String()
}

// AlbumCredit is a release group with its artist credit.
type AlbumCredit struct {
	// MBID is the current id.
	MBID, Title string
	Credits     []CreditedArtist
	// SecondaryTypes are names such as "Compilation" and "Live", sorted.
	SecondaryTypes []string
}

// AlbumCredits holds what LoadAlbumCredits was asked for.
type AlbumCredits struct {
	// Albums holds the release groups by the id asked for, in the form of IDKey.
	// Under an old id stands the one it was merged into. An id that is not here
	// is not in the export.
	Albums map[string]*AlbumCredit
	// Artists gives the current id of each artist id asked for, by its IDKey. An
	// id that is not here is not in the export.
	Artists map[string]string
	// Rows says how many rows each table had, in reading order.
	Rows []TableRows
}

// LoadAlbumCredits reads the release groups that releaseGroups name with their
// credits, and finds the current ids of artists.
//
// It fails when a table is missing, malformed or ends inside a row, when a row
// names a row that its table lacks, and when a credit has fewer artists than it
// should. A lost secondary type, redirect, or release group that no other row
// names stays unseen; Rows is there to compare with another export.
func (d *Dump) LoadAlbumCredits(ctx context.Context, releaseGroups, artists []string) (*AlbumCredits, error) {
	if err := d.requireTables(releaseGroupRedirectTable, releaseGroupTable, releaseGroupSecondaryTypeTable, releaseGroupSecondaryTypeJoinTable,
		artistRedirectTable, artistCreditTable, artistCreditNameTable, artistTable); err != nil {
		return nil, err
	}
	out := &AlbumCredits{Albums: map[string]*AlbumCredit{}, Artists: map[string]string{}}
	read := func(t table, row func([][]byte) error) error {
		n, err := d.read(ctx, t, row)
		out.Rows = append(out.Rows, TableRows{Table: t.name, Rows: n})
		return err
	}

	askedGroups := askFor(releaseGroups)
	oldGroups, groupReplacements, err := readOldIDs(read, releaseGroupRedirectTable, releaseGroupRedirectGID, releaseGroupRedirectNewID, askedGroups)
	if err != nil {
		return nil, err
	}
	albums, creditOf := map[int32]*AlbumCredit{}, map[int32]int32{}
	names := map[int32][]creditRow{}
	var groups, namedCredits idSet
	if err := read(releaseGroupTable, func(f [][]byte) error {
		id, err := parseID(f[releaseGroupID])
		if err != nil {
			return err
		}
		gid, err := parseGID(f[releaseGroupGID])
		if err != nil {
			return err
		}
		credit, err := parseID(f[releaseGroupArtistCredit])
		if err != nil {
			return err
		}
		groups.add(id)
		namedCredits.add(credit)
		if !askedGroups.found(gid, id) && len(oldGroups[id]) == 0 {
			return nil
		}
		album := &AlbumCredit{MBID: gid, Title: parseText(f[releaseGroupName])}
		albums[id], creditOf[id], names[credit] = album, credit, nil
		if askedGroups.row[gid] == id {
			out.Albums[gid] = album
		}
		for _, old := range oldGroups[id] {
			out.Albums[old] = album
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if id := groupReplacements.firstMissing(groups); id != 0 {
		return nil, fmt.Errorf("table %s: %w", releaseGroupRedirectTable.name, missingFrom(releaseGroupTable, id))
	}
	if err := readSecondaryTypes(read, groups, albums); err != nil {
		return nil, err
	}

	askedArtists := askFor(artists)
	oldArtists, artistReplacements, err := readOldIDs(read, artistRedirectTable, artistRedirectGID, artistRedirectNewID, askedArtists)
	if err != nil {
		return nil, err
	}
	credits, allArtists, err := readCredits(read, names, namedCredits, releaseGroupTable, func(row int32, gid string) {
		if askedArtists.found(gid, row) {
			out.Artists[gid] = gid
		}
		for _, old := range oldArtists[row] {
			out.Artists[old] = gid
		}
	})
	if err != nil {
		return nil, err
	}
	if id := artistReplacements.firstMissing(allArtists); id != 0 {
		return nil, fmt.Errorf("table %s: %w", artistRedirectTable.name, missingFrom(artistTable, id))
	}
	for id, album := range albums {
		album.Credits = credits[creditOf[id]]
	}
	return out, nil
}

// readOldIDs reads a table of merged ids: the old ids that were asked for, by
// the row that replaced them, and every row that replaced any.
func readOldIDs(read tableReader, t table, gidColumn, newIDColumn int, asked askedIDs) (map[int32][]string, idSet, error) {
	old := map[int32][]string{}
	var replacements idSet
	err := read(t, func(f [][]byte) error {
		gid, err := parseGID(f[gidColumn])
		if err != nil {
			return err
		}
		id, err := parseID(f[newIDColumn])
		if err != nil {
			return err
		}
		replacements.add(id)
		if _, ok := asked.row[gid]; ok {
			old[id] = append(old[id], gid)
		}
		return nil
	})
	return old, replacements, err
}

func readSecondaryTypes(read tableReader, groups idSet, albums map[int32]*AlbumCredit) error {
	types, err := readKinds(read, releaseGroupSecondaryTypeTable)
	if err != nil {
		return err
	}
	if err := read(releaseGroupSecondaryTypeJoinTable, func(f [][]byte) error {
		group, err := parseID(f[secondaryTypeJoinReleaseGroup])
		if err != nil {
			return err
		}
		kind, err := parseID(f[secondaryTypeJoinType])
		if err != nil {
			return err
		}
		if !groups.has(group) {
			return missingFrom(releaseGroupTable, group)
		}
		name, ok := types[kind]
		if !ok {
			return missingFrom(releaseGroupSecondaryTypeTable, kind)
		}
		if album := albums[group]; album != nil {
			album.SecondaryTypes = append(album.SecondaryTypes, name)
		}
		return nil
	}); err != nil {
		return err
	}
	for _, album := range albums {
		slices.Sort(album.SecondaryTypes)
	}
	return nil
}

// creditRow is one name of a credit while its artist is still a row id.
type creditRow struct {
	position               int
	artist                 int32
	creditedAs, joinPhrase string
}

// readCredits reads the credits that wanted has a key for, fills in their rows,
// and returns them by row id with the set of all artist rows. named holds every
// credit that table of names, all of which must exist. artist is called for each
// row of the artist table.
func readCredits(read tableReader, wanted map[int32][]creditRow, named idSet, of table, artist func(row int32, gid string)) (map[int32][]CreditedArtist, idSet, error) {
	artistCounts := map[int32]int{}
	if err := read(artistCreditTable, func(f [][]byte) error {
		credit, err := parseID(f[artistCreditID])
		if err != nil {
			return err
		}
		if _, ok := wanted[credit]; !ok {
			return nil
		}
		count, err := strconv.Atoi(string(f[artistCreditArtistCount]))
		if err != nil {
			return fmt.Errorf("%q is not a count", f[artistCreditArtistCount])
		}
		artistCounts[credit] = count
		return nil
	}); err != nil {
		return nil, nil, err
	}
	var credits, namedArtists, artists idSet
	if err := read(artistCreditNameTable, func(f [][]byte) error {
		credit, err := parseID(f[artistCreditNameCredit])
		if err != nil {
			return err
		}
		artist, err := parseID(f[artistCreditNameArtist])
		if err != nil {
			return err
		}
		credits.add(credit)
		namedArtists.add(artist)
		names, ok := wanted[credit]
		if !ok {
			return nil
		}
		position, err := strconv.Atoi(string(f[artistCreditNamePosition]))
		if err != nil {
			return fmt.Errorf("%q is not a position", f[artistCreditNamePosition])
		}
		wanted[credit] = append(names, creditRow{position: position, artist: artist,
			creditedAs: parseText(f[artistCreditNameName]), joinPhrase: parseText(f[artistCreditNameJoinPhrase])})
		return nil
	}); err != nil {
		return nil, nil, err
	}
	if id := named.firstMissing(credits); id != 0 {
		return nil, nil, fmt.Errorf("table %s: %w", of.name, missingFrom(artistCreditNameTable, id))
	}
	credited := map[int32]CreditedArtist{}
	for credit, names := range wanted {
		if want := artistCounts[credit]; len(names) != want {
			return nil, nil, fmt.Errorf("table %s has %d artists of credit %d, and table %s says %d", artistCreditNameTable.name, len(names), credit, artistCreditTable.name, want)
		}
		for _, n := range names {
			credited[n.artist] = CreditedArtist{}
		}
	}
	if err := read(artistTable, func(f [][]byte) error {
		id, err := parseID(f[artistID])
		if err != nil {
			return err
		}
		gid, err := parseGID(f[artistGID])
		if err != nil {
			return err
		}
		artists.add(id)
		artist(id, gid)
		if _, ok := credited[id]; ok {
			credited[id] = CreditedArtist{MBID: gid, Name: parseText(f[artistName]), Disambiguation: parseText(f[artistComment])}
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}
	if id := namedArtists.firstMissing(artists); id != 0 {
		return nil, nil, fmt.Errorf("table %s: %w", artistCreditNameTable.name, missingFrom(artistTable, id))
	}
	out := make(map[int32][]CreditedArtist, len(wanted))
	for credit, names := range wanted {
		slices.SortFunc(names, func(a, b creditRow) int { return a.position - b.position })
		for _, n := range names {
			c := credited[n.artist]
			c.CreditedAs, c.JoinPhrase = n.creditedAs, n.joinPhrase
			out[credit] = append(out[credit], c)
		}
	}
	return out, artists, nil
}
