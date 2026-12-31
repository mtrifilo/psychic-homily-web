package albumlabels

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// Group is a part of a report that can be saved.
type Group string

const (
	// EarliestPressing is Report.Proposed.
	EarliestPressing Group = "earliest_pressing"
	// OrderUnclearSameYear is the part of Report.Unclear where our label has a
	// pressing from the year of the earliest one, and LaterPressingSameYear that of
	// Report.Reissues.
	OrderUnclearSameYear  Group = "order_unclear_same_year"
	LaterPressingSameYear Group = "later_pressing_same_year"
)

// Groups are all of them. The rest of a report is never saved.
var Groups = []Group{EarliestPressing, OrderUnclearSameYear, LaterPressingSameYear}

// In lists the missing labels of a group.
func (r *Report) In(g Group) []Missing {
	sameYear := func(list []Missing) []Missing {
		return slices.DeleteFunc(slices.Clone(list), func(m Missing) bool { return !m.Evidence.SameYear() })
	}
	switch g {
	case EarliestPressing:
		return r.Proposed
	case OrderUnclearSameYear:
		return sameYear(r.Unclear)
	case LaterPressingSameYear:
		return sameYear(r.Reissues)
	}
	return nil
}

// Read reads a report and refuses one that propose-musicbrainz-labels cannot have
// written: a field it does not write, a missing label in the wrong list, a sample
// that was edited or has a verdict, or counts that do not match.
func Read(path string) (*Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var r Report
	if err := mbtool.DecodeStrict(f, &r); err != nil {
		return nil, fmt.Errorf("%s is not a report of propose-musicbrainz-labels: %w", path, err)
	}
	if err := r.validate(); err != nil {
		return nil, fmt.Errorf("%s is not a report to trust: %w", path, err)
	}
	return &r, nil
}

func (r *Report) validate() error {
	if !r.DryRun || r.GeneratedAt.IsZero() || r.Database == "" || r.Download.ExportedAt.IsZero() {
		return errors.New("it does not say when, from which database and from which download it was made")
	}
	labels := map[uint]Label{}
	for _, l := range r.Labels {
		labels[l.LabelID] = l
	}
	seen := map[[2]uint]bool{}
	for _, list := range []struct {
		position Position
		missing  []Missing
	}{{First, r.Proposed}, {Unclear, r.Unclear}, {Later, r.Reissues}} {
		for _, m := range list.missing {
			k := [2]uint{m.ReleaseID, m.Label.LabelID}
			err := m.validate(labels[m.Label.LabelID])
			switch {
			case err != nil:
			case m.Position != list.position:
				err = fmt.Errorf("its position is %q, in the list of %q", m.Position, list.position)
			case seen[k]:
				err = errors.New("it is there twice")
			}
			if err != nil {
				return fmt.Errorf("label %d on release %d: %w", m.Label.LabelID, m.ReleaseID, err)
			}
			seen[k] = true
		}
	}
	for _, m := range r.Held {
		if _, has := labels[m.Label.LabelID]; !has || len(m.Reasons) == 0 {
			return fmt.Errorf("label %d on release %d is held back without a reason, or the report does not have the label", m.Label.LabelID, m.ReleaseID)
		}
	}
	for _, s := range r.Sample.Rows {
		if s.Verdict != "" {
			return fmt.Errorf("its sample has a verdict for label %d on release %d: %q. Verdicts cannot be weighed here; give the report as it was written, once every verdict is good",
				s.Label.LabelID, s.ReleaseID, s.Verdict)
		}
	}
	if !reflect.DeepEqual(DrawSample(r.Proposed, r.NewFromYear), r.Sample) {
		return errors.New("its sample is not the one its proposals give")
	}
	if !r.countsMatch() {
		return errors.New("its counts do not match its entries")
	}
	return nil
}

// countsMatch compares the counts that Count makes. The others, such as those of
// the albums looked at, have no list to compare with.
func (r *Report) countsMatch() bool {
	again := *r
	c := r.Counts
	again.Counts = Counts{Releases: c.Releases, WithoutID: c.WithoutID, UnknownID: c.UnknownID, ExcludedAlbumsUnknown: c.ExcludedAlbumsUnknown, OtherStatus: c.OtherStatus}
	again.Labels = slices.Clone(r.Labels)
	for i := range again.Labels {
		n := again.Labels[i].Counts
		again.Labels[i].Counts = LabelCounts{Today: n.Today, Supported: n.Supported, Unsupported: n.Unsupported, Unchecked: n.Unchecked}
	}
	again.Count()
	return reflect.DeepEqual(again.Counts, r.Counts) && reflect.DeepEqual(again.Labels, r.Labels)
}

// validate checks a label that is not held back. l is the label in the report.
func (m Missing) validate(l Label) error {
	switch {
	case m.ReleaseID == 0 || m.Label.LabelID == 0:
		return errors.New("it names no album or no label")
	case l.OurLabel != m.Label || l.Decision != m.Decision:
		return errors.New("it does not agree with the report on the label")
	case len(m.Reasons) > 0 || len(m.Why) > 0:
		return errors.New("it has reasons to be held back")
	case len(m.Evidence.Labels) == 0:
		return errors.New("no MusicBrainz label puts it there")
	}
	for _, id := range m.Evidence.Labels {
		if !slices.Contains(l.Theirs, id) {
			return fmt.Errorf("the MusicBrainz label %q is not the one of ours", id)
		}
	}
	for _, id := range append([]string{m.ReleaseGroupID, m.Evidence.ReleaseGroupID}, m.Evidence.Labels...) {
		if !utils.IsValidMBID(id) || id != mbdump.IDKey(id) {
			return fmt.Errorf("%q is no MusicBrainz id", id)
		}
	}
	return nil
}
