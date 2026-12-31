package catalog

import (
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// createMusicBrainzAlbum creates one dated twenty days from now, by the artists.
func (s *ArtistDeleteRefsSuite) createMusicBrainzAlbum(id uint, change func(*MusicBrainzAlbum), artists ...uint) (MusicBrainzAlbum, error) {
	day := time.Now().UTC().AddDate(0, 0, 20)
	date, year := day.Format(time.DateOnly), day.Year()
	album := MusicBrainzAlbum{Announce: true, ReleaseID: id, ReleaseGroupID: fmt.Sprintf("70000000-0000-4000-8000-%012d", id), Title: fmt.Sprintf("Album %d", id),
		Type: catalogm.ReleaseTypeEP, ReleaseDate: &date, ReleaseYear: &year}
	for _, a := range artists {
		album.Artists = append(album.Artists, contracts.CreateReleaseArtistEntry{ArtistID: a, Role: "main"})
	}
	if change != nil {
		change(&album)
	}
	s.T().Cleanup(func() {
		s.db.Exec("DELETE FROM release_labels WHERE release_id = ?", id)
		s.db.Exec("DELETE FROM releases WHERE id = ?", id)
	})
	return album, s.db.Transaction(func(tx *gorm.DB) error { return CreateMusicBrainzAlbumsTx(tx, []MusicBrainzAlbum{album}) })
}

func (s *ArtistDeleteRefsSuite) TestCreateMusicBrainzAlbum() {
	s.T().Setenv("ENABLE_IMAGE_ENRICH_SWEEP", "1")
	sun, fan := s.seedArtist("Sun"), s.seedFixtures()
	s.seedArtistRefRow("user_bookmarks", sun.ID, fan)
	label := catalogm.Label{Name: "Sacred", Slug: ptrTo("sacred-mb-album")}
	s.Require().NoError(s.db.Create(&label).Error)
	s.T().Cleanup(func() { s.db.Delete(&label) })

	created, err := s.createMusicBrainzAlbum(900001, func(a *MusicBrainzAlbum) { a.LabelID = &label.ID }, sun.ID)
	s.Require().NoError(err)
	var r catalogm.Release
	s.Require().NoError(s.db.First(&r, 900001).Error)
	s.Equal([]any{"Album 900001", "album-900001", catalogm.ReleaseTypeEP, created.ReleaseGroupID, "musicbrainz"},
		[]any{r.Title, *r.Slug, r.ReleaseType, *r.MusicBrainzReleaseGroupID, *r.DataSource})
	s.True(r.CreatedAt.Equal(r.UpdatedAt), "an undo tells by it that nobody wrote the row since")
	var said catalogm.ReleaseLabelAssertion
	s.Require().NoError(s.db.First(&said, "release_id = ?", r.ID).Error)
	s.Equal([]any{label.ID, "musicbrainz"}, []any{said.LabelID, said.Source})
	s.Nil(said.AssertedByUserID)
	s.NotNil(said.CreatedAt)

	thisYear := time.Now().UTC().Year()
	_, err = s.createMusicBrainzAlbum(900002, func(a *MusicBrainzAlbum) {
		a.ReleaseDate, a.ReleaseYear = nil, &thisYear
		a.Announce = a.Announceable(time.Now())
	}, sun.ID)
	s.Require().NoError(err)
	long := time.Now().UTC().AddDate(-1, 0, 0).Format(time.DateOnly)
	_, err = s.createMusicBrainzAlbum(900003, func(a *MusicBrainzAlbum) {
		a.ReleaseDate = &long
		a.Announce = a.Announceable(time.Now())
	}, sun.ID)
	s.Require().NoError(err)
	var told []uint
	s.Require().NoError(s.db.Raw("SELECT release_id FROM artist_release_alert_batch ORDER BY release_id").Scan(&told).Error)
	s.Equal([]uint{900001}, told, "not one with a year alone, which ReleaseAnnounceable calls new, and not an old one")

	var jobs int64
	s.Require().NoError(s.db.Table("image_enrich_queue").Where("entity_type = 'release'").Count(&jobs).Error)
	s.Zero(jobs, "no cover is looked for")

	for name, change := range map[string]func(*MusicBrainzAlbum){
		"no id":          func(a *MusicBrainzAlbum) { a.ReleaseID = 0 },
		"no title":       func(a *MusicBrainzAlbum) { a.Title = " " },
		"no artist":      func(a *MusicBrainzAlbum) { a.Artists = nil },
		"a malformed id": func(a *MusicBrainzAlbum) { a.ReleaseGroupID = "x" },
		"news by a year": func(a *MusicBrainzAlbum) { a.ReleaseDate = nil },
		"an id we have":  func(a *MusicBrainzAlbum) { a.ReleaseGroupID = created.ReleaseGroupID },
	} {
		_, err := s.createMusicBrainzAlbum(900004, change, sun.ID)
		s.Error(err, name)
	}
}

func ptrTo[T any](v T) *T { return &v }

// The slugs of one call are those that a release by release create would give.
func (s *ArtistDeleteRefsSuite) TestCreateMusicBrainzAlbumsGivesEachItsOwnSlug() {
	sun := s.seedArtist("Sun")
	for i, slug := range []string{"kite", "kite-3", "kitesurf"} {
		s.Require().NoError(s.db.Create(&catalogm.Release{ID: uint(900020 + i), Title: slug, Slug: &slug}).Error)
	}
	defer s.db.Exec("DELETE FROM releases WHERE id BETWEEN 900020 AND 900040")
	var albums []MusicBrainzAlbum
	for i, title := range []string{"Kite", "KITE!", "Kite 2", "Gnosis", "Gnosis"} {
		id := uint(900030 + i)
		albums = append(albums, MusicBrainzAlbum{ReleaseID: id, ReleaseGroupID: fmt.Sprintf("70000000-0000-4000-8000-%012d", id), Title: title, Type: catalogm.ReleaseTypeLP,
			Artists: []contracts.CreateReleaseArtistEntry{{ArtistID: sun.ID}}})
	}
	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error { return CreateMusicBrainzAlbumsTx(tx, albums) }))
	var slugs []string
	s.Require().NoError(s.db.Raw("SELECT slug FROM releases WHERE id >= 900030 ORDER BY id").Scan(&slugs).Error)
	s.Equal([]string{"kite-2", "kite-4", "kite-2-2", "gnosis", "gnosis-2"}, slugs)
}

// A trigger stands in for a person who saves the release while it is deleted.
func (s *ArtistDeleteRefsSuite) TestDeleteUnreferencedReleasesLooksAgainAfterTheDelete() {
	release, err := s.createMusicBrainzAlbum(900050, nil, s.seedArtist("Moon").ID)
	s.Require().NoError(err)
	s.Require().NoError(s.db.Exec(fmt.Sprintf(`
CREATE FUNCTION save_deleted() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action) VALUES (%d, 'release', OLD.id, 'save'); RETURN NULL; END $$;
CREATE TRIGGER save_deleted AFTER DELETE ON releases FOR EACH ROW EXECUTE FUNCTION save_deleted()`, s.seedUser("saver@test.com").ID)).Error)
	defer s.db.Exec("DROP TRIGGER save_deleted ON releases; DROP FUNCTION save_deleted")
	err = s.db.Transaction(func(tx *gorm.DB) error { return DeleteUnreferencedReleases(tx, []uint{release.ReleaseID}) })
	s.ErrorContains(err, "release 900050 has rows in user_bookmarks by now")
	s.NoError(s.db.First(&catalogm.Release{}, release.ReleaseID).Error)
}

// Every table of the inventory that a person writes to keeps an undo away from the
// release, and so do a link and a play.
func (s *ArtistDeleteRefsSuite) TestReleaseReferencesFindsEveryInventoriedTable() {
	release, err := s.createMusicBrainzAlbum(900010, nil, s.seedArtist("Moon").ID)
	s.Require().NoError(err)
	refuses := func(table string) {
		refs, err := ReleaseReferences(s.db, []uint{release.ReleaseID, 900011})
		s.Require().NoError(err)
		s.Equal(map[uint][]string{release.ReleaseID: {table}}, refs)
		s.ErrorContains(DeleteUnreferencedReleases(s.db, []uint{release.ReleaseID}), table)
	}
	for _, ref := range entityRefsWalkedOnDelete() {
		if goesWithTheEntity(ref.table) {
			continue
		}
		s.Run(ref.table, func() {
			artist := s.seedArtist("Refs " + ref.table)
			s.seedArtistRefRow(ref.table, artist.ID, s.seedFixtures())
			res := s.db.Exec(fmt.Sprintf("UPDATE %s SET entity_type = 'release', %s = ? WHERE entity_type = 'artist' AND %[2]s = ?", ref.table, ref.idCol), release.ReleaseID, artist.ID)
			s.Require().NoError(res.Error)
			s.Require().Equal(int64(1), res.RowsAffected)
			refuses(ref.table)
			s.Require().NoError(s.db.Exec(fmt.Sprintf("DELETE FROM %s WHERE entity_type = 'release'", ref.table)).Error)
		})
	}
	s.Require().NoError(s.db.Exec("INSERT INTO release_external_links (release_id, platform, url) VALUES (?, 'bandcamp', 'https://moon.bandcamp.com/album/a')", release.ReleaseID).Error)
	refuses("release_external_links")
	s.Require().NoError(s.db.Exec("DELETE FROM release_external_links").Error)

	s.Require().NoError(s.db.Exec("INSERT INTO image_enrich_queue (entity_type, entity_id) VALUES ('release', ?)", release.ReleaseID).Error)
	undo := func(ids ...uint) error {
		return s.db.Transaction(func(tx *gorm.DB) error { return DeleteUnreferencedReleases(tx, ids) })
	}
	s.ErrorContains(undo(release.ReleaseID, 900011), "1 releases deleted, not 2")
	s.Require().NoError(undo(release.ReleaseID))
	var jobs int64
	s.Require().NoError(s.db.Table("image_enrich_queue").Where("entity_type = 'release'").Count(&jobs).Error)
	s.Zero(jobs, "our jobs' rows about a release go with it")
}

// A table that gets a foreign key to releases must be looked at by
// ReleaseReferences, or be part of a release as those of the second group are.
func (s *ArtistDeleteRefsSuite) TestEveryForeignKeyToReleasesIsKnown() {
	var tables []string
	s.Require().NoError(s.db.Raw("SELECT DISTINCT conrelid::regclass::text FROM pg_constraint WHERE contype = 'f' AND confrelid = 'releases'::regclass").Scan(&tables).Error)
	slices.Sort(tables)
	known := append([]string{"release_external_links", "radio_plays"}, "artist_releases", "release_labels", "artist_release_alert_batch", "label_release_alert_batch")
	slices.Sort(known)
	s.Equal(known, tables)
}
