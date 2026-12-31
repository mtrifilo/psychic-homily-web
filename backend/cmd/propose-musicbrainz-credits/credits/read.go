package credits

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// Read reads a report and refuses one that propose-musicbrainz-credits cannot
// have written: a field it does not write, a proposal it would hold back, a
// sample that was edited or has a verdict, or counts that do not match.
func Read(path string) (*Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var r Report
	if err := mbtool.DecodeStrict(f, &r); err != nil {
		return nil, fmt.Errorf("%s is not a report of propose-musicbrainz-credits: %w", path, err)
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
	case len(r.Proposed) == 0:
		return errors.New("it proposes nothing")
	}
	type key struct{ release, artist uint }
	seen := map[key]bool{}
	for _, c := range r.Proposed {
		k := key{c.Album.ReleaseID, c.Artist.ArtistID}
		err := c.validate()
		if err == nil && seen[k] {
			err = errors.New("it is proposed twice")
		}
		seen[k] = true
		if err != nil {
			return fmt.Errorf("artist %d on release %d: %w", c.Artist.ArtistID, c.Album.ReleaseID, err)
		}
	}
	for _, c := range r.Held {
		if len(c.Reasons) == 0 {
			return fmt.Errorf("artist %d on release %d is held back without a reason", c.Artist.ArtistID, c.Album.ReleaseID)
		}
	}
	for _, s := range r.Sample.Credits {
		if s.Verdict != "" {
			return fmt.Errorf("its sample has a verdict for artist %d on release %d: %q. Verdicts cannot be weighed here; give the report as it was written, once every verdict is good",
				s.Artist.ArtistID, s.Album.ReleaseID, s.Verdict)
		}
	}
	if !reflect.DeepEqual(DrawSample(r.Proposed, SampleSize), r.Sample) {
		return errors.New("its sample is not the one its proposals give")
	}
	again := *r
	Count(&again)
	if !reflect.DeepEqual(again.Counts, r.Counts) {
		return errors.New("its counts do not match its entries")
	}
	return nil
}

// ProposesRole reports whether role is one that a proposal can have.
func ProposesRole(role string) bool {
	return role == string(catalogm.ArtistReleaseRoleMain) || role == string(catalogm.ArtistReleaseRoleFeatured)
}

func (c Credit) validate() error {
	switch {
	case c.Album.ReleaseID == 0 || c.Artist.ArtistID == 0:
		return errors.New("it names no album or no artist")
	case len(c.Reasons) > 0 || len(c.Why) > 0:
		return errors.New("it has reasons to be held back")
	case !ProposesRole(c.Role):
		return fmt.Errorf("the role %q is never proposed", c.Role)
	case c.HeldWord != "" || c.MusicBrainz.ByNameOnly:
		return errors.New("such a credit is never proposed")
	case c.Album.Type == string(catalogm.ReleaseTypeCompilation) || slices.Contains(c.MusicBrainz.SecondaryTypes, CompilationType):
		return errors.New("a credit on a compilation is never proposed")
	case len(c.CreditedNow) == 0:
		return errors.New("the album has no artist")
	}
	for _, id := range []string{c.Album.ReleaseGroupID, c.Artist.MBID, c.MusicBrainz.ReleaseGroupID, c.MusicBrainz.ArtistID} {
		if !utils.IsValidMBID(id) || id != mbdump.IDKey(id) {
			return fmt.Errorf("%q is no MusicBrainz id", id)
		}
	}
	for _, now := range c.CreditedNow {
		if now.ArtistID == c.Artist.ArtistID {
			return errors.New("the album has the artist already")
		}
	}
	return nil
}
