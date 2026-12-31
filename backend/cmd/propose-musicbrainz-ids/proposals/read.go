package proposals

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"

	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

var (
	kindsFor     = []string{ForLink, ForStreaming, ForStoredPlace, ForShowsAtHome, ForSharedBill, ForSharedLabel}
	kindsAgainst = []string{AgainstLink, AgainstPlace, AgainstCity, AgainstOther, AgainstEnded, AgainstIDInUse, AgainstProposed}
)

// Read reads a report and refuses one that propose-musicbrainz-ids cannot have
// written: a field it does not write, a list it always writes missing, or
// entries that contradict each other, their tier or the report's own counts.
func Read(path string) (*Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var r Report
	if err := DecodeStrict(f, &r); err != nil {
		return nil, fmt.Errorf("%s is not a proposals file: %w", path, err)
	}
	if err := r.validate(); err != nil {
		return nil, fmt.Errorf("%s is not a proposals file to trust: %w", path, err)
	}
	return &r, nil
}

// DecodeStrict reads one JSON document and nothing after it. It refuses a field
// that into does not have, and one given twice, where a person may read the
// first and the decoder keeps the last.
func DecodeStrict(from io.Reader, into any) error {
	raw, err := io.ReadAll(from)
	if err != nil {
		return err
	}
	if err := refuseRepeatedKeys(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more follows the first document")
	}
	return nil
}

// refuseRepeatedKeys walks one JSON value. Keys that differ in letter case only
// are the same field to the decoder.
func refuseRepeatedKeys(from *json.Decoder) error {
	open, err := from.Token()
	if err != nil {
		return err
	}
	if open != json.Delim('{') && open != json.Delim('[') {
		return nil
	}
	keys := map[string]bool{}
	for from.More() {
		if open == json.Delim('{') {
			key, err := from.Token()
			if err != nil {
				return err
			}
			name := strings.ToLower(key.(string))
			if keys[name] {
				return fmt.Errorf("field %q is there twice", key)
			}
			keys[name] = true
		}
		if err := refuseRepeatedKeys(from); err != nil {
			return err
		}
	}
	_, err = from.Token()
	return err
}

func (r *Report) validate() error {
	switch {
	case !r.DryRun, r.GeneratedAt.IsZero(), r.Database == "", r.Download.ExportedAt.IsZero():
		return errors.New("it does not say when, from which database and from which download it was made")
	case len(r.Artists) == 0:
		return errors.New("it has no artists")
	}
	byArtist := map[uint]Entry{}
	proposedFor := map[string][]Entry{}
	tiers := map[int]TierCount{}
	for i, e := range r.Artists {
		if err := e.validate(); err != nil {
			return fmt.Errorf("entry %d, artist %d: %w", i+1, e.ArtistID, err)
		}
		if _, twice := byArtist[e.ArtistID]; twice {
			return fmt.Errorf("artist %d has two entries", e.ArtistID)
		}
		byArtist[e.ArtistID] = e
		if e.Proposed == nil {
			continue
		}
		proposedFor[e.Proposed.MBID] = append(proposedFor[e.Proposed.MBID], e)
		t := tiers[e.Tier]
		t.Artists++
		if len(e.Proposed.Against) > 0 {
			t.WithAgainst++
		}
		tiers[e.Tier] = t
	}
	for id, entries := range proposedFor {
		if len(entries) == 1 {
			continue
		}
		for _, e := range entries {
			if !slices.ContainsFunc(e.Proposed.Against, func(a Evidence) bool { return a.Kind == AgainstProposed }) {
				return fmt.Errorf("id %s is proposed for %d artists, and artist %d does not say so", id, len(entries), e.ArtistID)
			}
		}
	}
	// The sample is what a person checks, so a correction made there alone, or
	// an entry taken out of it, must not pass unseen.
	want := min(SampleSize, tiers[TierLink].Artists+tiers[TierFact].Artists)
	if len(r.Sample.Entries) != want {
		return fmt.Errorf("its sample has %d entries, not %d", len(r.Sample.Entries), want)
	}
	sampled := map[uint]bool{}
	for _, e := range r.Sample.Entries {
		if sampled[e.ArtistID] {
			return fmt.Errorf("artist %d is in the sample twice", e.ArtistID)
		}
		sampled[e.ArtistID] = true
		if !reflect.DeepEqual(e.Entry, byArtist[e.ArtistID]) {
			return fmt.Errorf("artist %d is not the same in the sample and in the list", e.ArtistID)
		}
	}
	if r.Counts.Artists != len(r.Artists) || len(r.Counts.Tiers) != TierName {
		return fmt.Errorf("it counts %d artists in %d tiers and has %d entries", r.Counts.Artists, len(r.Counts.Tiers), len(r.Artists))
	}
	for i, t := range r.Counts.Tiers {
		have := tiers[i+1]
		if t.Tier != i+1 || t.Artists != have.Artists || t.WithAgainst != have.WithAgainst {
			return fmt.Errorf("its counts for tier %d do not match its entries", i+1)
		}
	}
	return nil
}

func (e Entry) validate() error {
	if e.ArtistID == 0 || strings.TrimSpace(e.Name) == "" {
		return errors.New("it names no artist")
	}
	if e.SameName == nil || e.OtherName == nil {
		return errors.New("a list of candidates is missing")
	}
	for _, c := range slices.Concat(e.SameName, e.OtherName) {
		if err := c.validate(); err != nil {
			return err
		}
	}
	var tiers []int
	switch e.Outcome {
	case OutcomeProposed:
		tiers = []int{TierLink, TierFact}
	case OutcomeNameOnly:
		tiers = []int{TierName}
	case OutcomeSeveral, OutcomeOtherNameOnly, OutcomeNoMatch:
		tiers = []int{0}
	default:
		return fmt.Errorf("unknown outcome %q", e.Outcome)
	}
	if !slices.Contains(tiers, e.Tier) || (e.Proposed != nil) != (e.Tier != 0) {
		return fmt.Errorf("outcome %q, tier %d and the proposal contradict each other", e.Outcome, e.Tier)
	}
	if e.Proposed == nil {
		return nil
	}
	if err := e.Proposed.validate(); err != nil {
		return err
	}
	var fits bool
	switch e.Tier {
	case TierLink:
		fits = e.Proposed.HasLink()
	case TierFact:
		fits = len(e.Proposed.For) > 0 && !e.Proposed.HasLink() && len(e.SameName) == 0
	case TierName:
		fits = len(e.Proposed.For) == 0 && len(e.SameName) == 0
	}
	if !fits {
		return fmt.Errorf("its evidence does not fit tier %d", e.Tier)
	}
	return nil
}

// validate refuses a missing list of evidence, since it would read as nothing
// against the candidate.
func (c Candidate) validate() error {
	if !utils.IsValidMBID(c.MBID) || c.MBID != mbtool.IDKey(c.MBID) {
		return fmt.Errorf("%q is not a MusicBrainz id as the download writes it", c.MBID)
	}
	if c.For == nil || c.Against == nil || c.NotCounted == nil {
		return fmt.Errorf("a list of evidence on %s is missing", c.MBID)
	}
	for _, list := range []struct {
		evidence []Evidence
		kinds    []string
	}{{c.For, kindsFor}, {c.NotCounted, kindsFor}, {c.Against, kindsAgainst}} {
		for _, e := range list.evidence {
			if !slices.Contains(list.kinds, e.Kind) {
				return fmt.Errorf("evidence %q on %s is unknown or in the wrong list", e.Kind, c.MBID)
			}
		}
	}
	return nil
}
