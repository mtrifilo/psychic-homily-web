package main

import (
	"cmp"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"psychic-homily-backend/cmd/propose-musicbrainz-credits/credits"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbtool"
)

const (
	// sampleSeed is fixed so that the same proposals give the same sample.
	sampleSeed = 1
	sampleSize = 50
	// printedCredits is how many proposals the summary prints.
	printedCredits = 40
)

// rules are what a reader must know before trusting a proposal.
var rules = []string{
	"Every proposal is as right as the stored MusicBrainz ids of the artist and of the album. name_differs and title_differs mark where a name or title is not the one MusicBrainz has.",
	"The credit is the one of the release group. A single pressing can credit others.",
	"A credit with one unclear joining word gives nobody a role, also not the names joined by a clear word: \"A & B with C\" is held back whole. A word that is in no list is unclear, and so is one that joins two listed words, such as \", and\".",
	"| and ; are not part of the decided rule. The credits with one are held as unconfirmed_joining_word, with the role they would get if these joined equals.",
	"Compilations are held apart: whether an artist on one is credited like on an album is not decided.",
	"A joint entry of ours, such as one named \"A & B\", is left as it is. The real artists are proposed beside it.",
	"our_artist_has_no_id: the name alone does not show that it is the same act. Nothing is said about artists that we have under another name, or with the name and the id of another act.",
	"namesakes are our other artists with the name and no id to trust. One can be a second entry for the act, to be joined first.",
	"another_artist_has_the_name: the artist with the MusicBrainz id does not have the credited name, and another of ours with no id to trust does, so the id may be on the wrong one. One with the id of another act is not reported.",
	"album_artists_not_confirmed: every artist that the album has here must be in MusicBrainz's credit by id, or be a joint entry. Else the album may be another act's, or the artist a second entry for the missing one.",
}

// count fills in the counts of what r lists.
func count(r *credits.Report) {
	c := &r.Counts
	c.Proposed = group(r.Proposed)
	c.ProposedUpcoming = group(slices.DeleteFunc(slices.Clone(r.Proposed), func(c credits.Credit) bool { return c.Artist.NextShow == nil }))
	c.Held, c.HeldAny, c.HeldUpcoming = map[credits.Reason]int{}, map[credits.Reason]int{}, map[credits.Reason]int{}
	c.HeldWords = map[credits.Reason]map[string]int{credits.UnclearWord: {}, credits.UnconfirmedWord: {}}
	for _, reason := range credits.Reasons {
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

func group(proposed []credits.Credit) credits.Group {
	g := credits.Group{Credits: len(proposed), ByRole: map[string]int{}, ByWord: map[string]int{}}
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

// drawSample takes half of the sample from the featured artists, of whom there
// are few, and half from the main ones.
func drawSample(proposed []credits.Credit, size int) credits.Sample {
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
	s := credits.Sample{Seed: sampleSeed, Credits: []credits.SampledCredit{}}
	for _, i := range mbtool.DrawSample(of(catalogm.ArtistReleaseRoleFeatured), of(catalogm.ArtistReleaseRoleMain), func(i uint) uint { return i }, sampleSeed, size) {
		s.Credits = append(s.Credits, credits.SampledCredit{Credit: proposed[i]})
	}
	return s
}

func printReport(w io.Writer, r credits.Report) {
	c := r.Counts
	mbtool.Say(w, "Albums with a release group id: %d (id not in the download: %d, an old id: %d)\n", c.Albums, c.AlbumsNotInDownload, c.AlbumsWithOldID)
	mbtool.Say(w, "  by several artists: %d, with Various Artists or another special-purpose artist: %d, held by a joint entry: %d\n",
		c.AlbumsBySeveral, c.AlbumsByVarious, c.AlbumsOfJointEntry)
	mbtool.Say(w, "Credits of MusicBrainz that the album has: %d, for artists we do not have: %d\n", c.AlreadyCredited, c.NotOurs)
	mbtool.Say(w, "Artist ids of ours that the download lacks: %d\n", c.ArtistIDsUnknown)
	mbtool.Say(w, "Excluded artists that this database does not have: %d, excluded albums not looked at: %d\n", len(r.ExcludedGone), len(r.ExcludedReleasesUnread))
	mbtool.Say(w, "Credits we have in another role, left as they are (ours, theirs):")
	printCounts(w, c.RolesDiffer)
	printGroup(w, "Proposed", c.Proposed)
	printGroup(w, "  of these, the artist has an upcoming show", c.ProposedUpcoming)

	mbtool.Say(w, "\nHeld back: %d\n  %-32s %6s %9s %11s\n", len(r.Held), "by the first reason", "", "upcoming", "any reason")
	for _, reason := range credits.Reasons {
		mbtool.Say(w, "  %-32s %6d %9d %11d\n", reason, c.Held[reason], c.HeldUpcoming[reason], c.HeldAny[reason])
	}
	for _, reason := range []credits.Reason{credits.UnclearWord, credits.UnconfirmedWord} {
		mbtool.Say(w, "  %s:", reason)
		printCounts(w, c.HeldWords[reason])
	}
	mbtool.Say(w, "\nJoint entries of ours: %d\n", len(r.JointEntries))
	for _, e := range r.JointEntries {
		mbtool.Say(w, "  %s (artist %d): %d albums\n", mbtool.Clean(e.Name), e.ArtistID, len(e.Albums))
	}
	mbtool.Say(w, "\nUpcoming: %s\n", r.Upcoming)

	mbtool.Say(w, "\nThe first %d proposals:\n", printedCredits)
	for _, credit := range r.Proposed[:min(printedCredits, len(r.Proposed))] {
		next := "no show   "
		if credit.Artist.NextShow != nil {
			next = credit.Artist.NextShow.Format(time.DateOnly)
		}
		var now []string
		for _, a := range credit.CreditedNow {
			now = append(now, a.Name)
		}
		mbtool.Say(w, "  %s  %s (artist %d) = %s on %s (release %d), by %s; MusicBrainz: %s\n", next, mbtool.Clean(credit.Artist.Name), credit.Artist.ArtistID, credit.Role,
			mbtool.Clean(credit.Album.Title), credit.Album.ReleaseID, mbtool.Clean(cmp.Or(strings.Join(now, " + "), "nobody")), mbtool.Clean(credit.MusicBrainz.Credit))
	}
	mbtool.Say(w, "\n")
	for _, rule := range r.Rules {
		mbtool.Say(w, "Note: %s\n", rule)
	}
	mbtool.Say(w, "Note: a copy of the download that lacks rows can make an album or an artist look unknown. Rows read:")
	for _, t := range r.Download.Rows {
		mbtool.Say(w, " %s %d", t.Table, t.Rows)
	}
	mbtool.Say(w, "\n\nSample for a check by hand: %d proposals, seed %d\n", len(r.Sample.Credits), r.Sample.Seed)
}

func printGroup(w io.Writer, title string, g credits.Group) {
	mbtool.Say(w, "\n%s: %d credits, %d artists, %d albums; another name in MusicBrainz: %d, another title: %d, with a namesake of ours: %d\n    role:",
		title, g.Credits, g.Artists, g.Albums, g.NameDiffers, g.TitleDiffers, g.WithNamesake)
	printCounts(w, g.ByRole)
	mbtool.Say(w, "    joining word:")
	printCounts(w, g.ByWord)
}

// printCounts prints the most frequent first.
func printCounts(w io.Writer, counts map[string]int) {
	keys := slices.SortedFunc(maps.Keys(counts), func(a, b string) int { return cmp.Or(counts[b]-counts[a], strings.Compare(a, b)) })
	for _, key := range keys {
		mbtool.Say(w, "  %q %d", mbtool.Clean(key), counts[key])
	}
	if len(keys) == 0 {
		mbtool.Say(w, "  none")
	}
	mbtool.Say(w, "\n")
}
