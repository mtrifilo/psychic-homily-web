package mbdump

import (
	"context"
	"fmt"
	"slices"
)

// tableReader calls row for every row of a table and records how many it had.
type tableReader func(t table, row func(fields [][]byte) error) error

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
	Artist
	// MergedIDs are old ids of the artist.
	MergedIDs []string
	Peers     []NamesakePeer
	// Labels are the labels on releases that credit the artist.
	Labels []NamesakeLabel
}

// NamesakeLabel is one label. SameName counts the labels with an equal name key,
// itself included: a name that several share says little about which one it is.
type NamesakeLabel struct {
	Name     string
	SameName int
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

// namesakeLoad is the state of one LoadNamesakes call.
type namesakeLoad struct {
	artistLoad
	out *Namesakes

	// found and peers are keyed by artist row; peers lists the ids asked for.
	found map[int32]*Namesake
	peers map[int32][]string
	key   func(string) string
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
	l.artistLoad = d.newArtistLoad(ctx, &l.out.Rows)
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
		n := &Namesake{}
		if err := l.keep(id, &n.Artist, f, gid); err != nil {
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
