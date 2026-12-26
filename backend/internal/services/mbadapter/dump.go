package mbadapter

import (
	"context"
	"errors"
	"fmt"

	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbdump"
)

// dumpArtistRels answers catalog's artist-rels lookups from links read out of a
// MusicBrainz download. It holds no client, so it sends nothing.
type dumpArtistRels struct {
	links *mbdump.ArtistLinks
}

// DumpArtistRelsLoader returns a loader of lookups over dump, for
// catalog.MBArtistLinkReview. The tables are read during the load; a lookup
// afterwards cannot fail for a reason other than its id.
func DumpArtistRelsLoader(dump *mbdump.Dump) func(ctx context.Context, mbids []string) (catalog.MBArtistRelsLookups, error) {
	return func(ctx context.Context, mbids []string) (catalog.MBArtistRelsLookups, error) {
		links, err := dump.LoadArtistLinks(ctx, mbids)
		if err != nil {
			return nil, err
		}
		return dumpArtistRels{links: links}, nil
	}
}

func (d dumpArtistRels) LookupArtistArtistRelations(_ context.Context, mbid string) ([]catalog.MBArtistRel, catalog.MBLookupReport, error) {
	links, err := d.links.Of(mbid)
	if err != nil {
		if errors.Is(err, mbdump.ErrArtistNotFound) {
			err = fmt.Errorf("%w: %w", catalog.ErrMBArtistNotFound, err)
		}
		return nil, catalog.MBLookupReport{}, err
	}
	rels := make([]catalog.MBArtistRel, len(links))
	for i, l := range links {
		rels[i] = catalog.MBArtistRel{Type: dumpRelType(l.Kind), PeerMBID: l.PeerMBID, Ended: l.Ended}
	}
	return rels, catalog.MBLookupReport{}, nil
}

func (d dumpArtistRels) LookupArtistArtistRelationsOnce(ctx context.Context, mbid string) ([]catalog.MBArtistRel, catalog.MBLookupReport, error) {
	return d.LookupArtistArtistRelations(ctx, mbid)
}

func dumpRelType(kind mbdump.ArtistLinkKind) string {
	if kind == mbdump.IsPerson {
		return catalog.MBRelTypeIsPerson
	}
	return catalog.MBRelTypeMemberOfBand
}
