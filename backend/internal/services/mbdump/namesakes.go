package mbdump

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

// tableReader calls row for every row of a table and records how many it had.
type tableReader func(t table, row func(fields [][]byte) error) error

// partOfArea is MusicBrainz's id for the link from an area to one inside it.
const partOfArea = "de7cc874-8b1b-3a05-8272-f3834c968fb7"

// CreditedTogether is the relation of two artists named in one release credit.
const CreditedTogether = "credited together on a release"

// NamesakeQuery says which artists LoadNamesakes looks for.
type NamesakeQuery struct {
	// Key is the form names are compared in. An empty key matches nothing.
	Key func(name string) string
	// Names holds the keys looked for.
	Names map[string]bool
	// Peers are ids of other artists. A namesake's links to them are loaded.
	Peers []string
}

// Namesake is one MusicBrainz artist with a name that was looked for.
type Namesake struct {
	MBID, Name, Disambiguation string
	// MergedIDs are old ids of the artist.
	MergedIDs []string
	// Ended is set for an artist that died or broke up; EndYear may still be 0.
	Ended   bool
	EndYear int
	// Places holds the artist's area and the area it began in, those it has:
	// each as the area itself followed by the areas that contain it.
	Places [][]Area
	URLs   []ArtistURL
	Peers  []NamesakePeer
	// Labels are the labels on releases that credit the artist.
	Labels []NamesakeLabel

	areas []int32
}

// NamesakeLabel is one label. SameName counts the labels with an equal name key,
// itself included: a name that several share says little about which one it is.
type NamesakeLabel struct {
	Name     string
	SameName int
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
	URL   string
	Ended bool
}

// NamesakePeer is a link to one of NamesakeQuery.Peers, named in lower case.
type NamesakePeer struct{ MBID, Relation string }

// Namesakes holds the artists found, by name key, in the export's order.
type Namesakes struct {
	ByName map[string][]*Namesake
	// ByOtherName holds artists that have the name only as another name.
	ByOtherName map[string][]*Namesake
	// Rows says how many rows each table had, in reading order.
	Rows []TableRows
}

// linkRow is a row of table link.
type linkRow struct {
	kind  int32
	ended bool
}

// namesakeLoad is the state of one LoadNamesakes call.
type namesakeLoad struct {
	read tableReader
	out  *Namesakes

	artists idSet
	// found and peers are keyed by artist row; peers lists the ids asked for.
	found map[int32]*Namesake
	peers map[int32][]string

	links     map[int32]linkRow
	linkNames map[int32]string
	partOf    int32
	key       func(string) string
}

// LoadNamesakes finds every artist with one of the names looked for, and reads
// their places, web links, labels and links to the peers.
//
// It fails when a table is missing, malformed or ends inside a row, and when a
// row it uses names a row that its table lacks. A table cut off between two
// rows can otherwise show only in Rows: a lost artist, other name, web link or
// label makes the evidence thinner, and a lost artist can make a shared name
// look like the name of one artist.
func (d *Dump) LoadNamesakes(ctx context.Context, q NamesakeQuery) (*Namesakes, error) {
	if err := d.requireTables(artistAliasTable, artistTable, artistRedirectTable, linkTypeTable, linkTable, artistArtistTable,
		artistURLTable, urlTable, areaTypeTable, areaTable, areaAreaTable,
		artistCreditNameTable, releaseTable, releaseLabelTable, labelTable); err != nil {
		return nil, err
	}
	l := &namesakeLoad{
		out:   &Namesakes{ByName: map[string][]*Namesake{}, ByOtherName: map[string][]*Namesake{}},
		found: map[int32]*Namesake{}, peers: map[int32][]string{}, key: q.Key,
	}
	l.read = func(t table, row func([][]byte) error) error {
		n, err := d.read(ctx, t, row)
		l.out.Rows = append(l.out.Rows, TableRows{Table: t.name, Rows: n})
		return err
	}
	if err := l.readArtists(q); err != nil {
		return nil, err
	}
	for _, step := range []func() error{l.readLinks, l.readPeers, l.readURLs, l.readAreas, l.readReleases} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return l.out, nil
}

func (l *namesakeLoad) readArtists(q NamesakeQuery) error {
	otherNames := map[int32][]string{}
	var named idSet
	if err := l.read(artistAliasTable, func(f [][]byte) error {
		id, err := parseID(f[artistAliasArtist])
		if err != nil {
			return err
		}
		named.add(id)
		if key := q.Key(parseText(f[artistAliasName])); key != "" && q.Names[key] && !slices.Contains(otherNames[id], key) {
			otherNames[id] = append(otherNames[id], key)
		}
		return nil
	}); err != nil {
		return err
	}
	peers := askFor(q.Peers)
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
		if peers.found(gid, id) {
			l.peers[id] = append(l.peers[id], gid)
		}
		name := parseText(f[artistName])
		key := q.Key(name)
		sameName := key != "" && q.Names[key]
		others := otherNames[id]
		if !sameName && len(others) == 0 {
			return nil
		}
		n, err := parseNamesake(f, gid, name)
		if err != nil {
			return err
		}
		l.found[id] = n
		if sameName {
			l.out.ByName[key] = append(l.out.ByName[key], n)
		}
		for _, other := range others {
			if other != key {
				l.out.ByOtherName[other] = append(l.out.ByOtherName[other], n)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if id := named.firstMissing(l.artists); id != 0 {
		return fmt.Errorf("table %s: %w", artistAliasTable.name, missingFrom(artistTable, id))
	}
	return readRedirects(l.read, artistRedirectTable, artistTable, artistRedirectGID, artistRedirectNewID, l.artists, func(gid string, id int32) {
		if peers.foundMerged(gid, id) {
			l.peers[id] = append(l.peers[id], gid)
		}
		if n := l.found[id]; n != nil {
			n.MergedIDs = append(n.MergedIDs, gid)
		}
	})
}

func parseNamesake(f [][]byte, gid, name string) (*Namesake, error) {
	n := &Namesake{MBID: gid, Name: name, Disambiguation: parseText(f[artistComment])}
	var err error
	if n.Ended, err = parseBool(f[artistEnded]); err != nil {
		return nil, err
	}
	if string(f[artistEndYear]) != null {
		if n.EndYear, err = strconv.Atoi(string(f[artistEndYear])); err != nil {
			return nil, fmt.Errorf("%q is not a year", f[artistEndYear])
		}
	}
	for _, column := range []int{artistBeginArea, artistArea} {
		area, err := parseOptionalID(f[column])
		if err != nil {
			return nil, err
		}
		if area != 0 && !slices.Contains(n.areas, area) {
			n.areas = append(n.areas, area)
		}
	}
	return n, nil
}

func (l *namesakeLoad) readLinks() error {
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
func (l *namesakeLoad) readPairs(t table, pair func(link linkRow, a, b int32) error) error {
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

// linkPeer records a relation between two artists when the first was found by
// name and the second is a peer.
func (l *namesakeLoad) linkPeer(a, b int32, relation string) {
	n := l.found[a]
	if n == nil || a == b {
		return
	}
	for _, mbid := range l.peers[b] {
		if p := (NamesakePeer{MBID: mbid, Relation: relation}); !slices.Contains(n.Peers, p) {
			n.Peers = append(n.Peers, p)
		}
	}
}

func (l *namesakeLoad) readPeers() error {
	return l.readPairs(artistArtistTable, func(link linkRow, a, b int32) error {
		for _, id := range [2]int32{a, b} {
			if !l.artists.has(id) {
				return missingFrom(artistTable, id)
			}
		}
		l.linkPeer(a, b, l.linkNames[link.kind])
		l.linkPeer(b, a, l.linkNames[link.kind])
		return nil
	})
}

func (l *namesakeLoad) readURLs() error {
	type use struct {
		by    *Namesake
		ended bool
	}
	uses := map[int32][]use{}
	if err := l.readPairs(artistURLTable, func(link linkRow, artist, url int32) error {
		if !l.artists.has(artist) {
			return missingFrom(artistTable, artist)
		}
		if n := l.found[artist]; n != nil {
			uses[url] = append(uses[url], use{by: n, ended: link.ended})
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
			u.by.URLs = append(u.by.URLs, ArtistURL{URL: parseText(f[urlText]), Ended: u.ended})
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

func (l *namesakeLoad) readAreas() error {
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
	for _, n := range l.found {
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

func (l *namesakeLoad) readReleases() error {
	// credits holds the namesakes and peers of each release credit.
	credits := map[int32][]int32{}
	var allCredits idSet
	if err := l.read(artistCreditNameTable, func(f [][]byte) error {
		credit, err := parseID(f[artistCreditNameCredit])
		if err != nil {
			return err
		}
		artist, err := parseID(f[artistCreditNameArtist])
		if err != nil {
			return err
		}
		if !l.artists.has(artist) {
			return missingFrom(artistTable, artist)
		}
		allCredits.add(credit)
		if l.found[artist] != nil || l.peers[artist] != nil {
			credits[credit] = append(credits[credit], artist)
		}
		return nil
	}); err != nil {
		return err
	}
	var releases idSet
	creditOf := map[int32]int32{}
	if err := l.read(releaseTable, func(f [][]byte) error {
		id, err := parseID(f[releaseID])
		if err != nil {
			return err
		}
		credit, err := parseID(f[releaseArtistCredit])
		if err != nil {
			return err
		}
		if !allCredits.has(credit) {
			return missingFrom(artistCreditNameTable, credit)
		}
		releases.add(id)
		artists := credits[credit]
		if len(artists) > 0 {
			creditOf[id] = credit
		}
		for _, a := range artists {
			for _, b := range artists {
				l.linkPeer(a, b, CreditedTogether)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	onLabel := map[int32][]*Namesake{}
	if err := l.read(releaseLabelTable, func(f [][]byte) error {
		release, err := parseID(f[releaseLabelRelease])
		if err != nil {
			return err
		}
		label, err := parseOptionalID(f[releaseLabelLabel])
		if err != nil {
			return err
		}
		if !releases.has(release) {
			return missingFrom(releaseTable, release)
		}
		if label == 0 {
			return nil
		}
		for _, artist := range credits[creditOf[release]] {
			if n := l.found[artist]; n != nil && !slices.Contains(onLabel[label], n) {
				onLabel[label] = append(onLabel[label], n)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	sameName := map[string]int{}
	if err := l.read(labelTable, func(f [][]byte) error {
		id, err := parseID(f[labelID])
		if err != nil {
			return err
		}
		name := parseText(f[labelName])
		sameName[l.key(name)]++
		for _, n := range onLabel[id] {
			n.Labels = append(n.Labels, NamesakeLabel{Name: name})
		}
		delete(onLabel, id)
		return nil
	}); err != nil {
		return err
	}
	for id := range onLabel {
		return fmt.Errorf("table %s: %w", releaseLabelTable.name, missingFrom(labelTable, id))
	}
	for _, n := range l.found {
		for i := range n.Labels {
			n.Labels[i].SameName = sameName[l.key(n.Labels[i].Name)]
		}
	}
	return nil
}
