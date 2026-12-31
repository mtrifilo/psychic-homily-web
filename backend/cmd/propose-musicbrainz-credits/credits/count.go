package credits

import (
	"slices"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

const (
	// sampleSeed is fixed so that the same proposals give the same sample.
	sampleSeed = 1
	SampleSize = 50
)

// Count fills in the counts of what r lists.
func Count(r *Report) {
	c := &r.Counts
	c.Proposed = group(r.Proposed)
	c.ProposedUpcoming = group(slices.DeleteFunc(slices.Clone(r.Proposed), func(c Credit) bool { return c.Artist.NextShow == nil }))
	c.Held, c.HeldAny, c.HeldUpcoming = map[Reason]int{}, map[Reason]int{}, map[Reason]int{}
	c.HeldWords = map[Reason]map[string]int{UnclearWord: {}, UnconfirmedWord: {}}
	for _, reason := range Reasons {
		c.Held[reason], c.HeldAny[reason], c.HeldUpcoming[reason] = 0, 0, 0
	}
	for _, held := range r.Held {
		first := held.Reasons[0]
		c.Held[first]++
		if held.Artist.NextShow != nil {
			c.HeldUpcoming[first]++
		}
		if words := c.HeldWords[first]; words != nil {
			words[held.HeldWord]++
		}
		for _, reason := range held.Reasons {
			c.HeldAny[reason]++
		}
	}
}

func group(proposed []Credit) Group {
	g := Group{Credits: len(proposed), ByRole: map[string]int{}, ByWord: map[string]int{}}
	artists, albums := map[uint]bool{}, map[uint]bool{}
	for _, c := range proposed {
		artists[c.Artist.ArtistID], albums[c.Album.ReleaseID] = true, true
		g.ByRole[c.Role]++
		g.ByWord[c.Word]++
		if c.MusicBrainz.NameDiffers {
			g.NameDiffers++
		}
		if c.MusicBrainz.TitleDiffers {
			g.TitleDiffers++
		}
		if len(c.Namesakes) > 0 {
			g.WithNamesake++
		}
	}
	g.Artists, g.Albums = len(artists), len(albums)
	return g
}

// DrawSample takes half of the sample from the featured artists, of whom there
// are few, and half from the main ones.
func DrawSample(proposed []Credit, size int) Sample {
	// An artist can have several proposals, so their place in the list, which is
	// the same for the same proposals, tells them apart.
	of := func(role catalogm.ArtistReleaseRole) []uint {
		places := []uint{}
		for i, c := range proposed {
			if c.Role == string(role) {
				places = append(places, uint(i))
			}
		}
		return places
	}
	s := Sample{Seed: sampleSeed, Credits: []SampledCredit{}}
	for _, i := range mbtool.DrawSample(of(catalogm.ArtistReleaseRoleFeatured), of(catalogm.ArtistReleaseRoleMain), func(i uint) uint { return i }, sampleSeed, size) {
		s.Credits = append(s.Credits, SampledCredit{Credit: proposed[i]})
	}
	return s
}
