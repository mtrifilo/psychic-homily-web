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

// NewDumpArtistRels returns lookups over links. A lookup fails only for an id
// the download does not have or the links were not loaded for.
func NewDumpArtistRels(links *mbdump.ArtistLinks) catalog.MBArtistRelsLookups {
	return dumpArtistRels{links: links}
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

// dumpRelType names a kind as MapMBArtistRels knows it; a kind it does not
// know has no name and makes no link.
func dumpRelType(kind mbdump.ArtistLinkKind) string {
	switch kind {
	case mbdump.MemberOfBand:
		return catalog.MBRelTypeMemberOfBand
	case mbdump.IsPerson:
		return catalog.MBRelTypeIsPerson
	}
	return ""
}
