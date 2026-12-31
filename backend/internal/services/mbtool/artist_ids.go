package mbtool

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"psychic-homily-backend/internal/services/mbdump"
)

// IDDoubt says why the MusicBrainz id of an artist of ours does not show which
// act it is.
type IDDoubt string

const (
	// NoID: the artist has none.
	NoID IDDoubt = "our_artist_has_no_id"
	// SharedID: several of our artists have it.
	SharedID IDDoubt = "id_on_several_artists"
	// UnknownID: the download lacks it.
	UnknownID IDDoubt = "artist_id_not_in_download"
	// Excluded: an exclusion file names the artist.
	Excluded IDDoubt = "artist_excluded"
)

// ArtistIDs tells which of our artists are the acts MusicBrainz credits. It is
// the one place that decides whether a stored id is safe to act on.
type ArtistIDs struct {
	current  map[string]string
	excluded map[uint][]string
	// holders lists our artists by the current id they have, and byName those with
	// a doubt and everyone all of them, by NameKey.
	holders, byName, everyone map[string][]*OurArtist

	// Unknown counts the artists whose id the download lacks.
	Unknown int
	// ExcludedGone are the excluded artists that are not among ours, in order.
	ExcludedGone []uint
}

// NewArtistIDs takes all our artists, the current id of each of their ids that the
// download has (mbdump.AlbumCredits.Artists), and Exclusions.Artists.
func NewArtistIDs(artists []*OurArtist, current map[string]string, excluded map[uint][]string) *ArtistIDs {
	ids := &ArtistIDs{current: current, excluded: excluded, holders: map[string][]*OurArtist{}, byName: map[string][]*OurArtist{}, everyone: map[string][]*OurArtist{}}
	gone := maps.Clone(excluded)
	for _, a := range artists {
		delete(gone, a.ArtistID)
		if a.MBID == "" {
			continue
		}
		if current[a.MBID] == "" {
			ids.Unknown++
		}
		ids.holders[ids.Current(a.MBID)] = append(ids.holders[ids.Current(a.MBID)], a)
	}
	for _, a := range artists {
		ids.everyone[NameKey(a.Name)] = append(ids.everyone[NameKey(a.Name)], a)
		if len(ids.Doubts(a)) > 0 {
			ids.byName[NameKey(a.Name)] = append(ids.byName[NameKey(a.Name)], a)
		}
	}
	ids.ExcludedGone = append([]uint{}, slices.Sorted(maps.Keys(gone))...)
	return ids
}

// Current is the id that replaced a merged one. One that the download lacks
// stays as it is, so that two artists of ours with it still share it.
func (ids *ArtistIDs) Current(id string) string { return cmp.Or(ids.current[id], id) }

// Holders are our artists with a current id, whatever the doubts.
func (ids *ArtistIDs) Holders(current string) []*OurArtist { return ids.holders[current] }

// Safe is our artist who is the credited one for certain, or nil.
func (ids *ArtistIDs) Safe(c mbdump.CreditedArtist) *OurArtist {
	if holders := ids.holders[c.MBID]; len(holders) == 1 && len(ids.Doubts(holders[0])) == 0 && !c.IsSpecialPurpose() {
		return holders[0]
	}
	return nil
}

// WrongAct says, by SharedID and Excluded, why the artist may carry the id of
// another act. It is empty when nothing is known against the id.
func (ids *ArtistIDs) WrongAct(a *OurArtist) map[IDDoubt]string {
	doubts := map[IDDoubt]string{}
	if a.MBID != "" {
		if holders := ids.holders[ids.Current(a.MBID)]; len(holders) > 1 {
			doubts[SharedID] = fmt.Sprintf("the id of artist %d, %s, is also on %s", a.ArtistID, a.Name, describe(holders, a))
		}
	}
	if reasons, ok := ids.excluded[a.ArtistID]; ok {
		doubts[Excluded] = fmt.Sprintf("artist %d, %s, is excluded: %s", a.ArtistID, a.Name, strings.Join(reasons, "; "))
	}
	return doubts
}

// Doubts is WrongAct, and also NoID and UnknownID: an artist with one of these can
// be told only by the name. An id is safe when Doubts is empty.
func (ids *ArtistIDs) Doubts(a *OurArtist) map[IDDoubt]string {
	doubts := ids.WrongAct(a)
	switch {
	case a.MBID == "":
		doubts[NoID] = "our artist has the name, but no MusicBrainz id"
	case ids.current[a.MBID] == "":
		doubts[UnknownID] = "our artist has the name, and an id that the download lacks"
	}
	return doubts
}

// Named are ours with the name of a credited artist and a doubt about the id.
func (ids *ArtistIDs) Named(c mbdump.CreditedArtist) []*OurArtist { return named(ids.byName, c) }

func named(byName map[string][]*OurArtist, c mbdump.CreditedArtist) []*OurArtist {
	found := slices.Clone(byName[NameKey(c.Name)])
	if NameKey(c.CreditedAs) != NameKey(c.Name) {
		found = append(found, byName[NameKey(c.CreditedAs)]...)
	}
	return found
}

// OtherWithName says who of ours has the credited name when a, who has the id,
// does not: the id may be on the wrong one of them. Else it is empty.
func (ids *ArtistIDs) OtherWithName(a *OurArtist, c mbdump.CreditedArtist) string {
	others := named(ids.everyone, c)
	if len(others) == 0 || a.IsNamed(c) {
		return ""
	}
	return fmt.Sprintf("artist %d, %s, does not have the credited name, and %s does", a.ArtistID, a.Name, describe(others, a))
}

// IsNamed reports whether the artist has the credited name or the act's own.
func (a *OurArtist) IsNamed(c mbdump.CreditedArtist) bool {
	return NameKey(a.Name) == NameKey(c.Name) || NameKey(a.Name) == NameKey(c.CreditedAs)
}

func describe(artists []*OurArtist, but *OurArtist) string {
	var out []string
	for _, a := range artists {
		if a != but {
			out = append(out, fmt.Sprintf("artist %d, %s", a.ArtistID, a.Name))
		}
	}
	return strings.Join(out, " and ")
}
