package albums

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/testutil"
)

func readable() Report {
	day, year := "2026-05-08", 2026
	kite := Album{ReleaseGroupID: "70000000-0000-4000-8000-000000000001", Title: "Kite", Type: "lp", Era: New,
		Date:  Date{Value: day, Precision: "full", ReleaseDate: &day, ReleaseYear: &year},
		Label: Label{State: OneLabel, Proposed: &OurLabel{LabelID: 3, Name: "Sacred"}},
		Artists: []Artist{{OurArtist: mbtool.OurArtist{ArtistID: 1, Name: "Sun", MBID: "60000000-0000-4000-8000-000000000001"}, Role: "main",
			TheirID: "60000000-0000-4000-8000-000000000001", TheirName: "Sun", CreditedAs: "Sun"}}}
	r := Report{DryRun: true, GeneratedAt: time.Now().UTC(), Database: "a database", NewFromYear: 2026, Proposed: []Album{kite}}
	r.Download.ExportedAt = time.Now().UTC()
	r.Counts.Proposed = map[Era]Group{New: {Albums: 1}}
	r.Sample.Albums = []SampledAlbum{{Album: kite}}
	return r
}

func TestRead(t *testing.T) {
	read := func(r Report) error {
		raw, err := json.Marshal(r)
		require.NoError(t, err)
		path := filepath.Join(t.TempDir(), "report.json")
		require.NoError(t, os.WriteFile(path, raw, 0o600))
		_, err = Read(path)
		return err
	}
	require.NoError(t, read(readable()))

	// Each spoils the proposal, and the sample alike.
	for name, spoil := range map[string]func(*Album){
		"a month made into a day":    func(a *Album) { a.Date.Value, a.Date.Precision = "2026-05", "month" },
		"a year made into a day":     func(a *Album) { a.Date.Value, a.Date.Precision = "2026", "year" },
		"another day to store":       func(a *Album) { a.Date.ReleaseDate = testutil.Ptr("2026-05-09") },
		"another year to store":      func(a *Album) { a.Date.ReleaseYear = testutil.Ptr(2027) },
		"a day that does not exist":  func(a *Album) { a.Date.Value, a.Date.ReleaseDate = "2026-02-30", testutil.Ptr("2026-02-30") },
		"a precision without a date": func(a *Album) { a.Date = Date{Precision: "full"} },
		"no precision":               func(a *Album) { a.Date.Precision = "" },
		"a date called none":         func(a *Album) { a.Date.Precision = "none" },
		"another era":                func(a *Album) { a.Era = Older },
		"a reason to hold it":        func(a *Album) { a.Reasons = []Reason{PossibleMatch} },
		"an artist in doubt":         func(a *Album) { a.InDoubt = []Doubted{{ArtistID: 2}} },
		"another type":               func(a *Album) { a.Type = "single" },
		"no title":                   func(a *Album) { a.Title = " " },
		"an id in capitals":          func(a *Album) { a.ReleaseGroupID = "7000000A-0000-4000-8000-000000000001" },
		"only a guest":               func(a *Album) { a.Artists[0].Role = "featured" },
		"no artist":                  func(a *Album) { a.Artists = nil },
		"an artist without an id":    func(a *Album) { a.Artists[0].MBID = "" },
		"an artist twice":            func(a *Album) { a.Artists = append(a.Artists, a.Artists[0]) },
		"a label it is unsure of":    func(a *Album) { a.Label.State = UncertainLabel },
		"a label that is missing":    func(a *Album) { a.Label.Proposed = nil },
	} {
		r := readable()
		spoil(&r.Proposed[0])
		r.Counts.Proposed = map[Era]Group{r.Proposed[0].Era: {Albums: 1}}
		r.Sample.Albums = []SampledAlbum{{Album: r.Proposed[0]}}
		assert.ErrorContains(t, read(r), "is not a report to trust: album ", name)
	}
	for name, spoil := range map[string]func(*Report){
		"it does not say when, from which database": func(r *Report) { r.Database = "" },
		"album 70000000-0000-4000-8000-000000000001 is proposed twice": func(r *Report) {
			r.Proposed = append(r.Proposed, r.Proposed[0])
			r.Counts.Proposed[New] = Group{Albums: 2}
		},
		"it proposes 1 albums of the era new and counts 0": func(r *Report) { r.Counts.Proposed[New] = Group{} },
		"its sample is missing":                            func(r *Report) { r.Sample.Albums = nil },
		"its sample has a verdict for album":               func(r *Report) { r.Sample.Albums[0].Verdict = "wrong" },
		"album 70000000-0000-4000-8000-000000000001 is not the same in the sample and in the list": func(r *Report) { r.Proposed[0].Title = "Kites" },
	} {
		r := readable()
		spoil(&r)
		assert.ErrorContains(t, read(r), "is not a report to trust: "+name)
	}
}
