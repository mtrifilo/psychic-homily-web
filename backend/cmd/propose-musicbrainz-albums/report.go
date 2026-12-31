package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/internal/services/mbtool"
)

const (
	// sampleSeed is fixed so that the same proposals give the same sample.
	sampleSeed = 1
	sampleSize = 50
	// printedAlbums is how many proposals the summary prints.
	printedAlbums = 40
)

// rules are what a reader must know before trusting a proposal.
var rules = []string{
	"Every proposal is as right as the stored MusicBrainz id of the artist. name_differs marks where the artist's name is not the one MusicBrainz has.",
	"The date is the earliest one of the official pressings, as far as MusicBrainz knows it: a day, a month or a year. Of 2026-03 and 2026 it takes 2026-03. A month cannot be stored without its day, so release_year alone is given for it.",
	"announceable is what catalog.ReleaseAnnounceable said at generated_at. The answer changes with the day: an album with a year alone is new until 31 December of that year (UTC), and one with a day for 180 days.",
	"album_excluded_for_the_artist: a file says that the album is another act's. An album that credits this artist and another of ours is held back whole; whether the other should get it alone is not decided.",
	"possible_match: a release of ours without a MusicBrainz id, or with one that the download lacks, by the same artist or by another entry of ours with the name, has the same title or nearly so, or one by nobody has the same title. Vol. counts as volume and pt. as part, and after them a number to twenty is the same in figures, words and Roman numerals. Nearly the same: without brackets, a subtitle, the act's name or a final EP or LP; or one letter changed, or two from eight letters on, but no digit and nothing in a title of three letters. It can also be the single of the same name.",
	"same_title_and_type: we have an album with both under another MusicBrainz id, by the artist or by another of ours whose name differs only in accents, spaces or punctuation (here), or another album in this report has them (in_this_report). MusicBrainz may have one album twice, also with the year of a reissue, or the artist made two of one name, or it is another act's: why names the artists of ours.",
	"same_title_here and same_title_in_this_report: an album with that title and another MusicBrainz id. When its type or a note in brackets is another one, it holds nothing back.",
	"may_be_older_than_its_date: a promotional, withdrawn or other pressing is from an earlier year, or, of new albums, an official pressing has no date. An older album with such a pressing is proposed, with may_be_older_because.",
	"new_albums_by_artists_we_lack: held back by nothing, so may_be_older_because can be there too.",
	"The label is the one on any pressing that is no bootleg, reissues included. Our labels have no MusicBrainz id, so a label is ours for certain only by a whole name that no other label has, and that is no distributor or other company (other_kind). Which label an album with several shows is not decided.",
	"real_labels_without_a_page: labels that are no placeholder such as [no label], no distributor, publisher, holding or other company, and do not have an artist's name.",
}

// count fills in the counts of what r lists.
func count(r *albums.Report) {
	c := &r.Counts
	c.Proposed = map[albums.Era]albums.Group{}
	for _, era := range albums.Eras {
		c.Proposed[era] = group(r.Proposed, era)
	}
	years := map[int]*albums.Year{}
	for _, a := range r.Proposed {
		y := 0
		if a.Date.ReleaseYear != nil {
			y = *a.Date.ReleaseYear
		}
		if years[y] == nil {
			years[y] = &albums.Year{Year: y}
		}
		if hasShow(a) {
			years[y].Upcoming++
		} else {
			years[y].Others++
		}
	}
	c.ByYear = []albums.Year{}
	for _, y := range years {
		c.ByYear = append(c.ByYear, *y)
	}
	byLabel := map[uint]*albums.LabelCount{}
	for _, a := range r.Proposed {
		if l := a.Label.Proposed; l != nil {
			if byLabel[l.LabelID] == nil {
				byLabel[l.LabelID] = &albums.LabelCount{OurLabel: *l, Albums: map[albums.Era]int{}}
			}
			byLabel[l.LabelID].Albums[a.Era]++
		}
	}
	c.ByLabel = []albums.LabelCount{}
	for _, id := range slices.Sorted(maps.Keys(byLabel)) {
		c.ByLabel = append(c.ByLabel, *byLabel[id])
	}
	slices.SortFunc(c.ByYear, func(a, b albums.Year) int { return b.Year - a.Year })

	c.Held, c.HeldAny, c.HeldNew, c.HeldWords = map[albums.Reason]int{}, map[albums.Reason]int{}, map[albums.Reason]int{}, map[string]int{}
	for _, reason := range albums.Reasons {
		c.Held[reason], c.HeldAny[reason], c.HeldNew[reason] = 0, 0, 0
	}
	for _, a := range r.Held {
		first := a.Reasons[0]
		c.Held[first]++
		if a.Era == albums.New {
			c.HeldNew[first]++
		}
		if first == albums.UnclearWord || first == albums.UnconfirmedWord {
			c.HeldWords[a.HeldWord]++
		}
		for _, reason := range a.Reasons {
			c.HeldAny[reason]++
		}
	}
}

func hasShow(a albums.Album) bool {
	return slices.ContainsFunc(a.Artists, func(artist albums.Artist) bool { return artist.NextShow != nil })
}

func group(proposed []albums.Album, era albums.Era) albums.Group {
	g := albums.Group{NotAnnounceable: map[string]int{}, ByType: map[string]int{}, ByPrecision: map[string]int{}, AnnounceableBy: map[string]int{}, ByLabel: map[albums.LabelState]int{}}
	artists := map[uint]bool{}
	add := func(to *int, when bool) {
		if when {
			*to++
		}
	}
	for _, a := range proposed {
		if a.Era != era {
			continue
		}
		g.Albums++
		for _, artist := range a.Artists {
			artists[artist.ArtistID] = artist.NextShow != nil
		}
		g.ByType[a.Type]++
		g.ByPrecision[a.Date.Precision]++
		g.ByLabel[a.Label.State]++
		if a.Announceable {
			g.Announceable++
			g.AnnounceableBy[a.Date.Precision]++
		} else {
			g.NotAnnounceable[a.NotAnnounceable]++
		}
		add(&g.Upcoming, hasShow(a))
		add(&g.WithoutPage, a.Label.State == albums.NoLabelOfOurs && len(a.Label.WithoutPage) > 0)
		add(&g.WithStranger, len(a.NotOurs) > 0)
		add(&g.SeveralOfUs, len(a.Artists) > 1)
		add(&g.NameDiffers, slices.ContainsFunc(a.Artists, func(artist albums.Artist) bool { return artist.NameDiffers }))
		add(&g.DateDoubted, a.DateDoubt != "")
		add(&g.SameTitle, len(a.SameTitle) > 0)
		add(&g.SameTitleListed, len(a.SameTitleListed) > 0)
	}
	g.Artists = len(artists)
	for _, upcoming := range artists {
		add(&g.ArtistsUpcoming, upcoming)
	}
	return g
}

// drawSample takes half of the sample from the new albums.
func drawSample(proposed []albums.Album, size int) albums.Sample {
	// The place of an album among the ids stands for it: its place in the report
	// changes with the shows.
	proposed = slices.Clone(proposed)
	slices.SortFunc(proposed, func(a, b albums.Album) int { return strings.Compare(a.ReleaseGroupID, b.ReleaseGroupID) })
	var fresh, rest []uint
	for i, a := range proposed {
		if a.Era == albums.New {
			fresh = append(fresh, uint(i))
		} else {
			rest = append(rest, uint(i))
		}
	}
	s := albums.Sample{Seed: sampleSeed, Albums: []albums.SampledAlbum{}}
	for _, i := range mbtool.DrawSample(fresh, rest, func(i uint) uint { return i }, sampleSeed, size) {
		s.Albums = append(s.Albums, albums.SampledAlbum{Album: proposed[i]})
	}
	return s
}

func printReport(w io.Writer, r albums.Report) {
	c := r.Counts
	mbtool.Say(w, "Our artists: %d, with a safe MusicBrainz id: %d; passed over:", c.Artists, c.ArtistsSafe)
	mbtool.SayCounts(w, c.ArtistsDoubted)
	mbtool.Say(w, "Our releases: %d (without a release group id: %d, with one that is not in the download: %d)\n", c.Releases, c.ReleasesWithoutID, c.ReleasesUnknownID)
	mbtool.Say(w, "Excluded releases that this database does not have: %d\n", len(r.ExcludedReleasesGone))
	mbtool.SayGone(w, "Excluded artists", r.ExcludedGone)
	mbtool.SayGone(w, "Artists with an excluded album", r.ExcludedAlbumsGone)
	mbtool.Say(w, "Excluded albums that the download does not have: %d; albums held back by the others: %d\n", c.ExcludedAlbumsUnknown, c.HeldAny[albums.ArtistBlocked])
	mbtool.Say(w, "Release groups of the safe artists: %d\n  neither album nor EP:", c.Credited)
	mbtool.SayCounts(w, c.OtherTypes)
	mbtool.Say(w, "  with a secondary type: %d, we have it: %d, no pressing: %d, only bootlegs: %d\n", c.SecondaryType, c.Had, c.NoPressing, c.NothingButBootlegs)
	mbtool.Say(w, "  proposed: %d, held back: %d\n", len(r.Proposed), len(r.Held))
	titles := map[albums.Era]string{albums.New: fmt.Sprintf("dated %d or later", r.NewFromYear), albums.Older: fmt.Sprintf("dated before %d", r.NewFromYear), albums.Undated: "without an official date"}
	for _, era := range albums.Eras {
		mbtool.Say(w, "\nProposed, %s", titles[era])
		printGroup(w, c.Proposed[era])
	}
	mbtool.Say(w, "\nProposed by year:   year  with a show  others\n")
	for _, y := range c.ByYear {
		mbtool.Say(w, "%24d %12d %7d\n", y.Year, y.Upcoming, y.Others)
	}

	mbtool.Say(w, "\nHeld back: %d\n  %-32s %6s %6s %11s\n", len(r.Held), "by the first reason", "", "new", "any reason")
	for _, reason := range albums.Reasons {
		mbtool.Say(w, "  %-32s %6d %6d %11d\n", reason, c.Held[reason], c.HeldNew[reason], c.HeldAny[reason])
	}
	mbtool.Say(w, "  joining words:")
	mbtool.SayCounts(w, c.HeldWords)

	mbtool.Say(w, "\nMusicBrainz labels named like ours, and their albums and EPs dated %d or later: all; those we have; proposed; held back; by artists we lack; by artists of ours without a safe id; by nobody in particular, such as Various Artists. Last, the older ones proposed.\n  %4s %5s %9s %5s %8s %8s %7s %6s  label\n",
		r.NewFromYear, "all", "have", "proposed", "held", "we lack", "no id", "nobody", "older")
	for _, row := range r.Labels {
		mbtool.Say(w, "  %4d %5d %9d %5d %8d %8d %7d %6d  %s (label %d), %s of %s %s %q\n", row.New, row.NewHere, row.Proposed[albums.New], row.NewHeld, row.NewByStrangers, row.NewByDoubted, row.NewByNobody, row.Proposed[albums.Older],
			mbtool.Clean(row.OurLabel.Name), row.LabelID, row.Likeness, mbtool.Clean(row.Name), row.MBID, mbtool.Clean(row.Disambiguation))
	}
	for _, l := range r.LabelsUnmatched {
		mbtool.Say(w, "  no label like %s (label %d), or it is another one of ours\n", mbtool.Clean(l.Name), l.LabelID)
	}
	certain, doubted := 0, 0
	for _, a := range r.ByStrangers {
		if a.DateDoubt != "" {
			doubted++
		}
		if slices.ContainsFunc(a.Labels, func(l albums.LabelMatch) bool { return l.Likeness == albums.SameName }) {
			certain++
		}
	}
	mbtool.Say(w, "New albums on these labels by artists we lack: %d, of which on a label that is ours for certain: %d, and that may be older: %d\n", len(r.ByStrangers), certain, doubted)
	mbtool.Say(w, "Proposals that would get a label:")
	for _, l := range c.ByLabel {
		mbtool.Say(w, "  %s: %d new, %d older, %d undated", mbtool.Clean(l.Name), l.Albums[albums.New], l.Albums[albums.Older], l.Albums[albums.Undated])
	}
	mbtool.Say(w, "\n")
	mbtool.Say(w, "\nUpcoming: %s\n", r.Upcoming)

	mbtool.Say(w, "\nThe first %d proposals:\n", printedAlbums)
	for _, a := range r.Proposed[:min(printedAlbums, len(r.Proposed))] {
		next := "no show   "
		for _, artist := range a.Artists {
			if artist.NextShow != nil && (next == "no show   " || artist.NextShow.Format(time.DateOnly) < next) {
				next = artist.NextShow.Format(time.DateOnly)
			}
		}
		label := string(a.Label.State)
		if a.Label.Proposed != nil {
			label = a.Label.Proposed.Name
		}
		mbtool.Say(w, "  %s  %s: %s (%s, %s), label: %s, announceable: %t, %s\n", next, mbtool.Clean(a.Credit), mbtool.Clean(a.Title), a.Type, a.Date.Value, mbtool.Clean(label), a.Announceable, a.ReleaseGroupID)
	}
	mbtool.Say(w, "\n")
	for _, rule := range r.Rules {
		mbtool.Say(w, "Note: %s\n", rule)
	}
	mbtool.Say(w, "Note: a copy of the download that lacks rows can hide albums, and can show a live album or a compilation as a plain one. Compare the rows with an earlier copy. Rows read:")
	for _, t := range r.Download.Rows {
		mbtool.Say(w, " %s %d", t.Table, t.Rows)
	}
	mbtool.Say(w, "\n\nSample for a check by hand: %d proposals, seed %d\n", len(r.Sample.Albums), r.Sample.Seed)
}

func printGroup(w io.Writer, g albums.Group) {
	mbtool.Say(w, ": %d albums by %d artists; of an artist with an upcoming show: %d by %d\n    type:", g.Albums, g.Artists, g.Upcoming, g.ArtistsUpcoming)
	mbtool.SayCounts(w, g.ByType)
	mbtool.Say(w, "    date known to the:")
	mbtool.SayCounts(w, g.ByPrecision)
	mbtool.Say(w, "    announceable: %d, by date:", g.Announceable)
	mbtool.SayCounts(w, g.AnnounceableBy)
	mbtool.Say(w, "    not announceable:")
	mbtool.SayCounts(w, g.NotAnnounceable)
	mbtool.Say(w, "    label:")
	mbtool.SayCounts(w, g.ByLabel)
	mbtool.Say(w, "    a real label and none of ours: %d, also by an artist we lack: %d, by several of ours: %d, another name in MusicBrainz: %d, the title of another album here: %d, of another one in this report: %d, with a doubt about the date: %d\n",
		g.WithoutPage, g.WithStranger, g.SeveralOfUs, g.NameDiffers, g.SameTitle, g.SameTitleListed, g.DateDoubted)
}
