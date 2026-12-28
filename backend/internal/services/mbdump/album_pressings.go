package mbdump

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Pressing is one MusicBrainz release with its labels and credited artists.
// Its artist and label ids are the current ones: the tables refer to a merged
// artist or label by the row it was merged into.
type Pressing struct {
	MBID string
	// ReleaseGroups are the ids, among those asked for, that name its release
	// group, lower-cased and trimmed: more than one when an old id and the
	// current one were asked for.
	ReleaseGroups []string
	Title         string
	// Status is empty when MusicBrainz has none.
	Status  string
	Labels  []PressingLabel
	Credits []CreditedArtist
}

// PressingLabel is one label entry of a pressing. An entry that names no
// label, such as a catalog number alone, has an empty MBID.
type PressingLabel struct {
	MBID, Name, Type, Disambiguation string
	CatalogNumber                    string
}

// CreditedArtist is one artist of a pressing's credit.
type CreditedArtist struct {
	// CreditedAs is the name on the pressing; Name is the artist's own.
	MBID, CreditedAs, Name string
}

// ErrReleaseGroupNotFound marks an id that is neither a release group's nor one
// merged into a release group.
var ErrReleaseGroupNotFound = errors.New("the MusicBrainz download has no release group with that id")

// AlbumPressings holds every pressing of one set of release groups.
type AlbumPressings struct {
	groups, artists askedIDs
	// byGroup and byArtist are keyed by row.
	byGroup, byArtist map[int32][]*Pressing
	// Rows says how many rows each table had, in reading order.
	Rows []TableRows
}

// askedIDs maps ids asked for to the rows they name.
type askedIDs struct {
	// row is 0 for an id that was not found.
	row map[string]int32
	// merged counts the ids found only as merged ones.
	merged int
}

func askFor(mbids []string) askedIDs {
	a := askedIDs{row: make(map[string]int32, len(mbids))}
	for _, id := range mbids {
		a.row[idKey(id)] = 0
	}
	return a
}

// found records the row a current id names, if it was asked for.
func (a *askedIDs) found(gid string, row int32) bool {
	_, ok := a.row[gid]
	if ok {
		a.row[gid] = row
	}
	return ok
}

// foundMerged records the row an old id was merged into, if it was asked for
// and is no current id.
func (a *askedIDs) foundMerged(gid string, row int32) bool {
	have, ok := a.row[gid]
	if !ok || have != 0 {
		return false
	}
	a.row[gid] = row
	a.merged++
	return true
}

// MergedReleaseGroups is how many of the release group ids asked for are old
// ids of a merged release group.
func (p *AlbumPressings) MergedReleaseGroups() int { return p.groups.merged }

// MergedArtists is how many of the artist ids asked for are old ids of a merged
// artist.
func (p *AlbumPressings) MergedArtists() int { return p.artists.merged }

// OfReleaseGroup returns the pressings of one of the release groups given to
// LoadAlbumPressings, whoever they credit.
func (p *AlbumPressings) OfReleaseGroup(mbid string) ([]*Pressing, error) {
	row, loaded := p.groups.row[idKey(mbid)]
	if !loaded {
		return nil, fmt.Errorf("release group %s: %w", mbid, ErrNotLoaded)
	}
	if row == 0 {
		return nil, fmt.Errorf("%s: %w", mbid, ErrReleaseGroupNotFound)
	}
	return p.byGroup[row], nil
}

// OfArtist returns the pressings that credit one of the artists given to
// LoadAlbumPressings, among those of the release groups given.
func (p *AlbumPressings) OfArtist(mbid string) ([]*Pressing, error) {
	row, loaded := p.artists.row[idKey(mbid)]
	if !loaded {
		return nil, fmt.Errorf("artist %s: %w", mbid, ErrNotLoaded)
	}
	if row == 0 {
		return nil, fmt.Errorf("%s: %w", mbid, ErrArtistNotFound)
	}
	return p.byArtist[row], nil
}

// idKey is the form the tables write ids in.
func idKey(mbid string) string { return strings.ToLower(strings.TrimSpace(mbid)) }

// pressingRow is a pressing while its references are still row ids.
type pressingRow struct {
	*Pressing
	credit int32
}

type creditRow struct {
	position   int
	artist     int32
	creditedAs string
}

type labelEntry struct {
	pressing      *Pressing
	label         int32
	catalogNumber string
}

// albumLoad is the state of one LoadAlbumPressings call. The sets hold the rows
// a table has, or the rows other tables name, for every row of the export and
// not only for the pressings kept.
type albumLoad struct {
	d   *Dump
	ctx context.Context
	out *AlbumPressings

	groups, releases, credits, artists idSet
	namedCredits, namedArtists         idSet
	namedLabels                        idSet

	pressings   map[int32]pressingRow
	order       []int32
	creditNames map[int32][]creditRow
	entries     []labelEntry
}

// LoadAlbumPressings reads every pressing of the release groups named by
// releaseGroups, and finds the artists named by artists. An old id of a merged
// release group or artist counts as the one it was merged into.
//
// It fails when a table is missing, malformed or ends inside a row, and when a
// row of any table read here names a row that its table lacks or a credit has
// fewer artists than it should, each of which means that a table lost rows.
//
// Three losses stay unseen; Rows is there to compare with another export. A
// pressing whose release_label rows are lost has fewer labels. A lost release
// that no label entry names is missing. A lost redirect, or a lost artist or
// release group that no other row names, makes an id read as not found.
func (d *Dump) LoadAlbumPressings(ctx context.Context, releaseGroups, artists []string) (*AlbumPressings, error) {
	if err := d.requireTables(releaseGroupTable, releaseGroupRedirectTable, releaseStatusTable, releaseTable, artistCreditTable, artistCreditNameTable,
		artistTable, artistRedirectTable, releaseLabelTable, labelTypeTable, labelTable); err != nil {
		return nil, err
	}
	l := &albumLoad{d: d, ctx: ctx,
		out: &AlbumPressings{
			groups: askFor(releaseGroups), artists: askFor(artists),
			byGroup: map[int32][]*Pressing{}, byArtist: map[int32][]*Pressing{},
		},
		pressings: map[int32]pressingRow{}, creditNames: map[int32][]creditRow{},
	}
	for _, step := range []func() error{l.readReleases, l.readCredits, l.readLabels} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return l.out, nil
}

func (l *albumLoad) read(t table, row func([][]byte) error) error {
	n, err := l.d.read(l.ctx, t, row)
	l.out.Rows = append(l.out.Rows, TableRows{Table: t.name, Rows: n})
	return err
}

// readKinds reads a table that names statuses or types.
func readKinds(read tableReader, t table) (map[int32]string, error) {
	names := map[int32]string{}
	err := read(t, func(f [][]byte) error {
		id, err := parseID(f[kindID])
		names[id] = parseText(f[kindName])
		return err
	})
	return names, err
}

// readRedirects reads a table of merged ids and calls found for each with the
// row that replaced it, which must be one of have, the rows of table of.
func readRedirects(read tableReader, t, of table, gidColumn, newIDColumn int, have idSet, found func(gid string, row int32)) error {
	return read(t, func(f [][]byte) error {
		gid, err := parseGID(f[gidColumn])
		if err != nil {
			return err
		}
		id, err := parseID(f[newIDColumn])
		if err != nil {
			return err
		}
		if !have.has(id) {
			return missingFrom(of, id)
		}
		found(gid, id)
		return nil
	})
}

func (l *albumLoad) readReleases() error {
	// wanted lists the ids asked for that name each release group row.
	wanted := map[int32][]string{}
	if err := l.read(releaseGroupTable, func(f [][]byte) error {
		id, err := parseID(f[releaseGroupID])
		if err != nil {
			return err
		}
		gid, err := parseGID(f[releaseGroupGID])
		if err != nil {
			return err
		}
		l.groups.add(id)
		if l.out.groups.found(gid, id) {
			wanted[id] = append(wanted[id], gid)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := readRedirects(l.read, releaseGroupRedirectTable, releaseGroupTable, releaseGroupRedirectGID, releaseGroupRedirectNewID, l.groups, func(gid string, id int32) {
		if l.out.groups.foundMerged(gid, id) {
			wanted[id] = append(wanted[id], gid)
		}
	}); err != nil {
		return err
	}
	statuses, err := readKinds(l.read, releaseStatusTable)
	if err != nil {
		return err
	}
	return l.read(releaseTable, func(f [][]byte) error {
		id, err := parseID(f[releaseID])
		if err != nil {
			return err
		}
		credit, err := parseID(f[releaseArtistCredit])
		if err != nil {
			return err
		}
		group, err := parseID(f[releaseReleaseGroup])
		if err != nil {
			return err
		}
		status, err := parseOptionalID(f[releaseStatus])
		if err != nil {
			return err
		}
		if !l.groups.has(group) {
			return missingFrom(releaseGroupTable, group)
		}
		if _, ok := statuses[status]; !ok && status != 0 {
			return missingFrom(releaseStatusTable, status)
		}
		l.releases.add(id)
		l.namedCredits.add(credit)
		ids, ok := wanted[group]
		if !ok {
			return nil
		}
		gid, err := parseGID(f[releaseGID])
		if err != nil {
			return err
		}
		p := &Pressing{MBID: gid, ReleaseGroups: ids, Title: parseText(f[releaseName]), Status: statuses[status]}
		l.pressings[id] = pressingRow{Pressing: p, credit: credit}
		l.order = append(l.order, id)
		l.out.byGroup[group] = append(l.out.byGroup[group], p)
		l.creditNames[credit] = nil
		return nil
	})
}

func (l *albumLoad) readCredits() error {
	// artistCounts holds how many artists each credit of a pressing kept has.
	artistCounts := map[int32]int{}
	if err := l.read(artistCreditTable, func(f [][]byte) error {
		credit, err := parseID(f[artistCreditID])
		if err != nil {
			return err
		}
		if _, ok := l.creditNames[credit]; !ok {
			return nil
		}
		count, err := strconv.Atoi(string(f[artistCreditArtistCount]))
		if err != nil {
			return fmt.Errorf("%q is not a count", f[artistCreditArtistCount])
		}
		artistCounts[credit] = count
		return nil
	}); err != nil {
		return err
	}
	if err := l.read(artistCreditNameTable, func(f [][]byte) error {
		credit, err := parseID(f[artistCreditNameCredit])
		if err != nil {
			return err
		}
		artist, err := parseID(f[artistCreditNameArtist])
		if err != nil {
			return err
		}
		l.credits.add(credit)
		l.namedArtists.add(artist)
		names, ok := l.creditNames[credit]
		if !ok {
			return nil
		}
		position, err := strconv.Atoi(string(f[artistCreditNamePosition]))
		if err != nil {
			return fmt.Errorf("%q is not a position", f[artistCreditNamePosition])
		}
		l.creditNames[credit] = append(names, creditRow{position: position, artist: artist, creditedAs: parseText(f[artistCreditNameName])})
		return nil
	}); err != nil {
		return err
	}
	if id := l.namedCredits.firstMissing(l.credits); id != 0 {
		return fmt.Errorf("table %s: %w", releaseTable.name, missingFrom(artistCreditNameTable, id))
	}
	for credit, names := range l.creditNames {
		if want := artistCounts[credit]; len(names) != want {
			return fmt.Errorf("table %s has %d artists of credit %d, and table %s says %d", artistCreditNameTable.name, len(names), credit, artistCreditTable.name, want)
		}
	}

	type artistRow struct{ mbid, name string }
	credited := map[int32]artistRow{}
	for _, names := range l.creditNames {
		for _, n := range names {
			credited[n.artist] = artistRow{}
		}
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
		l.out.artists.found(gid, id)
		if _, ok := credited[id]; ok {
			credited[id] = artistRow{mbid: gid, name: parseText(f[artistName])}
		}
		return nil
	}); err != nil {
		return err
	}
	if id := l.namedArtists.firstMissing(l.artists); id != 0 {
		return fmt.Errorf("table %s: %w", artistCreditNameTable.name, missingFrom(artistTable, id))
	}
	if err := readRedirects(l.read, artistRedirectTable, artistTable, artistRedirectGID, artistRedirectNewID, l.artists, func(gid string, id int32) {
		l.out.artists.foundMerged(gid, id)
	}); err != nil {
		return err
	}

	// Pressings with the same credit share one slice.
	credits := make(map[int32][]CreditedArtist, len(l.creditNames))
	for credit, names := range l.creditNames {
		slices.SortFunc(names, func(a, b creditRow) int { return a.position - b.position })
		for _, n := range names {
			credits[credit] = append(credits[credit], CreditedArtist{MBID: credited[n.artist].mbid, CreditedAs: n.creditedAs, Name: credited[n.artist].name})
		}
	}
	for _, id := range l.order {
		p := l.pressings[id]
		p.Credits = credits[p.credit]
		seen := map[int32]bool{}
		for _, n := range l.creditNames[p.credit] {
			if !seen[n.artist] {
				seen[n.artist] = true
				l.out.byArtist[n.artist] = append(l.out.byArtist[n.artist], p.Pressing)
			}
		}
	}
	return nil
}

func (l *albumLoad) readLabels() error {
	if err := l.read(releaseLabelTable, func(f [][]byte) error {
		release, err := parseID(f[releaseLabelRelease])
		if err != nil {
			return err
		}
		label, err := parseOptionalID(f[releaseLabelLabel])
		if err != nil {
			return err
		}
		if !l.releases.has(release) {
			return missingFrom(releaseTable, release)
		}
		if label != 0 {
			l.namedLabels.add(label)
		}
		if p, ok := l.pressings[release]; ok {
			l.entries = append(l.entries, labelEntry{pressing: p.Pressing, label: label, catalogNumber: parseText(f[releaseLabelCatalogNumber])})
		}
		return nil
	}); err != nil {
		return err
	}
	types, err := readKinds(l.read, labelTypeTable)
	if err != nil {
		return err
	}
	labels := map[int32]PressingLabel{}
	for _, e := range l.entries {
		labels[e.label] = PressingLabel{}
	}
	var all idSet
	if err := l.read(labelTable, func(f [][]byte) error {
		id, err := parseID(f[labelID])
		if err != nil {
			return err
		}
		gid, err := parseGID(f[labelGID])
		if err != nil {
			return err
		}
		typ, err := parseOptionalID(f[labelType])
		if err != nil {
			return err
		}
		if _, ok := types[typ]; !ok && typ != 0 {
			return missingFrom(labelTypeTable, typ)
		}
		all.add(id)
		if _, ok := labels[id]; ok {
			labels[id] = PressingLabel{MBID: gid, Name: parseText(f[labelName]), Type: types[typ], Disambiguation: parseText(f[labelComment])}
		}
		return nil
	}); err != nil {
		return err
	}
	if id := l.namedLabels.firstMissing(all); id != 0 {
		return fmt.Errorf("table %s: %w", releaseLabelTable.name, missingFrom(labelTable, id))
	}
	for _, e := range l.entries {
		label := labels[e.label]
		label.CatalogNumber = e.catalogNumber
		e.pressing.Labels = append(e.pressing.Labels, label)
	}
	return nil
}
