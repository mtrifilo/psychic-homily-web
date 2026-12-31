package albumlabels

import (
	"strings"

	"psychic-homily-backend/internal/services/mbtool"
)

const (
	// sampleSeed is fixed so that the same proposals give the same sample.
	sampleSeed = 1
	sampleSize = 50
)

// Count works out the counts of what r lists. It keeps those that no list gives,
// such as the albums that were looked at.
func (r *Report) Count() {
	c := &r.Counts
	*c = Counts{Releases: c.Releases, WithoutID: c.WithoutID, UnknownID: c.UnknownID, ExcludedAlbumsUnknown: c.ExcludedAlbumsUnknown, OtherStatus: c.OtherStatus}
	of := map[uint]*LabelCounts{}
	for i := range r.Labels {
		n := &r.Labels[i].Counts
		*n = LabelCounts{Today: n.Today, Supported: n.Supported, Unsupported: n.Unsupported, Unchecked: n.Unchecked}
		of[r.Labels[i].LabelID] = n
	}
	albums, fresh, several := map[uint]bool{}, map[uint]bool{}, map[uint]bool{}
	for _, m := range r.Proposed {
		l := of[m.Label.LabelID]
		l.Proposed++
		albums[m.ReleaseID] = true
		if IsNew(m.Year, r.NewFromYear) {
			l.New++
			fresh[m.ReleaseID] = true
		}
		if m.Year != nil {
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
		if m.Evidence.SameYear() {
			l.SameYear++
			c.SameYear++
		}
	}
	for _, m := range r.Unclear {
		l := of[m.Label.LabelID]
		l.Unclear++
		if m.Evidence.SameYear() {
			l.UnclearSameYear++
			c.UnclearSameYear++
		}
	}
	c.Held, c.HeldAny = map[Reason]int{}, map[Reason]int{}
	for _, reason := range Reasons {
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

// IsNew reports whether an album of the year counts as new.
func IsNew(year *int, newFromYear int) bool { return year != nil && *year >= newFromYear }

// SameYear reports whether our label has a pressing from the year of the earliest
// one, as far as both have a date.
func (e Evidence) SameYear() bool {
	first, _, _ := strings.Cut(e.Earliest, "-")
	ours, _, _ := strings.Cut(e.OnLabelFrom, "-")
	return first != "" && first == ours
}

// DrawSample takes half of the sample from the new albums.
func DrawSample(proposed []Missing, newFromYear int) Sample {
	var fresh, rest []uint
	for i, m := range proposed {
		if IsNew(m.Year, newFromYear) {
			fresh = append(fresh, uint(i))
		} else {
			rest = append(rest, uint(i))
		}
	}
	s := Sample{Seed: sampleSeed, Rows: []SampledMissing{}}
	for _, i := range mbtool.DrawSample(fresh, rest, func(i uint) uint { return i }, sampleSeed, sampleSize) {
		s.Rows = append(s.Rows, SampledMissing{Missing: proposed[i]})
	}
	return s
}
