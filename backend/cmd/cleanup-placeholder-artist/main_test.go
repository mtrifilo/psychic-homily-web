package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/testutil"
)

type CleanupSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB

	various, neighbour, tba uint
	episodes                []uint
}

func TestCleanupPlaceholderArtistSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(CleanupSuite))
}

func (s *CleanupSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
}

func (s *CleanupSuite) TearDownSuite() { s.testDB.Cleanup() }

func (s *CleanupSuite) SetupTest() {
	for _, tbl := range []string{
		"audit_logs", "artist_relationships", "radio_artist_affinity", "radio_plays", "radio_episodes",
		"radio_shows", "radio_stations", "artist_labels", "labels", "artist_aliases", "artists",
	} {
		s.Require().NoError(s.db.Exec("DELETE FROM " + tbl).Error)
	}
	s.various = s.artist("Various Artists")
	s.neighbour = s.artist("Neighbour Band")
	s.tba = s.artist("TBA")

	station := &catalogm.RadioStation{Name: "Test FM", Slug: "test-fm", BroadcastType: catalogm.BroadcastTypeInternet}
	s.Require().NoError(s.db.Create(station).Error)
	show := &catalogm.RadioShow{StationID: station.ID, Name: "Show", Slug: "show"}
	s.Require().NoError(s.db.Create(show).Error)
	s.episodes = nil
	for _, date := range []string{"2026-05-01", "2026-05-08"} {
		ep := &catalogm.RadioEpisode{ShowID: show.ID, AirDate: date}
		s.Require().NoError(s.db.Create(ep).Error)
		s.episodes = append(s.episodes, ep.ID)
	}
}

func (s *CleanupSuite) artist(name string) uint {
	a := &catalogm.Artist{Name: name}
	s.Require().NoError(s.db.Create(a).Error)
	return a.ID
}

func (s *CleanupSuite) roster(artistID uint, label, source string) {
	l := &catalogm.Label{Name: label}
	s.Require().NoError(s.db.Where("name = ?", label).FirstOrCreate(l).Error)
	s.Require().NoError(s.db.Create(&catalogm.ArtistLabel{ArtistID: artistID, LabelID: l.ID, Source: source}).Error)
}

func (s *CleanupSuite) play(episode, position int, credit string, artistID uint) uint {
	p := &catalogm.RadioPlay{
		EpisodeID: s.episodes[episode], Position: position, ArtistName: credit,
		ArtistID: &artistID, MatchState: catalogm.RadioPlayMatchStateMatched,
	}
	s.Require().NoError(s.db.Create(p).Error)
	return p.ID
}

func (s *CleanupSuite) audit(action string, playID uint, metadata string) {
	s.Require().NoError(s.db.Exec(
		`INSERT INTO audit_logs (action, entity_type, entity_id, metadata, created_at) VALUES (?, 'radio_play', ?, ?::jsonb, ?)`,
		action, playID, metadata, auditTime).Error)
}

// auditTime is later than every play a test creates, except one it moves past.
var auditTime = time.Now().Add(time.Hour)

func (s *CleanupSuite) linkedTo(playID uint) *uint {
	var p catalogm.RadioPlay
	s.Require().NoError(s.db.First(&p, playID).Error)
	return p.ArtistID
}

func (s *CleanupSuite) count(query string, args ...any) int64 {
	var n int64
	s.Require().NoError(s.db.Raw(query, args...).Scan(&n).Error)
	return n
}

func (s *CleanupSuite) run(opts options) (string, error) {
	var out bytes.Buffer
	if opts.artistID == 0 {
		opts.artistID = s.various
	}
	opts.target = "test"
	err := run(s.db, opts, &out)
	return out.String(), err
}

var digestLine = regexp.MustCompile(`Plan digest: (\S+)`)

func (s *CleanupSuite) dryRun() (out, digest string) {
	out, err := s.run(options{})
	s.Require().NoError(err)
	m := digestLine.FindStringSubmatch(out)
	s.Require().Len(m, 2, out)
	return out, m[1]
}

func (s *CleanupSuite) record() string { return filepath.Join(s.T().TempDir(), "record.jsonl") }

func (s *CleanupSuite) TestDryRunWritesNothing() {
	s.roster(s.various, "Label One", catalogm.ConnectionFactSourceUnknown)
	play := s.play(0, 1, "Various Artists", s.various)

	out, digest := s.dryRun()
	s.True(strings.HasPrefix(digest, "rosters1-plays1-"), digest)
	s.Contains(out, "Label One")
	s.Contains(out, "To remove: 1 roster row(s), 1 play match(es).")
	s.Equal(s.various, *s.linkedTo(play))
	s.Equal(int64(1), s.count("SELECT COUNT(*) FROM artist_labels"))
}

func (s *CleanupSuite) TestConfirmRemovesThePlanAndKeepsHandMadeRows() {
	s.roster(s.various, "Label One", catalogm.ConnectionFactSourceUnknown)
	s.roster(s.various, "Label Two", catalogm.ConnectionFactSourceUnknown)
	s.roster(s.various, "Stated Label", catalogm.ConnectionFactSourceEditor)
	s.roster(s.tba, "Label One", catalogm.ConnectionFactSourceUnknown)

	byName := s.play(0, 1, "various artists", s.various)
	joined := s.play(0, 2, "Preymo & Various Artists", s.various)
	byHand := s.play(0, 3, "Various Artists", s.various)
	bulk := s.play(0, 4, "V/A", s.various)
	afterBulk := s.play(0, 8, "V/A", s.various)
	s.Require().NoError(s.db.Exec("UPDATE radio_plays SET created_at = ? WHERE id = ?", auditTime.Add(time.Minute), afterBulk).Error)
	otherCredit := s.play(0, 5, "Some Compilation Crew", s.various)
	otherAudit := s.play(0, 6, "Various", s.various)
	tbaPlay := s.play(0, 7, "TBA", s.tba)
	id := func(v uint) string { b, _ := json.Marshal(v); return string(b) }
	s.audit("link_radio_play", byHand, `{"artist_id": `+id(s.various)+`}`)
	s.audit("bulk_link_radio_plays", 0, `{"artist_name": "V/A", "artist_id": `+id(s.various)+`}`)
	// An admin act that chose another artist does not make this link theirs.
	s.audit("link_radio_play", otherAudit, `{"artist_id": `+id(s.neighbour)+`}`)

	// Linked by hand to a duplicate that was then merged away.
	merged := s.play(0, 8, "Various", s.various)
	s.audit("link_radio_play", merged, `{"artist_id": 999999}`)
	// Only the release was chosen by hand.
	releaseOnly := s.play(0, 9, "Various", s.various)
	s.audit("link_radio_play", releaseOnly, `{"artist_id": null}`)

	out, digest := s.dryRun()
	s.Contains(out, "Play matches kept: an admin linked them by hand: 2")
	s.Contains(out, "Play matches kept: an admin linked them to an artist that no longer exists: 1")
	s.Contains(out, "Play matches kept: neither the credit nor its MusicBrainz id explains them: 1")
	s.Contains(out, "Stated Label  source=editor")

	record := s.record()
	_, err := s.run(options{confirm: true, expectPlan: digest, recordPath: record})
	s.Require().NoError(err)

	s.NotNil(s.linkedTo(merged))
	for _, removed := range []uint{byName, joined, otherAudit, afterBulk, releaseOnly} {
		s.Nil(s.linkedTo(removed))
	}
	for _, kept := range []uint{byHand, bulk, otherCredit} {
		s.Require().NotNil(s.linkedTo(kept))
		s.Equal(s.various, *s.linkedTo(kept))
	}
	s.Equal(int64(5), s.count("SELECT COUNT(*) FROM radio_plays WHERE match_state = 'unmatched'"))
	s.Zero(s.count("SELECT COUNT(*) FROM artist_labels WHERE artist_id = ?", s.various))
	s.Equal(s.tba, *s.linkedTo(tbaPlay))
	s.Equal(int64(1), s.count("SELECT COUNT(*) FROM artist_labels WHERE artist_id = ?", s.tba))
	s.Equal(int64(3), s.count("SELECT COUNT(*) FROM artists"))

	raw, err := os.ReadFile(record)
	s.Require().NoError(err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	s.Require().Len(lines, 2)
	s.JSONEq(`{"applied": true}`, lines[1])
	var doc struct {
		Labels []rosterRow `json:"removed_artist_labels"`
		Plays  []playRow   `json:"unlinked_radio_plays"`
	}
	s.Require().NoError(json.Unmarshal([]byte(lines[0]), &doc))
	s.Len(doc.Labels, 3)
	s.Len(doc.Plays, 5)

	_, again := s.dryRun()
	s.True(strings.HasPrefix(again, "rosters0-plays0-"), again)
}

func (s *CleanupSuite) TestConfirmRefusesAPlanThatChanged() {
	first := s.play(0, 1, "Various Artists", s.various)
	_, digest := s.dryRun()
	second := s.play(0, 2, "Various Artists", s.various)

	record := s.record()
	_, err := s.run(options{confirm: true, expectPlan: digest, recordPath: record})
	s.Require().ErrorContains(err, "the plan is now rosters0-plays2-")
	s.NoFileExists(record)
	s.NotNil(s.linkedTo(first))
	s.NotNil(s.linkedTo(second))
}

func (s *CleanupSuite) TestConfirmKeepsAnExistingRecordFile() {
	play := s.play(0, 1, "Various Artists", s.various)
	_, digest := s.dryRun()
	record := s.record()
	s.Require().NoError(os.WriteFile(record, []byte("earlier run"), 0o600))

	_, err := s.run(options{confirm: true, expectPlan: digest, recordPath: record})
	s.Require().ErrorContains(err, "not applied")
	s.NotNil(s.linkedTo(play))
	raw, err := os.ReadFile(record)
	s.Require().NoError(err)
	s.Equal("earlier run", string(raw))
}

// A commit that fails is not reported as a run that wrote nothing.
func (s *CleanupSuite) TestConfirmReportsAFailedCommitAsUnknown() {
	s.play(0, 1, "Various Artists", s.various)
	_, digest := s.dryRun()
	s.Require().NoError(s.db.Exec(`
CREATE FUNCTION refuse_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$;
CREATE CONSTRAINT TRIGGER refuse_commit AFTER UPDATE ON radio_plays DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION refuse_commit()`).Error)
	defer func() { s.Require().NoError(s.db.Exec("DROP FUNCTION refuse_commit() CASCADE").Error) }()

	record := s.record()
	_, err := s.run(options{confirm: true, expectPlan: digest, recordPath: record})
	s.Require().ErrorContains(err, "may or may not have been applied")
	raw, readErr := os.ReadFile(record)
	s.Require().NoError(readErr)
	s.NotContains(string(raw), "applied")
}

func (s *CleanupSuite) TestDatabaseIdentityIsReportedByTheServer() {
	identity, err := databaseIdentity(s.db)
	s.Require().NoError(err)
	s.Regexp(`^oid \d+, cluster \d+$`, identity)
}

// The count check is what stands between a wrong plan and a commit.
func (s *CleanupSuite) TestApplyPlanFailsWhenARowIsGone() {
	play := s.play(0, 1, "Various Artists", s.various)
	plan, err := loadPlan(s.db, s.various, false)
	s.Require().NoError(err)
	plan.Plays = append(plan.Plays, playRow{PlayID: play + 1000})
	err = s.db.Transaction(func(tx *gorm.DB) error { return applyPlan(tx, plan) })
	s.Require().ErrorContains(err, "1 changed, the plan has 2")
	s.NotNil(s.linkedTo(play))
}

func (s *CleanupSuite) TestRefusesEveryOtherArtist() {
	for _, id := range []uint{s.tba, s.neighbour, s.artist("TBD"), s.artist("Untitled"), s.artist("Various"), 999999} {
		_, err := s.run(options{artistID: id})
		s.Require().ErrorIs(err, errNotWritable)
		_, err = s.run(options{artistID: id, confirm: true, expectPlan: "x", recordPath: s.record()})
		s.Require().ErrorIs(err, errNotWritable)
	}
}

func (s *CleanupSuite) TestListsOtherPlaceholderArtists() {
	s.play(0, 1, "TBA", s.tba)
	out, _ := s.dryRun()
	_, others, found := strings.Cut(out, "never written: 1\n")
	s.Require().True(found, out)
	s.Contains(others, `"TBA"`)
	s.Contains(others, "plays=1")
	s.NotContains(others, "Neighbour")
}

// After the cleanup, the scheduled derivations and the rematch leave the artist
// with no computed link and no play.
func (s *CleanupSuite) TestDerivedLinksGoAndPlaysStayUnlinked() {
	mbid := "89ad4ac3-39f7-470e-963a-56509c546377"
	s.Require().NoError(s.db.Exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", mbid, s.various).Error)
	for i := range s.episodes {
		s.play(i, 1, "Various Artists", s.various)
		byID := s.play(i, 3, "V.A.", s.various)
		s.Require().NoError(s.db.Exec("UPDATE radio_plays SET musicbrainz_artist_id = ? WHERE id = ?", mbid, byID).Error)
		s.play(i, 2, "Neighbour Band", s.neighbour)
	}
	s.roster(s.various, "Label One", catalogm.ConnectionFactSourceUnknown)
	s.roster(s.neighbour, "Label One", catalogm.ConnectionFactSourceUnknown)
	radio := catalog.NewRadioService(s.db)
	relationships := catalog.NewArtistRelationshipService(s.db)
	derive := func() {
		_, err := relationships.DeriveSharedLabels(1)
		s.Require().NoError(err)
		s.Require().NoError(radio.ComputeAffinity())
		_, err = radio.SyncAffinityToRelationships()
		s.Require().NoError(err)
	}
	links := func() int64 {
		return s.count("SELECT COUNT(*) FROM artist_relationships WHERE ? IN (source_artist_id, target_artist_id)", s.various)
	}
	derive()
	s.Require().Equal(int64(2), links(), "one shared-label and one radio link before the cleanup")

	_, digest := s.dryRun()
	_, err := s.run(options{confirm: true, expectPlan: digest, recordPath: s.record()})
	s.Require().NoError(err)
	_, err = catalog.NewRadioMatchingEngine(s.db).BulkLinkUnmatchedArtistPlays(context.Background())
	s.Require().NoError(err)
	derive()

	s.Zero(links())
	s.Zero(s.count("SELECT COUNT(*) FROM radio_plays WHERE artist_id = ?", s.various))
}

func TestOptionsValidate(t *testing.T) {
	for name, opts := range map[string]options{
		"no artist":             {},
		"confirm alone":         {artistID: 1, confirm: true},
		"confirm, no record":    {artistID: 1, confirm: true, expectPlan: "x"},
		"confirm, no plan":      {artistID: 1, confirm: true, recordPath: "x"},
		"dry run with a plan":   {artistID: 1, expectPlan: "x"},
		"dry run with a record": {artistID: 1, recordPath: "x"},
	} {
		if opts.validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := (options{artistID: 1, confirm: true, expectPlan: "x", recordPath: "y"}).validate(); err != nil {
		t.Error(err)
	}
}

func TestDatabaseAddress(t *testing.T) {
	for dsn, want := range map[string]string{
		"postgres://u:s3cret@db.example:5433/ph?sslmode=disable":     "db.example:5433/ph",
		"host=db.example port=5433 user=u password=s3cret dbname=ph": "db.example:5433/ph",
		"postgres://u:s3cret@shown.example/ph?host=real.example":     "real.example:5432/ph",
	} {
		if got, err := databaseAddress(dsn); err != nil || got != want {
			t.Errorf("got %q, %v; want %q", got, err, want)
		}
	}
	if _, err := databaseAddress("postgres://u:s3cret@bad host/ph"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("want a refusal that does not quote the string, got %v", err)
	}
}

func TestLoadNamedEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://shell/db")
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for name, path := range map[string]string{
		"missing flag": "", "missing file": filepath.Join(dir, "none"), "no url": write("no-url", "ENVIRONMENT=test\n"),
	} {
		if loadNamedEnv(path) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := loadNamedEnv(write("bad", "s3cret value without equals\n")); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("a parse failure must not quote the file: %v", err)
	}
	if err := loadNamedEnv(write("good", "DATABASE_URL=postgres://file/db\n")); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("DATABASE_URL"); got != "postgres://file/db" {
		t.Errorf("the named file must win, got %s", got)
	}
}
