package mbdump

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SchemaSequence is the one MusicBrainz schema version this package reads.
const SchemaSequence = schemaSequence

// Tables returns the names of the tables a local copy of the export holds: the
// ones this package's loaders read, and more for reports to come. It is the only
// such list; whatever unpacks an archive takes it from here. The names and their
// order are part of a copy's version: any change to either makes every copy out
// of date, and the next refresh downloads the export again. So a table stays in
// its place when it gets a loader.
func Tables() []string {
	var names []string
	for _, t := range []table{
		// LoadArtistLinks: the band member and alias links.
		artistTable, artistRedirectTable, artistArtistTable, linkTable, linkTypeTable,
		// LoadAlbumPressings: the album label report, with artistTable and
		// artistRedirectTable above.
		releaseGroupTable, releaseGroupRedirectTable, releaseTable, releaseStatusTable, releaseLabelTable,
		labelTable, labelTypeTable, artistCreditTable, artistCreditNameTable,
	} {
		names = append(names, t.name)
	}
	return append(names,
		// Web links, places and album facts, with or without a loader.
		"area", "area_type", "l_area_area",
		"artist_alias", "artist_type",
		"label_gid_redirect", "l_artist_label",
		"url", "l_artist_url", "l_release_group_url", "l_release_url",
		"link_attribute", "link_attribute_type",
		"release_country", "release_unknown_country",
		"release_group_primary_type", "release_group_secondary_type", "release_group_secondary_type_join",
	)
}

// CheckComplete returns an error naming every table of Tables that is missing,
// empty, or not a regular file. It does not read the rows. A table that cannot
// be looked at gives the file system's own error.
func (d *Dump) CheckComplete() error {
	var bad []string
	for _, name := range Tables() {
		info, err := os.Lstat(filepath.Join(d.tables, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			bad = append(bad, name)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("the MusicBrainz download lacks these tables, or has them empty: %s", strings.Join(bad, ", "))
	}
	return nil
}
