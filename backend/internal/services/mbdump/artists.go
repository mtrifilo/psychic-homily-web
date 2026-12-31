package mbdump

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

// Artist is one MusicBrainz artist with its places and web links.
type Artist struct {
	MBID, Name, Disambiguation string
	// Type is "Person", "Group" and so on, or empty when MusicBrainz has none.
	// Only LoadArtists fills it.
	Type string
	// Ended is set for an artist that died or broke up; EndYear may still be 0.
	Ended   bool
	EndYear int
	// Places holds the area the artist began in and then its area, those it has
	// and each once: as the area itself followed by the areas that contain it.
	Places [][]Area
	// BeganApart is set when the first of Places is where the artist began, which
	// for a person is the place of birth, and MusicBrainz has no area or another.
	BeganApart bool
	URLs       []ArtistURL

	areas []int32
	kind  int32
}

// Area is one place. Type is empty when MusicBrainz has none. Districts names
// the districts and cities inside a city, at any depth, and is empty for any
// other type.
type Area struct {
	Name, Type string
	Districts  []string
}

// ArtistURL is one web link of an artist.
type ArtistURL struct {
	URL string
	// Relation is what MusicBrainz calls the link, such as "official homepage".
	Relation string
	Ended    bool
	// Shared is set when another artist has a current link to the same address.
	Shared bool
}

// Artists holds the artists LoadArtists was asked for.
type Artists struct {
	// ByID holds the artists by their current id. An id that is neither here nor
	// in MergedInto is not in the export.
	ByID map[string]*Artist
	// MergedInto gives the current id of each old id that was asked for.
	MergedInto map[string]string
	// Rows says how many rows each table had, in reading order.
	Rows []TableRows
}

// partOfArea is MusicBrainz's id for the link from an area to one inside it.
const partOfArea = "de7cc874-8b1b-3a05-8272-f3834c968fb7"

// linkRow is a row of table link.
type linkRow struct {
	kind  int32
	ended bool
}

// artistLoad reads the places and web links of the artists it is told to keep.
type artistLoad struct {
	read tableReader

	// artists holds every row of the artist table.
	artists idSet
	// kept is keyed by artist row.
	kept map[int32]*Artist

	links     map[int32]linkRow
	linkNames map[int32]string
	partOf    int32
}

// newArtistLoad returns a load whose reads are counted in rows.
func (d *Dump) newArtistLoad(ctx context.Context, rows *[]TableRows) artistLoad {
	return artistLoad{kept: map[int32]*Artist{}, read: func(t table, row func([][]byte) error) error {
		n, err := d.read(ctx, t, row)
		*rows = append(*rows, TableRows{Table: t.name, Rows: n})
		return err
	}}
}

// LoadArtists reads the artists that mbids name, in any letter case, with their
// places and web links. All ids it gives are in lower case. An old id of a
// merged artist loads nothing and is named in MergedInto; the artist it was
// merged into is loaded only when its own id was asked for.
//
// It fails when a table is missing, malformed or ends inside a row, and when a
// row it uses names a row that its table lacks. A table cut off between two
// rows can otherwise show only in Rows: an id then looks unknown, or an artist
// has fewer links, so that one of two links can look like the only one.
func (d *Dump) LoadArtists(ctx context.Context, mbids []string) (*Artists, error) {
	if err := d.requireTables(artistTable, artistTypeTable, artistRedirectTable, linkTypeTable, linkTable, artistURLTable, urlTable,
		areaTypeTable, areaTable, areaAreaTable); err != nil {
		return nil, err
	}
	out := &Artists{ByID: map[string]*Artist{}, MergedInto: map[string]string{}}
	l := d.newArtistLoad(ctx, &out.Rows)
	asked := map[string]bool{}
	for _, id := range mbids {
		asked[IDKey(id)] = true
	}
	// The old ids come first, so that one read of the artists finds the ids that
	// replaced them.
	var replacements idSet
	oldIDs := map[int32][]string{}
	if err := l.read(artistRedirectTable, func(f [][]byte) error {
		gid, err := parseGID(f[artistRedirectGID])
		if err != nil {
			return err
		}
		id, err := parseID(f[artistRedirectNewID])
		if err != nil {
			return err
		}
		replacements.add(id)
		if asked[gid] {
			oldIDs[id] = append(oldIDs[id], gid)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := l.read(artistTable, func(f [][]byte) error {
		id, err := parseID(f[artistID])
		if err != nil {
			return err
		}
		gid, err := parseGID(f[artistGID])
		if err != nil {
			return err
		}
		l.artists.add(id)
		for _, old := range oldIDs[id] {
			out.MergedInto[old] = gid
		}
		if !asked[gid] {
			return nil
		}
		artist := &Artist{}
		out.ByID[gid] = artist
		return l.keep(id, artist, f, gid)
	}); err != nil {
		return nil, err
	}
	if id := replacements.firstMissing(l.artists); id != 0 {
		return nil, fmt.Errorf("table %s: %w", artistRedirectTable.name, missingFrom(artistTable, id))
	}
	for _, step := range []func() error{l.readTypes, l.readLinks, l.readURLs, l.readAreas} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// keep fills artist from the fields f of its row, and registers it under id as
// one whose web links and places are loaded.
func (l *artistLoad) keep(id int32, artist *Artist, f [][]byte, gid string) error {
	artist.MBID, artist.Name, artist.Disambiguation = gid, parseText(f[artistName]), parseText(f[artistComment])
	var err error
	if artist.Ended, err = parseBool(f[artistEnded]); err != nil {
		return err
	}
	if string(f[artistEndYear]) != null {
		if artist.EndYear, err = strconv.Atoi(string(f[artistEndYear])); err != nil {
			return fmt.Errorf("%q is not a year", f[artistEndYear])
		}
	}
	if artist.kind, err = parseOptionalID(f[artistType]); err != nil {
		return err
	}
	artist.BeganApart = string(f[artistBeginArea]) != null && string(f[artistBeginArea]) != string(f[artistArea])
	for _, column := range []int{artistBeginArea, artistArea} {
		area, err := parseOptionalID(f[column])
		if err != nil {
			return err
		}
		if area != 0 && !slices.Contains(artist.areas, area) {
			artist.areas = append(artist.areas, area)
		}
	}
	l.kept[id] = artist
	return nil
}

func (l *artistLoad) readTypes() error {
	types, err := readKinds(l.read, artistTypeTable)
	if err != nil {
		return err
	}
	for _, artist := range l.kept {
		if artist.kind == 0 {
			continue
		}
		var ok bool
		if artist.Type, ok = types[artist.kind]; !ok {
			return fmt.Errorf("table %s: %w", artistTable.name, missingFrom(artistTypeTable, artist.kind))
		}
	}
	return nil
}

func (l *artistLoad) readLinks() error {
	l.linkNames = map[int32]string{}
	if err := l.read(linkTypeTable, func(f [][]byte) error {
		id, err := parseID(f[linkTypeID])
		if err != nil {
			return err
		}
		l.linkNames[id] = parseText(f[linkTypeName])
		if string(f[linkTypeGID]) == partOfArea {
			l.partOf = id
		}
		return nil
	}); err != nil {
		return err
	}
	if l.partOf == 0 {
		return fmt.Errorf("table %s lacks the link from an area to one inside it", linkTypeTable.name)
	}
	l.links = map[int32]linkRow{}
	return l.read(linkTable, func(f [][]byte) error {
		id, err := parseID(f[linkID])
		if err != nil {
			return err
		}
		kind, err := parseID(f[linkType])
		if err != nil {
			return err
		}
		ended, err := parseBool(f[linkEnded])
		if err != nil {
			return err
		}
		if _, ok := l.linkNames[kind]; !ok {
			return missingFrom(linkTypeTable, kind)
		}
		l.links[id] = linkRow{kind: kind, ended: ended}
		return nil
	})
}

// readPairs reads a table that links two entities.
func (l *artistLoad) readPairs(t table, pair func(link linkRow, a, b int32) error) error {
	return l.read(t, func(f [][]byte) error {
		id, err := parseID(f[pairLink])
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
		link, ok := l.links[id]
		if !ok {
			return missingFrom(linkTable, id)
		}
		return pair(link, a, b)
	})
}

func (l *artistLoad) readURLs() error {
	type use struct {
		by     *Artist
		artist int32
		link   linkRow
	}
	uses := map[int32][]use{}
	// holders has, by url row, the only artist with a current link to it, or
	// several. A slice, since the table has millions of rows.
	const several = -1
	var holders []int32
	if err := l.readPairs(artistURLTable, func(link linkRow, artist, url int32) error {
		if !l.artists.has(artist) {
			return missingFrom(artistTable, artist)
		}
		if n := l.kept[artist]; n != nil {
			uses[url] = append(uses[url], use{by: n, artist: artist, link: link})
		}
		if !link.ended {
			if missing := int(url) + 1 - len(holders); missing > 0 {
				holders = append(holders, make([]int32, missing)...)
			}
			switch holders[url] {
			case 0:
				holders[url] = artist
			case artist:
			default:
				holders[url] = several
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := l.read(urlTable, func(f [][]byte) error {
		id, err := parseID(f[urlID])
		if err != nil {
			return err
		}
		for _, u := range uses[id] {
			shared := int(id) < len(holders) && holders[id] != 0 && holders[id] != u.artist
			u.by.URLs = append(u.by.URLs, ArtistURL{URL: parseText(f[urlText]), Relation: l.linkNames[u.link.kind], Ended: u.link.ended, Shared: shared})
		}
		delete(uses, id)
		return nil
	}); err != nil {
		return err
	}
	for id := range uses {
		return fmt.Errorf("table %s: %w", artistURLTable.name, missingFrom(urlTable, id))
	}
	return nil
}

func (l *artistLoad) readAreas() error {
	types, err := readKinds(l.read, areaTypeTable)
	if err != nil {
		return err
	}
	areas := map[int32]Area{}
	if err := l.read(areaTable, func(f [][]byte) error {
		id, err := parseID(f[areaID])
		if err != nil {
			return err
		}
		kind, err := parseOptionalID(f[areaType])
		if err != nil {
			return err
		}
		if _, ok := types[kind]; !ok && kind != 0 {
			return missingFrom(areaTypeTable, kind)
		}
		areas[id] = Area{Name: parseText(f[areaName]), Type: types[kind]}
		return nil
	}); err != nil {
		return err
	}
	containers := map[int32][]int32{}
	if err := l.readPairs(areaAreaTable, func(link linkRow, outer, inner int32) error {
		for _, id := range [2]int32{outer, inner} {
			if _, ok := areas[id]; !ok {
				return missingFrom(areaTable, id)
			}
		}
		if link.kind == l.partOf && !link.ended {
			containers[inner] = append(containers[inner], outer)
		}
		return nil
	}); err != nil {
		return err
	}
	// An area can lie in several, and a walk must end if they circle.
	walkUp := func(from int32, follow func(Area) bool) []int32 {
		walk := []int32{from}
		for i := 0; i < len(walk); i++ {
			for _, outer := range containers[walk[i]] {
				if follow(areas[outer]) && !slices.Contains(walk, outer) {
					walk = append(walk, outer)
				}
			}
		}
		return walk
	}
	urban := func(a Area) bool { return a.Type == "City" || a.Type == "District" }
	for _, inner := range slices.Sorted(maps.Keys(containers)) {
		if !urban(areas[inner]) {
			continue
		}
		for _, outer := range walkUp(inner, urban)[1:] {
			if city := areas[outer]; city.Type == "City" {
				city.Districts = append(city.Districts, areas[inner].Name)
				areas[outer] = city
			}
		}
	}
	for _, n := range l.kept {
		for _, area := range n.areas {
			if _, ok := areas[area]; !ok {
				return fmt.Errorf("table %s: %w", artistTable.name, missingFrom(areaTable, area))
			}
			walk := walkUp(area, func(Area) bool { return true })
			chain := make([]Area, len(walk))
			for i, id := range walk {
				chain[i] = areas[id]
			}
			n.Places = append(n.Places, chain)
		}
	}
	return nil
}
