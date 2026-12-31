package mbdump

import (
	"context"
	"fmt"
	"slices"
)

// MergedArtistIDs gives, for each current artist id in mbids, the old ids of
// the artists merged into it, by the id in lower case. An artist without any is
// left out.
//
// It fails for an id that is no artist's current one, an old id included. A
// table of old ids cut off between two rows shows in nothing: the lost ones are
// missing from the answer.
func (d *Dump) MergedArtistIDs(ctx context.Context, mbids []string) (map[string][]string, error) {
	if err := d.requireTables(artistTable, artistRedirectTable); err != nil {
		return nil, err
	}
	read := func(t table, row func([][]byte) error) error {
		_, err := d.read(ctx, t, row)
		return err
	}
	asked := askFor(mbids)
	idOf := map[int32]string{}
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
		if asked.found(gid, id) {
			idOf[id] = gid
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for _, mbid := range mbids {
		if asked.row[IDKey(mbid)] == 0 {
			return nil, fmt.Errorf("%s is no artist's current id in the MusicBrainz download", mbid)
		}
	}
	merged := map[string][]string{}
	if err := readRedirects(read, artistRedirectTable, artistTable, artistRedirectGID, artistRedirectNewID, artists, func(gid string, id int32) {
		if current, ok := idOf[id]; ok {
			merged[current] = append(merged[current], gid)
		}
	}); err != nil {
		return nil, err
	}
	for _, ids := range merged {
		slices.Sort(ids)
	}
	return merged, nil
}
