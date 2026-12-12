package catalog

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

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

func sorted(in ...string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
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

	s.Equal(sorted(fact("release", release.ID), fact("artist", a1.ID), fact("artist", a2.ID)),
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

// Every column the trigger watches, changed on its own, records exactly one
// fact. Iterating releaseRefreshColumns means a column added to the pin must
// also fire, or this fails by name.
func (s *PageRefreshQueueSuite) TestReleaseEachPublicColumn_RecordsOneFact() {
	release := s.createRelease()
	newValue := map[string]any{
		"title":                "Retitled " + s.unique("title"),
		"slug":                 s.unique("slug"),
		"release_type":         "ep",
		"release_year":         1999,
		"release_date":         "1999-09-09",
		"cover_art_url":        "https://example.com/cover.jpg",
		"cover_art_source":     "user",
		"cover_art_source_url": "https://example.com/source",
		"description":          "liner notes",
	}
	for _, column := range releaseRefreshColumns {
		value, ok := newValue[column]
		s.Require().Truef(ok, "no new value for releases.%s; add one above", column)

		var before string
		s.Require().NoError(s.db.Raw(`SELECT slug FROM releases WHERE id = ?`, release.ID).Scan(&before).Error)
		s.clearFacts()

		// #nosec G201 -- column comes from the pinned list in this file.
		s.exec(fmt.Sprintf(`UPDATE releases SET %s = ? WHERE id = ?`, column), value, release.ID)

		want := fact("release", release.ID)
		if column == "slug" {
			want = factWithFormer("release", release.ID, before)
		}
		s.Equalf([]string{want}, s.facts(), "changing releases.%s", column)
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
	            data_source = 'test', source_confidence = 0.5, last_verified_at = now()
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

	s.Equal(sorted(
		factWithFormer("release", release.ID, release.Slug), // the release row
		fact("release", release.ID),                         // its cascaded links
		fact("artist", artist.ID),                           // the cascaded credit
		fact("label", label.ID),                             // the cascaded label link
	), s.distinctFacts())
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

	for column, value := range map[string]string{
		"url":      "https://someband.bandcamp.com/album/y",
		"platform": "spotify",
	} {
		s.clearFacts()
		// #nosec G201 -- column comes from the literal map above.
		s.exec(fmt.Sprintf(`UPDATE release_external_links SET %s = ? WHERE id = ?`, column), value, link.ID)
		s.Equalf([]string{fact("release", release.ID)}, s.facts(), "changing %s", column)
	}

	other := s.createRelease()
	s.clearFacts()
	s.exec(`UPDATE release_external_links SET release_id = ? WHERE id = ?`, other.ID, link.ID)
	s.Equal(sorted(fact("release", release.ID), fact("release", other.ID)), s.distinctFacts(),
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
	s.Equal(sorted(fact("release", release.ID), fact("label", label.ID)), s.facts(), "adding")

	s.clearFacts()
	s.exec(`UPDATE release_labels SET catalog_number = catalog_number WHERE release_id = ?`, release.ID)
	s.Empty(s.facts(), "a same-value re-save")

	s.clearFacts()
	s.exec(`UPDATE release_labels SET catalog_number = 'CAT-001' WHERE release_id = ?`, release.ID)
	s.Equal(sorted(fact("release", release.ID), fact("label", label.ID)), s.facts(), "catalog number")

	s.clearFacts()
	s.exec(`UPDATE release_labels SET label_id = ? WHERE release_id = ?`, other.ID, release.ID)
	s.Equal(sorted(fact("release", release.ID), fact("label", label.ID), fact("label", other.ID)),
		s.facts(), "re-pointing names both labels")

	s.clearFacts()
	s.exec(`DELETE FROM release_labels WHERE release_id = ?`, release.ID)
	s.Equal(sorted(fact("release", release.ID), fact("label", other.ID)), s.facts(), "removing")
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
	s.Equal(sorted(fact("release", release.ID), fact("artist", a1.ID)), s.facts(), "adding a credit")

	s.clearFacts()
	s.exec(`UPDATE artist_releases SET artist_id = ? WHERE artist_id = ? AND release_id = ?`,
		a2.ID, a1.ID, release.ID)
	s.Equal(sorted(fact("release", release.ID), fact("artist", a1.ID), fact("artist", a2.ID)),
		s.facts(), "re-pointing a credit names the artist it left and the one it joined")

	for column, value := range map[string]any{"role": "producer", "position": 3} {
		s.clearFacts()
		// #nosec G201 -- column comes from the literal map above.
		s.exec(fmt.Sprintf(`UPDATE artist_releases SET %s = ? WHERE release_id = ?`, column), value, release.ID)
		s.Equalf(sorted(fact("release", release.ID), fact("artist", a2.ID)), s.facts(), "changing %s", column)
	}

	s.clearFacts()
	s.exec(`UPDATE artist_releases SET role = role, position = position WHERE release_id = ?`, release.ID)
	s.Empty(s.facts(), "a same-value re-save")

	s.clearFacts()
	s.exec(`DELETE FROM artist_releases WHERE release_id = ?`, release.ID)
	s.Equal(sorted(fact("release", release.ID), fact("artist", a2.ID)), s.facts(), "removing a credit")
}

// A merge re-points credits with raw SQL and deletes the loser. The facts it
// leaves name both artists and every release whose credits moved, the loser
// with the slug its page was served at; facts queued before the merge still
// name the loser (merges leave the queue alone, see entityChangeFactTables).
func (s *PageRefreshQueueSuite) TestArtistMerge_RecordsBothArtistsAndTheirReleases() {
	winner, loser := s.createArtist(), s.createArtist()
	release := s.createRelease(loser)
	s.clearFacts()

	queuedBefore := "Renamed " + s.unique("name")
	s.exec(`UPDATE artists SET name = ? WHERE id = ?`, queuedBefore, loser.ID)

	_, err := s.artists.MergeArtists(winner.ID, loser.ID)
	s.Require().NoError(err)

	got := s.distinctFacts()
	for _, want := range []string{
		fact("artist", loser.ID), // the rename queued before the merge, untouched
		factWithFormer("artist", loser.ID, *loser.Slug),
		fact("artist", winner.ID),
		fact("release", release.ID),
	} {
		s.Contains(got, want)
	}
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

	s.Require().NoError(s.artists.DeleteArtist(artist.ID, deleteAsAdmin()))

	s.Equal(sorted(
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
	s.Equal(sorted(fact("release", r2.ID), fact("artist", a1.ID), fact("artist", a2.ID), fact("artist", a3.ID)),
		s.facts(), "three credits on one release")

	s.clearFacts()
	s.exec(`UPDATE releases SET description = 'same notes' WHERE id IN (?, ?)`, r1.ID, r2.ID)
	s.Equal(sorted(fact("release", r1.ID), fact("release", r2.ID)), s.facts(), "two releases in one update")
}

// A failed fact must not fail the write: the write is the user's, the fact is
// a refresh hint whose loss the page lifetime bounds. testutil.FailInserts makes
// every insert into the queue raise.
func (s *PageRefreshQueueSuite) TestFailedQueueInsert_DoesNotFailTheWrite() {
	artist, label := s.createArtist(), s.createLabel()
	release := s.createRelease(artist)
	s.clearFacts()
	testutil.FailInserts(s.T(), s.db, "page_refresh_queue")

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

// releaseRefreshColumns are the releases columns the release detail response
// reads and the update trigger watches.
var releaseRefreshColumns = []string{
	"title", "slug", "release_type", "release_year", "release_date",
	"cover_art_url", "cover_art_source", "cover_art_source_url", "description",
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
	"artists.id": true, "labels.id": true,
}

// jsonFieldPaths lists a struct's JSON field names, descending into slices of
// structs as parent.child.
func jsonFieldPaths(t reflect.Type, prefix string) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		ft := f.Type
		if ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Struct {
			out = append(out, jsonFieldPaths(ft.Elem(), prefix+name+".")...)
			continue
		}
		out = append(out, prefix+name)
	}
	return out
}

// A field added to the release detail response has to be given a source here,
// and a releases, artists or labels column given a source has to be watched by
// that table's update trigger.
func (s *PageRefreshQueueSuite) TestReleaseRefreshColumnsMatchTheDetailResponse() {
	fields := jsonFieldPaths(reflect.TypeOf(contracts.ReleaseDetailResponse{}), "")
	declared := make([]string, 0, len(releaseDetailSources))
	for field := range releaseDetailSources {
		declared = append(declared, field)
	}
	s.ElementsMatch(fields, declared,
		"ReleaseDetailResponse's fields changed. Give each new field the column it is read from in "+
			"releaseDetailSources; if that column is on a table with no refresh trigger, the trigger "+
			"set has to grow too.")

	watched := map[string][]string{}
	for _, source := range releaseDetailSources {
		if releaseDetailBookkeeping[source] {
			continue
		}
		table, column, _ := strings.Cut(source, ".")
		watched[table] = append(watched[table], column)
	}
	s.ElementsMatch(releaseRefreshColumns, watched["releases"], "releaseRefreshColumns")

	for table, trigger := range map[string]string{
		"releases": "releases_page_refresh_on_update",
		"artists":  "artists_page_refresh_on_update",
		"labels":   "labels_page_refresh_on_update",
	} {
		var columns []string
		s.Require().NoError(s.db.Raw(`
			SELECT a.attname
			FROM pg_trigger t
			JOIN pg_attribute a ON a.attrelid = t.tgrelid AND a.attnum = ANY (t.tgattr::int2[])
			WHERE t.tgname = ? AND t.tgrelid = ?::regclass`, trigger, table).Scan(&columns).Error)
		s.ElementsMatchf(watched[table], columns,
			"%s watches the wrong columns for what the release page reads from %s", trigger, table)
	}
}
