package mbdump

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ArtistLinkKind is a kind of artist-to-artist link this package reads.
type ArtistLinkKind int

const (
	MemberOfBand ArtistLinkKind = iota
	IsPerson
)

// artistLinkKinds are the link types read, by MusicBrainz's id for the type,
// which stays the same when a type is renamed.
var artistLinkKinds = map[string]ArtistLinkKind{
	"5be4c609-9afa-4ea0-910b-12ffb71e3821": MemberOfBand,
	"dd9886f2-1dfe-4270-97db-283f6839a666": IsPerson,
}

// ArtistLink is one link from the artist asked about to PeerMBID.
type ArtistLink struct {
	Kind     ArtistLinkKind
	PeerMBID string
	Ended    bool
}

var (
	// ErrArtistNotFound marks an id that is neither an artist's nor one merged
	// into an artist.
	ErrArtistNotFound = errors.New("the MusicBrainz download has no artist with that id")
	// ErrNotLoaded marks an id that was not among those the links were loaded
	// for, so nothing is known about it.
	ErrNotLoaded = errors.New("the links of that id were not loaded")
)

// ArtistLinks holds the links among one set of artists.
type ArtistLinks struct {
	// rowOf maps every id asked for to its artist's row; 0 means not found.
	rowOf map[string]int32
	// idsOf lists the ids asked for that name each row: several when an old id
	// and the current one were both asked for.
	idsOf map[int32][]string
	byRow map[int32][]rowLink
	// Rows says how many rows each table had, in reading order. A table cut off
	// between two rows can show in nothing else.
	Rows []TableRows
}

// TableRows is the number of rows read from one table.
type TableRows struct {
	Table string
	Rows  int
}

// DistinctRows gives each table of several reads once, in the order first read.
func DistinctRows(reads ...[]TableRows) []TableRows {
	out, seen := []TableRows{}, map[string]bool{}
	for _, read := range reads {
		for _, t := range read {
			if !seen[t.Table] {
				out, seen[t.Table] = append(out, t), true
			}
		}
	}
	return out
}

type rowLink struct {
	peer  int32
	kind  ArtistLinkKind
	ended bool
}

// Of returns the links of one of the ids given to LoadArtistLinks. A peer is
// named by the ids that were given for it, whichever ids MusicBrainz uses now,
// one link for each; peers outside the set are left out.
func (l *ArtistLinks) Of(mbid string) ([]ArtistLink, error) {
	row, loaded := l.rowOf[mbid]
	if !loaded {
		return nil, fmt.Errorf("%s: %w", mbid, ErrNotLoaded)
	}
	if row == 0 {
		return nil, fmt.Errorf("%s: %w", mbid, ErrArtistNotFound)
	}
	var out []ArtistLink
	for _, link := range l.byRow[row] {
		for _, peer := range l.idsOf[link.peer] {
			out = append(out, ArtistLink{Kind: link.kind, PeerMBID: peer, Ended: link.ended})
		}
	}
	return out, nil
}

// LoadArtistLinks reads the links among the artists that mbids name. An old id
// of a merged artist counts as that artist.
//
// It fails when a table is missing, malformed or ends inside a row, and when
// the tables disagree: a row names an artist, link or link type that its table
// lacks, or a link of a kind read here is used by no artist pair. MusicBrainz
// keeps none of these, so each means a table lost rows. Three losses stay
// unseen. Rows of artist_gid_redirect, and of artist for an artist with no link
// and no merged id, make an id "not found". Rows of l_artist_artist whose links
// other pairs share make a link look gone.
func (d *Dump) LoadArtistLinks(ctx context.Context, mbids []string) (*ArtistLinks, error) {
	l := &ArtistLinks{rowOf: map[string]int32{}, idsOf: map[int32][]string{}, byRow: map[int32][]rowLink{}}
	// Ids as asked for, by the form the tables use.
	asked := make(map[string][]string, len(mbids))
	for _, id := range mbids {
		if _, dup := l.rowOf[id]; dup {
			continue
		}
		l.rowOf[id] = 0
		key := strings.ToLower(strings.TrimSpace(id))
		asked[key] = append(asked[key], id)
	}
	found := func(gid string, row int32) {
		for _, id := range asked[gid] {
			if l.rowOf[id] == 0 {
				l.rowOf[id] = row
				l.idsOf[row] = append(l.idsOf[row], id)
			}
		}
	}

	read := func(t table, row func([][]byte) error) error {
		n, err := d.read(ctx, t, row)
		l.Rows = append(l.Rows, TableRows{Table: t.name, Rows: n})
		return err
	}

	var artists idSet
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
		found(gid, id)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := read(artistRedirectTable, func(f [][]byte) error {
		gid, err := parseGID(f[artistRedirectGID])
		if err != nil {
			return err
		}
		id, err := parseID(f[artistRedirectNewID])
		if err != nil {
			return err
		}
		if !artists.has(id) {
			return missingFrom(artistTable, id)
		}
		found(gid, id)
		return nil
	}); err != nil {
		return nil, err
	}

	links, err := loadLinks(read)
	if err != nil {
		return nil, err
	}
	if err := read(artistArtistTable, func(f [][]byte) error {
		link, err := parseID(f[pairLink])
		if err != nil {
			return err
		}
		a, err := parseID(f[pairEntity0])
		if err != nil {
			return err
		}
		b, err := parseID(f[pairEntity1])
		if err != nil {
			return err
		}
		if !links.all.has(link) {
			return missingFrom(linkTable, link)
		}
		for _, artist := range [2]int32{a, b} {
			if !artists.has(artist) {
				return missingFrom(artistTable, artist)
			}
		}
		read, ok := links.read[link]
		if !ok {
			return nil
		}
		if !read.used {
			read.used = true
			links.read[link] = read
		}
		if l.idsOf[a] != nil && l.idsOf[b] != nil {
			l.byRow[a] = append(l.byRow[a], rowLink{peer: b, kind: read.kind, ended: read.ended})
			l.byRow[b] = append(l.byRow[b], rowLink{peer: a, kind: read.kind, ended: read.ended})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	unused := 0
	for _, link := range links.read {
		if !link.used {
			unused++
		}
	}
	if unused > 0 {
		return nil, fmt.Errorf("table %s lacks rows: %d links of table %s are used by no artist pair", artistArtistTable.name, unused, linkTable.name)
	}
	return l, nil
}

// readLink is a link of a kind this package reads. MusicBrainz shares one link
// row between all artist pairs with the same type, dates and attributes.
type readLink struct {
	kind  ArtistLinkKind
	ended bool
	used  bool
}

type linkRows struct {
	all  idSet
	read map[int32]readLink
}

func loadLinks(read func(table, func([][]byte) error) error) (linkRows, error) {
	var types idSet
	kinds := map[int32]ArtistLinkKind{}
	if err := read(linkTypeTable, func(f [][]byte) error {
		id, err := parseID(f[linkTypeID])
		if err != nil {
			return err
		}
		gid, err := parseGID(f[linkTypeGID])
		if err != nil {
			return err
		}
		types.add(id)
		if kind, ok := artistLinkKinds[gid]; ok {
			kinds[id] = kind
		}
		return nil
	}); err != nil {
		return linkRows{}, err
	}
	if len(kinds) != len(artistLinkKinds) {
		return linkRows{}, fmt.Errorf("table %s has %d of the %d link types read here", linkTypeTable.name, len(kinds), len(artistLinkKinds))
	}

	links := linkRows{read: map[int32]readLink{}}
	err := read(linkTable, func(f [][]byte) error {
		id, err := parseID(f[linkID])
		if err != nil {
			return err
		}
		typeID, err := parseID(f[linkType])
		if err != nil {
			return err
		}
		ended, err := parseBool(f[linkEnded])
		if err != nil {
			return err
		}
		if !types.has(typeID) {
			return missingFrom(linkTypeTable, typeID)
		}
		links.all.add(id)
		if kind, ok := kinds[typeID]; ok {
			links.read[id] = readLink{kind: kind, ended: ended}
		}
		return nil
	})
	return links, err
}

func missingFrom(t table, id int32) error {
	return fmt.Errorf("it names row %d of table %s, which that table lacks", id, t.name)
}
