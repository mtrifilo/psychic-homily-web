package albums

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// Read reads a report and refuses one that propose-musicbrainz-albums cannot have
// written: a field it does not write, a proposal that it would hold back or that
// contradicts itself, counts that do not match, or a sample that was edited or has
// a verdict.
func Read(path string) (*Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var r Report
	if err := mbtool.DecodeStrict(f, &r); err != nil {
		return nil, fmt.Errorf("%s is not a report of propose-musicbrainz-albums: %w", path, err)
	}
	if err := r.validate(); err != nil {
		return nil, fmt.Errorf("%s is not a report to trust: %w", path, err)
	}
	return &r, nil
}

func (r *Report) validate() error {
	if !r.DryRun || r.GeneratedAt.IsZero() || r.Database == "" || r.Download.ExportedAt.IsZero() || r.NewFromYear == 0 {
		return errors.New("it does not say when, from which database and from which download it was made")
	}
	byID, perEra := map[string]Album{}, map[Era]int{}
	for _, a := range r.Proposed {
		if err := a.validate(r.NewFromYear); err != nil {
			return fmt.Errorf("album %s: %w", a.ReleaseGroupID, err)
		}
		if _, twice := byID[a.ReleaseGroupID]; twice {
			return fmt.Errorf("album %s is proposed twice", a.ReleaseGroupID)
		}
		byID[a.ReleaseGroupID] = a
		perEra[a.Era]++
	}
	for _, era := range Eras {
		if perEra[era] != r.Counts.Proposed[era].Albums {
			return fmt.Errorf("it proposes %d albums of the era %s and counts %d", perEra[era], era, r.Counts.Proposed[era].Albums)
		}
	}
	if len(r.Proposed) > 0 && len(r.Sample.Albums) == 0 {
		return errors.New("its sample is missing")
	}
	for _, s := range r.Sample.Albums {
		if s.Verdict != "" {
			return fmt.Errorf("its sample has a verdict for album %s, %q: %q. Verdicts cannot be weighed here; give the report as it was written, once every verdict is good", s.ReleaseGroupID, s.Title, s.Verdict)
		}
		if !reflect.DeepEqual(s.Album, byID[s.ReleaseGroupID]) {
			return fmt.Errorf("album %s is not the same in the sample and in the list", s.ReleaseGroupID)
		}
	}
	return nil
}

func (a Album) validate(newFromYear int) error {
	switch {
	case !utils.IsValidMBID(a.ReleaseGroupID) || a.ReleaseGroupID != mbdump.IDKey(a.ReleaseGroupID):
		return errors.New("its id is not one as the download writes it")
	case strings.TrimSpace(a.Title) == "":
		return errors.New("it has no title")
	case a.Type != string(catalogm.ReleaseTypeLP) && a.Type != string(catalogm.ReleaseTypeEP):
		return fmt.Errorf("the type %q is never proposed", a.Type)
	case len(a.Reasons) > 0 || len(a.Why) > 0 || len(a.InDoubt) > 0 || a.HeldWord != "" || len(a.PossibleMatches) > 0:
		return errors.New("it has a reason to be held back")
	case (a.Label.State == OneLabel) != (a.Label.Proposed != nil):
		return fmt.Errorf("its label is %q, which does not go with what it proposes", a.Label.State)
	case a.Label.Proposed != nil && (a.Label.Proposed.LabelID == 0 || a.Label.Proposed.Name == ""):
		return errors.New("its label is not named")
	}
	if err := a.Date.validate(); err != nil {
		return err
	}
	if era := a.Date.Era(newFromYear); a.Era != era {
		return fmt.Errorf("its era is %q, and its date gives %q", a.Era, era)
	}
	if !slices.ContainsFunc(a.Artists, func(artist Artist) bool { return artist.Role == string(catalogm.ArtistReleaseRoleMain) }) {
		return errors.New("no artist of ours is a main one")
	}
	seen := map[uint]bool{}
	for _, artist := range a.Artists {
		switch {
		case artist.ArtistID == 0 || artist.Name == "" || seen[artist.ArtistID]:
			return errors.New("one of its artists has no id or name, or is there twice")
		case artist.Role != string(catalogm.ArtistReleaseRoleMain) && artist.Role != string(catalogm.ArtistReleaseRoleFeatured):
			return fmt.Errorf("the role %q of artist %d is never proposed", artist.Role, artist.ArtistID)
		case !utils.IsValidMBID(artist.MBID) || !utils.IsValidMBID(artist.TheirID):
			return fmt.Errorf("artist %d has no MusicBrainz id", artist.ArtistID)
		}
		seen[artist.ArtistID] = true
	}
	return nil
}

// Era is the era of the date in a list whose new albums begin with newFromYear.
func (d Date) Era(newFromYear int) Era {
	switch {
	case d.ReleaseYear == nil:
		return Undated
	case *d.ReleaseYear >= newFromYear:
		return New
	}
	return Older
}

// validate refuses a stored date or year that says more or less than Value, above
// all a day that MusicBrainz does not know.
func (d Date) validate() error {
	layouts := map[string]string{mbdump.FullDate: time.DateOnly, mbdump.MonthOnly: "2006-01", mbdump.YearOnly: "2006"}
	if d.Precision == mbdump.NoDate {
		if d.Value != "" || d.ReleaseDate != nil || d.ReleaseYear != nil {
			return errors.New("it has a date and says that it has none")
		}
		return nil
	}
	at, err := time.Parse(layouts[d.Precision], d.Value)
	switch {
	case layouts[d.Precision] == "" || err != nil:
		return fmt.Errorf("the date %q is not of the precision %q", d.Value, d.Precision)
	case d.ReleaseYear == nil || *d.ReleaseYear != at.Year():
		return fmt.Errorf("the year to store is not that of %s", d.Value)
	case (d.ReleaseDate != nil) != (d.Precision == mbdump.FullDate):
		return fmt.Errorf("%s has the precision %q, which does not go with the date to store", d.Value, d.Precision)
	case d.ReleaseDate != nil && *d.ReleaseDate != d.Value:
		return fmt.Errorf("the date to store is %s, not %s", *d.ReleaseDate, d.Value)
	}
	return nil
}
