package catalog

import (
	"context"
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testutil"
)

// PageRefreshQueueSuite exercises the page_refresh_queue triggers against a
// fully migrated database: which writes record a fact, which record none, and
// that a failed fact never fails the write that caused it.
type PageRefreshQueueSuite struct {
	suite.Suite
	testDB   *testutil.TestDatabase
	db       *gorm.DB
	releases *ReleaseService
	artists  *ArtistService
	seq      int
}

func TestPageRefreshQueueIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(PageRefreshQueueSuite))
}

func (s *PageRefreshQueueSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	s.releases = NewReleaseService(s.db)
	s.artists = NewArtistService(s.db)
}

func (s *PageRefreshQueueSuite) TearDownSuite() {
	s.testDB.Cleanup()
}

// SetupTest empties the catalog tables first and the queue last, because
// emptying the catalog tables records facts of its own.
func (s *PageRefreshQueueSuite) SetupTest() {
	for _, stmt := range []string{
		"DELETE FROM audit_logs",
		"DELETE FROM entity_former_slugs",
		"DELETE FROM release_external_links",
		"DELETE FROM release_labels",
		"DELETE FROM artist_releases",
		"DELETE FROM image_enrich_queue",
		"DELETE FROM releases",
		"DELETE FROM labels",
		"DELETE FROM artist_aliases",
		"DELETE FROM artists",
		"DELETE FROM page_refresh_queue",
	} {
		s.Require().NoError(s.db.Exec(stmt).Error, stmt)
	}
}

// ──────────────────────────────────────────────
// Fixtures and reads
// ──────────────────────────────────────────────

func (s *PageRefreshQueueSuite) unique(label string) string {
	s.seq++
	return fmt.Sprintf("%s-%d-%d", label, s.seq, time.Now().UnixNano())
}

func (s *PageRefreshQueueSuite) createArtist() *catalogm.Artist {
	slug := s.unique("artist")
	a := &catalogm.Artist{Name: "Band " + slug, Slug: &slug}
	s.Require().NoError(s.db.Create(a).Error)
	return a
}

func (s *PageRefreshQueueSuite) createLabel() *catalogm.Label {
	slug := s.unique("label")
	l := &catalogm.Label{Name: "Label " + slug, Slug: &slug}
	s.Require().NoError(s.db.Create(l).Error)
	return l
}

// createRelease creates a release with the given credited artists through the
// release service, the funnel the API uses.
func (s *PageRefreshQueueSuite) createRelease(artists ...*catalogm.Artist) *contracts.ReleaseDetailResponse {
	req := &contracts.CreateReleaseRequest{Title: "Record " + s.unique("title")}
	for _, a := range artists {
		req.Artists = append(req.Artists, contracts.CreateReleaseArtistEntry{ArtistID: a.ID, Role: "main"})
	}
	release, err := s.releases.CreateRelease(req)
	s.Require().NoError(err)
	return release
}

func (s *PageRefreshQueueSuite) linkLabel(releaseID, labelID uint) {
	s.exec(`INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)`, releaseID, labelID)
}

func (s *PageRefreshQueueSuite) exec(sql string, args ...any) {
	s.Require().NoError(s.db.Exec(sql, args...).Error, sql)
}

func (s *PageRefreshQueueSuite) clearFacts() {
	s.exec(`DELETE FROM page_refresh_queue`)
}

// facts returns every queued fact, repeats kept, sorted, as "type:id" or
// "type:id former:slug", so an assertion reads as the facts it expects. The
// order one statement inserts its facts in is not specified, so it is not
// asserted.
func (s *PageRefreshQueueSuite) facts() []string {
	var rows []catalogm.PageRefreshQueueItem
	s.Require().NoError(s.db.Find(&rows).Error)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, factString(r.EntityType, r.EntityID, r.FormerSlug))
	}
	sort.Strings(out)
	return out
}

// distinctFacts is facts with repeats removed, for writes whose statement
// count (and so whose number of repeats) is the funnel's business.
func (s *PageRefreshQueueSuite) distinctFacts() []string {
	var out []string
	for _, f := range s.facts() {
		if len(out) == 0 || out[len(out)-1] != f {
			out = append(out, f)
		}
	}
	return out
}

func factString(entityType string, id uint, formerSlug *string) string {
	if formerSlug != nil {
		return fmt.Sprintf("%s:%d former:%s", entityType, id, *formerSlug)
	}
	return fmt.Sprintf("%s:%d", entityType, id)
}

func fact(entityType string, id uint) string { return factString(entityType, id, nil) }

func factWithFormer(entityType string, id uint, former string) string {
	return factString(entityType, id, &former)
}

// ──────────────────────────────────────────────
// releases
// ──────────────────────────────────────────────

func (s *PageRefreshQueueSuite) TestReleaseCreate_RecordsTheReleaseAndItsCreditedArtists() {
	a1, a2 := s.createArtist(), s.createArtist()
	s.clearFacts()

	release, err := s.releases.CreateRelease(&contracts.CreateReleaseRequest{
		Title: "Record " + s.unique("title"),
		Artists: []contracts.CreateReleaseArtistEntry{
			{ArtistID: a1.ID, Role: "main"},
			{ArtistID: a2.ID, Role: "featured"},
		},
		ExternalLinks: []contracts.CreateReleaseLinkEntry{
			{Platform: "bandcamp", URL: "https://someband.bandcamp.com/album/record"},
		},
	})
	s.Require().NoError(err)

	s.Equal(sortedStrings(fact("release", release.ID), fact("artist", a1.ID), fact("artist", a2.ID)),
		s.distinctFacts())
}

func (s *PageRefreshQueueSuite) TestReleaseTitleChange_RecordsTheOldSlug() {
	release := s.createRelease()
	s.clearFacts()

	newTitle := "Renamed " + s.unique("title")
	updated, err := s.releases.UpdateRelease(release.ID, &contracts.UpdateReleaseRequest{Title: &newTitle})
	s.Require().NoError(err)
	s.Require().NotEqual(release.Slug, updated.Slug, "a title change regenerates the slug")

	s.Equal([]string{factWithFormer("release", release.ID, release.Slug)}, s.facts())
}

// Every watched column of every table the release page reads, changed on its
// own, records the facts of the row it changed. Iterating releaseDetailTables
// and watchedColumns means a column or table added to the sources must also
// fire, whether its trigger names its columns or its function compares them,
// or this fails by name.
func (s *PageRefreshQueueSuite) TestEachWatchedColumn_RecordsTheRowsFacts() {
	artist, label := s.createArtist(), s.createLabel()
	release := s.createRelease(artist)
	s.linkLabel(release.ID, label.ID)
	_, err := s.releases.AddExternalLink(release.ID, "bandcamp", "https://someband.bandcamp.com/album/x")
	s.Require().NoError(err)

	type changedRow struct {
		where     string
		id        uint
		entity    string // the entity whose slug the table holds, for a slug change
		facts     []string
		newValues map[string]any
	}
	rel, art, lab := fact("release", release.ID), fact("artist", artist.ID), fact("label", label.ID)
	rows := map[string]changedRow{
		"releases": {"id = ?", release.ID, "release", []string{rel}, map[string]any{
			"title":                "Retitled " + s.unique("title"),
			"slug":                 s.unique("slug"),
			"release_type":         "ep",
			"release_year":         1999,
			"release_date":         "1999-09-09",
			"cover_art_url":        "https://example.com/cover.jpg",
			"cover_art_source":     "user",
			"cover_art_source_url": "https://example.com/source",
			"description":          "liner notes",
		}},
		"artists": {"id = ?", artist.ID, "artist", []string{art}, map[string]any{
			"name": "Renamed " + s.unique("name"),
			"slug": s.unique("artist-slug"),
		}},
		"labels": {"id = ?", label.ID, "label", []string{lab}, map[string]any{
			"name": "Renamed " + s.unique("name"),
			"slug": s.unique("label-slug"),
		}},
		"artist_releases": {"release_id = ?", release.ID, "", sortedStrings(rel, art), map[string]any{
			"role":     "producer",
			"position": 3,
		}},
		"release_labels": {"release_id = ?", release.ID, "", sortedStrings(rel, lab), map[string]any{
			"catalog_number": "CAT-001",
		}},
		"release_external_links": {"release_id = ?", release.ID, "", []string{rel}, map[string]any{
			"platform": "spotify",
			"url":      "https://someband.bandcamp.com/album/y",
		}},
	}

	for _, table := range releaseDetailTables() {
		row, ok := rows[table]
		s.Require().Truef(ok, "no row to change in %s; add one above", table)
		for _, column := range watchedColumns(table) {
			value, ok := row.newValues[column]
			s.Require().Truef(ok, "no new value for %s.%s; add one above", table, column)

			want := row.facts
			if column == "slug" {
				var before string
				// #nosec G201 -- table comes from the pinned sources in this file.
				s.Require().NoError(s.db.Raw(fmt.Sprintf(`SELECT slug FROM %s WHERE id = ?`, table), row.id).
					Scan(&before).Error)
				want = []string{factWithFormer(row.entity, row.id, before)}
			}
			s.clearFacts()

			// #nosec G201 -- table and column come from the pinned sources in this file.
			s.exec(fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s`, table, column, row.where), value, row.id)

			s.Equalf(want, s.facts(), "changing %s.%s", table, column)
		}
	}
}

func (s *PageRefreshQueueSuite) TestReleaseUnchangedResave_RecordsNothing() {
	created := s.createRelease()
	s.clearFacts()

	var release catalogm.Release
	s.Require().NoError(s.db.First(&release, created.ID).Error)
	s.Require().NoError(s.db.Save(&release).Error, "a full re-save writes every column")
	s.Require().NoError(s.db.Model(&catalogm.Release{}).Where("id = ?", created.ID).
		Updates(map[string]any{"title": release.Title, "slug": *release.Slug}).Error)

	s.Empty(s.facts(), "a re-save with the same public values must record nothing")
}

func (s *PageRefreshQueueSuite) TestReleaseBookkeepingUpdate_RecordsNothing() {
	release := s.createRelease()
	s.clearFacts()

	s.exec(`UPDATE releases
	        SET updated_at = now(), created_at = now(),
	            image_enrich_attempted_at = now(), links_enrich_attempted_at = now(),
	            musicbrainz_release_group_id = '11111111-1111-1111-1111-111111111111',
	            data_source = 'musicbrainz', source_confidence = 0.5, last_verified_at = now()
	        WHERE id = ?`, release.ID)

	s.Empty(s.facts(), "columns the release page does not read must record nothing")
}

func (s *PageRefreshQueueSuite) TestReleaseDelete_RecordsTheSlugAndEveryCascadedLink() {
	artist, label := s.createArtist(), s.createLabel()
	release := s.createRelease(artist)
	s.linkLabel(release.ID, label.ID)
	_, err := s.releases.AddExternalLink(release.ID, "bandcamp", "https://someband.bandcamp.com/album/gone")
	s.Require().NoError(err)
	s.clearFacts()

	s.Require().NoError(s.releases.DeleteRelease(release.ID))

	s.Equal(sortedStrings(
		factWithFormer("release", release.ID, release.Slug), // the release row
		fact("release", release.ID),                         // its cascaded credit, label link and link
		fact("artist", artist.ID),                           // the cascaded credit
		fact("label", label.ID),                             // the cascaded label link
	), s.distinctFacts())

	// Every cascade above repeats the plain release fact, so a release whose
	// only cascade is its link shows that cascade records it.
	linkedOnly := s.createRelease()
	_, err = s.releases.AddExternalLink(linkedOnly.ID, "bandcamp", "https://someband.bandcamp.com/album/alone")
	s.Require().NoError(err)
	s.clearFacts()

	s.Require().NoError(s.releases.DeleteRelease(linkedOnly.ID))

	s.Equal(sortedStrings(
		factWithFormer("release", linkedOnly.ID, linkedOnly.Slug),
		fact("release", linkedOnly.ID),
	), s.distinctFacts(), "the cascaded link")
}

// ──────────────────────────────────────────────
// release_external_links
// ──────────────────────────────────────────────

func (s *PageRefreshQueueSuite) TestExternalLinkAddAndRemove_EachRecordTheRelease() {
	artist := s.createArtist()
	release := s.createRelease(artist)
	s.clearFacts()

	link, err := s.releases.AddExternalLink(release.ID, "bandcamp", "https://someband.bandcamp.com/album/x")
	s.Require().NoError(err)
	s.Equal([]string{fact("release", release.ID)}, s.facts(), "adding a link")

	s.clearFacts()
	s.Require().NoError(s.releases.RemoveExternalLink(link.ID))
	s.Equal([]string{fact("release", release.ID)}, s.facts(), "removing a link")
}

func (s *PageRefreshQueueSuite) TestExternalLinkUpdate_RecordsOnlyPublicChanges() {
	release := s.createRelease()
	link, err := s.releases.AddExternalLink(release.ID, "bandcamp", "https://someband.bandcamp.com/album/x")
	s.Require().NoError(err)

	s.clearFacts()
	s.exec(`UPDATE release_external_links SET source = 'mb_backfill', created_at = now() WHERE id = ?`, link.ID)
	s.exec(`UPDATE release_external_links SET url = url WHERE id = ?`, link.ID)
	s.Empty(s.facts(), "source, created_at and a same-value re-save are not on the release page")

	other := s.createRelease()
	s.clearFacts()
	s.exec(`UPDATE release_external_links SET release_id = ? WHERE id = ?`, other.ID, link.ID)
	s.Equal(sortedStrings(fact("release", release.ID), fact("release", other.ID)), s.distinctFacts(),
		"moving a link names the release it left and the one it joined")
}

// ──────────────────────────────────────────────
// release_labels
// ──────────────────────────────────────────────

func (s *PageRefreshQueueSuite) TestLabelLinkAddChangeAndRemove() {
	label, other := s.createLabel(), s.createLabel()
	release := s.createRelease()

	s.clearFacts()
	s.linkLabel(release.ID, label.ID)
	s.Equal(sortedStrings(fact("release", release.ID), fact("label", label.ID)), s.facts(), "adding")

	s.clearFacts()
	s.exec(`UPDATE release_labels SET catalog_number = catalog_number WHERE release_id = ?`, release.ID)
	s.Empty(s.facts(), "a same-value re-save")

	s.clearFacts()
	s.exec(`UPDATE release_labels SET catalog_number = 'CAT-001' WHERE release_id = ?`, release.ID)
	s.Equal(sortedStrings(fact("release", release.ID), fact("label", label.ID)), s.facts(), "catalog number")

	s.clearFacts()
	s.exec(`UPDATE release_labels SET label_id = ? WHERE release_id = ?`, other.ID, release.ID)
	s.Equal(sortedStrings(fact("release", release.ID), fact("label", label.ID), fact("label", other.ID)),
		s.facts(), "re-pointing names both labels")

	s.clearFacts()
	s.exec(`DELETE FROM release_labels WHERE release_id = ?`, release.ID)
	s.Equal(sortedStrings(fact("release", release.ID), fact("label", other.ID)), s.facts(), "removing")
}

// ──────────────────────────────────────────────
// artist_releases
// ──────────────────────────────────────────────

func (s *PageRefreshQueueSuite) TestCreditAddRemoveAndRepoint() {
	a1, a2 := s.createArtist(), s.createArtist()
	release := s.createRelease()

	s.clearFacts()
	s.exec(`INSERT INTO artist_releases (artist_id, release_id, role, position) VALUES (?, ?, 'main', 0)`,
		a1.ID, release.ID)
	s.Equal(sortedStrings(fact("release", release.ID), fact("artist", a1.ID)), s.facts(), "adding a credit")

	s.clearFacts()
	s.exec(`UPDATE artist_releases SET artist_id = ? WHERE artist_id = ? AND release_id = ?`,
		a2.ID, a1.ID, release.ID)
	s.Equal(sortedStrings(fact("release", release.ID), fact("artist", a1.ID), fact("artist", a2.ID)),
		s.facts(), "re-pointing a credit names the artist it left and the one it joined")

	s.clearFacts()
	s.exec(`UPDATE artist_releases SET role = role, position = position WHERE release_id = ?`, release.ID)
	s.Empty(s.facts(), "a same-value re-save")

	s.clearFacts()
	s.exec(`DELETE FROM artist_releases WHERE release_id = ?`, release.ID)
	s.Equal(sortedStrings(fact("release", release.ID), fact("artist", a2.ID)), s.facts(), "removing a credit")
}

// A merge re-points credits with raw SQL and deletes the loser. The facts it
// leaves name both artists and every release whose credits moved, the loser
// with the slug its page was served at; facts queued before the merge still
// name the loser (merges leave the queue alone, see entityChangeFactTables).
func (s *PageRefreshQueueSuite) TestArtistMerge_RecordsBothArtistsAndTheirReleases() {
	winner, loser := s.createArtist(), s.createArtist()
	release := s.createRelease(loser)
	s.clearFacts()

	s.exec(`UPDATE artists SET name = ? WHERE id = ?`, "Renamed "+s.unique("name"), loser.ID)
	var queuedBefore catalogm.PageRefreshQueueItem
	s.Require().NoError(s.db.First(&queuedBefore).Error)

	_, err := s.artists.MergeArtists(winner.ID, loser.ID)
	s.Require().NoError(err)

	got := s.distinctFacts()
	for _, want := range []string{
		fact("artist", loser.ID),
		factWithFormer("artist", loser.ID, *loser.Slug),
		fact("artist", winner.ID),
		fact("release", release.ID),
	} {
		s.Contains(got, want)
	}

	var after catalogm.PageRefreshQueueItem
	s.Require().NoError(s.db.First(&after, queuedBefore.ID).Error)
	s.Equal(loser.ID, after.EntityID, "a fact queued before the merge still names the loser")
}

// ──────────────────────────────────────────────
// artists and labels
// ──────────────────────────────────────────────

func (s *PageRefreshQueueSuite) TestArtistNameAndSlugChanges() {
	artist := s.createArtist()
	s.clearFacts()

	s.exec(`UPDATE artists SET name = ? WHERE id = ?`, "Renamed "+s.unique("name"), artist.ID)
	s.Equal([]string{fact("artist", artist.ID)}, s.facts(), "a rename keeps the slug")

	s.clearFacts()
	newSlug := s.unique("artist-slug")
	s.exec(`UPDATE artists SET slug = ? WHERE id = ?`, newSlug, artist.ID)
	s.Equal([]string{factWithFormer("artist", artist.ID, *artist.Slug)}, s.facts(), "a slug change")

	s.clearFacts()
	s.exec(`UPDATE artists SET name = name, slug = slug, updated_at = now(), city = 'Phoenix',
	        description = 'bio', bandcamp_embed_url = 'https://x.bandcamp.com/album/y' WHERE id = ?`, artist.ID)
	s.Empty(s.facts(), "other columns and a same-value re-save are not on the release page")

	s.clearFacts()
	s.exec(`DELETE FROM artists WHERE id = ?`, artist.ID)
	s.Equal([]string{factWithFormer("artist", artist.ID, newSlug)}, s.facts(), "a delete")
}

func (s *PageRefreshQueueSuite) TestArtistInsert_RecordsNothing() {
	s.createArtist()
	s.Empty(s.facts(), "a new artist is on no release page until a credit links it")
}

func (s *PageRefreshQueueSuite) TestArtistDelete_RecordsTheCascadedCredits() {
	artist := s.createArtist()
	release := s.createRelease(artist)
	s.clearFacts()

	// DeleteArtist refuses an artist with a credit, so this is the row's own delete.
	s.exec(`DELETE FROM artists WHERE id = ?`, artist.ID)

	s.Equal(sortedStrings(
		factWithFormer("artist", artist.ID, *artist.Slug),
		fact("artist", artist.ID),
		fact("release", release.ID),
	), s.distinctFacts())
}

func (s *PageRefreshQueueSuite) TestLabelNameAndSlugChanges() {
	label := s.createLabel()
	s.clearFacts()

	s.exec(`UPDATE labels SET name = ? WHERE id = ?`, "Renamed "+s.unique("name"), label.ID)
	s.Equal([]string{fact("label", label.ID)}, s.facts(), "a rename keeps the slug")

	s.clearFacts()
	newSlug := s.unique("label-slug")
	s.exec(`UPDATE labels SET slug = ? WHERE id = ?`, newSlug, label.ID)
	s.Equal([]string{factWithFormer("label", label.ID, *label.Slug)}, s.facts(), "a slug change")

	s.clearFacts()
	s.exec(`UPDATE labels SET name = name, city = 'Tucson', status = 'inactive', updated_at = now() WHERE id = ?`,
		label.ID)
	s.Empty(s.facts(), "other columns and a same-value re-save are not on the release page")

	s.clearFacts()
	s.exec(`DELETE FROM labels WHERE id = ?`, label.ID)
	s.Equal([]string{factWithFormer("label", label.ID, newSlug)}, s.facts(), "a delete")
}

func (s *PageRefreshQueueSuite) TestLabelDelete_RecordsTheCascadedLabelLinks() {
	label := s.createLabel()
	release := s.createRelease()
	s.linkLabel(release.ID, label.ID)
	s.clearFacts()

	s.exec(`DELETE FROM labels WHERE id = ?`, label.ID)

	s.Equal(sortedStrings(
		factWithFormer("label", label.ID, *label.Slug),
		fact("label", label.ID),
		fact("release", release.ID),
	), s.distinctFacts())
}

// ──────────────────────────────────────────────
// Transactions, statements and failures
// ──────────────────────────────────────────────

func (s *PageRefreshQueueSuite) TestRolledBackWrite_LeavesNoFact() {
	artist := s.createArtist()
	release := s.createRelease(artist)
	s.clearFacts()

	rollback := fmt.Errorf("roll back")
	err := s.db.Transaction(func(tx *gorm.DB) error {
		s.Require().NoError(tx.Exec(`UPDATE releases SET title = 'Never' WHERE id = ?`, release.ID).Error)
		s.Require().NoError(tx.Exec(`UPDATE artists SET name = 'Never' WHERE id = ?`, artist.ID).Error)
		s.Require().NoError(tx.Exec(`DELETE FROM artist_releases WHERE release_id = ?`, release.ID).Error)
		return rollback
	})
	s.Require().ErrorIs(err, rollback)

	s.Empty(s.facts())
}

func (s *PageRefreshQueueSuite) TestMultiRowStatement_RecordsOneFactPerEntity() {
	a1, a2, a3 := s.createArtist(), s.createArtist(), s.createArtist()
	r1, r2 := s.createRelease(), s.createRelease()

	s.clearFacts()
	s.exec(`INSERT INTO release_external_links (release_id, platform, url) VALUES
	        (?, 'bandcamp', 'https://a.bandcamp.com/album/1'),
	        (?, 'spotify', 'https://open.spotify.com/album/1'),
	        (?, 'discogs', 'https://www.discogs.com/release/1')`, r1.ID, r1.ID, r1.ID)
	s.Equal([]string{fact("release", r1.ID)}, s.facts(), "three links on one release")

	s.clearFacts()
	s.exec(`INSERT INTO artist_releases (artist_id, release_id, role, position) VALUES
	        (?, ?, 'main', 0), (?, ?, 'main', 1), (?, ?, 'main', 2)`,
		a1.ID, r2.ID, a2.ID, r2.ID, a3.ID, r2.ID)
	s.Equal(sortedStrings(fact("release", r2.ID), fact("artist", a1.ID), fact("artist", a2.ID), fact("artist", a3.ID)),
		s.facts(), "three credits on one release")

	s.clearFacts()
	s.exec(`UPDATE releases SET description = 'same notes' WHERE id IN (?, ?)`, r1.ID, r2.ID)
	s.Equal(sortedStrings(fact("release", r1.ID), fact("release", r2.ID)), s.facts(), "two releases in one update")
}

// One fact when an account closes and one when it reopens, however it closes,
// and none for any other write to the row.
func (s *PageRefreshQueueSuite) TestAccountCloseAndReopen_RecordTheAccount() {
	var id uint
	s.Require().NoError(s.db.Raw(`INSERT INTO users (email, is_active) VALUES (?, TRUE) RETURNING id`,
		s.unique("account")+"@example.com").Scan(&id).Error)
	s.clearFacts()

	s.exec(`UPDATE users SET first_name = 'New', is_active = TRUE, deleted_at = NULL WHERE id = ?`, id)
	s.Empty(s.facts(), "an unchanged account state")
	for _, closeIt := range []func(){
		func() { testutil.DeactivateAccount(s.T(), s.db, id) },
		func() { testutil.SoftDeleteAccount(s.T(), s.db, id) },
	} {
		closeIt()
		s.Equal([]string{fact("user", id)}, s.facts())
		s.clearFacts()
		testutil.ReopenAccount(s.T(), s.db, id)
		s.Equal([]string{fact("user", id)}, s.facts())
		s.clearFacts()
	}

	testutil.FailInserts(s.T(), s.db, "page_refresh_queue")
	testutil.SoftDeleteAccount(s.T(), s.db, id)
	var open bool
	s.Require().NoError(s.db.Raw(`SELECT is_active FROM users WHERE id = ?`, id).Scan(&open).Error)
	s.False(open, "the account closed though its fact was refused")
}

// A failed fact must not fail the write: the write is the user's, the fact is
// a refresh hint whose loss the page lifetime bounds. testutil.FailInserts makes
// every insert into the queue raise.
func (s *PageRefreshQueueSuite) TestFailedQueueInsert_DoesNotFailTheWrite() {
	artist, label := s.createArtist(), s.createLabel()
	release := s.createRelease(artist)
	s.clearFacts()
	testutil.FailInserts(s.T(), s.db, "page_refresh_queue")

	created := s.createRelease(artist)
	var credits int64
	s.Require().NoError(s.db.Raw(`SELECT COUNT(*) FROM artist_releases WHERE release_id = ?`, created.ID).
		Scan(&credits).Error)
	s.Equal(int64(1), credits, "statement-level insert trigger path: the release and its credit committed")

	newTitle := "Survives " + s.unique("title")
	updated, err := s.releases.UpdateRelease(release.ID, &contracts.UpdateReleaseRequest{Title: &newTitle})
	s.Require().NoError(err, "row-level trigger path")
	s.Equal(newTitle, updated.Title)

	link, err := s.releases.AddExternalLink(release.ID, "bandcamp", "https://someband.bandcamp.com/album/z")
	s.Require().NoError(err, "statement-level trigger path")
	s.NotZero(link.ID)

	s.linkLabel(release.ID, label.ID)
	s.exec(`UPDATE artists SET name = ? WHERE id = ?`, "Survives "+s.unique("name"), artist.ID)
	s.Require().NoError(s.releases.DeleteRelease(release.ID), "delete with cascades")

	var remaining int64
	s.Require().NoError(s.db.Raw(`SELECT COUNT(*) FROM releases WHERE id = ?`, release.ID).Scan(&remaining).Error)
	s.Zero(remaining, "the delete committed")
	s.Empty(s.facts(), "every fact insert was refused")
}

// The table is shaped for shared.JobQueue: claim, finalize, reclaim and prune
// all address it with image_enrich_queue's vocabulary.
func (s *PageRefreshQueueSuite) TestJobQueueServesTheTable() {
	s.createRelease()
	s.Require().NotEmpty(s.facts())

	q := shared.NewJobQueue[catalogm.PageRefreshQueueItem](s.db, "page refresh queue", shared.QueueStatuses{
		Pending:    catalogm.PageRefreshStatusPending,
		Processing: catalogm.PageRefreshStatusProcessing,
		Failed:     catalogm.PageRefreshStatusFailed,
		Terminal:   []string{catalogm.PageRefreshStatusDone, catalogm.PageRefreshStatusFailed},
	}, nil)
	ctx := context.Background()

	claimed, err := q.Claim(ctx, 100)
	s.Require().NoError(err)
	s.Require().Len(claimed, len(s.facts()))

	// A stale claim goes back to pending and is claimed again.
	s.exec(`UPDATE page_refresh_queue SET updated_at = now() - interval '1 hour'`)
	q.ReclaimStale(ctx, time.Minute, "stranded")
	reclaimed, err := q.Claim(ctx, 100)
	s.Require().NoError(err)
	s.Require().Len(reclaimed, len(claimed))

	q.Finalize(ctx, shared.QueueRowIDs(reclaimed), map[string]interface{}{"status": catalogm.PageRefreshStatusDone})
	s.exec(`UPDATE page_refresh_queue SET updated_at = now() - interval '1 hour'`)
	s.Equal(int64(len(claimed)), q.PruneTerminal(ctx, time.Minute))
	s.Empty(s.facts())
}

// ──────────────────────────────────────────────
// Drift guards
// ──────────────────────────────────────────────

// pageRefreshTriggers is every trigger that writes page_refresh_queue, by
// table. A trigger added to or dropped from any table without this list
// changing fails TestRefreshTriggersArePinned by name.
var pageRefreshTriggers = map[string][]string{
	"artist_releases": {
		"artist_releases_page_refresh_on_delete",
		"artist_releases_page_refresh_on_insert",
		"artist_releases_page_refresh_on_update",
	},
	"artists": {
		"artists_page_refresh_on_delete",
		"artists_page_refresh_on_update",
	},
	"labels": {
		"labels_page_refresh_on_delete",
		"labels_page_refresh_on_update",
	},
	"release_external_links": {
		"release_external_links_page_refresh_on_delete",
		"release_external_links_page_refresh_on_insert",
		"release_external_links_page_refresh_on_update",
	},
	"release_labels": {
		"release_labels_page_refresh_on_delete",
		"release_labels_page_refresh_on_insert",
		"release_labels_page_refresh_on_update",
	},
	"releases": {
		"releases_page_refresh_on_delete",
		"releases_page_refresh_on_insert",
		"releases_page_refresh_on_update",
	},
	"users": {
		"users_page_refresh_on_account_state",
	},
}

// refreshTriggersInSchema reads, through db, every user trigger whose function
// writes page_refresh_queue, grouped by table and sorted.
func (s *PageRefreshQueueSuite) refreshTriggersInSchema(db *gorm.DB) map[string][]string {
	var rows []struct{ Tbl, Trigger string }
	s.Require().NoError(db.Raw(`
		SELECT c.relname AS tbl, t.tgname AS trigger
		FROM pg_trigger t
		JOIN pg_class c ON c.oid = t.tgrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_proc p ON p.oid = t.tgfoid
		WHERE NOT t.tgisinternal
		  AND n.nspname = current_schema()
		  AND p.prosrc LIKE '%page_refresh_queue%'
		ORDER BY 1, 2`).Scan(&rows).Error)
	out := map[string][]string{}
	for _, r := range rows {
		out[r.Tbl] = append(out[r.Tbl], r.Trigger)
	}
	return out
}

func (s *PageRefreshQueueSuite) TestRefreshTriggersArePinned() {
	s.Equal(pageRefreshTriggers, s.refreshTriggersInSchema(s.db),
		"the tables carrying page_refresh_queue triggers changed. Update pageRefreshTriggers, "+
			"and say in the migration which page reads the newly triggered table.")
}

// The guard above has to fail when a refresh trigger appears or disappears, so
// both directions are applied to the live schema and rolled back.
func (s *PageRefreshQueueSuite) TestRefreshTriggerGuardFailsOnDrift() {
	for name, ddl := range map[string]string{
		"a trigger added to an untriggered table": `CREATE TRIGGER artist_labels_page_refresh_on_insert
			AFTER INSERT ON artist_labels REFERENCING NEW TABLE AS new_rows
			FOR EACH STATEMENT EXECUTE FUNCTION page_refresh_enqueue_release_labels()`,
		"a trigger dropped from a triggered table": `DROP TRIGGER release_labels_page_refresh_on_update ON release_labels`,
	} {
		tx := s.db.Begin()
		s.Require().NoError(tx.Error)
		s.Require().NoError(tx.Exec(ddl).Error, name)
		s.NotEqualf(pageRefreshTriggers, s.refreshTriggersInSchema(tx), "the pin must notice %s", name)
		s.Require().NoError(tx.Rollback().Error)
	}
	s.Equal(pageRefreshTriggers, s.refreshTriggersInSchema(s.db), "the drift was rolled back")
}

// releaseDetailSources maps every JSON field of the release detail response,
// nested ones as parent.child, to the table column it is read from. The
// columns in releaseDetailBookkeeping are in the response but never record a
// fact: an id does not change, and created_at and updated_at are not shown on
// the release page.
var releaseDetailSources = map[string]string{
	"id":                      "releases.id",
	"title":                   "releases.title",
	"slug":                    "releases.slug",
	"release_type":            "releases.release_type",
	"release_year":            "releases.release_year",
	"release_date":            "releases.release_date",
	"cover_art_url":           "releases.cover_art_url",
	"cover_art_source":        "releases.cover_art_source",
	"cover_art_source_url":    "releases.cover_art_source_url",
	"description":             "releases.description",
	"created_at":              "releases.created_at",
	"updated_at":              "releases.updated_at",
	"artists.id":              "artists.id",
	"artists.slug":            "artists.slug",
	"artists.name":            "artists.name",
	"artists.role":            "artist_releases.role",
	"labels.id":               "labels.id",
	"labels.name":             "labels.name",
	"labels.slug":             "labels.slug",
	"labels.catalog_number":   "release_labels.catalog_number",
	"external_links.id":       "release_external_links.id",
	"external_links.platform": "release_external_links.platform",
	"external_links.url":      "release_external_links.url",
}

var releaseDetailBookkeeping = map[string]bool{
	"releases.id": true, "releases.created_at": true, "releases.updated_at": true,
	"artists.id": true, "labels.id": true, "release_external_links.id": true,
}

// releaseDetailOrderedBy is every column the release detail response is
// sorted by without showing it. A change reorders the page, so it is watched
// like a shown column.
var releaseDetailOrderedBy = []string{"artist_releases.position"}

// releaseDetailColumns is every table.column the release page depends on:
// the response's sources and its sort columns.
func releaseDetailColumns() []string {
	out := append([]string(nil), releaseDetailOrderedBy...)
	for _, source := range releaseDetailSources {
		out = append(out, source)
	}
	return out
}

// watchedColumns is table's columns the release page depends on, minus the
// bookkeeping ones: the columns whose change must record a fact.
func watchedColumns(table string) []string {
	var out []string
	for _, source := range releaseDetailColumns() {
		t, column, _ := strings.Cut(source, ".")
		if t == table && !releaseDetailBookkeeping[source] {
			out = append(out, column)
		}
	}
	sort.Strings(out)
	return out
}

// releaseDetailTables is every table the release page reads, sorted.
func releaseDetailTables() []string {
	seen := map[string]bool{}
	var out []string
	for _, source := range releaseDetailColumns() {
		table, _, _ := strings.Cut(source, ".")
		if !seen[table] {
			seen[table] = true
			out = append(out, table)
		}
	}
	sort.Strings(out)
	return out
}

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

// jsonFieldPaths lists the field names encoding/json writes for a struct type,
// nested ones as parent.child: an embedded struct's fields are promoted, an
// untagged exported field keeps its Go name, and a struct field (direct,
// pointed to, or in a slice) is descended into. A type that marshals itself,
// as time.Time does (embedded ones promote the method to the outer type), is
// one leaf, and so is a type already being walked, which ends a type that
// contains itself.
func jsonFieldPaths(t reflect.Type, prefix string) []string {
	return appendJSONFieldPaths(nil, t, prefix, map[reflect.Type]bool{})
}

func appendJSONFieldPaths(out []string, t reflect.Type, prefix string, onPath map[reflect.Type]bool) []string {
	if marshalsItself(t) || onPath[t] {
		return append(out, strings.TrimSuffix(prefix, "."))
	}
	onPath[t] = true
	defer delete(onPath, t)
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		ft := derefType(f.Type)
		if f.Anonymous && name == "" && ft.Kind() == reflect.Struct {
			out = appendJSONFieldPaths(out, ft, prefix, onPath)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if ft.Kind() == reflect.Slice || ft.Kind() == reflect.Array {
			ft = derefType(ft.Elem())
		}
		if ft.Kind() == reflect.Struct {
			out = appendJSONFieldPaths(out, ft, prefix+name+".", onPath)
			continue
		}
		out = append(out, prefix+name)
	}
	return out
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func marshalsItself(t reflect.Type) bool {
	pt := reflect.PointerTo(t)
	return pt.Implements(jsonMarshalerType) || pt.Implements(textMarshalerType)
}

// jsonFieldPaths has to list what encoding/json actually writes, or the
// response guard below misses fields.
func TestJSONFieldPaths_ListsWhatEncodingJSONWrites(t *testing.T) {
	type inner struct {
		A string `json:"a"`
	}
	type Embedded struct {
		E string `json:"e"`
	}
	type sample struct {
		Embedded
		Tagged   string `json:"tagged,omitempty"`
		Untagged string
		Skipped  string    `json:"-"`
		When     time.Time `json:"when"`
		One      *inner    `json:"one"`
		Many     []*inner  `json:"many"`
	}
	value := sample{Tagged: "x", Skipped: "x", One: &inner{}, Many: []*inner{{}}}

	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(encoded, &decoded))

	var written []string
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, child := range v {
				walk(prefix+k+".", child)
			}
		case []any:
			walk(prefix, v[0])
		default:
			written = append(written, strings.TrimSuffix(prefix, "."))
		}
	}
	walk("", decoded)

	assert.ElementsMatch(t, written, jsonFieldPaths(reflect.TypeOf(value), ""))

	// An embedded marshaler writes the whole value, so the struct is one leaf.
	assert.Equal(t, []string{""}, jsonFieldPaths(reflect.TypeOf(struct{ time.Time }{}), ""))

	type node struct {
		Name     string `json:"name"`
		Children []node `json:"children"`
	}
	assert.ElementsMatch(t, []string{"name", "children"}, jsonFieldPaths(reflect.TypeOf(node{}), ""),
		"a type that contains itself ends at the repeat")
}

// A field added to the release detail response has to be given a source here;
// every table a source names has to carry refresh triggers; and a releases,
// artists or labels column the page depends on has to be watched by that
// table's update trigger.
func (s *PageRefreshQueueSuite) TestReleaseRefreshColumnsMatchTheDetailResponse() {
	fields := jsonFieldPaths(reflect.TypeOf(contracts.ReleaseDetailResponse{}), "")
	declared := make([]string, 0, len(releaseDetailSources))
	for field := range releaseDetailSources {
		declared = append(declared, field)
	}
	s.ElementsMatch(fields, declared,
		"ReleaseDetailResponse's fields changed. Give each new field the column it is read from in "+
			"releaseDetailSources, then make TestEachWatchedColumn_RecordsTheRowsFacts pass.")

	for _, table := range releaseDetailTables() {
		s.Containsf(pageRefreshTriggers, table,
			"the release page reads %s, which has no refresh triggers: add them in a migration", table)
	}

	// The row-level update triggers name their columns, checked here; the
	// statement-level junction triggers compare columns inside their
	// functions, which TestEachWatchedColumn_RecordsTheRowsFacts checks by
	// changing each one.
	for _, table := range []string{"releases", "artists", "labels"} {
		trigger := table + "_page_refresh_on_update"
		var columns []string
		s.Require().NoError(s.db.Raw(`
			SELECT a.attname
			FROM pg_trigger t
			JOIN pg_attribute a ON a.attrelid = t.tgrelid AND a.attnum = ANY (t.tgattr::int2[])
			WHERE t.tgname = ? AND t.tgrelid = ?::regclass`, trigger, table).Scan(&columns).Error)
		s.ElementsMatchf(watchedColumns(table), columns,
			"%s watches the wrong columns for what the release page reads from %s", trigger, table)
	}
}
