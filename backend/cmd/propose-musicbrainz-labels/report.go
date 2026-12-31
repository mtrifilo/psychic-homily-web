package main

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbtool"
)

const (
	// sampleSeed is fixed so that the same proposals give the same sample.
	sampleSeed = 1
	sampleSize = 50
	// printedRows is how many proposals the summary prints for each label.
	printedRows = 5
)

// rules are what a reader must know before trusting a proposal.
var rules = []string{
	"Every proposal is as right as the MusicBrainz label that stands for ours. label_decision says how it was decided. from_file is what the mapping file says; every other choice is that of a rule and waits for a person, also when mapping_to_confirm lists it.",
	fmt.Sprintf("The rule compares our albums with the label and the artists on its roster. At least %d of them (or both, when only one record label has the name and there are only two) and one in %d must be on the MusicBrainz label, and when several record labels have the name, %d times those of any other. A distributor, publisher or other company is never chosen, and one with more of them than the winner leaves the label undecided. The places and years are shown for a check by eye and not used.", leastEvidence, oneIn, clearWin),
	"Nothing is proposed for a label that is undecided, name_alone (one label has the name, and we have too little to compare) or claimed_by_several_of_ours, and also_on_our_labels leaves it out.",
	"It is also as right as the release group id that the album has here. title_differs marks an album whose title is not the one MusicBrainz has.",
	"Only official and promotional pressings count. A label is on an album when one of them is on it.",
	"earliest_pressing: our label is on a pressing with the earliest date that any pressing that counts has, or on every pressing. Pressings of another status can be older, and so can undated ones: undated_pressings_not_on_label counts those.",
	"later_pressing_only: every pressing on our label is later than the earliest one, as with a reissue or a release in another country. They are not proposed; whether such an album belongs to the label is not decided. later_pressing_same_year counts those of the same year, which are often the edition for another country.",
	"order_unclear: a pressing on our label has no date, or one that is known only to the month or the year and can be the earliest; or ours is the earliest and another one, known only to the month or the year, can be older; or no pressing has a date, or the earliest one names no label, not even [no label].",
	"also_on_our_labels: our other labels on the album. Each is a row of its own when it is missing. Which one the album shows is not decided.",
	"The year is ours, and that of the earliest pressing that counts when we have none.",
	"stored_and_not_in_download: MusicBrainz may lack the pressing, or the album has another act's id, or it is on another MusicBrainz label with the name of ours, which on_candidates_not_chosen shows and which can belong in the mapping. It is no proposal to remove the label. Albums that are held back are not checked.",
	"The evidence for a MusicBrainz label counts our albums with our label, and the artists on its roster, unless the source is known to be MusicBrainz, the artist is there by the labels of their releases, or the album or artist is held back. The source of what was stored before sources were kept is unknown, and such rows count. The rosters are read only, and nothing is proposed for them.",
}

// count fills in the counts of what r lists.
func count(r *albumlabels.Report) {
	c := &r.Counts
	of := map[uint]*albumlabels.LabelCounts{}
	for i := range r.Labels {
		of[r.Labels[i].LabelID] = &r.Labels[i].Counts
	}
	albums, fresh, several := map[uint]bool{}, map[uint]bool{}, map[uint]bool{}
	for _, m := range r.Proposed {
		l := of[m.Label.LabelID]
		l.Proposed++
		albums[m.ReleaseID] = true
		if m.Year != nil {
			if *m.Year >= r.NewFromYear {
				l.New++
				fresh[m.ReleaseID] = true
			}
			if l.Oldest == nil || *m.Year < *l.Oldest {
				l.Oldest = m.Year
			}
			if l.Newest == nil || *m.Year > *l.Newest {
				l.Newest = m.Year
			}
		}
		if m.Evidence.TitleDiffers {
			l.TitleDiffers++
			c.TitleDiffers++
		}
		if m.Evidence.UndatedOthers > 0 {
			l.Undated++
			c.Undated++
		}
		if len(m.AlsoOn) > 0 {
			l.Several++
			several[m.ReleaseID] = true
		}
	}
	for _, m := range r.Reissues {
		l := of[m.Label.LabelID]
		l.Reissues++
		if isSameYear(m.Evidence) {
			l.SameYear++
			c.SameYear++
		}
	}
	for _, m := range r.Unclear {
		l := of[m.Label.LabelID]
		l.Unclear++
		if isSameYear(m.Evidence) {
			l.UnclearSameYear++
			c.UnclearSameYear++
		}
	}
	c.Held, c.HeldAny = map[albumlabels.Reason]int{}, map[albumlabels.Reason]int{}
	for _, reason := range albumlabels.Reasons {
		c.Held[reason], c.HeldAny[reason] = 0, 0
	}
	for _, m := range r.Held {
		of[m.Label.LabelID].Held++
		c.Held[m.Reasons[0]]++
		for _, reason := range m.Reasons {
			c.HeldAny[reason]++
		}
	}
	for _, u := range r.Unsupported {
		if len(u.OtherCandidates) > 0 {
			c.OnOtherCandidate++
		}
	}
	c.Proposed, c.Albums, c.New, c.SeveralOurs = len(r.Proposed), len(albums), len(fresh), len(several)
	c.Reissues, c.Unclear, c.Unsupported = len(r.Reissues), len(r.Unclear), len(r.Unsupported)
}

// isSameYear reports whether our label has a pressing from the year of the earliest
// one, as far as both have a date.
func isSameYear(e albumlabels.Evidence) bool {
	return e.Earliest != "" && e.OnLabelFrom != "" && e.Earliest[:4] == e.OnLabelFrom[:4]
}

// drawSample takes half of the sample from the new albums.
func drawSample(proposed []albumlabels.Missing, newFromYear, size int) albumlabels.Sample {
	var fresh, rest []uint
	for i, m := range proposed {
		if yearOf(m) >= newFromYear {
			fresh = append(fresh, uint(i))
		} else {
			rest = append(rest, uint(i))
		}
	}
	s := albumlabels.Sample{Seed: sampleSeed, Rows: []albumlabels.SampledMissing{}}
	for _, i := range mbtool.DrawSample(fresh, rest, func(i uint) uint { return i }, sampleSeed, size) {
		s.Rows = append(s.Rows, albumlabels.SampledMissing{Missing: proposed[i]})
	}
	return s
}

func printReport(w io.Writer, r albumlabels.Report) {
	c := r.Counts
	mbtool.Say(w, "Our releases: %d (without a release group id: %d, with one that is not in the download: %d)\n", c.Releases, c.WithoutID, c.UnknownID)
	mbtool.Say(w, "Excluded releases that this database does not have: %d; excluded albums that the download does not have: %d\n", len(r.ExcludedReleasesGone), c.ExcludedAlbumsUnknown)
	mbtool.SayGone(w, "Excluded artists", r.ExcludedGone)
	mbtool.SayGone(w, "Artists with an excluded album", r.ExcludedAlbumsGone)

	mbtool.Say(w, "\nWhich MusicBrainz labels are ours. After each candidate: our albums on it that have our label here, artists of our roster with a pressing on it, all our albums on it, those on none of the candidates above it, all albums in the download.\n")
	for _, l := range r.Labels {
		mbtool.Say(w, "  %s (label %d; %s; since %s): %s; albums to compare: %d, roster with a safe id: %d\n", mbtool.Clean(l.Name), l.LabelID, mbtool.Clean(cmp.Or(l.Place, "no place")), year(l.Founded), l.Decision, l.Stored, l.Roster)
		for _, candidate := range l.Candidates {
			mark := " "
			if slices.Contains(l.Theirs, candidate.MBID) {
				mark = "*"
			}
			mbtool.Say(w, "   %s %4d %4d %5d %5d %6d  %s %q, %s, %s, %s %q\n", mark, candidate.AlbumsAgree, candidate.Roster, candidate.AlbumsHere, candidate.AlbumsOnlyHere, candidate.Albums, candidate.MBID, mbtool.Clean(candidate.Name),
				mbtool.Clean(cmp.Or(candidate.Type, "no type")), mbtool.Clean(cmp.Or(candidate.Area, "no area")), life(candidate), mbtool.Clean(candidate.Disambiguation))
		}
	}

	mbtool.Say(w, "\nBy label: albums that have it today (in the download, not in it, not checked); proposed (dated %d or later; from and to year; also on another of ours; with another title there; with an undated pressing elsewhere); not proposed: on later pressings only (of the same year), order unclear (of the same year), held back\n", r.NewFromYear)
	mbtool.Say(w, "  %5s %5s %5s %5s | %8s %5s %4s %4s %7s %5s %7s | %5s %5s %7s %5s %5s  label\n", "today", "in", "not", "?", "proposed", "new", "from", "to", "several", "title", "undated", "later", "same", "unclear", "same", "held")
	for _, l := range r.Labels {
		n := l.Counts
		mbtool.Say(w, "  %5d %5d %5d %5d | %8d %5d %4s %4s %7d %5d %7d | %5d %5d %7d %5d %5d  %s (%s)\n", n.Today, n.Supported, n.Unsupported, n.Unchecked, n.Proposed, n.New, year(n.Oldest), year(n.Newest), n.Several, n.TitleDiffers, n.Undated,
			n.Reissues, n.SameYear, n.Unclear, n.UnclearSameYear, n.Held, mbtool.Clean(l.Name), l.Decision)
	}
	for _, l := range r.Labels {
		if l.Decision == albumlabels.FromFile || len(l.Theirs) > 0 {
			continue
		}
		albums := 0
		for _, candidate := range l.Candidates {
			albums += candidate.AlbumsOnlyHere
		}
		mbtool.Say(w, "Nothing is proposed for %s, %s: our albums on its candidates: %d\n", mbtool.Clean(l.Name), l.Decision, albums)
	}
	mbtool.Say(w, "\nProposed: %d labels on %d albums, %d of them dated %d or later, and %d on several of our labels\n", c.Proposed, c.Albums, c.New, r.NewFromYear, c.SeveralOurs)
	mbtool.Say(w, "Among the proposed, with another title in MusicBrainz: %d; with an undated pressing that is not on our label: %d\n", c.TitleDiffers, c.Undated)
	mbtool.Say(w, "On a later pressing only, not proposed: %d, of which from the same year: %d\nOrder unclear, not proposed: %d, of which our label has one from the same year: %d\n", c.Reissues, c.SameYear, c.Unclear, c.UnclearSameYear)
	mbtool.Say(w, "Only on pressings that are neither official nor promotional, in no list: %d\n", c.OtherStatus)
	mbtool.Say(w, "Stored here and not in the download: %d, of which on a candidate that was not chosen: %d\n", c.Unsupported, c.OnOtherCandidate)
	mbtool.Say(w, "Held back: %d\n  %-32s %6s %11s\n", len(r.Held), "by the first reason", "", "any reason")
	for _, reason := range albumlabels.Reasons {
		mbtool.Say(w, "  %-32s %6d %11d\n", reason, c.Held[reason], c.HeldAny[reason])
	}

	mbtool.Say(w, "\nThe newest %d proposals of each label:\n", printedRows)
	printed := map[uint]int{}
	for _, m := range r.Proposed {
		if printed[m.Label.LabelID]++; printed[m.Label.LabelID] > printedRows {
			continue
		}
		note := ""
		if m.Evidence.TitleDiffers {
			note = ", there " + mbtool.Clean(m.Evidence.Title)
		}
		mbtool.Say(w, "  %s: %s, %s%s (release %d, %s), first %s, on the label from %s\n", mbtool.Clean(m.Label.Name), mbtool.Clean(strings.Join(m.Artists, " + ")), mbtool.Clean(m.Title), note, m.ReleaseID,
			year(m.Year), cmp.Or(m.Evidence.Earliest, "undated"), cmp.Or(m.Evidence.OnLabelFrom, "undated"))
	}
	mbtool.Say(w, "\n")
	for _, rule := range r.Rules {
		mbtool.Say(w, "Note: %s\n", rule)
	}
	mbtool.Say(w, "Note: a copy of the download that lacks rows can hide a label, or an earlier pressing. Compare the rows with an earlier copy. Rows read:")
	for _, t := range r.Download.Rows {
		mbtool.Say(w, " %s %d", t.Table, t.Rows)
	}
	mbtool.Say(w, "\n\nSample for a check by hand: %d proposals, seed %d\n", len(r.Sample.Rows), r.Sample.Seed)
}

func year(y *int) string {
	if y == nil {
		return "?"
	}
	return strconv.Itoa(*y)
}

func life(c albumlabels.Candidate) string {
	from, to := "?", "today"
	if c.BeginYear != 0 {
		from = strconv.Itoa(c.BeginYear)
	}
	if c.EndYear != 0 {
		to = strconv.Itoa(c.EndYear)
	} else if c.Ended {
		to = "ended"
	}
	return from + " to " + to
}
