package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/utils"
)

// reviewedList is a file of matches that a person checked by hand.
type reviewedList struct {
	// Database is what mbtool.Target gives for the database that the artist ids
	// are from.
	Database string `json:"database"`
	// ExportedAt is the export time of the download that the list was made with.
	ExportedAt time.Time       `json:"download_exported_at"`
	Artists    []reviewedMatch `json:"artists"`
}

type reviewedMatch struct {
	ArtistID uint `json:"artist_id"`
	// Name is the artist's name as we have it.
	Name string `json:"name"`
	MBID string `json:"musicbrainz_id"`
	// MBName is the name that the download has for MBID.
	MBName string `json:"musicbrainz_name"`
	Reason string `json:"reason"`
	// Reviewed has to be true: a person checked this match.
	Reviewed bool `json:"reviewed"`
}

// review is what the plan shows about a match for a person to judge it by.
type review struct {
	MBName string
	// Disambiguation is what MusicBrainz writes to tell acts of one name apart.
	Disambiguation string
	// WhySameAct is the reason that the list gives for the match.
	WhySameAct string
}

func (p plan) printReview(out *bytes.Buffer, artistID uint) {
	r, ok := p.Reviews[artistID]
	if !ok {
		return
	}
	fmt.Fprintf(out, "      MusicBrainz: %q", r.MBName)
	if r.Disambiguation != "" {
		fmt.Fprintf(out, " (%q)", r.Disambiguation)
	}
	fmt.Fprintf(out, ", the same act because: %q\n", r.WhySameAct)
}

func readReviewed(path string) (reviewedList, error) {
	f, err := os.Open(path)
	if err != nil {
		return reviewedList{}, err
	}
	defer func() { _ = f.Close() }()
	var list reviewedList
	if err := mbtool.DecodeStrict(f, &list); err != nil {
		return reviewedList{}, fmt.Errorf("%s is not a list of reviewed ids: %w", path, err)
	}
	if err := list.check(); err != nil {
		return reviewedList{}, fmt.Errorf("%s: %w", path, err)
	}
	return list, nil
}

func (l reviewedList) check() error {
	switch {
	case l.Database == "":
		return errors.New(`it lacks "database"; put any text there, and the refusal gives the right one`)
	case l.ExportedAt.IsZero():
		return errors.New(`it lacks "download_exported_at", when the download it was made with was exported`)
	case len(l.Artists) == 0:
		return errors.New("it lists no artist")
	}
	artists, ids := map[uint]bool{}, map[string]uint{}
	for i, m := range l.Artists {
		if err := m.check(); err != nil {
			return fmt.Errorf("entry %d, artist %d: %w", i+1, m.ArtistID, err)
		}
		if artists[m.ArtistID] {
			return fmt.Errorf("entry %d: artist %d is there twice", i+1, m.ArtistID)
		}
		if other, twice := ids[m.MBID]; twice {
			return fmt.Errorf("entry %d, artist %d: artist %d has the same id, %s", i+1, m.ArtistID, other, m.MBID)
		}
		artists[m.ArtistID], ids[m.MBID] = true, m.ArtistID
	}
	return nil
}

func (m reviewedMatch) check() error {
	if m.ArtistID == 0 {
		return errors.New(`it lacks "artist_id"`)
	}
	for _, field := range []struct{ name, value string }{{"name", m.Name}, {"musicbrainz_name", m.MBName}, {"reason", m.Reason}} {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("it lacks %q", field.name)
		}
	}
	if !utils.IsValidMBID(m.MBID) || m.MBID != mbdump.IDKey(m.MBID) {
		return fmt.Errorf("%q is not a MusicBrainz id as the download writes it", m.MBID)
	}
	if !m.Reviewed {
		return errors.New(`"reviewed" is not true: only a match that a person checked is saved`)
	}
	return nil
}

// openReviewed reads the list and checks every match in it against the download.
func openReviewed(ctx context.Context, opts options, target string) (source, error) {
	list, err := readReviewed(opts.reviewedPath)
	if err != nil {
		return source{}, err
	}
	if list.Database != target {
		return source{}, fmt.Errorf("the list was made for %q, not for this database, %q", list.Database, target)
	}
	dump, err := mbdump.Open(opts.dumpDir)
	if err != nil {
		return source{}, err
	}
	if dump.ExportedAt.Before(list.ExportedAt) {
		return source{}, fmt.Errorf("the list was made with the download exported %s, and this one is older, exported %s",
			list.ExportedAt.UTC().Format(time.RFC3339), dump.ExportedAt.UTC().Format(time.RFC3339))
	}
	reviews, err := list.lookUp(ctx, dump)
	if err != nil {
		return source{}, err
	}
	matches := make([]match, len(list.Artists))
	for i, m := range list.Artists {
		matches[i] = match{ArtistID: m.ArtistID, Name: m.Name, MBID: m.MBID}
	}
	s, err := saveSource(ctx, dump, matches, fmt.Sprintf("List: %s, %d artists that a person reviewed\nDownload: exported %s\n",
		opts.reviewedPath, len(matches), dump.ExportedAt.UTC().Format(time.RFC3339)))
	if err != nil {
		return source{}, err
	}
	save := s.plan
	s.plan = func(now stored) plan {
		p := save(now)
		p.Reviews = reviews
		return p
	}
	return s, nil
}

// lookUp gives the review of each match, by artist id. It fails, naming every
// match at fault, unless each id is the current one of an artist with the listed
// name.
func (l reviewedList) lookUp(ctx context.Context, dump *mbdump.Dump) (map[uint]review, error) {
	mbids := make([]string, len(l.Artists))
	for i, m := range l.Artists {
		mbids[i] = m.MBID
	}
	theirs, err := dump.LoadArtists(ctx, mbids)
	if err != nil {
		return nil, err
	}
	reviews := map[uint]review{}
	var wrong []error
	for _, m := range l.Artists {
		their := theirs.ByID[m.MBID]
		switch current := theirs.MergedInto[m.MBID]; {
		case current != "":
			wrong = append(wrong, fmt.Errorf("  artist %d %q: %s is an old id, merged into %s", m.ArtistID, m.Name, m.MBID, current))
		case their == nil:
			wrong = append(wrong, fmt.Errorf("  artist %d %q: %s is no artist there", m.ArtistID, m.Name, m.MBID))
		case their.Name != m.MBName:
			wrong = append(wrong, fmt.Errorf("  artist %d %q: %s is named %q there, not %q", m.ArtistID, m.Name, m.MBID, their.Name, m.MBName))
		default:
			reviews[m.ArtistID] = review{MBName: their.Name, Disambiguation: their.Disambiguation, WhySameAct: m.Reason}
		}
	}
	if len(wrong) > 0 {
		return nil, fmt.Errorf("the list does not fit the MusicBrainz download, so none of it is saved:\n%w", errors.Join(wrong...))
	}
	return reviews, nil
}
