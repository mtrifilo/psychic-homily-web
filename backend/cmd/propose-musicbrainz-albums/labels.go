package main

import (
	"slices"
	"strings"

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// businessWords can stand at the end of a label's name on one side and be missing
// on the other.
var businessWords = []string{"records", "record", "recordings", "recording", "rec", "co", "company", "inc", "ltd", "llc", "label"}

// shortName is a label's NameKey without the business words at its end.
func shortName(name string) string {
	words := strings.Fields(mbtool.NameKey(name))
	for len(words) > 1 && slices.Contains(businessWords, strings.Trim(words[len(words)-1], ".,")) {
		words = words[:len(words)-1]
	}
	return strings.Trim(strings.Join(words, " "), ".,")
}

// ourLabels finds which MusicBrainz labels are, or could be, ours. No label of
// ours has a MusicBrainz id, so the name is all there is to go by.
type ourLabels struct {
	byKey, byShort map[string][]albums.OurLabel
}

func newOurLabels(all []albums.OurLabel) *ourLabels {
	l := &ourLabels{byKey: map[string][]albums.OurLabel{}, byShort: map[string][]albums.OurLabel{}}
	for _, label := range all {
		l.byKey[mbtool.NameKey(label.Name)] = append(l.byKey[mbtool.NameKey(label.Name)], label)
		l.byShort[shortName(label.Name)] = append(l.byShort[shortName(label.Name)], label)
	}
	return l
}

// isLike reports whether a MusicBrainz label has the name of one of ours, or one
// that is nearly it.
func (l *ourLabels) isLike(name string) bool { return len(l.byShort[shortName(name)]) > 0 }

// isRecordLabel reports whether a MusicBrainz label is no placeholder such as [no
// label], and no company that releases nothing under its own name.
func isRecordLabel(name, kind string) bool {
	return !mbtool.IsLabelPlaceholder(name) && !mbtool.StandsForNoLabel(name) && !mbtool.IsDistributorPlaceholder(name) && !slices.Contains(notRecordLabels, kind)
}

// match gives the matches of each MusicBrainz label, by its id, out of all those
// that isLike accepts. A label of ours whose whole name one MusicBrainz label has,
// and no second label on either side, is that one, and neither of the two matches
// a nearly equal name. For any other, every label with the whole or nearly the
// same name is a candidate.
func (l *ourLabels) match(theirs []mbdump.Label) map[string][]albums.LabelMatch {
	withKey := map[string]int{}
	for _, t := range theirs {
		withKey[mbtool.NameKey(t.Name)]++
	}
	settled := func(name string) bool {
		key := mbtool.NameKey(name)
		return withKey[key] == 1 && len(l.byKey[key]) == 1
	}
	out := map[string][]albums.LabelMatch{}
	for _, t := range theirs {
		for _, ours := range l.byShort[shortName(t.Name)] {
			m := albums.LabelMatch{OurLabel: ours, MBID: t.MBID, Name: t.Name, Likeness: albums.NearName}
			switch same := mbtool.NameKey(t.Name) == mbtool.NameKey(ours.Name); {
			case !same && (settled(ours.Name) || settled(t.Name)):
				continue
			case settled(ours.Name) && !isRecordLabel(t.Name, t.Type):
				m.Likeness = albums.OtherKind
			case settled(ours.Name):
				m.Likeness = albums.SameName
			case same:
				m.Likeness = albums.NameTwin
			}
			out[t.MBID] = append(out[t.MBID], m)
		}
	}
	return out
}

// notRecordLabels are the kinds of MusicBrainz label that release nothing under
// their own name.
var notRecordLabels = []string{"Distributor", "Holding", "Publisher", "Rights Society", "Manufacturer", "Creative Agency", "Broadcaster", "Bootleg Production"}

// isRealLabel reports whether a label could have a page: it is a record label, and
// not an artist's own name on a self-release.
func isRealLabel(l mbdump.PressingLabel, isActName func(string) bool) bool {
	return l.MBID != "" && isRecordLabel(l.Name, l.Type) && !isActName(l.Name)
}

// labelOf reads the labels of an album's pressings that count.
func labelOf(pressings []*mbdump.Pressing, matches map[string][]albums.LabelMatch, isActName func(name string) bool) albums.Label {
	out := albums.Label{State: albums.NoLabelOfOurs}
	seen := map[string]bool{}
	for _, p := range pressings {
		for _, l := range p.Labels {
			if seen[l.MBID] {
				continue
			}
			seen[l.MBID] = true
			if like := matches[l.MBID]; len(like) > 0 {
				out.Candidates = append(out.Candidates, like...)
			} else if isRealLabel(l, isActName) {
				out.WithoutPage = append(out.WithoutPage, l.Name)
			}
		}
	}
	slices.SortFunc(out.Candidates, func(a, b albums.LabelMatch) int {
		if a.LabelID != b.LabelID {
			return int(a.LabelID) - int(b.LabelID)
		}
		return strings.Compare(a.MBID, b.MBID)
	})
	slices.Sort(out.WithoutPage)
	out.WithoutPage = slices.Compact(out.WithoutPage)
	switch {
	case len(out.Candidates) == 1 && out.Candidates[0].Likeness == albums.SameName:
		out.State, out.Proposed = albums.OneLabel, &albums.OurLabel{LabelID: out.Candidates[0].LabelID, Name: out.Candidates[0].OurLabel.Name}
	case len(out.Candidates) == 1:
		out.State = albums.UncertainLabel
	case len(out.Candidates) > 1:
		out.State = albums.SeveralLabels
	}
	return out
}
