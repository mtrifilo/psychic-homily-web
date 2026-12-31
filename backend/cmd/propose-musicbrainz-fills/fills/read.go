package fills

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// Read reads a report and refuses one that propose-musicbrainz-fills cannot have
// written: a field it does not write, a list it always writes missing, a value
// that it would not propose, a sample that was edited, or entries that
// contradict each other or the report's own counts.
func Read(path string) (*Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var r Report
	if err := mbtool.DecodeStrict(f, &r); err != nil {
		return nil, fmt.Errorf("%s is not a report of propose-musicbrainz-fills: %w", path, err)
	}
	if err := r.validate(); err != nil {
		return nil, fmt.Errorf("%s is not a report to trust: %w", path, err)
	}
	return &r, nil
}

func (r *Report) validate() error {
	switch {
	case !r.DryRun, r.GeneratedAt.IsZero(), r.Database == "", r.Download.ExportedAt.IsZero():
		return errors.New("it does not say when, from which database and from which download it was made")
	case len(r.Artists) == 0:
		return errors.New("it has no artists")
	}
	byArtist, byID, byAccount := map[uint]Entry{}, map[string]uint{}, map[mbtool.Account]uint{}
	proposals := 0
	for _, e := range r.Artists {
		if err := e.validate(); err != nil {
			return fmt.Errorf("artist %d: %w", e.ArtistID, err)
		}
		if _, twice := byArtist[e.ArtistID]; twice {
			return fmt.Errorf("artist %d has two entries", e.ArtistID)
		}
		if other, twice := byID[e.MusicBrainz.ID]; twice {
			return fmt.Errorf("artists %d and %d have one MusicBrainz id", other, e.ArtistID)
		}
		byArtist[e.ArtistID], byID[e.MusicBrainz.ID] = e, e.ArtistID
		if e.HasProposal() {
			proposals++
		}
		for _, l := range e.Links {
			if l.Status != Proposed {
				continue
			}
			account, ok := PageAccount(l.Value)
			if !ok || l.Field != Website && account.Platform == "" {
				return fmt.Errorf("artist %d: %s is the page of nobody", e.ArtistID, l.Value)
			}
			if other, twice := byAccount[account]; twice && other != e.ArtistID {
				return fmt.Errorf("%s is proposed for the artists %d and %d", l.Value, other, e.ArtistID)
			}
			byAccount[account] = e.ArtistID
		}
	}
	if !reflect.DeepEqual(Count(r.Artists, r.LeftOut), r.Counts) {
		return errors.New("its counts do not match its entries")
	}
	return r.Sample.validate(byArtist, min(SampleSize, proposals))
}

// validate refuses a sample that is not as it was written. It is what a person
// checks, so a correction or a verdict there, or an entry taken out of it, must
// not pass unseen.
func (s Sample) validate(byArtist map[uint]Entry, want int) error {
	if len(s.Entries) != want {
		return fmt.Errorf("its sample has %d entries, not %d", len(s.Entries), want)
	}
	seen := map[uint]bool{}
	for _, e := range s.Entries {
		if e.Verdict != "" {
			return fmt.Errorf("its sample has a verdict filled in for artist %d, %q: %q. Verdicts are not read here; use the report as it was written, and name what is wrong in a file for --exclude",
				e.ArtistID, e.Name, e.Verdict)
		}
		if seen[e.ArtistID] {
			return fmt.Errorf("artist %d is in the sample twice", e.ArtistID)
		}
		seen[e.ArtistID] = true
		if !reflect.DeepEqual(e.Entry, byArtist[e.ArtistID]) {
			return fmt.Errorf("artist %d is not the same in the sample and in the list", e.ArtistID)
		}
	}
	return nil
}

func (e Entry) validate() error {
	switch {
	case e.ArtistID == 0 || strings.TrimSpace(e.Name) == "":
		return errors.New("the entry names no artist")
	case !utils.IsValidMBID(e.MusicBrainz.ID) || e.MusicBrainz.ID != mbdump.IDKey(e.MusicBrainz.ID):
		return fmt.Errorf("%q is not a MusicBrainz id as the download writes it", e.MusicBrainz.ID)
	case e.Contradictions == nil || e.Agrees == nil || e.NotCompared == nil || e.Links == nil:
		// A missing list would read as nothing against the artist.
		return errors.New("a list is missing")
	}
	if len(e.Contradictions) > 0 && e.HasProposal() {
		return errors.New("it is contradicted and has a proposal")
	}
	fields := map[string]bool{}
	for _, l := range e.Links {
		if !slices.Contains(LinkFields, l.Field) || fields[l.Field] {
			return fmt.Errorf("link field %q is unknown or there twice", l.Field)
		}
		fields[l.Field] = true
		if (l.Status == Proposed) != (l.Value != "") {
			return fmt.Errorf("the %s link has status %q and value %q", l.Field, l.Status, l.Value)
		}
		if l.Status != Proposed {
			continue
		}
		if strings.TrimSpace(l.Value) != l.Value {
			return fmt.Errorf("the %s link has space around it", l.Field)
		}
		if strings.ContainsAny(l.Value, "?#") {
			return fmt.Errorf("the %s link has a query or a fragment", l.Field)
		}
		if err := CheckLink(l.Field, l.Value); err != nil {
			return err
		}
	}
	return e.Place.validate()
}

func (p Place) validate() error {
	if p.Status != Proposed {
		if p.City+p.State+p.Country != "" {
			return fmt.Errorf("it has a place with status %q", p.Status)
		}
		return nil
	}
	if p.Country == "" {
		return errors.New("it has a place without a country")
	}
	for _, name := range []string{p.City, p.State, p.Country} {
		if strings.TrimSpace(name) != name {
			return fmt.Errorf("the place name %q has space around it", name)
		}
	}
	return CheckPlace(p)
}
