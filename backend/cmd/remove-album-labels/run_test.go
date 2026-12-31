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

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/services/notification"
	"psychic-homily-backend/internal/services/user"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

const environment = "test"

type RemoveSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	labels *catalog.LabelService
	sun    uint
	list   []albumLabel
}

func TestRemoveSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(RemoveSuite))
}

func (s *RemoveSuite) SetupTest() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	s.labels = catalog.NewLabelService(s.db)
	sun := catalogm.Artist{Name: "Sun", Slug: testutil.Ptr("sun")}
	s.Require().NoError(s.db.Create(&sun).Error)
	s.sun, s.list = sun.ID, nil
}

func (s *RemoveSuite) TearDownTest() { s.testDB.Cleanup() }

func (s *RemoveSuite) exec(sql string, args ...any) {
	s.Require().NoError(s.db.Exec(sql, args...).Error)
}

func (s *RemoveSuite) label(name string) uint {
	l := catalogm.Label{Name: name, Slug: testutil.Ptr(strings.ToLower(name))}
	s.Require().NoError(s.db.Create(&l).Error)
	return l.ID
}

// album makes an album of this week, which a roundup would announce.
func (s *RemoveSuite) album(title string) uint {
	r, err := catalog.NewReleaseService(s.db).CreateRelease(&contracts.CreateReleaseRequest{Title: title, ReleaseType: "lp",
		ReleaseDate: testutil.Ptr(time.Now().UTC().AddDate(0, 0, -3).Format(time.DateOnly)), Artists: []contracts.CreateReleaseArtistEntry{{ArtistID: s.sun, Role: "main"}}})
	s.Require().NoError(err)
	return r.ID
}

// link puts an album on a label as the migration that began to keep sources left it.
func (s *RemoveSuite) link(album, label uint, number *string) {
	s.exec("INSERT INTO release_labels (release_id, label_id, catalog_number) VALUES (?, ?, ?)", album, label, number)
	s.exec("INSERT INTO release_label_assertions (release_id, label_id, source, created_at) VALUES (?, ?, 'unknown', NULL)", album, label)
}

// wrong makes an album with a label, and puts that on the list as it is now.
func (s *RemoveSuite) wrong(title string, label uint) uint {
	album := s.album(title)
	s.link(album, label, nil)
	s.review(album, label)
	return album
}

func (s *RemoveSuite) review(album, label uint) {
	now, err := loadStored(s.db, []albumLabel{{ReleaseID: album, LabelID: label}})
	s.Require().NoError(err)
	s.list = append(s.list, albumLabel{ReleaseID: album, Slug: now.releases[album].Slug, Title: now.releases[album].Title, LabelID: label, Label: now.names[label]})
}

func (s *RemoveSuite) listOptions() options {
	raw, err := json.Marshal(s.list)
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), "list.json")
	s.Require().NoError(os.WriteFile(path, raw, 0o600))
	return options{listPath: path}
}

func (s *RemoveSuite) run(opts options) (string, error) {
	var out bytes.Buffer
	err := run(context.Background(), s.db, environment, opts, &out)
	return out.String(), err
}

var digestLine = regexp.MustCompile(`Plan digest: (\S+)`)

func (s *RemoveSuite) dryRun(opts options) (out, digest string) {
	out, err := s.run(opts)
	s.Require().NoError(err)
	m := digestLine.FindStringSubmatch(out)
	s.Require().Len(m, 2, out)
	return out, m[1]
}

func (s *RemoveSuite) confirmed(opts options, digest string) options {
	opts.Confirm, opts.ExpectPlan, opts.RecordPath = true, digest, filepath.Join(s.T().TempDir(), "record.jsonl")
	return opts
}

// apply does a dry run and the confirmed run, and returns the record.
func (s *RemoveSuite) apply(opts options) string {
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	out, err := s.run(opts)
	s.Require().NoError(err)
	s.Contains(out, "LIVE: committed.")
	return opts.RecordPath
}

// albumLabels is every album label and every source in full.
func (s *RemoveSuite) albumLabels() []string {
	rows := []string{}
	s.Require().NoError(s.db.Raw(`SELECT to_jsonb(rl)::text FROM release_labels rl UNION ALL SELECT to_jsonb(a)::text FROM release_label_assertions a ORDER BY 1`).Scan(&rows).Error)
	return rows
}

// rest is all that a removal must leave alone: every album, label, artist, roster row
// and tag in full, and all that would reach a person.
func (s *RemoveSuite) rest() string {
	var all string
	s.Require().NoError(s.db.Raw(`
SELECT concat((SELECT string_agg(to_jsonb(r)::text, E'\n' ORDER BY r.id) FROM releases r),
  (SELECT string_agg(to_jsonb(l)::text, E'\n' ORDER BY l.id) FROM labels l),
  (SELECT string_agg(to_jsonb(a)::text, E'\n' ORDER BY a.id) FROM artists a),
  (SELECT string_agg(to_jsonb(al)::text, E'\n' ORDER BY al.artist_id, al.label_id) FROM artist_labels al),
  (SELECT string_agg(to_jsonb(ar)::text, E'\n' ORDER BY ar.release_id, ar.artist_id) FROM artist_releases ar),
  (SELECT string_agg(to_jsonb(t)::text, E'\n' ORDER BY t.id) FROM tags t),
  (SELECT string_agg(to_jsonb(et)::text, E'\n' ORDER BY et.id) FROM entity_tags et),
  (SELECT string_agg(to_jsonb(b)::text, E'\n' ORDER BY b.release_id, b.artist_id) FROM artist_release_alert_batch b),
  (SELECT string_agg(to_jsonb(b)::text, E'\n' ORDER BY b.release_id, b.label_id) FROM label_release_alert_batch b),
  (SELECT count(*) FROM notification_log), (SELECT count(*) FROM audit_logs), (SELECT count(*) FROM revisions))`).Scan(&all).Error)
	return all
}

func (s *RemoveSuite) user(email string) uint {
	u := authm.User{Email: testutil.Ptr(email)}
	s.Require().NoError(s.db.Create(&u).Error)
	return u.ID
}

func (s *RemoveSuite) refreshed() []string {
	var pages []string
	s.Require().NoError(s.db.Raw("SELECT entity_type || ' ' || entity_id FROM page_refresh_queue ORDER BY entity_type, entity_id").Scan(&pages).Error)
	return pages
}

func (s *RemoveSuite) TestRemovesExactlyTheListAndUndoRestoresIt() {
	dais, warp := s.label("Dais"), s.label("Warp")
	s.exec("INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", s.sun, dais)
	numbered, both, alone := s.album("Numbered"), s.album("Both"), s.wrong("Alone", dais)
	s.link(numbered, dais, testutil.Ptr("DAIS 1"))
	s.review(numbered, dais)
	s.link(both, dais, nil)
	s.link(both, warp, testutil.Ptr("W1"))
	s.review(both, dais)
	unlisted := s.album("Unlisted")
	s.link(unlisted, dais, nil)
	s.exec("INSERT INTO tags (name, slug, category) VALUES ('noise', 'noise', 'genre')")
	s.exec("INSERT INTO entity_tags (tag_id, entity_type, entity_id, added_by_user_id) SELECT id, 'release', ?, ? FROM tags", alone, s.user("tagger@example.com"))
	before, rest := s.albumLabels(), s.rest()
	s.exec("DELETE FROM page_refresh_queue")

	opts := s.listOptions()
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "removal3-skip0-"), digest)
	for _, want := range []string{"To remove: 3 album labels, on 3 albums. Skipped: 0\n", fmt.Sprintf("  label %d \"Dais\": 3 to remove, 0 skipped\n", dais),
		fmt.Sprintf(`release %d "Numbered" ("numbered"): label %d "Dais", catalog number "DAIS 1"`, numbered, dais),
		"Pages that are refreshed: 3 albums and 1 labels", fmt.Sprintf("  %d \"Dais\": 4, then 1\n", dais),
		"Albums without any other label: 2\n", fmt.Sprintf("Albums with other labels, which stay: 1\n  %d \"Both\": \"Warp\"\n", both), "DRY RUN: nothing was written."} {
		s.Contains(out, want)
	}
	s.Equal(before, s.albumLabels(), "a dry run writes nothing")

	record := s.apply(opts)
	var left []pair
	s.Require().NoError(s.db.Raw("SELECT release_id, label_id FROM release_labels ORDER BY 1, 2").Scan(&left).Error)
	s.ElementsMatch([]pair{{both, warp}, {unlisted, dais}}, left)
	s.Len(s.albumLabels(), 4, "the sources went along")
	s.Equal(rest, s.rest())
	s.ElementsMatch([]string{fmt.Sprintf("label %d", dais), fmt.Sprintf("release %d", numbered), fmt.Sprintf("release %d", both), fmt.Sprintf("release %d", alone)}, s.refreshed())

	out, again := s.dryRun(opts)
	s.True(strings.HasPrefix(again, "removal0-skip3-"), again)
	s.Contains(out, "the album does not have the label now")

	// A new name does not keep a label off its album.
	s.exec("UPDATE releases SET title = 'Alone Renamed' WHERE id = ?", alone)
	rest = s.rest()
	s.exec("DELETE FROM page_refresh_queue")
	out, digest = s.dryRun(options{undoPath: record})
	s.True(strings.HasPrefix(digest, "undo3-skip0-"), digest)
	s.Contains(out, "To put back: 3 album labels")
	s.Contains(out, `"Alone Renamed"`)
	s.Contains(out, fmt.Sprintf("  %d \"Dais\": 1, then 4\n", dais))
	s.NotContains(out, "NOTE")
	undone := s.apply(options{undoPath: record})
	s.Equal(before, s.albumLabels())
	s.Equal(rest, s.rest())
	s.Len(s.refreshed(), 4)

	_, err := s.run(options{undoPath: undone})
	s.ErrorContains(err, `it records "undo", not a save`)
	// What an undo put back can be removed again.
	s.list = s.list[1:]
	_, digest = s.dryRun(s.listOptions())
	s.True(strings.HasPrefix(digest, "removal2-skip0-"), digest)
}

func (s *RemoveSuite) TestSkipsWhatIsNotAsItWasReviewed() {
	editor := s.user("editor@example.com")
	wants := []string{}
	add := func(name, want string, edit func(album, label uint)) {
		label := s.label("Label " + name)
		album := s.wrong(name, label)
		edit(album, label)
		wants = append(wants, fmt.Sprintf(`label %d "Label %s": %s`, label, name, want))
	}
	set := func(sql string) func(uint, uint) { return func(album, _ uint) { s.exec(sql, album) } }
	remove := func(album, label uint) {
		s.exec("DELETE FROM release_labels WHERE release_id = ? AND label_id = ?", album, label)
	}
	add("Gone", "the album no longer exists", set("DELETE FROM releases WHERE id = ?"))
	add("No Label", "the label no longer exists", func(_, label uint) { s.exec("DELETE FROM labels WHERE id = ?", label) })
	add("Off", "the album does not have the label now", remove)
	add("Renamed", `the album is now named "New"`, set("UPDATE releases SET title = 'New' WHERE id = ?"))
	add("Moved", `the album now has the address "moved-2"`, set("UPDATE releases SET slug = 'moved-2' WHERE id = ?"))
	add("Label Renamed", `the label is now named "New"`, func(_, label uint) { s.exec("UPDATE labels SET name = 'New' WHERE id = ?", label) })
	const since = "it was added again or confirmed since sources are kept: its sources are "
	add("Again", since+`"editor"`, func(album, label uint) {
		remove(album, label)
		s.Require().NoError(s.labels.AddReleaseToLabel(label, album, nil, false, editor))
	})
	add("Confirmed", since+`"editor, unknown"`, func(album, label uint) {
		s.Require().NoError(s.labels.AddReleaseToLabel(label, album, nil, false, editor))
	})
	add("Without Source", since+`""`, set("DELETE FROM release_label_assertions WHERE release_id = ?"))
	add("Unknown With A Time", since+`"unknown"`, set("UPDATE release_label_assertions SET created_at = now() WHERE release_id = ?"))
	before := s.albumLabels()

	out, digest := s.dryRun(s.listOptions())
	s.True(strings.HasPrefix(digest, fmt.Sprintf("removal0-skip%d-", len(wants))), out)
	for _, want := range wants {
		s.Contains(out, want)
	}
	s.Equal(before, s.albumLabels())
	opts := s.confirmed(s.listOptions(), digest)
	_, err := s.run(opts)
	s.ErrorContains(err, "the plan changes nothing")
	s.NoFileExists(opts.RecordPath)
}

func (s *RemoveSuite) TestUndoSkipsWhatCannotComeBack() {
	dais, gone := s.label("Dais"), s.label("Gone Label")
	back, again, deleted := s.wrong("Back", dais), s.wrong("Again", dais), s.wrong("Deleted", dais)
	s.wrong("Other", gone)
	record := s.apply(s.listOptions())
	s.Require().NoError(s.labels.AddReleaseToLabel(dais, again, testutil.Ptr("D2"), false, s.user("editor@example.com")))
	s.exec("DELETE FROM releases WHERE id = ?", deleted)
	s.exec("DELETE FROM labels WHERE id = ?", gone)
	byHand := s.albumLabels()

	out, digest := s.dryRun(options{undoPath: record})
	s.True(strings.HasPrefix(digest, "undo1-skip3-"), out)
	for _, want := range []string{"the album has the label again", "the album no longer exists", "the label no longer exists"} {
		s.Equal(1, strings.Count(out, want), want)
	}
	s.apply(options{undoPath: record})
	after := s.albumLabels()
	s.Len(after, len(byHand)+2)
	s.Subset(after, byHand, "the one that a person added stays as it is")
	s.Contains(strings.Join(after, "\n"), fmt.Sprintf(`"release_id": %d`, back))
}

// The reader follows the label and has the roundup on, and the album is of this week.
func (s *RemoveSuite) TestNobodyIsToldOfALabelThatComesBack() {
	dais, reader := s.label("Dais"), s.user("reader@example.com")
	s.exec(`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at, settings) VALUES (?, 'label', ?, 'follow', now(), '{}')`, reader, dais)
	on := true
	s.Require().NoError(user.NewUserService(s.db).SetAccountAlertDefaults(reader, authm.AccountAlertDefaultsUpdate{LabelRoundup: &on}))
	album := s.wrong("New", dais)
	told := func() (n int64) {
		notification.NewNotificationFilterService(s.db, nil, "test-secret", "http://localhost:3000", "http://localhost:8080").FlushLabelDigests(context.Background(), 50, 0, 0)
		s.Require().NoError(s.db.Table("notification_log").Where("user_id = ?", reader).Count(&n).Error)
		return n
	}
	s.apply(options{undoPath: s.apply(s.listOptions())})
	s.Zero(told())
	// The label is there, so adding it again is no news either.
	s.Require().NoError(s.labels.AddReleaseToLabel(dais, album, nil, false, reader))
	s.Zero(told())
	// The same reader is told of a new label, so the zero is not that of a roundup
	// that never sends.
	s.Require().NoError(s.labels.AddReleaseToLabel(dais, s.album("Newer"), nil, false, reader))
	s.EqualValues(1, told())
}

// A filter keeps matching an artist that is on the roster or has another album on the
// label.
func (s *RemoveSuite) TestCountsTheFiltersThatStopMatching() {
	dais, kept := s.label("Dais"), s.label("Kept")
	reader := s.user("reader@example.com")
	for _, id := range []uint{dais, kept} {
		s.exec("INSERT INTO notification_filters (user_id, name, label_ids) VALUES (?, ?, ARRAY[?]::bigint[])", reader, fmt.Sprintf("label %d", id), id)
	}
	s.wrong("First", dais)
	s.wrong("Second", dais)
	s.wrong("Third", kept)
	s.link(s.album("Fourth"), kept, nil)
	opts := s.listOptions()
	out, _ := s.dryRun(opts)
	s.Contains(out, "that no longer match later shows of artists they match through these album labels alone: 1 (1 artists)\n")
	record := s.apply(opts)
	out, _ = s.dryRun(options{undoPath: record})
	s.Contains(out, "that match again later shows of artists they match through these album labels alone: 1 (1 artists)\n")

	s.apply(options{undoPath: record})
	s.exec("INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", s.sun, dais)
	out, _ = s.dryRun(opts)
	s.Contains(out, "through these album labels alone: 0 (0 artists)\n")
}

// A column that no removed row used can go without making the record useless.
func (s *RemoveSuite) TestUndoAfterAColumnIsGone() {
	dais := s.label("Dais")
	s.wrong("Split", dais)
	unused := s.apply(s.listOptions())
	numbered := s.album("Numbered")
	s.link(numbered, dais, testutil.Ptr("DAIS 1"))
	s.list = nil
	s.review(numbered, dais)
	used := s.apply(s.listOptions())
	s.exec("ALTER TABLE release_labels DROP COLUMN catalog_number")

	s.apply(options{undoPath: unused})
	s.Len(s.albumLabels(), 2)
	_, digest := s.dryRun(options{undoPath: used})
	_, err := s.run(s.confirmed(options{undoPath: used}, digest))
	s.ErrorContains(err, `release_labels has no column "catalog_number" any more, and the record has values for it`)
	s.Len(s.albumLabels(), 2)
}

func (s *RemoveSuite) TestConfirmRefusesAPlanThatChanged() {
	dais := s.label("Dais")
	s.wrong("First", dais)
	second := s.wrong("Second", dais)
	opts := s.listOptions()
	_, digest := s.dryRun(opts)
	s.exec("UPDATE releases SET title = 'New' WHERE id = ?", second)
	before := s.albumLabels()

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "the plan is now removal1-skip1-")
	s.NoFileExists(opts.RecordPath)
	s.Equal(before, s.albumLabels())
}

// The count check is what stands between a wrong write and a commit.
func (s *RemoveSuite) TestAnIncompleteWriteRollsBackAndItsRecordUndoesNothing() {
	dais := s.label("Dais")
	s.wrong("First", dais)
	second := s.wrong("Second", dais)
	s.exec(fmt.Sprintf(`
CREATE FUNCTION pass_over() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
CREATE TRIGGER pass_over BEFORE DELETE ON release_labels FOR EACH ROW WHEN (OLD.release_id = %d) EXECUTE FUNCTION pass_over()`, second))
	before := s.albumLabels()
	opts := s.listOptions()
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorIs(err, mbtool.ErrChanged)
	s.ErrorContains(err, "not applied: removing the album labels: 1 rows changed, the plan has 2")
	s.Equal(before, s.albumLabels())

	out, digest := s.dryRun(options{undoPath: opts.RecordPath})
	s.Contains(out, "NOTE: the record does not say that this removal was committed.")
	s.True(strings.HasPrefix(digest, "undo0-skip2-"), digest)
}

func (s *RemoveSuite) TestConfirmGivesUpWhileAnotherWriterIsOpen() {
	album := s.wrong("Split", s.label("Dais"))
	opts := s.listOptions()
	_, digest := s.dryRun(opts)
	before := s.albumLabels()
	for write, want := range map[string]string{
		"SELECT 1 FROM releases WHERE id = ? FOR UPDATE":  "canceling statement due to lock timeout",
		"DELETE FROM release_labels WHERE release_id = ?": "could not obtain lock on relation",
	} {
		writer := s.db.Begin()
		s.Require().NoError(writer.Error)
		s.Require().NoError(writer.Exec(write, album).Error)
		_, err := s.run(s.confirmed(opts, digest))
		s.NoError(writer.Rollback().Error)
		s.ErrorContains(err, want, write)
		s.Equal(before, s.albumLabels())
	}
}

func (s *RemoveSuite) TestRefusesARecordFromAnotherDatabase() {
	s.wrong("Split", s.label("Dais"))
	raw, err := os.ReadFile(s.apply(s.listOptions()))
	s.Require().NoError(err)
	target, err := mbtool.Target(s.db, environment)
	s.Require().NoError(err)
	quoted, err := json.Marshal(target)
	s.Require().NoError(err)
	other := filepath.Join(s.T().TempDir(), "other.jsonl")
	s.Require().NoError(os.WriteFile(other, bytes.Replace(raw, quoted, []byte(`"elsewhere"`), 1), 0o600))
	_, err = s.run(options{undoPath: other})
	s.ErrorContains(err, `the removal was made on "elsewhere", not on this database`)
}
