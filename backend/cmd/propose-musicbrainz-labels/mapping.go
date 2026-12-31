package main

import (
	"cmp"
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// candidatesOf gives, for each of our labels, the MusicBrainz labels with its name,
// or nearly, and those that the mapping gives it.
func candidatesOf(labels []ourLabel, theirs []mbdump.LabelDetail, confirmed albumlabels.Confirmed) map[uint][]*albumlabels.Candidate {
	out := map[uint][]*albumlabels.Candidate{}
	shortNames := make([]string, len(theirs))
	for i, t := range theirs {
		shortNames[i] = mbtool.ShortLabelName(t.Name)
	}
	for _, l := range labels {
		short := mbtool.ShortLabelName(l.Name)
		for i, t := range theirs {
			if short != shortNames[i] && !slices.Contains(confirmed[l.LabelID], t.MBID) {
				continue
			}
			out[l.LabelID] = append(out[l.LabelID], &albumlabels.Candidate{MBID: t.MBID, Name: t.Name, Type: t.Type, Disambiguation: t.Disambiguation, Area: t.Area,
				BeginYear: t.BeginYear, EndYear: t.EndYear, Ended: t.Ended, SameName: mbtool.NameKey(l.Name) == mbtool.NameKey(t.Name), RecordLabel: mbtool.IsRecordLabel(t.Name, t.Type)})
		}
	}
	return out
}

const (
	// clearWin is how many times the evidence of every other candidate the winner of
	// several needs. leastEvidence is how much any choice needs, but a lone
	// candidate gets by with both when we have only two to compare.
	clearWin      = 5
	leastEvidence = 3
	// oneIn is the least part of what can be compared that any choice needs, as in
	// one in ten. A few artists of a roster can have a pressing on a namesake.
	oneIn = 10
)

// choose decides on the MusicBrainz labels of l. candidates have their evidence and
// come the strongest first, and comparable is the most evidence that one can have:
// the roster and the stored albums of albumlabels.Label. A name is no evidence, and
// one album or artist can be on a namesake by chance. A company is never chosen, but
// one with more evidence than the winner leaves the label undecided.
func choose(l ourLabel, candidates []*albumlabels.Candidate, comparable int, confirmed albumlabels.Confirmed) (albumlabels.Decision, []string) {
	if ids, ok := confirmed[l.LabelID]; ok {
		return albumlabels.FromFile, slices.Clone(ids)
	}
	if len(candidates) == 0 {
		return albumlabels.NoCandidate, []string{}
	}
	able := slices.DeleteFunc(slices.Clone(candidates), func(c *albumlabels.Candidate) bool { return !c.RecordLabel })
	if len(able) == 0 {
		return albumlabels.Undecided, []string{}
	}
	evidence := able[0].Evidence()
	enough := evidence >= max(2, min(leastEvidence, comparable)) && evidence*oneIn >= comparable
	switch {
	case candidates[0].Evidence() > evidence:
	case len(able) == 1 && !enough && comparable < leastEvidence:
		return albumlabels.NameAlone, []string{}
	case len(able) == 1 && enough:
		return albumlabels.OnlyCandidate, []string{able[0].MBID}
	case len(able) > 1 && enough && evidence >= max(leastEvidence, clearWin*able[1].Evidence()):
		return albumlabels.ByEvidence, []string{able[0].MBID}
	}
	return albumlabels.Undecided, []string{}
}

// stronger orders candidates by what speaks for them.
func stronger(a, b *albumlabels.Candidate) int {
	return cmp.Or(cmp.Compare(b.Evidence(), a.Evidence()), cmp.Compare(b.AlbumsHere, a.AlbumsHere), cmp.Compare(b.Albums, a.Albums), strings.Compare(a.MBID, b.MBID))
}

// undecideShared takes back the decisions of the rule that give one MusicBrainz
// label to several of ours. The mapping file cannot do that.
func undecideShared(labels []albumlabels.Label) {
	usedBy := map[string][]int{}
	for i, l := range labels {
		for _, id := range l.Theirs {
			usedBy[id] = append(usedBy[id], i)
		}
	}
	for _, users := range usedBy {
		if len(users) == 1 {
			continue
		}
		for _, i := range users {
			if labels[i].Decision != albumlabels.FromFile {
				labels[i].Decision, labels[i].Theirs = albumlabels.Shared, []string{}
			}
		}
	}
}
