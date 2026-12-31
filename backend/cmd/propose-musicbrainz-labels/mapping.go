package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/google/uuid"

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// mapping gives the MusicBrainz labels that the file names, by our label.
type mapping map[uint][]string

// readMapping reads a file of albumlabels.Mapping, or nothing for an empty path.
func readMapping(path string, labels []ourLabel) (mapping, error) {
	out := mapping{}
	if path == "" {
		return out, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("reading the mapping: %w", err)
	}
	defer func() { _ = f.Close() }()
	var entries []albumlabels.Mapping
	if err := mbtool.DecodeStrict(f, &entries); err != nil {
		return nil, fmt.Errorf("%s is no mapping: %w", path, err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s maps nothing", path)
	}
	usedBy := map[string]uint{}
	for i, e := range entries {
		if err := out.add(e, labels, usedBy); err != nil {
			return nil, fmt.Errorf("%s, entry %d: %w", path, i+1, err)
		}
	}
	return out, nil
}

func (m mapping) add(e albumlabels.Mapping, labels []ourLabel, usedBy map[string]uint) error {
	at := slices.IndexFunc(labels, func(l ourLabel) bool { return l.LabelID == e.LabelID })
	if at < 0 {
		return fmt.Errorf("we have no label %d", e.LabelID)
	}
	if our := labels[at].Name; mbtool.NameKey(our) != mbtool.NameKey(e.Name) {
		return fmt.Errorf("label %d is %q here, and the mapping says %q", e.LabelID, mbtool.Clean(our), mbtool.Clean(e.Name))
	}
	if _, ok := m[e.LabelID]; ok {
		return fmt.Errorf("label %d is there twice", e.LabelID)
	}
	if e.IDs == nil {
		return errors.New("musicbrainz_label_ids is missing; an empty list says that there is none")
	}
	m[e.LabelID] = []string{}
	for _, raw := range e.IDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			return fmt.Errorf("%q is no MusicBrainz id", mbtool.Clean(raw))
		}
		key := mbdump.IDKey(id.String())
		if other, ok := usedBy[key]; ok {
			return fmt.Errorf("%s is there already, for label %d", key, other)
		}
		usedBy[key] = e.LabelID
		m[e.LabelID] = append(m[e.LabelID], key)
	}
	return nil
}

func (m mapping) ids() []string {
	var out []string
	for _, ids := range m {
		out = append(out, ids...)
	}
	slices.Sort(out)
	return out
}

// toCurrent replaces old ids of merged labels. It fails for an id that the
// download lacks, and for two that are one label now.
func (m mapping) toCurrent(current map[string]string) error {
	usedBy := map[string]uint{}
	for _, label := range sortedKeys(m) {
		for i, id := range m[label] {
			now := current[id]
			if now == "" {
				return fmt.Errorf("the MusicBrainz download has no label %s, which the mapping gives to label %d", id, label)
			}
			if other, ok := usedBy[now]; ok {
				return fmt.Errorf("the mapping gives %s to label %d and to label %d", now, other, label)
			}
			usedBy[now], m[label][i] = label, now
		}
	}
	return nil
}

// candidatesOf gives, for each of our labels, the MusicBrainz labels with its name,
// or nearly, and those that the mapping gives it.
func candidatesOf(labels []ourLabel, theirs []mbdump.LabelDetail, confirmed mapping) map[uint][]*albumlabels.Candidate {
	out := map[uint][]*albumlabels.Candidate{}
	for _, l := range labels {
		for _, t := range theirs {
			if mbtool.ShortLabelName(l.Name) != mbtool.ShortLabelName(t.Name) && !slices.Contains(confirmed[l.LabelID], t.MBID) {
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
	// several needs, and leastEvidence how much it needs at all.
	clearWin      = 5
	leastEvidence = 3
)

// choose decides on the MusicBrainz labels of l. candidates are ours by name with
// their evidence, and roster is that of albumlabels.Label.
func choose(l ourLabel, candidates []*albumlabels.Candidate, roster int, confirmed mapping) (albumlabels.Decision, []string) {
	if ids, ok := confirmed[l.LabelID]; ok {
		return albumlabels.FromFile, slices.Clone(ids)
	}
	if len(candidates) == 0 {
		return albumlabels.NoCandidate, []string{}
	}
	able := slices.DeleteFunc(slices.Clone(candidates), func(c *albumlabels.Candidate) bool { return !c.RecordLabel })
	slices.SortFunc(able, stronger)
	switch {
	case len(able) == 0:
	case len(able) == 1 && (able[0].Evidence() > 0 || roster < leastEvidence):
		return albumlabels.OnlyCandidate, []string{able[0].MBID}
	case len(able) > 1 && able[0].Evidence() >= max(leastEvidence, clearWin*able[1].Evidence()):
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
				labels[i].Decision, labels[i].Theirs = albumlabels.Undecided, []string{}
			}
		}
	}
}
