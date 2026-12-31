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

	"psychic-homily-backend/cmd/propose-musicbrainz-labels/albumlabels"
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

// albumMBID and labelMBID give well-formed ids with letters in them, so that
// letter case matters.
func albumMBID(n uint) string { return fmt.Sprintf("fedcba00-0000-4000-8000-%012d", n) }
func labelMBID(n uint) string { return fmt.Sprintf("abcdef00-0000-4000-8000-%012d", n) }

const environment = "test"

type ApplySuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	target string

	report albumlabels.Report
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
	s.report = albumlabels.Report{DryRun: true, GeneratedAt: time.Now(), Database: s.target, NewFromYear: 2026, MappingFile: "confirmed.json"}
	s.report.Download.ExportedAt = time.Now()
}

func (s *ApplySuite) TearDownTest() { s.testDB.Cleanup() }

func (s *ApplySuite) exec(sql string, args ...any) {
	s.Require().NoError(s.db.Exec(sql, args...).Error)
}

func (s *ApplySuite) artist(name string) uint {
	a := catalogm.Artist{Name: name, Slug: testutil.Ptr(name)}
	s.Require().NoError(s.db.Create(&a).Error)
	s.exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", strings.ToUpper(albumMBID(a.ID)), a.ID)
	return a.ID
}

// label makes a label that the mapping file of the report names.
func (s *ApplySuite) label(name string) uint {
	l := catalogm.Label{Name: name, Slug: testutil.Ptr(name)}
	s.Require().NoError(s.db.Create(&l).Error)
	theirs := []string{labelMBID(l.ID)}
	s.report.Labels = append(s.report.Labels, albumlabels.Label{OurLabel: albumlabels.OurLabel{LabelID: l.ID, Name: name}, Decision: albumlabels.FromFile, Theirs: theirs})
	s.report.Mapping = append(s.report.Mapping, albumlabels.Mapping{LabelID: l.ID, Name: name, IDs: theirs})
	return l.ID
}

// album makes an album of this week through the service that the API uses. Its
// stored MusicBrainz id is in capitals.
func (s *ApplySuite) album(title string, artist uint) uint {
	r, err := catalog.NewReleaseService(s.db).CreateRelease(&contracts.CreateReleaseRequest{Title: title, ReleaseType: "lp",
		ReleaseDate: testutil.Ptr(time.Now().UTC().AddDate(0, 0, -3).Format(time.DateOnly)), Artists: []contracts.CreateReleaseArtistEntry{{ArtistID: artist, Role: "main"}}})
	s.Require().NoError(err)
	s.exec("UPDATE releases SET musicbrainz_release_group_id = ? WHERE id = ?", strings.ToUpper(albumMBID(r.ID)), r.ID)
	return r.ID
}

// missing makes an entry of a report, as the database is now.
func (s *ApplySuite) missing(album, label uint, position albumlabels.Position, first, ours string) albumlabels.Missing {
	now, err := loadStored(s.db, []change{{ReleaseID: album, LabelID: label}})
	s.Require().NoError(err)
	return albumlabels.Missing{Release: albumlabels.Release{ReleaseID: album, Title: now.releases[album].Title, Artists: []string{"Sun"}, ReleaseGroupID: now.releases[album].MBID, CreditedHere: now.artists[album]},
		Label: albumlabels.OurLabel{LabelID: label, Name: now.names[label]}, Decision: albumlabels.FromFile, Position: position,
		Evidence: albumlabels.Evidence{ReleaseGroupID: now.releases[album].MBID, Labels: []string{labelMBID(label)}, Earliest: first, OnLabelFrom: ours, CatalogNumber: "CAT 1"}}
}

func (s *ApplySuite) propose(album, label uint) *albumlabels.Missing {
	s.report.Proposed = append(s.report.Proposed, s.missing(album, label, albumlabels.First, "2001", "2001"))
	return &s.report.Proposed[len(s.report.Proposed)-1]
}

func (s *ApplySuite) saveOptions(groups ...albumlabels.Group) options {
	s.report.Count()
	s.report.Sample = albumlabels.DrawSample(s.report.Proposed, s.report.NewFromYear)
	raw, err := json.Marshal(s.report)
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), "report.json")
	s.Require().NoError(os.WriteFile(path, raw, 0o600))
	if len(groups) == 0 {
		groups = []albumlabels.Group{albumlabels.EarliestPressing}
	}
	return options{reportPath: path, groups: groups}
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

// albumLabels lists every album label with its catalog number and its sources.
func (s *ApplySuite) albumLabels() []string {
	rows := []string{}
	s.Require().NoError(s.db.Raw(`
SELECT rl.release_id || ' ' || rl.label_id || ' ' || coalesce(rl.catalog_number, '-') || ' ' ||
  coalesce((SELECT string_agg(said.source || coalesce(' by ' || said.asserted_by_user_id, ''), ',' ORDER BY said.source)
            FROM release_label_assertions said WHERE said.release_id = rl.release_id AND said.label_id = rl.label_id), 'nobody')
FROM release_labels rl ORDER BY rl.release_id, rl.label_id`).Scan(&rows).Error)
	return rows
}

func row(album, label uint, rest string) string { return fmt.Sprintf("%d %d %s", album, label, rest) }

const saved = "- musicbrainz"

// rest is every album, label and artist in full, the rosters, and all that would
// reach a person.
func (s *ApplySuite) rest() string {
	var all string
	s.Require().NoError(s.db.Raw(`
SELECT concat((SELECT string_agg(to_jsonb(r)::text, E'\n' ORDER BY r.id) FROM releases r),
  (SELECT string_agg(to_jsonb(l)::text, E'\n' ORDER BY l.id) FROM labels l),
  (SELECT string_agg(to_jsonb(a)::text, E'\n' ORDER BY a.id) FROM artists a),
  (SELECT string_agg(to_jsonb(al)::text, E'\n' ORDER BY al.artist_id, al.label_id) FROM artist_labels al),
  (SELECT string_agg(to_jsonb(b)::text, E'\n' ORDER BY b.release_id, b.artist_id) FROM artist_release_alert_batch b),
  (SELECT count(*) FROM notification_log), (SELECT count(*) FROM audit_logs), (SELECT count(*) FROM revisions))`).Scan(&all).Error)
	return all
}

func (s *ApplySuite) user(email string) uint {
	u := authm.User{Email: testutil.Ptr(email)}
	s.Require().NoError(s.db.Create(&u).Error)
	return u.ID
}

func (s *ApplySuite) TestSavesTheGroupsThatAreNamed() {
	sun := s.artist("Sun")
	warp, moon := s.label("Warp"), s.label("Moon")
	s.exec("INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", sun, moon)
	both, has, unclear, later := s.album("Both", sun), s.album("Has", sun), s.album("Unclear", sun), s.album("Later", sun)
	otherYear, unknown, held := s.album("Other Year", sun), s.album("Unknown", sun), s.album("Held", sun)
	s.Require().NoError(catalog.NewLabelService(s.db).AddReleaseToLabel(moon, has, testutil.Ptr("M1"), false, s.user("editor@example.com")))
	s.propose(both, moon)
	s.propose(both, warp).Year = testutil.Ptr(2026)
	s.propose(has, warp)
	s.report.Unclear = []albumlabels.Missing{s.missing(unclear, warp, albumlabels.Unclear, "2001-05-02", "2001"), s.missing(unknown, warp, albumlabels.Unclear, "2001", "")}
	s.report.Reissues = []albumlabels.Missing{s.missing(later, warp, albumlabels.Later, "2001-05-02", "2001-06"), s.missing(otherYear, warp, albumlabels.Later, "2001", "2002")}
	h := s.missing(held, warp, albumlabels.First, "2001", "2001")
	h.Reasons, h.Why = []albumlabels.Reason{albumlabels.ReleaseExcluded}, []string{"excluded"}
	s.report.Held = []albumlabels.Missing{h}
	before, labelsBefore := s.rest(), s.albumLabels()
	s.exec("DELETE FROM page_refresh_queue")

	out, digest := s.dryRun(s.saveOptions())
	s.True(strings.HasPrefix(digest, "save3-skip0-"), digest)
	s.Contains(out, "earliest_pressing: 3, to save\n  order_unclear_same_year: 1, left out, its flag was not given\n  later_pressing_same_year: 1, left out")

	opts := s.saveOptions(albumlabels.Groups...)
	out, digest = s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save5-skip0-"), digest)
	for _, want := range []string{"To add: 5 album labels, of 2 labels on 4 albums\n", fmt.Sprintf(`release %d "Later" by ["Sun"] (no year): label %d "Warp", later_pressing_same_year`, later, warp),
		fmt.Sprintf(`release %d "Both" by ["Sun"] (2026): label %d "Warp"`, both, warp),
		"or in an unknown one: 2, never saved", "held back: 1, never saved", "Albums from 2026 or later: 1. None goes in the weekly roundup of followed artists.", "Weekly roundup of followed labels: 5 albums go in it. At most 0 followers", "Pages that are refreshed: 4 albums and 2 labels",
		fmt.Sprintf("  %d \"Warp\": 0, then 4\n  %d \"Moon\": 1, then 2\n", warp, moon),
		fmt.Sprintf("descriptions show can change: 1\n  %d \"Has\": has \"Moon\", gets \"Warp\"\n", has),
		fmt.Sprintf("of which those show one: 1\n  %d \"Both\": gets \"Warp, Moon\"\n", both), "DRY RUN: nothing was written."} {
		s.Contains(out, want)
	}
	s.Equal(labelsBefore, s.albumLabels(), "a dry run writes nothing")

	opts = s.confirmed(opts, digest)
	out, err := s.run(opts)
	s.Require().NoError(err)
	s.Contains(out, "LIVE: committed.")
	s.Equal([]string{row(both, warp, saved), row(both, moon, saved), row(has, warp, saved), labelsBefore[0], row(unclear, warp, saved), row(later, warp, saved)}, s.albumLabels())
	s.Equal(before, s.rest())

	var refreshed []string
	s.Require().NoError(s.db.Raw("SELECT entity_type || ' ' || entity_id FROM page_refresh_queue ORDER BY entity_type, entity_id").Scan(&refreshed).Error)
	s.Equal([]string{fmt.Sprintf("label %d", warp), fmt.Sprintf("label %d", moon), fmt.Sprintf("release %d", both), fmt.Sprintf("release %d", has), fmt.Sprintf("release %d", unclear), fmt.Sprintf("release %d", later)}, refreshed)

	raw, err := os.ReadFile(opts.RecordPath)
	s.Require().NoError(err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	s.Require().Len(lines, 2)
	s.JSONEq(`{"applied": true}`, lines[1])
	var r mbtool.Record[change]
	s.Require().NoError(json.Unmarshal([]byte(lines[0]), &r))
	s.Require().Len(r.Changes, 5)
	s.Equal(change{ReleaseID: both, Title: "Both", ReleaseGroupID: albumMBID(both), Year: testutil.Ptr(2026), Artists: []albumlabels.CreditedArtist{{ArtistID: sun, MBID: albumMBID(sun)}}, ArtistNames: []string{"Sun"}, LabelID: warp, Name: "Warp", Theirs: []string{labelMBID(warp)}, Group: albumlabels.EarliestPressing, LabelRoundup: true}, r.Changes[0])

	_, again := s.dryRun(options{reportPath: opts.reportPath, groups: opts.groups})
	s.True(strings.HasPrefix(again, "save0-skip5-"), again)
	_, err = s.run(s.confirmed(options{reportPath: opts.reportPath, groups: opts.groups}, again))
	s.ErrorContains(err, "the plan changes nothing")
	s.Len(s.albumLabels(), 6)
}

// What the site shows: the album's page every label, the label's catalog and the
// filtered list the album. An artist who was added since the report is no reason to
// skip a label.
func (s *ApplySuite) TestTheSiteShowsTheLabels() {
	album := s.album("Split", s.artist("Sun"))
	first, second := s.label("First"), s.label("Second")
	s.propose(album, second)
	s.propose(album, first)
	s.exec(`INSERT INTO artist_releases (artist_id, release_id, role, "position") VALUES (?, ?, 'main', 1)`, s.artist("Moon"), album)
	s.save(s.saveOptions())

	page, err := catalog.NewReleaseService(s.db).GetRelease(album)
	s.Require().NoError(err)
	s.Equal([]contracts.ReleaseLabelResponse{{ID: first, Name: "First", Slug: "First"}, {ID: second, Name: "Second", Slug: "Second"}}, page.Labels)
	for _, id := range []uint{first, second} {
		list, _, err := catalog.NewReleaseService(s.db).ListReleases(contracts.ReleaseListFilters{LabelID: id, Limit: 10})
		s.Require().NoError(err)
		s.Require().Len(list, 1)
		s.NotNil(list[0].LabelName)
		rows, total, err := catalog.NewLabelService(s.db).GetLabelCatalog(id, contracts.LabelCatalogPage{Limit: 10})
		s.Require().NoError(err)
		s.EqualValues(1, total)
		s.Equal(album, rows[0].ID)
	}
}

func (s *ApplySuite) TestSkipsWhatIsNotAsInTheReport() {
	sun := s.artist("Sun")
	albums, wants := []uint{}, []string{}
	add := func(name, want string, edit func(album, label uint)) {
		album, label := s.album(name, sun), s.label("Label "+name)
		s.propose(album, label)
		edit(album, label)
		albums, wants = append(albums, album), append(wants, fmt.Sprintf(`release %d %q by ["Sun"] (no year): label %d "Label %s": %s`, album, name, label, name, want))
	}
	setAlbum := func(column string, value any) func(uint, uint) {
		return func(album, _ uint) { s.exec("UPDATE releases SET "+column+" = ? WHERE id = ?", value, album) }
	}
	add("Gone", "the album no longer exists", func(album, _ uint) { s.exec("DELETE FROM releases WHERE id = ?", album) })
	add("No Label", "the label no longer exists", func(_, label uint) { s.exec("DELETE FROM labels WHERE id = ?", label) })
	add("Renamed", `the album is now named "New"`, setAlbum("title", "New"))
	add("Other Id", fmt.Sprintf("the album now has the MusicBrainz id %q", albumMBID(9999)), setAlbum("musicbrainz_release_group_id", albumMBID(9999)))
	add("No Id", `the album now has the MusicBrainz id ""`, setAlbum("musicbrainz_release_group_id", nil))
	add("Label Renamed", `the label is now named "New"`, func(_, label uint) { s.exec("UPDATE labels SET name = 'New' WHERE id = ?", label) })
	add("Has It", "the album has the label by now", func(album, label uint) {
		s.exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", album, label)
	})
	stranger := s.artist("Stranger")
	add("Other Artist", fmt.Sprintf("the album no longer has artist %d", sun), func(album, _ uint) {
		s.exec("UPDATE artist_releases SET artist_id = ? WHERE release_id = ?", stranger, album)
	})
	star := s.artist("Star")
	add("Artist Without Id", fmt.Sprintf(`artist %d of the album now has the MusicBrainz id ""`, star), func(album, label uint) {
		s.exec("UPDATE artist_releases SET artist_id = ? WHERE release_id = ?", star, album)
		s.report.Proposed[len(s.report.Proposed)-1] = s.missing(album, label, albumlabels.First, "2001", "2001")
		s.exec("UPDATE artists SET musicbrainz_artist_id = NULL WHERE id = ?", star)
	})
	before := s.albumLabels()

	out, digest := s.dryRun(s.saveOptions())
	s.True(strings.HasPrefix(digest, fmt.Sprintf("save0-skip%d-", len(albums))), out)
	for _, want := range wants {
		s.Contains(out, want)
	}
	s.Equal(before, s.albumLabels())
}

func (s *ApplySuite) TestRefusesALabelThatNobodyConfirmed() {
	album, warp := s.album("Split", s.artist("Sun")), s.label("Warp")
	s.propose(album, warp).Decision = albumlabels.OnlyCandidate
	s.report.Labels[0].Decision = albumlabels.OnlyCandidate
	s.report.Mapping, s.report.ToConfirm = nil, s.report.Mapping
	_, err := s.run(s.saveOptions())
	s.ErrorContains(err, `"Warp", was not confirmed: it is "only_candidate"`)
	s.Empty(s.albumLabels())
}

// dated gives an album a day, or a year alone, or neither.
func (s *ApplySuite) dated(album uint, day *string, year *int) {
	s.exec("UPDATE releases SET release_date = ?, release_year = ? WHERE id = ?", day, year, album)
}

func daysAgo(n int) *string {
	return testutil.Ptr(time.Now().UTC().AddDate(0, 0, -n).Format(time.DateOnly))
}

func (s *ApplySuite) roundup() []string {
	rows := []string{}
	s.Require().NoError(s.db.Raw(`SELECT r.title FROM label_release_alert_batch b JOIN releases r ON r.id = b.release_id ORDER BY r.title`).Scan(&rows).Error)
	return rows
}

// labelReader is somebody who has the label roundup on and follows the label.
func (s *ApplySuite) labelReader(label uint) uint {
	reader, on := s.user(fmt.Sprintf("reader-%d@example.com", label)), true
	s.exec(`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at, settings) VALUES (?, 'label', ?, 'follow', now(), '{}')`, reader, label)
	s.Require().NoError(user.NewUserService(s.db).SetAccountAlertDefaults(reader, authm.AccountAlertDefaultsUpdate{LabelRoundup: &on}))
	return reader
}

// inbox flushes the label roundup and gives the titles in the reader's rows.
func (s *ApplySuite) inbox(reader uint) (rows int, titles []string) {
	svc := notification.NewNotificationFilterService(s.db, nil, "test-secret", "http://localhost:3000", "http://localhost:8080")
	svc.FlushLabelDigests(context.Background(), 50, 0, 0)
	entries, err := svc.GetUserNotifications(contracts.ShowViewer{UserID: reader}, 50, 0)
	s.Require().NoError(err)
	for _, e := range entries {
		for _, l := range e.AlertLabels {
			for _, r := range l.Releases {
				titles = append(titles, r.Title)
			}
		}
	}
	return len(entries), titles
}

// Only an album with its day, recent or announced, is news.
func (s *ApplySuite) TestOnlyAlbumsWithARecentDayAreNews() {
	sun, warp := s.artist("Sun"), s.label("Warp")
	reader, thisYear := s.labelReader(warp), time.Now().UTC().Year()
	for _, c := range []struct {
		title string
		day   *string
		year  *int
	}{
		{"Recent", daysAgo(20), nil},
		{"Announced", daysAgo(-40), nil},
		{"Year Alone", nil, &thisYear},
		{"Nothing", nil, nil},
		{"Too Old", daysAgo(200), &thisYear},
		{"Too Far", daysAgo(-500), nil},
		{"Ancient", daysAgo(9000), nil},
	} {
		album := s.album(c.title, sun)
		s.dated(album, c.day, c.year)
		s.propose(album, warp)
	}
	opts := s.saveOptions()
	out, digest := s.dryRun(opts)
	s.Contains(out, "2 albums go in it. At most 1 followers get them")
	s.Equal(2, strings.Count(out, ", in the label roundup\n"))
	s.Empty(s.roundup(), "a dry run writes nothing")

	s.T().Setenv("DISABLE_LABEL_RELEASE_ALERTS", "1")
	out, off := s.dryRun(opts)
	s.NotEqual(digest, off)
	s.Contains(out, "nothing goes in it, since DISABLE_LABEL_RELEASE_ALERTS=1 is set")
	s.T().Setenv("DISABLE_LABEL_RELEASE_ALERTS", "")

	s.save(opts)
	s.Equal([]string{"Announced", "Recent"}, s.roundup())
	rows, titles := s.inbox(reader)
	s.Equal(1, rows)
	s.ElementsMatch([]string{"Announced", "Recent"}, titles)
	s.Len(s.albumLabels(), 7)
}

func (s *ApplySuite) TestABulkSaveOfOldAlbumsReportsNothing() {
	sun, warp := s.artist("Sun"), s.label("Warp")
	reader := s.labelReader(warp)
	for i := range 60 {
		album := s.album(fmt.Sprintf("Old %d", i), sun)
		if i%3 == 0 {
			s.dated(album, nil, testutil.Ptr(time.Now().UTC().Year()-i%2))
		} else {
			s.dated(album, daysAgo(181+i*100), nil)
		}
		s.propose(album, warp)
	}
	opts := s.saveOptions()
	out, _ := s.dryRun(opts)
	s.Contains(out, "0 albums go in it.")
	s.save(opts)
	s.Len(s.albumLabels(), 60)
	s.Empty(s.roundup())
	rows, _ := s.inbox(reader)
	s.Zero(rows)
}

// A label that was news once is not news again, and one that a roundup told of is
// not told twice.
func (s *ApplySuite) TestUndoTakesTheNewsAlong() {
	sun, warp, editor := s.artist("Sun"), s.label("Warp"), s.user("editor@example.com")
	reader, labels := s.labelReader(warp), catalog.NewLabelService(s.db)
	waiting := s.album("Waiting", sun)
	s.propose(waiting, warp)
	opts := s.saveOptions()
	record := s.save(opts)
	s.Equal([]string{"Waiting"}, s.roundup())

	undo := func(record, says string) {
		out, digest := s.dryRun(options{undoPath: record})
		s.Contains(out, says)
		s.NotContains(out, "in the label roundup")
		_, err := s.run(s.confirmed(options{undoPath: record}, digest))
		s.Require().NoError(err)
		s.Empty(s.albumLabels())
	}
	undo(record, "not sent yet, and leave it: 1. In one that was sent, and disappear from it: 0.")
	s.Empty(s.roundup())
	rows, _ := s.inbox(reader)
	s.Zero(rows)

	// Saved and told, then undone: the row names it no longer.
	record = s.save(opts)
	_, titles := s.inbox(reader)
	s.Equal([]string{"Waiting"}, titles)
	undo(record, "not sent yet, and leave it: 0. In one that was sent, and disappear from it: 1.")
	rows, titles = s.inbox(reader)
	s.Equal(1, rows)
	s.Empty(titles)

	out, _ := s.dryRun(opts)
	s.Contains(out, "0 albums go in it.", "it was told before")
	s.Require().NoError(labels.AddReleaseToLabel(warp, waiting, nil, false, editor))
	rows, _ = s.inbox(reader)
	s.Equal(1, rows)
}

// Somebody follows the artist and the label and has a filter on the label, and the
// albums are of this week. Only the label roundup tells of a new label, and only
// those who turned it on.
func (s *ApplySuite) TestWhoIsToldOfANewLabel() {
	sun, moon := s.artist("Sun"), s.artist("Moon")
	warp, other := s.label("Warp"), s.label("Other")
	reader := s.user("reader@example.com")
	album, onRoster := s.album("New", sun), s.album("Of Moon", moon)
	s.exec("INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", moon, warp)
	for entity, id := range map[string]uint{"artist": sun, "label": warp} {
		s.exec(`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at, settings) VALUES (?, ?, ?, 'follow', now(), '{}')`, reader, entity, id)
	}
	for _, id := range []uint{warp, other} {
		s.exec("INSERT INTO notification_filters (user_id, name, label_ids) VALUES (?, ?, ARRAY[?]::bigint[])", reader, fmt.Sprintf("label %d", id), id)
	}
	s.propose(album, warp).Year = testutil.Ptr(2026)
	s.propose(onRoster, warp)
	on := true
	s.Require().NoError(user.NewUserService(s.db).SetAccountAlertDefaults(reader, authm.AccountAlertDefaultsUpdate{LabelRoundup: &on}))
	bystander := s.user("bystander@example.com")
	s.exec(`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at, settings) VALUES (?, 'label', ?, 'follow', now(), '{}')`, bystander, warp)
	told := func() (n int64) {
		svc := notification.NewNotificationFilterService(s.db, nil, "test-secret", "http://localhost:3000", "http://localhost:8080")
		svc.FlushArtistReleaseDigests(context.Background(), 50, 0, 0)
		svc.FlushLabelDigests(context.Background(), 50, 0, 0)
		s.Require().NoError(s.db.Table("notification_log").Where("user_id = ?", reader).Count(&n).Error)
		return n
	}
	s.Zero(told())

	opts := s.saveOptions()
	out, _ := s.dryRun(opts)
	s.Contains(out, "match later shows of more artists: 1 (1 artists)\n")
	s.save(opts)
	s.EqualValues(1, told())
	var kinds []string
	s.Require().NoError(s.db.Raw("SELECT entity_type || ' ' || user_id FROM notification_log").Scan(&kinds).Error)
	s.Equal([]string{fmt.Sprintf("label_digest %d", reader)}, kinds, "not the roundup of followed artists, and not who left this one off")

	// An editor who adds the same label makes no news of it.
	s.Require().NoError(catalog.NewLabelService(s.db).AddReleaseToLabel(warp, album, nil, false, reader))
	s.ElementsMatch([]string{"New", "Of Moon"}, s.roundup())
	s.EqualValues(1, told())
}

func (s *ApplySuite) TestUndoRemovesOnlyWhatIsAsItWasSaved() {
	sun, warp, editor := s.artist("Sun"), s.label("Warp"), s.user("editor@example.com")
	albums := map[string]uint{}
	for _, name := range []string{"Kept", "Number", "By A Person", "No Source", "Removed", "Gone", "Again By Hand"} {
		albums[name] = s.album(name, sun)
		s.propose(albums[name], warp)
	}
	byHand := s.album("By Hand", sun)
	labels := catalog.NewLabelService(s.db)
	s.Require().NoError(labels.AddReleaseToLabel(warp, byHand, nil, false, editor))
	record := s.save(s.saveOptions())

	s.exec("UPDATE release_labels SET catalog_number = 'W1' WHERE release_id = ?", albums["Number"])
	s.Require().NoError(labels.AddReleaseToLabel(warp, albums["By A Person"], nil, false, editor))
	s.exec("DELETE FROM release_label_assertions WHERE release_id = ?", albums["No Source"])
	s.exec("DELETE FROM release_labels WHERE release_id IN ?", []uint{albums["Removed"], albums["Again By Hand"]})
	s.Require().NoError(labels.AddReleaseToLabel(warp, albums["Again By Hand"], nil, false, editor))
	s.exec("DELETE FROM releases WHERE id = ?", albums["Gone"])
	// A new name does not keep ours there.
	s.exec("UPDATE releases SET title = 'Kept Renamed' WHERE id = ?", albums["Kept"])
	before, labelsBefore := s.rest(), s.albumLabels()
	s.exec("DELETE FROM page_refresh_queue")

	out, digest := s.dryRun(options{undoPath: record})
	s.True(strings.HasPrefix(digest, "undo1-skip6-"), out)
	for _, want := range []string{"To remove: 1 album labels", `"Kept Renamed"`, `the album label got the catalog number "W1" since`, "MusicBrainz is not its only source by now; the label and all its sources stay", "Not listed for an undo",
		"the album does not have the label now", "the album no longer exists", fmt.Sprintf("%d \"Warp\": 6, then 5\n", warp)} {
		s.Contains(out, want)
	}
	s.NotContains(out, "NOTE")
	s.Equal(labelsBefore, s.albumLabels(), "a dry run writes nothing")

	opts := s.confirmed(options{undoPath: record}, digest)
	_, err := s.run(opts)
	s.Require().NoError(err)
	person := fmt.Sprintf("editor by %d", editor)
	s.ElementsMatch([]string{row(albums["Number"], warp, "W1 musicbrainz"), row(albums["By A Person"], warp, "- "+person+",musicbrainz"), row(albums["No Source"], warp, "- nobody"),
		row(albums["Again By Hand"], warp, "- "+person), row(byHand, warp, "- "+person)}, s.albumLabels())
	s.Equal(before, s.rest())
	var refreshed int64
	s.Require().NoError(s.db.Table("page_refresh_queue").Where("entity_type = 'release' AND entity_id = ?", albums["Kept"]).Count(&refreshed).Error)
	s.EqualValues(1, refreshed)

	_, err = s.run(options{undoPath: opts.RecordPath})
	s.ErrorContains(err, `it records "undo", not a save`)
}

func (s *ApplySuite) TestConfirmRefusesAPlanThatChanged() {
	sun, warp := s.artist("Sun"), s.label("Warp")
	first, second := s.album("First", sun), s.album("Second", sun)
	s.propose(first, warp)
	s.propose(second, warp)
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	s.exec("UPDATE releases SET title = 'New' WHERE id = ?", second)

	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "the plan is now save1-skip1-")
	s.NoFileExists(opts.RecordPath)
	s.Empty(s.albumLabels())
}

// The count check is what stands between a wrong write and a commit.
func (s *ApplySuite) TestAnIncompleteWriteRollsBackAndItsRecordUndoesNothing() {
	sun, warp := s.artist("Sun"), s.label("Warp")
	first, second := s.album("First", sun), s.album("Second", sun)
	s.propose(first, warp)
	s.propose(second, warp)
	s.exec(fmt.Sprintf(`
CREATE FUNCTION pass_over() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
CREATE TRIGGER pass_over BEFORE INSERT ON release_label_assertions FOR EACH ROW WHEN (NEW.release_id = %d) EXECUTE FUNCTION pass_over()`, second))
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "not applied: writing the album labels: 1 rows changed, the plan has 2")
	s.Empty(s.albumLabels())

	out, digest := s.dryRun(options{undoPath: opts.RecordPath})
	s.Contains(out, "NOTE: the record does not say that this save was committed.")
	s.True(strings.HasPrefix(digest, "undo0-skip2-"), digest)
}

func (s *ApplySuite) TestConfirmGivesUpWhileAnotherWriterIsOpen() {
	sun, warp, moon := s.artist("Sun"), s.label("Warp"), s.label("Moon")
	album, other := s.album("Split", sun), s.album("Other", sun)
	s.exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", other, moon)
	s.propose(album, warp)
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)
	// The site takes a row FOR UPDATE and writes it in a later statement.
	const waited, gaveUp = "canceling statement due to lock timeout", "could not obtain lock on relation"
	for write, want := range map[string]string{
		"SELECT 1 FROM releases WHERE id = ? FOR UPDATE":            waited,
		"UPDATE releases SET title = title WHERE id = ?":            waited,
		"SELECT 1 FROM labels WHERE id <> ? FOR UPDATE":             gaveUp,
		"DELETE FROM release_labels WHERE release_id = ?":           gaveUp,
		"DELETE FROM release_label_assertions WHERE release_id = ?": gaveUp,
		"DELETE FROM artist_releases WHERE release_id = ?":          gaveUp,
		"UPDATE artists SET name = name WHERE id <> ?":              gaveUp,
	} {
		writer := s.db.Begin()
		s.Require().NoError(writer.Error)
		s.Require().NoError(writer.Exec(write, other).Error)
		_, err := s.run(s.confirmed(opts, digest))
		s.NoError(writer.Rollback().Error)
		s.Require().ErrorContains(err, "not applied: another writer, or the database's own cleanup, is at work on the albums, labels or artists; run the same command again: ERROR: "+want, write)
		s.Len(s.albumLabels(), 1)
	}
}

// A request that adds an album to a label writes release_labels first and then looks
// at the album, which waits for the save. The save must not wait for it in turn.
func (s *ApplySuite) TestConfirmLetsARequestThatWaitsForItGoOn() {
	album, warp := s.album("Split", s.artist("Sun")), s.label("Warp")
	other := s.album("Other", s.artist("Moon"))
	s.propose(album, warp)
	opts := s.saveOptions()
	_, digest := s.dryRun(opts)

	first := s.db.Begin()
	s.Require().NoError(first.Error)
	s.Require().NoError(first.Exec("UPDATE releases SET title = title WHERE id = ?", other).Error)
	saved := make(chan error, 1)
	go func() { _, err := s.run(s.confirmed(opts, digest)); saved <- err }()
	waiting := func(n int) func() bool {
		return func() bool {
			var got int
			s.NoError(s.db.Raw("SELECT count(*) FROM pg_locks WHERE NOT granted AND relation = 'releases'::regclass AND database = (SELECT oid FROM pg_database WHERE datname = current_database())").Scan(&got).Error)
			return got == n
		}
	}
	s.Require().Eventually(waiting(1), 4*time.Second, 10*time.Millisecond)
	added := make(chan error, 1)
	go func() {
		added <- s.db.Exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", other, warp).Error
	}()
	s.Require().Eventually(waiting(2), 4*time.Second, 10*time.Millisecond)
	s.Require().NoError(first.Rollback().Error)

	s.ErrorContains(<-saved, "could not obtain lock on relation")
	s.NoError(<-added)
	s.Equal([]string{row(other, warp, "- nobody")}, s.albumLabels())
}

func (s *ApplySuite) TestRefusesAFileFromAnotherDatabase() {
	s.propose(s.album("Split", s.artist("Sun")), s.label("Warp"))
	record := s.save(s.saveOptions())
	raw, err := os.ReadFile(record)
	s.Require().NoError(err)
	quoted, err := json.Marshal(s.target)
	s.Require().NoError(err)
	other := filepath.Join(s.T().TempDir(), "other.jsonl")
	s.Require().NoError(os.WriteFile(other, bytes.Replace(raw, quoted, []byte(`"elsewhere"`), 1), 0o600))
	_, err = s.run(options{undoPath: other})
	s.ErrorContains(err, `the save was made on "elsewhere", not on this database`)

	s.report.Database = "elsewhere"
	_, err = s.run(s.saveOptions())
	s.ErrorContains(err, `the report was made from "elsewhere", not from this database`)
}
