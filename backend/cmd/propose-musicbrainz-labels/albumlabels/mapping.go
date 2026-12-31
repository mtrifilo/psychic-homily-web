package albumlabels

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/google/uuid"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
)

// Confirmed gives the MusicBrainz labels that a file of Mapping names, by our label.
type Confirmed map[uint][]string

// ReadMapping reads a file of Mapping, or nothing for an empty path. labels are all
// of ours.
func ReadMapping(path string, labels []OurLabel) (Confirmed, error) {
	out := Confirmed{}
	if path == "" {
		return out, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("reading the mapping: %w", err)
	}
	defer func() { _ = f.Close() }()
	var entries []Mapping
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

func (m Confirmed) add(e Mapping, labels []OurLabel, usedBy map[string]uint) error {
	at := slices.IndexFunc(labels, func(l OurLabel) bool { return l.LabelID == e.LabelID })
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

// IDs are all of them, in order.
func (m Confirmed) IDs() []string {
	var out []string
	for _, ids := range m {
		out = append(out, ids...)
	}
	slices.Sort(out)
	return out
}

// ToCurrent replaces old ids of merged labels. It fails for an id that the
// download lacks, and for two that are one label now.
func (m Confirmed) ToCurrent(current map[string]string) error {
	usedBy := map[string]uint{}
	for _, label := range mbtool.SortedKeys(m) {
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
