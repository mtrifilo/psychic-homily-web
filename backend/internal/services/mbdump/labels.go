package mbdump

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// LabelDetail is a MusicBrainz label with what tells it from its namesakes.
type LabelDetail struct {
	Label
	// Area is the name of its place, or empty when MusicBrainz has none.
	Area string
	// BeginYear and EndYear are 0 when unknown. Ended can be set without EndYear.
	BeginYear, EndYear int
	Ended              bool
}

// FoundLabels is the answer of FindLabels.
type FoundLabels struct {
	// Labels are in the order of their ids.
	Labels []LabelDetail
	// Current gives the current id of each id asked for, by its IDKey. An id that is
	// not here is not in the export.
	Current map[string]string
	// Rows says how many rows each table had, in reading order.
	Rows []TableRows
}

// FindLabels finds the labels whose name isLabel accepts and those that mbids
// name, a merged label counting as the one it was merged into.
func (d *Dump) FindLabels(ctx context.Context, isLabel func(name string) bool, mbids []string) (*FoundLabels, error) {
	if err := d.requireTables(labelRedirectTable, labelTypeTable, areaTable, labelTable); err != nil {
		return nil, err
	}
	out := &FoundLabels{Labels: []LabelDetail{}, Current: map[string]string{}}
	read := func(t table, row func([][]byte) error) error {
		n, err := d.read(ctx, t, row)
		out.Rows = append(out.Rows, TableRows{Table: t.name, Rows: n})
		return err
	}
	asked := askFor(mbids)
	oldIDs, replacements, err := readOldIDs(read, labelRedirectTable, labelRedirectGID, labelRedirectNewID, asked)
	if err != nil {
		return nil, err
	}
	types, err := readKinds(read, labelTypeTable)
	if err != nil {
		return nil, err
	}
	areas := map[int32]string{}
	if err := read(areaTable, func(f [][]byte) error {
		id, err := parseID(f[areaID])
		areas[id] = parseText(f[areaName])
		return err
	}); err != nil {
		return nil, err
	}
	var all idSet
	if err := read(labelTable, func(f [][]byte) error {
		id, label, err := parseLabel(f, types)
		if err != nil {
			return err
		}
		all.add(id)
		for _, old := range oldIDs[id] {
			out.Current[old] = label.MBID
		}
		named := asked.found(label.MBID, id)
		if named {
			out.Current[label.MBID] = label.MBID
		}
		if !named && len(oldIDs[id]) == 0 && !isLabel(label.Name) {
			return nil
		}
		detail := LabelDetail{Label: label}
		area, err := parseOptionalID(f[labelArea])
		if err != nil {
			return err
		}
		if _, ok := areas[area]; !ok && area != 0 {
			return missingFrom(areaTable, area)
		}
		detail.Area = areas[area]
		if detail.Ended, err = parseBool(f[labelEnded]); err != nil {
			return err
		}
		if detail.BeginYear, err = parseOptionalYear(f[labelBeginYear]); err != nil {
			return err
		}
		if detail.EndYear, err = parseOptionalYear(f[labelEndYear]); err != nil {
			return err
		}
		out.Labels = append(out.Labels, detail)
		return nil
	}); err != nil {
		return nil, err
	}
	if id := replacements.firstMissing(all); id != 0 {
		return nil, fmt.Errorf("table %s: %w", labelRedirectTable.name, missingFrom(labelTable, id))
	}
	slices.SortFunc(out.Labels, func(a, b LabelDetail) int { return strings.Compare(a.MBID, b.MBID) })
	return out, nil
}

// ReleaseGroupsOnLabels gives the current ids, sorted, of the release groups with a
// pressing on one of the labels that mbids name by their current ids. Like
// FindAlbums it leaves it to the loaders that take the ids to check that the tables
// are whole.
func (d *Dump) ReleaseGroupsOnLabels(ctx context.Context, mbids []string) ([]string, []TableRows, error) {
	if err := d.requireTables(labelTypeTable, labelTable, releaseLabelTable, releaseTable, releaseGroupTable); err != nil {
		return nil, nil, err
	}
	var rows []TableRows
	read := func(t table, row func([][]byte) error) error {
		n, err := d.read(ctx, t, row)
		rows = append(rows, TableRows{Table: t.name, Rows: n})
		return err
	}
	asked := askFor(mbids)
	on, _, err := releaseGroupsOn(read, func(l Label) bool { _, ok := asked.row[l.MBID]; return ok })
	if err != nil {
		return nil, nil, err
	}
	groups := []string{}
	if err := read(releaseGroupTable, func(f [][]byte) error {
		id, err := parseID(f[releaseGroupID])
		if err != nil || !on.has(id) {
			return err
		}
		gid, err := parseGID(f[releaseGroupGID])
		groups = append(groups, gid)
		return err
	}); err != nil {
		return nil, nil, err
	}
	slices.Sort(groups)
	return groups, rows, nil
}
