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

	"psychic-homily-backend/cmd/propose-musicbrainz-albums/albums"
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

func groupID(n int) string  { return fmt.Sprintf("70000000-0000-4000-8000-%012d", n) }
func artistID(n int) string { return fmt.Sprintf("a0000000-0000-4000-8000-%012d", n) }

const environment = "test"

type ApplySuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	report albums.Report
	// excluded are the entries of the exclusion file.
	excluded []mbtool.Exclusion
	groups   int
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
	target, err := mbtool.Target(s.db, environment)
	s.Require().NoError(err)
	s.report = albums.Report{DryRun: true, GeneratedAt: time.Now().UTC(), Database: target, NewFromYear: time.Now().UTC().Year() - 1, Proposed: []albums.Album{}}
	s.report.Download.ExportedAt = time.Now().UTC()
	s.excluded = []mbtool.Exclusion{{ArtistID: 999999, Field: mbtool.WholeArtist, Reason: "gone"}}
	s.groups = 0
}

func (s *ApplySuite) TearDownTest() { s.testDB.Cleanup() }

func (s *ApplySuite) artist(name string, n int) *mbtool.OurArtist {
	a := catalogm.Artist{Name: name, Slug: testutil.Ptr(strings.ToLower(strings.ReplaceAll(name, " ", "-")) + fmt.Sprint(n))}
	if n > 0 {
		a.MusicBrainzArtistID = testutil.Ptr(artistID(n))
	}
	s.Require().NoError(s.db.Create(&a).Error)
	return &mbtool.OurArtist{ArtistID: a.ID, Name: name, Slug: *a.Slug, MBID: artistID(n)}
}

func (s *ApplySuite) label(name string) *albums.OurLabel {
	l := catalogm.Label{Name: name, Slug: testutil.Ptr(name)}
	s.Require().NoError(s.db.Create(&l).Error)
	return &albums.OurLabel{LabelID: l.ID, Name: name}
}

func (s *ApplySuite) follower(of ...*mbtool.OurArtist) uint {
	email := fmt.Sprintf("fan-%d@example.com", time.Now().UnixNano())
	u := authm.User{Email: &email, IsActive: true, EmailVerified: true}
	s.Require().NoError(s.db.Create(&u).Error)
	for _, a := range of {
		s.Require().NoError(s.db.Exec("INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action) VALUES (?, 'artist', ?, 'follow')", u.ID, a.ArtistID).Error)
	}
	return u.ID
}

// soon is a day that is new in any test run, and thisYear is new too, as a year.
func soon() string { return time.Now().UTC().AddDate(0, 0, 20).Format(time.DateOnly) }

func thisYear() string { return time.Now().UTC().Format("2006") }

func dateOf(value string) albums.Date {
	precision := map[int]string{0: "none", 4: "year", 7: "month", 10: "full"}[len(value)]
	d := albums.Date{Value: value, Precision: precision}
	if value != "" {
		var year int
		_, _ = fmt.Sscanf(value, "%4d", &year)
		d.ReleaseYear = &year
	}
	if precision == "full" {
		d.ReleaseDate = &value
	}
	return d
}

// propose adds an LP to the report and gives its MusicBrainz id.
func (s *ApplySuite) propose(title, date string, by ...*mbtool.OurArtist) *albums.Album {
	s.groups++
	a := albums.Album{ReleaseGroupID: groupID(s.groups), Title: title, Type: "lp", Date: dateOf(date), NotOurs: []albums.Stranger{}, Label: albums.Label{State: albums.NoLabelOfOurs}}
	a.Era = a.Date.Era(s.report.NewFromYear)
	var credit []string
	for i, artist := range by {
		credit = append(credit, artist.Name)
		a.Artists = append(a.Artists, albums.Artist{OurArtist: *artist, Role: "main", Position: i, CreditedAs: artist.Name, TheirID: artist.MBID, TheirName: artist.Name})
	}
	a.Credit = strings.Join(credit, " & ")
	s.report.Proposed = append(s.report.Proposed, a)
	return &s.report.Proposed[len(s.report.Proposed)-1]
}

func (s *ApplySuite) write(name string, doc any) string {
	raw, err := json.Marshal(doc)
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), name)
	s.Require().NoError(os.WriteFile(path, raw, 0o600))
	return path
}

// options are those that save the new albums of the report.
func (s *ApplySuite) options() options {
	s.report.Counts.Proposed = map[albums.Era]albums.Group{}
	s.report.Sample.Albums = nil
	for _, a := range s.report.Proposed {
		group := s.report.Counts.Proposed[a.Era]
		group.Albums++
		s.report.Counts.Proposed[a.Era] = group
		s.report.Sample.Albums = append(s.report.Sample.Albums, albums.SampledAlbum{Album: a})
	}
	return options{albumsPath: s.write("report.json", s.report), era: albums.New, excludePaths: []string{s.write("exclude.json", s.excluded)}}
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

// apply does a dry run and the confirmed run, and returns the record.
func (s *ApplySuite) apply(opts options) string {
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	out, err := s.run(opts)
	s.Require().NoError(err)
	s.Require().Contains(out, "LIVE: committed.")
	return opts.RecordPath
}

// releases gives every release as "title | type | date | year | credits | label and source".
func (s *ApplySuite) releases() []string {
	var out []string
	s.Require().NoError(s.db.Raw(`
SELECT concat_ws(' | ', r.title, r.release_type, coalesce(to_char(r.release_date, 'YYYY-MM-DD'), '-'), coalesce(r.release_year::text, '-'),
  (SELECT string_agg(a.name || ' ' || ar.role, ', ' ORDER BY ar.position) FROM artist_releases ar JOIN artists a ON a.id = ar.artist_id WHERE ar.release_id = r.id),
  (SELECT string_agg(l.name || ' ' || said.source, ', ') FROM release_label_assertions said JOIN labels l ON l.id = said.label_id WHERE said.release_id = r.id))
FROM releases r ORDER BY r.id`).Scan(&out).Error)
	return out
}

func (s *ApplySuite) release(title string) catalogm.Release {
	var r catalogm.Release
	s.Require().NoError(s.db.First(&r, "title = ?", title).Error)
	return r
}

func (s *ApplySuite) TestCreatesTheAlbumsAndASecondRunAddsNothing() {
	s.T().Setenv("ENABLE_IMAGE_ENRICH_SWEEP", "1")
	sun, moon := s.artist("Sun", 1), s.artist("Moon", 2)
	full := s.propose("Full", soon(), sun, moon)
	full.Artists[1].Role = "featured"
	full.Label = albums.Label{State: albums.OneLabel, Proposed: s.label("Sacred")}
	s.propose("Month", soon()[:7], sun)
	s.propose("Year", thisYear(), moon).Type = "ep"
	s.propose("Old", "1999-10-01", sun)
	s.propose("Undated", "", sun)

	opts := s.options()
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save3-skip0-"), digest)
	s.Contains(out, "To create: 3\n")
	s.Contains(out, fmt.Sprintf(`%s "Full" (lp, %s) by artist %d "Sun" main, artist %d "Moon" featured, label %d "Sacred", in the roundup, in the label roundup`, groupID(1), soon(), sun.ArtistID, moon.ArtistID, full.Label.Proposed.LabelID))
	s.Contains(out, fmt.Sprintf(`"Month" (lp, %s, no day)`, soon()[:4]))
	s.Contains(out, "DRY RUN: nothing was written.")
	s.Empty(s.releases())

	record := s.apply(opts)
	want := []string{
		"Full | lp | " + soon() + " | " + soon()[:4] + " | Sun main, Moon featured | Sacred musicbrainz",
		"Month | lp | - | " + soon()[:4] + " | Sun main",
		"Year | ep | - | " + thisYear() + " | Moon main",
	}
	s.Equal(want, s.releases(), "of a month only the year is kept, and the other eras wait")
	created := s.release("Full")
	s.Equal([]string{groupID(1), "musicbrainz", "full"}, []string{*created.MusicBrainzReleaseGroupID, *created.DataSource, *created.Slug})
	raw, err := os.ReadFile(record)
	s.Require().NoError(err)
	s.Contains(string(raw), fmt.Sprintf(`"changes":[{"release_id":%d,"release_group_id":%q`, created.ID, groupID(1)))
	s.Contains(string(raw), "\n{\"applied\":true}\n")

	var jobs int64
	s.Require().NoError(s.db.Table("image_enrich_queue").Count(&jobs).Error)
	s.Zero(jobs, "no cover is looked for, not even where the server's search is on")

	out, digest = s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save0-skip0-"), digest)
	s.Contains(out, "Here already: 3\n")
	_, err = s.run(s.confirmed(opts, digest))
	s.ErrorContains(err, "the plan changes nothing")
	s.Equal(want, s.releases())
}

// flush sends the roundup of the current week as the server does after its end,
// and returns what the inbox of the user says: the number of albums, or none.
func (s *ApplySuite) flush(user uint) []int {
	svc := notification.NewNotificationFilterService(s.db, nil, "secret", "http://localhost:3000", "http://localhost:8080")
	svc.FlushArtistReleaseDigests(context.Background(), 10, 0, time.Hour)
	entries, err := svc.GetUserNotifications(contracts.ShowViewer{UserID: user}, 50, 0)
	s.Require().NoError(err)
	out := []int{}
	for _, e := range entries {
		out = append(out, e.AlertReleaseCount)
	}
	return out
}

func (s *ApplySuite) TestManyAlbumsAreOneMessageAndOldOnesNone() {
	sun, moon, star := s.artist("Sun", 1), s.artist("Moon", 2), s.artist("Star", 3)
	fan, oldFan := s.follower(sun, moon), s.follower(star)
	for i := range 520 { // more than one insert takes
		s.propose(fmt.Sprintf("Sunlight %c%c", 'a'+i/26, 'a'+i%26), soon(), sun)
	}
	s.propose("Moonlight", soon(), moon)
	s.propose("Year", thisYear(), moon)
	s.propose("Month", soon()[:7], moon)
	s.propose("Last Year", time.Now().UTC().AddDate(0, 0, -300).Format(time.DateOnly), moon)
	s.propose("Starlight", thisYear(), star)
	s.propose("Old Star", "1999-10-01", star)
	s.propose("Older Star", "1998", star)

	opts := s.options()
	out, _ := s.dryRun(opts)
	s.Contains(out, "521 albums are new and have their day; 521 of them are by an artist somebody follows")
	s.Contains(out, "and at most 1 followers get them, in their one message for that week: fewer when some have release alerts off.\n  Not in it: 3 without a day, 1 too old or too far ahead.")
	s.Contains(out, "Personal Atom feed: 525 albums are by an artist somebody follows. At most 2 followers have such a feed, and it holds 100 entries.")
	s.Contains(out, "all 525 count as added on the day of the save; the 3 without a day")
	s.apply(opts)
	opts.era = albums.Older
	s.apply(opts)
	s.Len(s.releases(), 527)

	s.Equal([]int{521}, s.flush(fan), "one message for the week, without the year, the month and the old one")
	s.Empty(s.flush(oldFan), "back catalogue and a year alone are no news")

	var all []string
	s.Require().NoError(s.db.Raw("SELECT DISTINCT entity_type || ' ' || channel FROM notification_log").Scan(&all).Error)
	s.Equal([]string{"artist_release_digest in_app"}, all, "nothing else tells of a release")
}

func (s *ApplySuite) TestNothingIsAnnouncedWithTheAlertsOff() {
	sun := s.artist("Sun", 1)
	fan := s.follower(sun)
	s.propose("Sunlight", soon(), sun)
	opts := s.options()
	_, on := s.dryRun(opts)
	s.T().Setenv("DISABLE_ARTIST_RELEASE_ALERTS", "1")
	out, off := s.dryRun(opts)
	s.Contains(out, "Weekly roundup: nothing goes in it, since DISABLE_ARTIST_RELEASE_ALERTS=1 is set for this run.")
	s.NotContains(out, "in the roundup")
	_, err := s.run(s.confirmed(opts, on))
	s.ErrorContains(err, "the plan is now "+off, "a plan reviewed with the alerts on is another one")
	s.apply(opts)
	s.Require().NoError(os.Unsetenv("DISABLE_ARTIST_RELEASE_ALERTS"))
	s.Empty(s.flush(fan))
}

// An album that MusicBrainz credits to an artist whom we lack too has one artist
// here, and is no signing of that artist.
func (s *ApplySuite) TestAnAlbumWithAnArtistWeLackIsNoSigning() {
	sacred := s.label("Sacred")
	s.Require().NoError(s.db.Exec("UPDATE labels SET back_catalogue_checked_on = current_date WHERE id = ?", sacred.LabelID).Error)
	reader, on := s.follower(), true
	s.Require().NoError(s.db.Exec("INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action) VALUES (?, 'label', ?, 'follow')", reader, sacred.LabelID).Error)
	s.Require().NoError(user.NewUserService(s.db).SetAccountAlertDefaults(reader, authm.AccountAlertDefaultsUpdate{LabelRoundup: &on}))
	joint := s.propose("Joint", soon(), s.artist("Sun", 1))
	joint.NotOurs = []albums.Stranger{{MBID: artistID(600), Name: "Newcomer", CreditedAs: "Newcomer"}}
	joint.Label = albums.Label{State: albums.OneLabel, Proposed: sacred}
	s.propose("Alone", soon(), s.artist("Moon", 2)).Label = albums.Label{State: albums.OneLabel, Proposed: sacred}
	s.apply(s.options())

	svc := notification.NewNotificationFilterService(s.db, nil, "secret", "http://localhost:3000", "http://localhost:8080")
	s.Equal(1, svc.FlushLabelDigests(context.Background(), 50, 0, 0))
	entries, err := svc.GetUserNotifications(contracts.ShowViewer{UserID: reader}, 50, 0)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	signings := map[string]bool{}
	for _, r := range entries[0].AlertLabels[0].Releases {
		signings[r.Title] = r.Signing
	}
	s.Equal(map[string]bool{"Joint": false, "Alone": true}, signings)
}

func (s *ApplySuite) TestLabelFollowersWhoTurnedItOnAreToldOfNewAlbums() {
	sun, sacred := s.artist("Sun", 1), s.label("Sacred")
	on := true
	var readers []uint
	for range 2 {
		id := s.follower()
		s.Require().NoError(s.db.Exec("INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action) VALUES (?, 'label', ?, 'follow')", id, sacred.LabelID).Error)
		readers = append(readers, id)
	}
	s.Require().NoError(user.NewUserService(s.db).SetAccountAlertDefaults(readers[0], authm.AccountAlertDefaultsUpdate{LabelRoundup: &on}))
	for _, date := range []string{soon(), thisYear(), "1999-10-01"} {
		s.propose("Of "+date, date, sun).Label = albums.Label{State: albums.OneLabel, Proposed: sacred}
	}
	s.propose("No Label", soon(), sun)

	opts := s.options()
	s.T().Setenv("DISABLE_LABEL_RELEASE_ALERTS", "1")
	out, off := s.dryRun(opts)
	s.Contains(out, "Weekly roundup of followed labels: nothing goes in it, since DISABLE_LABEL_RELEASE_ALERTS=1 is set for this run.")
	s.NotContains(out, "in the label roundup")
	s.Require().NoError(os.Unsetenv("DISABLE_LABEL_RELEASE_ALERTS"))
	out, digest := s.dryRun(opts)
	s.NotEqual(off, digest, "a plan reviewed with the label roundup off is another one")
	s.Contains(out, "Weekly roundup of followed labels: 1 album labels go in it. At most 2 followers get them: only those who turned that roundup on.")
	record := s.apply(opts)
	opts.era = albums.Older
	s.apply(opts)

	svc := notification.NewNotificationFilterService(s.db, nil, "secret", "http://localhost:3000", "http://localhost:8080")
	inbox := func(reader uint) []contracts.NotificationLogEntry {
		entries, err := svc.GetUserNotifications(contracts.ShowViewer{UserID: reader}, 50, 0)
		s.Require().NoError(err)
		return entries
	}
	undo := options{undoPath: record}
	out, _ = s.dryRun(undo)
	s.Contains(out, "The same for the roundup of followed labels: 1, and 0.")
	svc.FlushLabelDigests(context.Background(), 10, 0, time.Hour)
	s.Require().Len(inbox(readers[0]), 1)
	s.Equal("Of "+soon(), inbox(readers[0])[0].AlertLabels[0].Releases[0].Title)
	s.Equal(1, inbox(readers[0])[0].AlertReleaseCount)
	s.Empty(inbox(readers[1]))

	out, _ = s.dryRun(undo)
	s.Contains(out, "The same for the roundup of followed labels: 0, and 1.")
	s.apply(undo)
	s.Zero(inbox(readers[0])[0].AlertReleaseCount, "an album that is gone is in no roundup")
}

func (s *ApplySuite) TestSkipsWhatIsNotAsInTheReport() {
	exec := func(sql string, args ...any) { s.Require().NoError(s.db.Exec(sql, args...).Error) }
	n := 0
	next := func(name string) *mbtool.OurArtist { n++; return s.artist(name, n) }
	have := func(title, group string, by *mbtool.OurArtist) uint {
		r := catalogm.Release{Title: title, Slug: testutil.Ptr(title + group)}
		if group != "" {
			r.MusicBrainzReleaseGroupID = &group
		}
		s.Require().NoError(s.db.Create(&r).Error)
		exec("INSERT INTO artist_releases (artist_id, release_id) VALUES (?, ?)", by.ArtistID, r.ID)
		return r.ID
	}
	reasons := map[string]string{}
	skipped := func(title string, by *mbtool.OurArtist, reason string) *albums.Album {
		reasons[title] = reason
		return s.propose(title, soon(), by)
	}

	fine := next("Fine")
	s.propose("Good", soon(), fine)
	gone := next("Gone")
	skipped("By Nobody", gone, "no longer exists")
	exec("DELETE FROM artists WHERE id = ?", gone.ArtistID)
	renamed := next("Old Name")
	skipped("Renamed", renamed, `is now named "New Name", not "Old Name"`)
	exec("UPDATE artists SET name = 'New Name' WHERE id = ?", renamed.ArtistID)
	cleared := next("Cleared")
	skipped("Without Id", cleared, `"Cleared", has no MusicBrainz id now`)
	exec("UPDATE artists SET musicbrainz_artist_id = NULL WHERE id = ?", cleared.ArtistID)
	other := next("Other Id")
	skipped("Another Id", other, "has another MusicBrainz id now")
	exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", artistID(500), other.ArtistID)
	shared := next("Shared")
	skipped("Id Of Two", shared, "is also on artist")
	twin := next("Shared Twin")
	exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE id = ?", strings.ToUpper(shared.MBID), twin.ArtistID)
	doubtful := next("Doubtful")
	skipped("Left Out", doubtful, "is excluded: wrong act")
	s.excluded = append(s.excluded, mbtool.Exclusion{ArtistID: doubtful.ArtistID, Name: "Doubtful", Field: mbtool.WholeArtist, Reason: "wrong act"})
	misnamed := next("Mis Named")
	credited := &skipped("Other Has The Name", misnamed, "does not have the credited name").Artists[0]
	credited.TheirName, credited.CreditedAs = "Right Name", "Right Name"
	next("Right Name")
	merged := next("Merged Away")
	skipped("Of A Merged Id", merged, "is also on artist").Artists[0].TheirID = next("Merged Into").MBID

	stranger := skipped("With A Stranger", fine, `lack its artist "Newcomer"`)
	stranger.NotOurs = []albums.Stranger{{MBID: artistID(600), Name: "Newcomer", CreditedAs: "Newcomer"}}
	s.artist("Newcomer", 0)

	skipped("Came In", fine, `"Came in EP", by Fine, can be the same album`)
	have("Came in EP", "", fine)
	skipped("Joint Work", fine, `"Joint Work", by Fine & Stranger, can be the same album`).Credit = "Fine & Stranger"
	have("Joint Work", "", s.artist("Fine & Stranger", 0))
	alias := &skipped("Second Name", fine, `"Second Name", by Fine Alias, can be the same album`).Artists[0]
	alias.CreditedAs = "Fine Alias"
	have("Second Name", "", s.artist("Fine Alias", 0))
	skipped("Came With Id", fine, `"Came With Id", by Fine, can be the same album`)
	have("Came With Id", groupID(700), fine)
	seen := s.propose("Seen", soon(), fine)
	seen.SameTitle = []albums.Release{{ReleaseID: have("Seen", groupID(701), fine), Title: "Seen", Type: "lp", Artists: []string{"Fine"}, ReleaseGroupID: groupID(701)}}
	here := s.propose("Here", soon(), fine)
	have("Here Under Another Title", here.ReleaseGroupID, fine)

	skipped("1999", fine, "/releases/1999")
	skipped("東京", fine, "no letter or digit")
	skipped(strings.Repeat("x", 256), fine, "256 characters")
	moved := skipped("On A Renamed Label", fine, `is now named "New Label", not "Old Label"`)
	moved.Label = albums.Label{State: albums.OneLabel, Proposed: s.label("Old Label")}
	exec("UPDATE labels SET name = 'New Label' WHERE id = ?", moved.Label.Proposed.LabelID)
	lost := skipped("On A Lost Label", fine, `"Lost Label", no longer exists`)
	lost.Label = albums.Label{State: albums.OneLabel, Proposed: &albums.OurLabel{LabelID: 999999, Name: "Lost Label"}}
	double := skipped("On A Double Label", fine, "is not the only one named")
	double.Label = albums.Label{State: albums.OneLabel, Proposed: s.label("Double")}
	s.label("DOUBLE")

	before := s.releases()
	opts := s.options()
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, fmt.Sprintf("save2-skip%d-", len(reasons))), digest)
	s.Contains(out, "Here already: 1\n")
	s.Contains(out, "artist 999999: THE FILE GIVES NO NAME to look for, so the exclusion does nothing")
	for title, reason := range reasons {
		line := ""
		for l := range strings.SplitSeq(out, "\n") {
			if strings.Contains(l, fmt.Sprintf(" %q: ", title)) {
				line = l
			}
		}
		s.Contains(line, reason, title)
	}
	s.apply(opts)
	s.Equal(append(before, "Good | lp | "+soon()+" | "+soon()[:4]+" | Fine main", "Seen | lp | "+soon()+" | "+soon()[:4]+" | Fine main"), s.releases())
}

func (s *ApplySuite) TestLimitGoesOnWhereTheLastRunStopped() {
	sun := s.artist("Sun", 1)
	for _, title := range []string{"A Side", "A Side", "B Side", "C Side", "D Side"} {
		s.propose(title, soon(), sun)
	}
	s.propose("1999", soon(), sun)
	opts := s.options()
	opts.limit = 1
	out, _ := s.dryRun(opts)
	s.Contains(out, "Skipped: 1\n")
	s.Contains(out, "Left for another run by --limit: 4\n")
	s.apply(opts)
	s.apply(opts)
	s.Len(s.releases(), 2)
	opts.limit = 2
	s.Equal(s.releases()[0], s.releases()[1], "the report has two of one title, and the first being here does not hide the second")
	s.apply(opts)
	s.Len(s.releases(), 4)
	opts.limit = 0
	s.apply(opts)
	s.Len(s.releases(), 5)
}

// An album that a person deleted after a save was judged by them. One that an undo
// deleted was not.
func (s *ApplySuite) TestWhatSomebodyDeletedStaysOut() {
	sun := s.artist("Sun", 1)
	for _, title := range []string{"Kite", "Gnosis", "Comet", "Eclipse"} {
		s.propose(title, soon(), sun)
	}
	opts := s.options()
	opts.limit = 2
	first := s.apply(opts)
	kite := s.release("Kite").ID
	s.Require().NoError(catalog.NewReleaseService(s.db).DeleteRelease(kite))
	reason := fmt.Sprintf(`"Kite": it was saved before, as release %d, and is gone since`, kite)

	out, _ := s.dryRun(opts)
	s.Contains(out, "NOTE: if there was an earlier save, give its record with --earlier")
	opts.limit, opts.earlierPaths = 1, []string{first}
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save1-skip1-"), digest)
	s.Contains(out, reason)
	s.NotContains(out, "NOTE:")
	second := s.apply(opts)
	comet := s.release("Comet").ID

	opts.limit, opts.earlierPaths = 0, []string{second}
	out, _ = s.dryRun(opts)
	s.Contains(out, "NOTE: 1 of those here are in no record given.")

	undo := s.apply(options{undoPath: first})
	opts.earlierPaths = []string{undo, first, second}
	out, digest = s.dryRun(opts)
	s.True(strings.HasPrefix(digest, "save2-skip1-"), digest)
	s.Contains(out, reason)
	s.Contains(out, `"Gnosis"`)

	s.Require().NoError(s.db.Exec("UPDATE releases SET musicbrainz_release_group_id = ?, title = 'Halley' WHERE id = ?", groupID(900), comet).Error)
	out, _ = s.dryRun(opts)
	s.Contains(out, fmt.Sprintf(`"Comet": it was saved before, as release %d, which has another MusicBrainz id now, %q`, comet, groupID(900)))
}

// A lost connection can leave the record of a committed run without its last line.
func (s *ApplySuite) TestAnUnfinishedRecordIsJudgedByTheReleases() {
	sun := s.artist("Sun", 1)
	s.propose("Kite", soon(), sun)
	s.propose("Gnosis", soon(), sun)
	opts := s.options()
	unfinished := func(record string) string {
		raw, err := os.ReadFile(record)
		s.Require().NoError(err)
		first, _, _ := strings.Cut(string(raw), "\n")
		path := filepath.Join(s.T().TempDir(), "unfinished.jsonl")
		s.Require().NoError(os.WriteFile(path, []byte(first+"\n"), 0o600))
		return path
	}
	saved := unfinished(s.apply(opts))
	s.Require().NoError(catalog.NewReleaseService(s.db).DeleteRelease(s.release("Kite").ID))
	opts.earlierPaths = []string{saved}
	out, _ := s.dryRun(opts)
	s.Contains(out, `"Kite": it was saved before`)

	undone := unfinished(s.apply(options{undoPath: saved}))
	_, err := s.run(opts)
	s.ErrorContains(err, "does not say that its save was committed, and none of its releases is here or in the record of an undo")
	for _, records := range [][]string{{saved, undone}, {undone, saved}} {
		opts.earlierPaths = records
		out, digest := s.dryRun(opts)
		s.True(strings.HasPrefix(digest, "save1-skip1-"), digest)
		s.Contains(out, `"Kite": it was saved before`, "the undo did not delete it, somebody did")
	}
	s.apply(opts)
	raw, err := os.ReadFile(undone)
	s.Require().NoError(err)
	var record mbtool.Record[change]
	s.Require().NoError(json.Unmarshal(raw, &record))
	record.Changes[0].ReleaseID = s.release("Gnosis").ID
	opts.earlierPaths = []string{s.write("undo.json", record)}
	_, err = s.run(opts)
	s.ErrorContains(err, "does not say that its undo was committed, and releases of it are here")
}

func (s *ApplySuite) TestUndoDeletesOnlyWhatNobodyTouched() {
	exec := func(sql string, args ...any) { s.Require().NoError(s.db.Exec(sql, args...).Error) }
	sun, moon := s.artist("Sun", 1), s.artist("Moon", 2)
	fan := s.follower(sun)
	reasons := map[string]string{"Gone": "is gone already", "Renamed": "was changed since", "Edited And Back": "was changed since", "Covered": "was changed since", "Other Group": "has another MusicBrainz id now",
		"Credited": "has other credits now", "Labelled": "has other labels now", "Confirmed Label": "has other labels now", "Saved": "is used in user_bookmarks", "Linked": "is used in release_external_links", "Played": "is used in radio_plays"}
	label := s.label("Sacred")
	s.propose("Untouched", soon(), sun, moon).Label = albums.Label{State: albums.OneLabel, Proposed: label}
	s.propose("Untouched Too", thisYear(), sun)
	for title := range reasons {
		a := s.propose(title, soon(), sun)
		if title == "Confirmed Label" {
			a.Label = albums.Label{State: albums.OneLabel, Proposed: label}
		}
	}
	s.artist("Bystander", 3)
	bystander, err := catalog.NewReleaseService(s.db).CreateRelease(&contracts.CreateReleaseRequest{Title: "Bystander", Artists: []contracts.CreateReleaseArtistEntry{{ArtistID: sun.ArtistID}}})
	s.Require().NoError(err)
	record := s.apply(s.options())

	exec("DELETE FROM releases WHERE title = 'Gone'")
	_, err = catalog.NewReleaseService(s.db).UpdateRelease(s.release("Renamed").ID, &contracts.UpdateReleaseRequest{Title: testutil.Ptr("New Title")})
	s.Require().NoError(err)
	back := s.release("Edited And Back").ID
	for _, title := range []string{"Edited", "Edited And Back"} {
		_, err = catalog.NewReleaseService(s.db).UpdateRelease(back, &contracts.UpdateReleaseRequest{Title: &title})
		s.Require().NoError(err)
	}
	exec("UPDATE releases SET cover_art_url = 'https://example.com/a.jpg' WHERE title = 'Covered'")
	exec("UPDATE releases SET musicbrainz_release_group_id = ? WHERE title = 'Other Group'", groupID(800))
	exec("INSERT INTO artist_releases (artist_id, release_id, role) VALUES (?, ?, 'producer')", moon.ArtistID, s.release("Credited").ID)
	exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", s.release("Labelled").ID, label.LabelID)
	s.Require().NoError(catalog.NewLabelService(s.db).AddReleaseToLabel(label.LabelID, s.release("Confirmed Label").ID, nil, false, fan))
	exec("INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action) VALUES (?, 'release', ?, 'save')", fan, s.release("Saved").ID)
	exec("INSERT INTO release_external_links (release_id, platform, url) VALUES (?, 'bandcamp', 'https://sun.bandcamp.com/album/linked')", s.release("Linked").ID)
	station := catalogm.RadioStation{Name: "Test FM", Slug: "test-fm", BroadcastType: catalogm.BroadcastTypeInternet}
	s.Require().NoError(s.db.Create(&station).Error)
	show := catalogm.RadioShow{StationID: station.ID, Name: "Show", Slug: "show"}
	s.Require().NoError(s.db.Create(&show).Error)
	episode := catalogm.RadioEpisode{ShowID: show.ID, AirDate: "2026-05-01"}
	s.Require().NoError(s.db.Create(&episode).Error)
	s.Require().NoError(s.db.Create(&catalogm.RadioPlay{EpisodeID: episode.ID, ArtistName: "Sun", ReleaseID: testutil.Ptr(s.release("Played").ID), MatchState: catalogm.RadioPlayMatchStateMatched}).Error)

	before := s.releases()
	opts := options{undoPath: record}
	out, digest := s.dryRun(opts)
	s.True(strings.HasPrefix(digest, fmt.Sprintf("undo2-skip%d-", len(reasons))), digest)
	for title, reason := range reasons {
		s.Regexp(regexp.QuoteMeta(fmt.Sprintf("%q: release ", title))+`\d+ `+reason, out)
	}
	s.Contains(out, "In a weekly roundup that was not sent yet, and leave it: 1.")
	s.Equal(before, s.releases())

	s.apply(opts)
	s.Equal(before[:1], s.releases()[:1])
	s.Len(s.releases(), len(before)-2)
	s.NotContains(strings.Join(s.releases(), "\n"), "Untouched")
	s.Equal(bystander.ID, s.release("Bystander").ID)
	var left int64
	s.Require().NoError(s.db.Raw("SELECT count(*) FROM artist_release_alert_batch b LEFT JOIN releases r ON r.id = b.release_id WHERE r.title IS NULL OR r.title LIKE 'Untouched%'").Scan(&left).Error)
	s.Zero(left, "an album that is gone is in no roundup")

	out, _ = s.dryRun(opts)
	s.Contains(out, "To delete: 0\n")

	// A save after the undo brings back what is missing, and nothing twice.
	s.apply(s.options())
	s.release("Untouched")
	s.release("Gone")
}

func (s *ApplySuite) TestConfirmRefusesAPlanThatChanged() {
	sun := s.artist("Sun", 1)
	s.propose("Kite", soon(), sun)
	opts := s.options()
	_, digest := s.dryRun(opts)
	s.Require().NoError(s.db.Exec("UPDATE artists SET musicbrainz_artist_id = NULL WHERE id = ?", sun.ArtistID).Error)
	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.ErrorContains(err, "the plan is now save0-skip1-")
	s.NoFileExists(opts.RecordPath)
	s.Empty(s.releases())
}

// A run that fails after the record was written leaves nothing, and its record
// undoes nothing.
func (s *ApplySuite) TestAFailedWriteLeavesNothing() {
	sun := s.artist("Sun", 1)
	s.propose("Kite", soon(), sun)
	s.propose("Gnosis", soon(), sun)
	opts := s.options()
	_, digest := s.dryRun(opts)
	s.Require().NoError(s.db.Exec(`
CREATE FUNCTION refuse_credit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$;
CREATE TRIGGER refuse_credit BEFORE INSERT ON artist_releases FOR EACH ROW EXECUTE FUNCTION refuse_credit()`).Error)
	opts = s.confirmed(opts, digest)
	_, err := s.run(opts)
	s.Require().ErrorContains(err, "not applied: failed to create artist-release links")
	s.Empty(s.releases())

	out, digest := s.dryRun(options{undoPath: opts.RecordPath})
	s.Contains(out, "NOTE: the record does not say that this save was committed.")
	s.True(strings.HasPrefix(digest, "undo0-skip2-"), digest)
}

// A release that is being created could be one of the albums.
func (s *ApplySuite) TestGivesUpWhileAnotherWriterIsOpen() {
	sun := s.artist("Sun", 1)
	s.propose("Kite", soon(), sun)
	opts := s.options()
	_, digest := s.dryRun(opts)
	writer := s.db.Begin()
	s.Require().NoError(writer.Error)
	defer writer.Rollback()
	s.Require().NoError(writer.Exec("INSERT INTO releases (title, slug) VALUES ('Kite', 'kite-by-hand')").Error)
	_, err := s.run(s.confirmed(opts, digest))
	s.ErrorContains(err, "not applied: locking the releases and labels")
}

func (s *ApplySuite) TestUndoWaitsForASaveOfTheRelease() {
	sun := s.artist("Sun", 1)
	fan := s.follower(sun)
	s.propose("Kite", soon(), sun)
	opts := options{undoPath: s.apply(s.options())}
	_, digest := s.dryRun(opts)
	opts = s.confirmed(opts, digest)
	kite := s.release("Kite").ID

	saver := s.db.Begin()
	s.Require().NoError(saver.Error)
	defer saver.Rollback()
	s.Require().NoError(saver.Exec("SELECT id FROM releases WHERE id = ? FOR SHARE", kite).Error)
	s.Require().NoError(saver.Exec("INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action) VALUES (?, 'release', ?, 'save')", fan, kite).Error)
	done := testutil.StartOnAnotherConnection(s.T(), s.db, func() error { _, err := s.run(opts); return err })
	s.Require().NoError(saver.Commit().Error)
	s.ErrorContains(testutil.AwaitConcurrentWrite(s.T(), done), "the plan is now undo0-skip1-")
	s.release("Kite")
}

func (s *ApplySuite) TestRefusesASourceItCannotTrust() {
	sun := s.artist("Sun", 1)
	s.propose("Kite", soon(), sun)
	opts := s.options()
	record := s.apply(opts)
	var out bytes.Buffer
	s.ErrorContains(run(context.Background(), s.db, "production", opts, &out), "not from this database")
	s.ErrorContains(run(context.Background(), s.db, "production", options{undoPath: record}, &out), "not on this database")

	s.excluded = []mbtool.Exclusion{{ArtistID: sun.ArtistID, Name: "Moon", Field: mbtool.WholeArtist}}
	_, err := s.run(s.options())
	s.ErrorContains(err, `as "Moon", and we have it as "Sun"`)
}
