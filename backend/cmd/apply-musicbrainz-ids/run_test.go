package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-ids/proposals"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbdump"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

// mbid gives a well-formed id with letters in it, so that letter case matters.
func mbid(n int) string { return fmt.Sprintf("abcdef00-0000-4000-8000-%012d", n) }

const environment = "test"

type ApplySuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	target string
	dump   string

	report  proposals.Report
	verdict string // of the first artist in the sample
}

func TestApplySuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(ApplySuite))
}

func (s *ApplySuite) SetupTest() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	var err error
	s.target, err = mbtool.Target(s.db, environment)
	s.Require().NoError(err)

	artists := map[int]string{}
	for n := 1; n <= 20; n++ {
		artists[n] = mbid(n)
	}
	// The old id 108 was merged into 8.
	s.dump = mbdumptest.Write(s.T(), mbdumptest.Dump{Artists: artists, Merged: map[string]int{mbid(108): 8},
		Names:   map[int]string{1: "The Sun", 2: "Moon"},
		Details: map[int]mbdumptest.Detail{1: {Comment: `the "bright" one`}},
		// A download without any web link lacks the tables that hold them.
		URLs: []mbdumptest.URL{{Artist: 1, URL: "https://sun.example/"}}})
	dump, err := mbdump.Open(s.dump)
	s.Require().NoError(err)
	s.report = proposals.Report{DryRun: true, GeneratedAt: time.Now(), Database: s.target}
	s.report.Download.ExportedAt = dump.ExportedAt
	s.verdict = ""

	shared.OnArtistMBIDStamped = func(id uint) { s.Failf("the import hook was called", "artist %d", id) }
}

func (s *ApplySuite) TearDownTest() {
	shared.OnArtistMBIDStamped = nil
	s.testDB.Cleanup()
}

func ptr[T any](v T) *T { return &v }

func (s *ApplySuite) artist(name string, id *string) uint {
	a := catalogm.Artist{Name: name, Slug: ptr(name), MusicBrainzArtistID: id}
	s.Require().NoError(s.db.Create(&a).Error)
	return a.ID
}

// propose adds an entry to the report.
func (s *ApplySuite) propose(artist uint, name string, tier int, id string, against ...string) {
	c := proposals.Candidate{MBID: id, Name: name, For: []proposals.Evidence{}, Against: []proposals.Evidence{}, NotCounted: []proposals.Evidence{}, Links: []string{}}
	outcome := proposals.OutcomeProposed
	switch tier {
	case proposals.TierLink:
		c.For = append(c.For, proposals.Evidence{Kind: proposals.ForLink, Text: "a link"})
	case proposals.TierFact:
		c.For = append(c.For, proposals.Evidence{Kind: proposals.ForSharedBill, Text: "a bill"})
	case proposals.TierName:
		outcome = proposals.OutcomeNameOnly
	}
	for _, kind := range against {
		c.Against = append(c.Against, proposals.Evidence{Kind: kind, Text: "against: " + kind})
	}
	s.report.Artists = append(s.report.Artists, proposals.Entry{ArtistID: artist, Name: name, Outcome: outcome, Tier: tier, Proposed: &c,
		SameName: []proposals.Candidate{}, OtherName: []proposals.Candidate{}})
}

func (s *ApplySuite) writeReport() string {
	s.report.Counts = proposals.Counts{Artists: len(s.report.Artists), Tiers: []proposals.TierCount{{Tier: 1}, {Tier: 2}, {Tier: 3}}}
	s.report.Sample.Entries = nil
	for _, e := range s.report.Artists {
		if e.Tier == 0 {
			continue
		}
		t := &s.report.Counts.Tiers[e.Tier-1]
		t.Artists++
		if len(e.Proposed.Against) > 0 {
			t.WithAgainst++
		}
		if e.Tier != proposals.TierName {
			s.report.Sample.Entries = append(s.report.Sample.Entries, proposals.SampledEntry{Entry: e})
		}
	}
	if s.verdict != "" {
		s.report.Sample.Entries[0].Verdict = s.verdict
	}
	raw, err := json.Marshal(s.report)
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), "report.json")
	s.Require().NoError(os.WriteFile(path, raw, 0o600))
	return path
}

func (s *ApplySuite) saveOptions() options {
	return options{proposalsPath: s.writeReport(), dumpDir: s.dump}
}

func (s *ApplySuite) run(opts options) (string, error) {
	var out bytes.Buffer
	err := run(context.Background(), s.db, environment, opts, &out)
	return out.String(), err
}

var digestLine = regexp.MustCompile(`Plan digest: (\S+)`)

func (s *ApplySuite) dryRun(opts options) (out, digest string) {
	out, err := s.run(opts)
	s.Require().NoError(err)
	m := digestLine.FindStringSubmatch(out)
	s.Require().Len(m, 2, out)
	return out, m[1]
}

// confirmed fills in what a confirmed run of the plan needs.
func (s *ApplySuite) confirmed(opts options, digest string) options {
	opts.Confirm, opts.ExpectPlan, opts.RecordPath = true, digest, filepath.Join(s.T().TempDir(), "record.jsonl")
	return opts
}

// save does a dry run and the confirmed run, and returns the record.
func (s *ApplySuite) save(opts options) string {
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().NoError(err)
	return opts.RecordPath
}

func (s *ApplySuite) idOf(artist uint) *string {
	var a catalogm.Artist
	s.Require().NoError(s.db.First(&a, artist).Error)
	return a.MusicBrainzArtistID
}

// rest is every artist and play in full, but for the artists' MusicBrainz ids.
func (s *ApplySuite) rest() string {
	var all string
	s.Require().NoError(s.db.Raw(`
SELECT (SELECT string_agg((to_jsonb(a) - 'musicbrainz_artist_id')::text, E'\n' ORDER BY a.id) FROM artists a)
    || coalesce((SELECT string_agg(to_jsonb(p)::text, E'\n' ORDER BY p.id) FROM radio_plays p), '')`).Scan(&all).Error)
	return all
}

func (s *ApplySuite) TestSavesOnlyWhatIsReviewedAndStillTrue() {
	sun, moon := s.artist("Sun", nil), s.artist("Moon", ptr(" "))
	nameOnly, contradicted, nothing := s.artist("Name Only", nil), s.artist("Contradicted", nil), s.artist("Nothing", nil)
	renamed, already, other := s.artist("New Name", nil), s.artist("Already", ptr(strings.ToUpper(mbid(6)))), s.artist("Other", ptr(mbid(200)))
	taken, takenOld := s.artist("Taken", nil), s.artist("Taken By Old Id", nil)
	holder, oldHolder := s.artist("Holder", ptr(strings.ToUpper(mbid(9)))), s.artist("Old Holder", ptr(mbid(108)))

	s.propose(sun, "Sun", proposals.TierLink, mbid(1))
	s.propose(moon, "Moon", proposals.TierFact, mbid(2))
	s.propose(nameOnly, "Name Only", proposals.TierName, mbid(3))
	s.propose(contradicted, "Contradicted", proposals.TierLink, mbid(4), proposals.AgainstLink)
	s.propose(renamed, "Old Name", proposals.TierFact, mbid(5))
	s.propose(already, "Already", proposals.TierFact, mbid(6))
	s.propose(other, "Other", proposals.TierFact, mbid(7))
	s.propose(takenOld, "Taken By Old Id", proposals.TierFact, mbid(8))
	s.propose(taken, "Taken", proposals.TierFact, mbid(9))
	s.propose(999999, "Gone", proposals.TierFact, mbid(10))
	s.report.Artists = append(s.report.Artists, proposals.Entry{ArtistID: nothing, Name: "Nothing", Outcome: proposals.OutcomeNoMatch,
		SameName: []proposals.Candidate{}, OtherName: []proposals.Candidate{}})
	before := s.rest()
	untouched := map[uint]*string{}
	for _, id := range []uint{nameOnly, contradicted, nothing, renamed, already, other, taken, takenOld, holder, oldHolder} {
		untouched[id] = s.idOf(id)
	}

	opts := s.saveOptions()
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save2-skip6-"), digest)
	for _, want := range []string{
		"tier 1 or 2 and nothing against it: 8 (tier 1: 1, tier 2: 7)",
		"only the name agrees (tier 3): 1\n", "no proposal: 1\n", "with evidence against it: 1\n", "against: other_account",
		"To save: 2\n", "Skipped: 6\n",
		fmt.Sprintf(`"Old Name", %s: the artist is now named "New Name"`, mbid(5)),
		`"Already", ` + mbid(6) + ": the artist already has this id",
		fmt.Sprintf("the artist already has another id, %q", mbid(200)),
		fmt.Sprintf(`"Taken", %s: artist %d, "Holder", has this id`, mbid(9), holder),
		fmt.Sprintf(`artist %d, "Old Holder", has %s, an old id of the same MusicBrainz artist`, oldHolder, mbid(108)),
		`"Gone", ` + mbid(10) + ": the artist no longer exists",
		"DRY RUN: nothing was written.",
	} {
		s.Contains(out, want)
	}
	s.Nil(s.idOf(sun), "a dry run writes nothing")

	opts = s.confirmed(opts, digest)
	out, err := s.run(opts)
	s.Require().NoError(err)
	s.Contains(out, "LIVE: committed.")
	s.Equal(mbid(1), *s.idOf(sun))
	s.Equal(mbid(2), *s.idOf(moon))
	for id, was := range untouched {
		s.Equal(was, s.idOf(id))
	}
	s.Equal(before, s.rest(), "no other column changes, updated_at included")

	raw, err := os.ReadFile(opts.RecordPath)
	s.Require().NoError(err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	s.Require().Len(lines, 2)
	s.JSONEq(`{"applied": true}`, lines[1])
	var r record
	s.Require().NoError(json.Unmarshal([]byte(lines[0]), &r))
	s.Equal(record{Kind: mbtool.KindSave, Target: s.target, Plan: digest, Changes: []change{
		{ArtistID: sun, Name: "Sun", After: ptr(mbid(1))}, {ArtistID: moon, Name: "Moon", Before: ptr(" "), After: ptr(mbid(2))}}}, r)

	_, again := s.dryRun(options{proposalsPath: opts.proposalsPath, dumpDir: opts.dumpDir})
	s.True(strings.HasPrefix(again, "save0-skip8-"), again)
	_, err = s.run(s.confirmed(options{proposalsPath: opts.proposalsPath, dumpDir: opts.dumpDir}, again))
	s.ErrorContains(err, "the plan changes nothing")
}

func (s *ApplySuite) TestUndoRestoresAndLeavesWhatChangedSince() {
	sun, moon := s.artist("Sun", nil), s.artist("Moon", ptr(""))
	changed, cleared, gone := s.artist("Changed", nil), s.artist("Cleared", nil), s.artist("Merged Away", nil)
	outsider := s.artist("Outsider", ptr(mbid(200)))
	for i, a := range []struct {
		id   uint
		name string
	}{{sun, "Sun"}, {moon, "Moon"}, {changed, "Changed"}, {cleared, "Cleared"}, {gone, "Merged Away"}} {
		s.propose(a.id, a.name, proposals.TierFact, mbid(i+1))
	}
	recordPath := s.save(s.saveOptions())

	set := func(id uint, value *string) {
		s.Require().NoError(s.db.Exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", value, id).Error)
	}
	set(changed, ptr(mbid(201)))
	set(cleared, nil)
	s.Require().NoError(s.db.Exec("DELETE FROM artists WHERE id = ?", gone).Error)
	survivor := s.artist("Survivor", ptr(mbid(5)))
	s.Require().NoError(s.db.Exec("UPDATE artists SET name = 'Sun Renamed' WHERE id = ?", sun).Error)
	before := s.rest()

	opts := options{undoPath: recordPath}
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "undo2-skip3-"), digest)
	s.Contains(out, fmt.Sprintf("the id was changed since, to %q", mbid(201)))
	s.Contains(out, "the artist has no id now")
	s.Contains(out, fmt.Sprintf(`the artist no longer exists; artist %d, "Survivor", has the id now and keeps it`, survivor))
	s.NotContains(out, "NOTE")
	s.Equal(mbid(1), *s.idOf(sun), "a dry run writes nothing")

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().NoError(err)
	s.Nil(s.idOf(sun))
	s.Equal("", *s.idOf(moon), "put back as it was stored")
	s.Equal(mbid(201), *s.idOf(changed))
	s.Nil(s.idOf(cleared))
	s.Equal(mbid(5), *s.idOf(survivor))
	s.Equal(mbid(200), *s.idOf(outsider))
	s.Equal(before, s.rest())

	_, err = s.run(options{undoPath: opts.RecordPath})
	s.ErrorContains(err, `it records "undo", not a save`)
}

func (s *ApplySuite) TestConfirmRefusesAPlanThatChanged() {
	sun, moon := s.artist("Sun", nil), s.artist("Moon", nil)
	s.propose(sun, "Sun", proposals.TierLink, mbid(1))
	s.propose(moon, "Moon", proposals.TierFact, mbid(2))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	s.artist("Newcomer", ptr(mbid(2)))

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "the plan is now save1-skip1-")
	s.NoFileExists(opts.RecordPath)
	s.Nil(s.idOf(sun))
}

func (s *ApplySuite) TestConfirmKeepsAnExistingRecordFile() {
	sun := s.artist("Sun", nil)
	s.propose(sun, "Sun", proposals.TierLink, mbid(1))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	s.Require().NoError(os.WriteFile(opts.RecordPath, []byte("earlier run"), 0o600))

	_, err := s.run(opts)
	s.Require().ErrorContains(err, "not applied: record file")
	s.Nil(s.idOf(sun))
	raw, err := os.ReadFile(opts.RecordPath)
	s.Require().NoError(err)
	s.Equal("earlier run", string(raw))
}

// The write succeeds for one artist of two, so only the rollback takes it back.
func (s *ApplySuite) TestAnIncompleteWriteRollsBackAndItsRecordUndoesNothing() {
	sun, moon := s.artist("Sun", nil), s.artist("Moon", nil)
	s.propose(sun, "Sun", proposals.TierLink, mbid(1))
	s.propose(moon, "Moon", proposals.TierFact, mbid(2))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	s.Require().NoError(s.db.Exec(fmt.Sprintf(`
CREATE FUNCTION pass_over() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
CREATE TRIGGER pass_over BEFORE UPDATE ON artists FOR EACH ROW WHEN (OLD.id = %d) EXECUTE FUNCTION pass_over()`, moon)).Error)

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "not applied: writing the ids: 1 artists changed, the plan has 2")
	s.Nil(s.idOf(sun))
	s.Nil(s.idOf(moon))

	out, digest := s.dryRun(options{undoPath: opts.RecordPath})
	s.Contains(out, "NOTE: the record does not say that this save was committed.")
	s.True(strings.HasPrefix(digest, "undo0-skip2-"), digest)
}

// A commit that fails is not reported as a run that wrote nothing.
func (s *ApplySuite) TestConfirmReportsAFailedCommitAsUnknown() {
	s.propose(s.artist("Sun", nil), "Sun", proposals.TierLink, mbid(1))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	s.Require().NoError(s.db.Exec(`
CREATE FUNCTION refuse_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$;
CREATE CONSTRAINT TRIGGER refuse_commit AFTER UPDATE ON artists DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION refuse_commit()`).Error)

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "may or may not have been applied")
	raw, err := os.ReadFile(opts.RecordPath)
	s.Require().NoError(err)
	s.NotContains(string(raw), "applied")
}

// The count check is what stands between a wrong plan and a commit.
func (s *ApplySuite) TestWriteFailsWhenAnArtistIsNotAsPlanned() {
	sun, moon := s.artist("Sun", nil), s.artist("Moon", ptr(mbid(200)))
	p := plan{Kind: mbtool.KindSave, Changes: []change{{ArtistID: sun, After: ptr(mbid(1))}, {ArtistID: moon, After: ptr(mbid(2))}}}
	err := s.db.Transaction(func(tx *gorm.DB) error { return p.Write(tx) })
	s.Require().ErrorContains(err, "1 artists changed, the plan has 2")
	s.Nil(s.idOf(sun))
	s.Equal(mbid(200), *s.idOf(moon))
}

// Another writer may be giving a planned id to an artist outside the plan.
func (s *ApplySuite) TestConfirmGivesUpWhileAnotherWriterIsOpen() {
	sun, bystander := s.artist("Sun", nil), s.artist("Bystander", nil)
	s.propose(sun, "Sun", proposals.TierLink, mbid(1))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)

	writer := s.db.Begin()
	s.Require().NoError(writer.Error)
	defer writer.Rollback()
	s.Require().NoError(writer.Exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", mbid(1), bystander).Error)

	_, err := s.run(s.confirmed(opts, digest))
	s.Require().ErrorContains(err, "not applied: locking the artists")
	s.Nil(s.idOf(sun))
}

// What another writer commits while this waits for the lock is in the plan.
func (s *ApplySuite) TestConfirmPlansOnlyOnceItHasTheLock() {
	sun, bystander := s.artist("Sun", nil), s.artist("Bystander", nil)
	s.propose(sun, "Sun", proposals.TierLink, mbid(1))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)

	writer := s.db.Begin()
	s.Require().NoError(writer.Error)
	defer writer.Rollback()
	s.Require().NoError(writer.Exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", mbid(1), bystander).Error)

	confirmed := make(chan error, 1)
	go func() {
		var out bytes.Buffer
		confirmed <- run(context.Background(), s.db, environment, opts, &out)
	}()
	s.Require().Eventually(func() bool {
		var waiting bool
		err := s.db.Raw("SELECT EXISTS (SELECT 1 FROM pg_locks WHERE relation = 'artists'::regclass AND NOT granted)").Scan(&waiting).Error
		return err == nil && waiting
	}, 10*time.Second, 20*time.Millisecond, "the run waits for the writer")
	s.Require().NoError(writer.Commit().Error)

	s.Require().ErrorContains(<-confirmed, "the plan is now save0-skip1-")
	s.Nil(s.idOf(sun))
	s.NoFileExists(opts.RecordPath)
}

func (s *ApplySuite) TestTimeoutsLastForTheTransaction() {
	s.Require().NoError(s.db.Connection(func(conn *gorm.DB) error {
		timeouts := func(on *gorm.DB) (got [3]string) {
			for i, setting := range []string{"lock_timeout", "statement_timeout", "idle_in_transaction_session_timeout"} {
				s.Require().NoError(on.Raw("SELECT current_setting(?)", setting).Scan(&got[i]).Error)
			}
			return got
		}
		before := timeouts(conn)
		s.Require().NoError(conn.Transaction(func(tx *gorm.DB) error {
			s.Require().NoError(mbtool.SetWriteTimeouts(tx))
			s.Equal([3]string{"5s", "15s", "15s"}, timeouts(tx))
			return nil
		}))
		s.Equal(before, timeouts(conn))
		return nil
	}))
}

func (s *ApplySuite) TestCountsThePlaysARematchCouldLink() {
	sun, moon, other := s.artist("Sun", nil), s.artist("Moon", nil), s.artist("Other", nil)
	s.propose(sun, "Sun", proposals.TierLink, mbid(1))
	s.propose(moon, "Moon", proposals.TierFact, mbid(2))
	station := &catalogm.RadioStation{Name: "Test FM", Slug: "test-fm", BroadcastType: catalogm.BroadcastTypeInternet}
	s.Require().NoError(s.db.Create(station).Error)
	show := &catalogm.RadioShow{StationID: station.ID, Name: "Show", Slug: "show"}
	s.Require().NoError(s.db.Create(show).Error)
	episode := &catalogm.RadioEpisode{ShowID: show.ID, AirDate: "2026-05-01"}
	s.Require().NoError(s.db.Create(episode).Error)
	ids := map[string]uint{}
	for i, p := range []struct {
		credit string
		id     string
		artist *uint
		state  string
	}{
		{"New", mbid(1), nil, catalogm.RadioPlayMatchStateUnmatched},
		{"Capitals", strings.ToUpper(mbid(1)), nil, catalogm.RadioPlayMatchStateUnmatched},
		{"Tried", mbid(1), nil, catalogm.RadioPlayMatchStateNoMatch},
		{"Tried And Waiting", mbid(1), nil, catalogm.RadioPlayMatchStateNoMatch},
		{"Tried And Waiting", mbid(3), nil, catalogm.RadioPlayMatchStateUnmatched},
		{"Elsewhere", mbid(1), &other, catalogm.RadioPlayMatchStateMatched},
		{"By Name", mbid(1), &sun, catalogm.RadioPlayMatchStateMatched},
	} {
		s.Require().NoError(s.db.Create(&catalogm.RadioPlay{EpisodeID: episode.ID, Position: i, ArtistName: p.credit,
			MusicBrainzArtistID: &p.id, ArtistID: p.artist, MatchState: p.state}).Error)
		var play catalogm.RadioPlay
		s.Require().NoError(s.db.Last(&play).Error)
		ids[fmt.Sprintf("%s, %s", p.credit, p.state)] = play.ID
	}
	before := s.rest()

	opts := s.saveOptions()
	out, digest := s.dryRun(opts)
	s.Contains(out, `Radio plays that carry a planned id and are not linked to its artist: 5, of 1 artists
  no artist yet, and the next scheduled rematch tries them: 2
  no artist after an earlier try; the scheduled rematch tries them only with a waiting play of the same credit: 2
  linked to another artist, which the scheduled rematch leaves: 1
Already linked to its artist: 1
`)
	s.Contains(out, "-> "+mbid(1)+"  (plays not linked to it: 5)")

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().NoError(err)
	s.Equal(before, s.rest(), "no play changes")

	// What the scheduled rematch runs links the plays as the dry run said.
	_, err = catalog.NewRadioService(s.db).ReMatchUnmatchedChunked(context.Background(), 100, catalog.UnmatchedArtistNameFilter{}, 0)
	s.Require().NoError(err)
	for play, want := range map[string]*uint{
		"New, unmatched": &sun, "Capitals, unmatched": nil, "Tried, no_match": nil, "Tried And Waiting, no_match": &sun,
		"Tried And Waiting, unmatched": nil, "Elsewhere, matched": &other, "By Name, matched": &sun,
	} {
		var p catalogm.RadioPlay
		s.Require().Contains(ids, play)
		s.Require().NoError(s.db.First(&p, ids[play]).Error)
		s.Equal(want, p.ArtistID, play)
	}
	out, _ = s.dryRun(options{undoPath: opts.RecordPath})
	s.Contains(out, "are linked to its artist: 3. The undo leaves the links.")
}

func (s *ApplySuite) TestRefusesASourceItCannotTrust() {
	s.propose(s.artist("Sun", nil), "Sun", proposals.TierLink, mbid(1))
	recordPath := s.save(s.saveOptions())

	var out bytes.Buffer
	s.ErrorContains(run(context.Background(), s.db, "production", s.saveOptions(), &out), "not from this database")
	s.ErrorContains(run(context.Background(), s.db, "production", options{undoPath: recordPath}, &out), "not on this database")

	s.verdict = "wrong"
	_, err := s.run(s.saveOptions())
	s.ErrorContains(err, "cannot weigh verdicts")
	s.verdict = ""

	s.report.Download.ExportedAt = s.report.Download.ExportedAt.Add(time.Hour)
	_, err = s.run(s.saveOptions())
	s.ErrorContains(err, "the report was made from the download exported")
}
