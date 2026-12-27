package catalog

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// EntityFormerSlugsSuite exercises entity_former_slugs end to end against a
// fully migrated database: the slug triggers, the merges that write it, the
// inventory re-point and delete sweep that maintain it, and the probe reads.
type EntityFormerSlugsSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	probe  *EntityExistenceService
	seq    int
}

func TestEntityFormerSlugsIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(EntityFormerSlugsSuite))
}

func (s *EntityFormerSlugsSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	s.probe = NewEntityExistenceService(s.db, NewSceneService(s.db))
}

func (s *EntityFormerSlugsSuite) TearDownSuite() {
	s.testDB.Cleanup()
}

func (s *EntityFormerSlugsSuite) SetupTest() {
	sqlDB, err := s.db.DB()
	s.Require().NoError(err)
	for _, stmt := range []string{
		"DELETE FROM audit_logs",
		"DELETE FROM entity_former_slugs",
		"DELETE FROM show_artists",
		"DELETE FROM show_venues",
		"DELETE FROM shows",
		"DELETE FROM releases",
		"DELETE FROM labels",
		"DELETE FROM festivals",
		"DELETE FROM tags",
		"DELETE FROM artist_aliases",
		"DELETE FROM artists",
		"DELETE FROM venues",
	} {
		_, err := sqlDB.Exec(stmt)
		s.Require().NoError(err, stmt)
	}
}

// ──────────────────────────────────────────────
// Fixtures
// ──────────────────────────────────────────────

// slug returns a slug unique to this run, so no fixture can collide with a row
// another test left behind.
func (s *EntityFormerSlugsSuite) slug(label string) string {
	s.seq++
	return fmt.Sprintf("%s-%d-%d", label, s.seq, time.Now().UnixNano())
}

func (s *EntityFormerSlugsSuite) createVenue(slug string) *catalogm.Venue {
	v := &catalogm.Venue{Name: "Room " + s.slug("name"), Slug: &slug, City: "Phoenix", State: "AZ"}
	s.Require().NoError(s.db.Create(v).Error)
	return v
}

func (s *EntityFormerSlugsSuite) createArtist(slug string) *catalogm.Artist {
	a := &catalogm.Artist{Name: "Band " + s.slug("name"), Slug: &slug}
	s.Require().NoError(s.db.Create(a).Error)
	return a
}

func (s *EntityFormerSlugsSuite) createShow(slug string) *catalogm.Show {
	show := &catalogm.Show{
		Title:     "Show " + slug,
		Slug:      &slug,
		EventDate: time.Now().UTC().Add(72 * time.Hour).Truncate(time.Microsecond),
		Status:    catalogm.ShowStatusApproved,
	}
	s.Require().NoError(s.db.Create(show).Error)
	return show
}

func (s *EntityFormerSlugsSuite) createRelease(slug string) *catalogm.Release {
	r := &catalogm.Release{Title: "Record " + s.slug("title"), Slug: &slug}
	s.Require().NoError(s.db.Create(r).Error)
	return r
}

func (s *EntityFormerSlugsSuite) createLabel(slug string) *catalogm.Label {
	l := &catalogm.Label{Name: "Label " + s.slug("name"), Slug: &slug}
	s.Require().NoError(s.db.Create(l).Error)
	return l
}

func (s *EntityFormerSlugsSuite) createFestival(slug string) *catalogm.Festival {
	f := &catalogm.Festival{
		Name: "Fest " + s.slug("name"), Slug: slug, SeriesSlug: s.slug("series"),
		EditionYear: 2027, StartDate: "2027-06-04", EndDate: "2027-06-06",
	}
	s.Require().NoError(s.db.Create(f).Error)
	return f
}

func (s *EntityFormerSlugsSuite) createTag(slug string) *catalogm.Tag {
	t := &catalogm.Tag{Name: "Tag " + s.slug("name"), Slug: slug, Category: catalogm.TagCategoryGenre}
	s.Require().NoError(s.db.Create(t).Error)
	return t
}

// createBilledShow is createShow at venue with artist billed, so the show has
// the dedup keys a venue merge reads.
func (s *EntityFormerSlugsSuite) createBilledShow(slug string, venue *catalogm.Venue, artist *catalogm.Artist, date time.Time) *catalogm.Show {
	show := &catalogm.Show{Title: "Show " + slug, Slug: &slug, EventDate: date, Status: catalogm.ShowStatusApproved}
	s.Require().NoError(s.db.Create(show).Error)
	s.Require().NoError(s.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venue.ID}).Error)
	d, vid := date, venue.ID
	s.Require().NoError(s.db.Create(&catalogm.ShowArtist{
		ShowID: show.ID, ArtistID: artist.ID, Position: 0, SetType: "performer", EventDate: &d, VenueID: &vid,
	}).Error)
	return show
}

// family is one entity family with a way to seed a row and change its slug,
// so the trigger cases run against every table that keeps former slugs.
type family struct {
	prefix string
	table  string
	create func(slug string) uint
	// remove deletes the entity through its service's delete path.
	remove func(id uint) error
	// slugNotNull is true where the slug column is NOT NULL.
	slugNotNull bool
}

func (s *EntityFormerSlugsSuite) families() []family {
	return []family{
		{
			prefix: "shows", table: "shows",
			create: func(slug string) uint { return s.createShow(slug).ID },
			remove: func(id uint) error { return NewShowService(s.db).DeleteShow(id) },
		},
		{
			prefix: "venues", table: "venues",
			create: func(slug string) uint { return s.createVenue(slug).ID },
			remove: func(id uint) error { return NewVenueService(s.db).DeleteVenue(id) },
		},
		{
			prefix: "artists", table: "artists",
			create: func(slug string) uint { return s.createArtist(slug).ID },
			remove: func(id uint) error {
				return NewArtistService(s.db).DeleteArtist(id, contracts.EntityDeleteActor{UserID: 1, IsAdmin: true})
			},
		},
		{
			prefix: "releases", table: "releases",
			create: func(slug string) uint { return s.createRelease(slug).ID },
			remove: func(id uint) error { return NewReleaseService(s.db).DeleteRelease(id) },
		},
		{
			prefix: "labels", table: "labels",
			create: func(slug string) uint { return s.createLabel(slug).ID },
			remove: func(id uint) error { return NewLabelService(s.db).DeleteLabel(id) },
		},
		{
			prefix: "festivals", table: "festivals", slugNotNull: true,
			create: func(slug string) uint { return s.createFestival(slug).ID },
			remove: func(id uint) error { return NewFestivalService(s.db).DeleteFestival(id) },
		},
		{
			prefix: "tags", table: "tags", slugNotNull: true,
			create: func(slug string) uint { return s.createTag(slug).ID },
			remove: func(id uint) error { return NewTagService(s.db).DeleteTag(id) },
		},
	}
}

func (s *EntityFormerSlugsSuite) setSlug(table string, id uint, slug any) {
	s.Require().NoError(s.trySetSlug(table, id, slug))
}

func (s *EntityFormerSlugsSuite) trySetSlug(table string, id uint, slug any) error {
	// #nosec G201 -- table is one of the literals in families().
	return s.db.Exec(fmt.Sprintf("UPDATE %s SET slug = ? WHERE id = ?", table), slug, id).Error
}

// formerRowsOf counts the rows naming entity id of entityType.
func (s *EntityFormerSlugsSuite) formerRowsOf(entityType string, id uint) int64 {
	var n int64
	s.Require().NoError(s.db.Raw(
		"SELECT COUNT(*) FROM entity_former_slugs WHERE entity_type = ? AND entity_id = ?",
		entityType, id).Scan(&n).Error)
	return n
}

// formerRow is the entity id a former slug names, or 0 when no row holds it.
func (s *EntityFormerSlugsSuite) formerRow(entityType, slug string) uint {
	var id uint
	s.Require().NoError(s.db.Raw(
		"SELECT entity_id FROM entity_former_slugs WHERE entity_type = ? AND former_slug = ?",
		entityType, slug).Scan(&id).Error)
	return id
}

// served is what the probe answers for a segment: whether the live lookup hits,
// and the current slug a miss resolves to.
func (s *EntityFormerSlugsSuite) served(prefix, segment string) (live bool, current string) {
	live, err := s.probe.Exists(prefix, segment)
	s.Require().NoError(err)
	if live {
		return true, ""
	}
	current, err = s.probe.CurrentSlugForFormerSlug(prefix, segment)
	s.Require().NoError(err)
	return false, current
}

// entityTypeOfPrefix is the entity_type value the family at a probe prefix
// records, written out so the tests do not read the code they check.
var entityTypeOfPrefix = map[string]string{
	"shows": "show", "venues": "venue", "artists": "artist",
	"releases": "release", "labels": "label", "festivals": "festival", "tags": "tag",
}

// ──────────────────────────────────────────────
// Slug changes (the triggers)
// ──────────────────────────────────────────────

func (s *EntityFormerSlugsSuite) TestSlugChangeIsRecordedAndResolves() {
	for _, f := range s.families() {
		s.Run(f.prefix, func() {
			oldSlug, newSlug := s.slug("old"), s.slug("new")
			id := f.create(oldSlug)
			s.setSlug(f.table, id, newSlug)

			s.Equal(id, s.formerRow(entityTypeOfPrefix[f.prefix], oldSlug))
			live, current := s.served(f.prefix, oldSlug)
			s.False(live, "the old slug is no longer live")
			s.Equal(newSlug, current)

			live, _ = s.served(f.prefix, newSlug)
			s.True(live, "the new slug is live")
		})
	}
}

func (s *EntityFormerSlugsSuite) TestRenameChainResolvesInOneHop() {
	for _, f := range s.families() {
		s.Run(f.prefix, func() {
			a, b, c := s.slug("a"), s.slug("b"), s.slug("c")
			id := f.create(a)
			s.setSlug(f.table, id, b)
			s.setSlug(f.table, id, c)

			for _, former := range []string{a, b} {
				_, current := s.served(f.prefix, former)
				s.Equalf(c, current, "%s resolves to the live slug", former)
			}
		})
	}
}

func (s *EntityFormerSlugsSuite) TestChangingBackRemovesTheRow() {
	for _, f := range s.families() {
		s.Run(f.prefix, func() {
			a, b := s.slug("a"), s.slug("b")
			id := f.create(a)
			s.setSlug(f.table, id, b)
			s.setSlug(f.table, id, a)

			s.Zero(s.formerRow(entityTypeOfPrefix[f.prefix], a), "the live entity owns its slug again")
			live, _ := s.served(f.prefix, a)
			s.True(live)
			_, current := s.served(f.prefix, b)
			s.Equal(a, current, "the slug it left in between redirects back")
		})
	}
}

// Only a change to a different non-empty value is a URL change: an unchanged,
// emptied or cleared slug records nothing, and an empty slug is never recorded
// as a former one. A family whose slug is NOT NULL refuses the clear.
func (s *EntityFormerSlugsSuite) TestOnlyAChangeToANonEmptySlugIsRecorded() {
	for _, f := range s.families() {
		s.Run(f.prefix, func() {
			entityType := entityTypeOfPrefix[f.prefix]
			a, b := s.slug("a"), s.slug("b")
			id := f.create(a)
			s.setSlug(f.table, id, a)
			s.Zero(s.formerRowsOf(entityType, id), "an unchanged slug records nothing")
			s.setSlug(f.table, id, "")
			s.Zero(s.formerRowsOf(entityType, id), "an emptied slug records nothing")
			s.setSlug(f.table, id, b)
			s.Zero(s.formerRowsOf(entityType, id), "a slug set from empty records nothing")

			err := s.trySetSlug(f.table, id, nil)
			if f.slugNotNull {
				s.Error(err, "the schema refuses a NULL slug")
				return
			}
			s.Require().NoError(err)
			s.Zero(s.formerRowsOf(entityType, id), "a cleared slug records nothing")
		})
	}
}

// A live entity always wins a slug: taking one that is a former slug, by
// insert or by update, removes the row, so the slug answers for the new
// entity now and does not resurface when that entity goes.
func (s *EntityFormerSlugsSuite) TestAFreedSlugTakenByANewEntityBelongsToIt() {
	for _, f := range s.families() {
		s.Run(f.prefix, func() {
			entityType := entityTypeOfPrefix[f.prefix]
			a, b := s.slug("a"), s.slug("b")
			first := f.create(a)
			s.setSlug(f.table, first, b)
			s.Require().Equal(first, s.formerRow(entityType, a))

			second := f.create(a)
			s.Zero(s.formerRow(entityType, a), "an insert taking the slug removes the row")
			live, _ := s.served(f.prefix, a)
			s.True(live)

			// The same through an update.
			c, d := s.slug("c"), s.slug("d")
			s.setSlug(f.table, first, c)
			s.Require().Equal(first, s.formerRow(entityType, b))
			s.setSlug(f.table, second, b)
			s.Zero(s.formerRow(entityType, b), "an update taking the slug removes the row")
			s.Equal(second, s.formerRow(entityType, a), "and records the slug it left")

			s.setSlug(f.table, second, d)
			_, current := s.served(f.prefix, b)
			s.Equal(d, current, "the slug now follows its latest owner")
		})
	}
}

// The show trigger sits beside show_dedup_keys' own trigger on shows; one
// statement that moves the date and the slug keeps both tables right.
func (s *EntityFormerSlugsSuite) TestShowSlugTriggerCoexistsWithDedupKeys() {
	venue := s.createVenue(s.slug("room"))
	artist := s.createArtist(s.slug("band"))
	date := time.Now().UTC().Add(96 * time.Hour).Truncate(time.Microsecond)
	oldSlug, newSlug := s.slug("old-show"), s.slug("new-show")
	show := s.createBilledShow(oldSlug, venue, artist, date)

	moved := date.Add(24 * time.Hour)
	s.Require().NoError(s.db.Exec("UPDATE shows SET event_date = ?, slug = ? WHERE id = ?", moved, newSlug, show.ID).Error)

	var keyDate time.Time
	s.Require().NoError(s.db.Raw("SELECT event_date FROM show_dedup_keys WHERE show_id = ?", show.ID).Scan(&keyDate).Error)
	s.True(keyDate.Equal(moved), "dedup key date %v, want %v", keyDate, moved)
	s.Equal(show.ID, s.formerRow("show", oldSlug))
}

// A former show slug resolves only to a show the probe serves, so a header can
// never name a private show's slug.
func (s *EntityFormerSlugsSuite) TestShowFormerSlugResolvesOnlyToAnApprovedShow() {
	oldSlug, newSlug := s.slug("old"), s.slug("new")
	show := s.createShow(oldSlug)
	s.setSlug("shows", show.ID, newSlug)
	s.Require().NoError(s.db.Model(&catalogm.Show{}).Where("id = ?", show.ID).Update("status", catalogm.ShowStatusPrivate).Error)

	live, current := s.served("shows", oldSlug)
	s.False(live)
	s.Empty(current)
}

// An id segment is never a former slug, so it costs no lookup and names
// nothing, and a family that keeps no former slugs answers without a query.
func (s *EntityFormerSlugsSuite) TestIDSegmentsAndOtherFamiliesNameNothing() {
	for _, f := range s.families() {
		s.Run(f.prefix, func() {
			id := f.create(s.slug("live"))
			current, err := s.probe.CurrentSlugForFormerSlug(f.prefix, fmt.Sprintf("%d", id))
			s.Require().NoError(err)
			s.Empty(current)
		})
	}
	current, err := s.probe.CurrentSlugForFormerSlug("scenes", "anything")
	s.Require().NoError(err)
	s.Empty(current)
}

// ──────────────────────────────────────────────
// Merges
// ──────────────────────────────────────────────

// A venue merge points the merged room's slug, and the slugs it had before, at
// the room that survives; a show it deletes as a duplicate points at the show
// that survives at the kept room; a show it moves keeps its slug.
func (s *EntityFormerSlugsSuite) TestMergeVenuesPointsTheLoserAndItsDuplicateShowsAtTheWinners() {
	kept := s.createVenue(s.slug("kept-room"))
	mergedOld, mergedSlug := s.slug("merged-room-old"), s.slug("merged-room")
	merged := s.createVenue(mergedOld)
	s.setSlug("venues", merged.ID, mergedSlug)

	artist := s.createArtist(s.slug("band"))
	date := time.Now().UTC().Add(120 * time.Hour).Truncate(time.Microsecond)
	survivor := s.createBilledShow(s.slug("survivor"), kept, artist, date)
	dupOld, dupSlug := s.slug("dup-old"), s.slug("dup")
	duplicate := s.createBilledShow(dupOld, merged, artist, date)
	s.setSlug("shows", duplicate.ID, dupSlug)
	movedSlug := s.slug("moved")
	s.createBilledShow(movedSlug, merged, artist, date.Add(48*time.Hour))

	result, err := NewVenueService(s.db).MergeVenues(kept.ID, merged.ID, 0)
	s.Require().NoError(err)
	s.Require().EqualValues(1, result.DuplicateShows)

	for _, former := range []string{mergedSlug, mergedOld} {
		_, current := s.served("venues", former)
		s.Equalf(*kept.Slug, current, "venue %s resolves to the kept room", former)
	}
	for _, former := range []string{dupSlug, dupOld} {
		_, current := s.served("shows", former)
		s.Equalf(*survivor.Slug, current, "show %s resolves to the surviving show", former)
	}
	live, _ := s.served("shows", movedSlug)
	s.True(live, "a moved show keeps its slug")
	s.Zero(s.formerRow("show", movedSlug))

	id, current, err := NewVenueService(s.db).VenueForFormerSlug(mergedSlug)
	s.Require().NoError(err)
	s.Equal(kept.ID, id)
	s.Equal(*kept.Slug, current)
}

// A show attached to both rooms can be the winner of a loser at the merged
// room and itself a loser to a show at the kept room. The merge deletes both
// losers, so each slug points at the show that survives the chain.
//
// The keys are written directly: the shape needs a show whose keys at its two
// rooms name different acts, which rebuilding keys from a bill does not
// produce, and the merge's duplicate map reads only the keys.
func (s *EntityFormerSlugsSuite) TestVenueMergeResolvesADuplicateChainToItsSurvivor() {
	kept := s.createVenue(s.slug("kept-room"))
	merged := s.createVenue(s.slug("merged-room"))
	first := s.createArtist(s.slug("band-a"))
	second := s.createArtist(s.slug("band-c"))
	date := time.Now().UTC().Add(144 * time.Hour).Truncate(time.Microsecond)
	at := func(slug string, rooms ...*catalogm.Venue) *catalogm.Show {
		show := &catalogm.Show{Title: "Show " + slug, Slug: &slug, EventDate: date, Status: catalogm.ShowStatusApproved}
		s.Require().NoError(s.db.Create(show).Error)
		for _, room := range rooms {
			s.Require().NoError(s.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: room.ID}).Error)
		}
		return show
	}
	survivor := at(s.slug("survivor"), kept)
	bothRooms := at(s.slug("both-rooms"), kept, merged)
	loser := at(s.slug("loser"), merged)
	key := func(show *catalogm.Show, artist *catalogm.Artist, room *catalogm.Venue) {
		s.Require().NoError(s.db.Exec(
			"INSERT INTO show_dedup_keys (show_id, artist_id, venue_id, event_date) VALUES (?, ?, ?, ?)",
			show.ID, artist.ID, room.ID, date).Error)
	}
	key(bothRooms, first, kept)    // the loser's duplicate at the kept room
	key(loser, first, merged)      // so loser -> bothRooms
	key(bothRooms, second, merged) // bothRooms' duplicate is the survivor
	key(survivor, second, kept)    // so bothRooms -> survivor

	result, err := NewVenueService(s.db).MergeVenues(kept.ID, merged.ID, 0)
	s.Require().NoError(err)
	s.Require().EqualValues(2, result.DuplicateShows, "the merge deletes the same two shows as before")

	for _, former := range []string{*loser.Slug, *bothRooms.Slug} {
		live, current := s.served("shows", former)
		s.False(live)
		s.Equalf(*survivor.Slug, current, "show %s resolves to the surviving show", former)
	}
}

// The same-place entry point records the merged room's slug too.
func (s *EntityFormerSlugsSuite) TestMergeVenuesInSamePlaceRecordsTheLoser() {
	kept := s.createVenue(s.slug("kept-room"))
	merged := s.createVenue(s.slug("merged-room"))
	_, err := NewVenueService(s.db).MergeVenuesInSamePlace(kept.ID, merged.ID, 0)
	s.Require().NoError(err)

	_, current := s.served("venues", *merged.Slug)
	s.Equal(*kept.Slug, current)
}

// A former slug whose entity has no usable live slug names nothing, so its
// URL answers 404 rather than a redirect to an address that cannot serve.
func (s *EntityFormerSlugsSuite) TestAFormerSlugOfAnEntityWithoutALiveSlugNamesNothing() {
	for _, f := range s.families() {
		s.Run(f.prefix, func() {
			a, b := s.slug("a"), s.slug("b")
			id := f.create(a)
			s.setSlug(f.table, id, b)
			s.Require().Equal(id, s.formerRow(entityTypeOfPrefix[f.prefix], a))

			s.setSlug(f.table, id, "")
			_, current := s.served(f.prefix, a)
			s.Empty(current, "an entity with an empty slug")

			if !f.slugNotNull {
				s.setSlug(f.table, id, nil)
				_, current = s.served(f.prefix, a)
				s.Empty(current, "an entity with no slug")
			}

			s.setSlug(f.table, id, "12345")
			_, current = s.served(f.prefix, a)
			s.Empty(current, "a live slug of digits alone reads as an id")
		})
	}
}

// A preview rolls back, and its former-slug writes with it.
func (s *EntityFormerSlugsSuite) TestVenueMergePreviewRecordsNothing() {
	kept := s.createVenue(s.slug("kept-room"))
	merged := s.createVenue(s.slug("merged-room"))
	_, err := NewVenueService(s.db).PreviewMergeVenues(kept.ID, merged.ID)
	s.Require().NoError(err)
	s.Zero(s.formerRow("venue", *merged.Slug))
}

func (s *EntityFormerSlugsSuite) TestMergeArtistsPointsTheLoserAtTheWinner() {
	kept := s.createArtist(s.slug("kept-band"))
	mergedOld, mergedSlug := s.slug("merged-band-old"), s.slug("merged-band")
	merged := s.createArtist(mergedOld)
	s.setSlug("artists", merged.ID, mergedSlug)

	_, err := NewArtistService(s.db).MergeArtists(kept.ID, merged.ID)
	s.Require().NoError(err)

	for _, former := range []string{mergedSlug, mergedOld} {
		_, current := s.served("artists", former)
		s.Equalf(*kept.Slug, current, "artist %s resolves to the kept artist", former)
	}
}

func (s *EntityFormerSlugsSuite) TestMergeDuplicateShowPointsTheLoserAtTheWinner() {
	winner := s.createShow(s.slug("winner"))
	loserOld, loserSlug := s.slug("loser-old"), s.slug("loser")
	loser := s.createShow(loserOld)
	s.setSlug("shows", loser.ID, loserSlug)

	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		return MergeDuplicateShow(tx, winner.ID, loser.ID, &ShowDedupSummary{})
	}))

	for _, former := range []string{loserSlug, loserOld} {
		_, current := s.served("shows", former)
		s.Equalf(*winner.Slug, current, "show %s resolves to the winner", former)
	}
}

// A into B, then B into C: both resolve to C in one hop, and so does every
// slug after C is renamed.
func (s *EntityFormerSlugsSuite) TestMergeChainsStayOneHop() {
	svc := NewArtistService(s.db)
	a := s.createArtist(s.slug("a"))
	b := s.createArtist(s.slug("b"))
	c := s.createArtist(s.slug("c"))
	_, err := svc.MergeArtists(b.ID, a.ID)
	s.Require().NoError(err)
	_, err = svc.MergeArtists(c.ID, b.ID)
	s.Require().NoError(err)

	for _, former := range []string{*a.Slug, *b.Slug} {
		_, current := s.served("artists", former)
		s.Equalf(*c.Slug, current, "%s resolves to the last survivor", former)
	}

	renamed := s.slug("c-renamed")
	s.setSlug("artists", c.ID, renamed)
	for _, former := range []string{*a.Slug, *b.Slug, *c.Slug} {
		_, current := s.served("artists", former)
		s.Equalf(renamed, current, "%s resolves to the renamed survivor", former)
	}
}

func (s *EntityFormerSlugsSuite) TestVenueMergeChainsStayOneHop() {
	svc := NewVenueService(s.db)
	a := s.createVenue(s.slug("room-a"))
	b := s.createVenue(s.slug("room-b"))
	c := s.createVenue(s.slug("room-c"))
	_, err := svc.MergeVenues(b.ID, a.ID, 0)
	s.Require().NoError(err)
	_, err = svc.MergeVenues(c.ID, b.ID, 0)
	s.Require().NoError(err)

	for _, former := range []string{*a.Slug, *b.Slug} {
		_, current := s.served("venues", former)
		s.Equalf(*c.Slug, current, "%s resolves to the last survivor", former)
	}
}

// A tag merge points the merged tag's slug, and the slugs it had before, at the
// tag that is kept.
func (s *EntityFormerSlugsSuite) TestMergeTagsPointsTheLoserAtTheKeptTag() {
	kept := s.createTag(s.slug("kept-tag"))
	mergedOld, mergedSlug := s.slug("merged-tag-old"), s.slug("merged-tag")
	merged := s.createTag(mergedOld)
	s.setSlug("tags", merged.ID, mergedSlug)

	_, err := NewTagService(s.db).MergeTags(merged.ID, kept.ID, 0)
	s.Require().NoError(err)

	for _, former := range []string{mergedSlug, mergedOld} {
		live, current := s.served("tags", former)
		s.False(live)
		s.Equalf(kept.Slug, current, "tag %s resolves to the kept tag", former)
	}
}

func (s *EntityFormerSlugsSuite) TestTagMergeChainsStayOneHop() {
	svc := NewTagService(s.db)
	a, b, c := s.createTag(s.slug("a")), s.createTag(s.slug("b")), s.createTag(s.slug("c"))
	_, err := svc.MergeTags(a.ID, b.ID, 0)
	s.Require().NoError(err)
	_, err = svc.MergeTags(b.ID, c.ID, 0)
	s.Require().NoError(err)

	for _, former := range []string{a.Slug, b.Slug} {
		_, current := s.served("tags", former)
		s.Equalf(c.Slug, current, "%s resolves to the last kept tag", former)
	}

	s.Require().NoError(svc.DeleteTag(c.ID))
	for _, former := range []string{a.Slug, b.Slug, c.Slug} {
		live, current := s.served("tags", former)
		s.False(live)
		s.Emptyf(current, "%s answers 404 once the kept tag is deleted", former)
	}
	s.Zero(s.formerRowsOf("tag", c.ID))
}

func (s *EntityFormerSlugsSuite) TestTagMergePreviewRecordsNothing() {
	kept, merged := s.createTag(s.slug("kept-tag")), s.createTag(s.slug("merged-tag"))
	_, err := NewTagService(s.db).PreviewMergeTags(merged.ID, kept.ID)
	s.Require().NoError(err)
	s.Zero(s.formerRow("tag", merged.Slug))
}

// UpdateTag regenerates the slug from the name, so renaming redirects the old
// address and renaming back returns it to the tag.
func (s *EntityFormerSlugsSuite) TestUpdateTagRenameAndRenameBack() {
	svc := NewTagService(s.db)
	rename := func(id uint, name string) string {
		updated, err := svc.UpdateTag(id, &name, nil, nil, nil, nil, catalogm.TagLinks{})
		s.Require().NoError(err)
		return updated.Slug
	}
	first, second := s.slug("first"), s.slug("second")
	tag, err := svc.CreateTag(first, nil, nil, catalogm.TagCategoryGenre, false, nil, catalogm.TagLinks{})
	s.Require().NoError(err)

	s.Require().Equal(second, rename(tag.ID, second))
	_, current := s.served("tags", first)
	s.Equal(second, current)

	s.Require().Equal(first, rename(tag.ID, first))
	live, _ := s.served("tags", first)
	s.True(live, "the original address is live again")
	_, current = s.served("tags", second)
	s.Equal(first, current, "the name it had in between redirects back")
}

// A tag created under a merged tag's address owns it. The redirect does not
// come back when that tag is deleted.
func (s *EntityFormerSlugsSuite) TestANewTagTakesAMergedTagsAddress() {
	svc := NewTagService(s.db)
	kept := s.createTag(s.slug("kept-tag"))
	address := s.slug("merged-tag")
	merged := s.createTag(address)
	_, err := svc.MergeTags(merged.ID, kept.ID, 0)
	s.Require().NoError(err)

	created, err := svc.CreateTag(address, nil, nil, catalogm.TagCategoryGenre, false, nil, catalogm.TagLinks{})
	s.Require().NoError(err)
	s.Require().Equal(address, created.Slug)
	live, _ := s.served("tags", address)
	s.True(live)

	s.Require().NoError(svc.DeleteTag(created.ID))
	live, current := s.served("tags", address)
	s.False(live)
	s.Empty(current)
}

// An alias is a name, never an address: one spelled like a former slug neither
// redirects it elsewhere nor keeps it alive.
func (s *EntityFormerSlugsSuite) TestAliasesDoNotDecideWhatAFormerTagSlugAnswers() {
	svc := NewTagService(s.db)
	kept, other := s.createTag(s.slug("kept-tag")), s.createTag(s.slug("other-tag"))
	merged := s.createTag(s.slug("merged-tag"))
	_, err := svc.MergeTags(merged.ID, kept.ID, 0)
	s.Require().NoError(err)

	_, err = svc.CreateAlias(other.ID, merged.Slug)
	s.Require().NoError(err)
	_, current := s.served("tags", merged.Slug)
	s.Equal(kept.Slug, current, "an alias of another tag does not take the address")

	var fromMerge catalogm.TagAlias
	s.Require().NoError(s.db.Where("tag_id = ? AND alias = ?", kept.ID, merged.Name).First(&fromMerge).Error)
	s.Require().NoError(svc.DeleteAlias(fromMerge.ID))
	_, current = s.served("tags", merged.Slug)
	s.Equal(kept.Slug, current, "the address outlives the alias the merge made")

	neverAnAddress := s.slug("alias-only")
	_, err = svc.CreateAlias(kept.ID, neverAnAddress)
	s.Require().NoError(err)
	live, current := s.served("tags", neverAnAddress)
	s.False(live)
	s.Empty(current)
}

func (s *EntityFormerSlugsSuite) TestBulkDeletedTagsLoseTheirFormerSlugs() {
	formers := []string{s.slug("old-1"), s.slug("old-2")}
	ids := make([]uint, 0, len(formers))
	for _, former := range formers {
		tag := s.createTag(former)
		s.setSlug("tags", tag.ID, s.slug("new"))
		ids = append(ids, tag.ID)
	}
	untouchedFormer := s.slug("untouched-old")
	untouched := s.createTag(untouchedFormer)
	s.setSlug("tags", untouched.ID, s.slug("untouched-new"))

	result, err := NewTagService(s.db).BulkActionLowQualityTags(BulkActionDelete, ids)
	s.Require().NoError(err)
	s.EqualValues(len(ids), result.Affected)

	for _, former := range formers {
		s.Zero(s.formerRow("tag", former))
	}
	s.Equal(untouched.ID, s.formerRow("tag", untouchedFormer))
}

// UpdateArtist regenerates the slug from the new name, and the old URL
// redirects to the new one.
func (s *EntityFormerSlugsSuite) TestUpdateArtistRenameRedirects() {
	artist := s.createArtist(s.slug("before-rename"))
	name := "Renamed " + s.slug("band")
	updated, err := NewArtistService(s.db).UpdateArtist(artist.ID, &contracts.UpdateArtistRequest{Name: &name})
	s.Require().NoError(err)
	s.Require().NotEqual(*artist.Slug, updated.Slug)

	_, current := s.served("artists", *artist.Slug)
	s.Equal(updated.Slug, current)
}

// KeepSlug renames without writing the slug, so nothing is recorded and a
// former slug equal to the new name's derived slug keeps its owner.
func (s *EntityFormerSlugsSuite) TestUpdateArtistKeepSlugRecordsNothing() {
	owner := s.createArtist(s.slug("owner"))
	taken := s.slug("kept-name")
	s.Require().NoError(s.db.Exec(
		"INSERT INTO entity_former_slugs (entity_type, former_slug, entity_id) VALUES ('artist', ?, ?)", taken, owner.ID).Error)
	artist := s.createArtist(s.slug("renamed-in-place"))

	updated, err := NewArtistService(s.db).UpdateArtist(artist.ID, &contracts.UpdateArtistRequest{Name: &taken, KeepSlug: true})
	s.Require().NoError(err)
	s.Equal(*artist.Slug, updated.Slug)
	s.Equal(taken, updated.Name)

	var n int64
	s.Require().NoError(s.db.Raw("SELECT COUNT(*) FROM entity_former_slugs").Scan(&n).Error)
	s.EqualValues(1, n, "no row recorded")
	s.Equal(owner.ID, s.formerRow("artist", taken), "another artist's former slug keeps its owner")
}

// The release, label and festival updates regenerate the slug from the new
// title or name, and the old URL redirects to the new one.
func (s *EntityFormerSlugsSuite) TestReleaseLabelAndFestivalRetitlesRedirect() {
	for _, tc := range []struct {
		prefix  string
		retitle func(newName string) (oldSlug, newSlug string)
	}{
		{"releases", func(newName string) (string, string) {
			r := s.createRelease(s.slug("record-before"))
			updated, err := NewReleaseService(s.db).UpdateRelease(r.ID, &contracts.UpdateReleaseRequest{Title: &newName})
			s.Require().NoError(err)
			return *r.Slug, updated.Slug
		}},
		{"labels", func(newName string) (string, string) {
			l := s.createLabel(s.slug("label-before"))
			updated, err := NewLabelService(s.db).UpdateLabel(l.ID, &contracts.UpdateLabelRequest{Name: &newName})
			s.Require().NoError(err)
			return *l.Slug, updated.Slug
		}},
		{"festivals", func(newName string) (string, string) {
			f := s.createFestival(s.slug("fest-before"))
			updated, err := NewFestivalService(s.db).UpdateFestival(f.ID, &contracts.UpdateFestivalRequest{Name: &newName})
			s.Require().NoError(err)
			return f.Slug, updated.Slug
		}},
	} {
		s.Run(tc.prefix, func() {
			oldSlug, newSlug := tc.retitle("Renamed " + s.slug(tc.prefix))
			s.Require().NotEqual(oldSlug, newSlug)

			live, current := s.served(tc.prefix, oldSlug)
			s.False(live)
			s.Equal(newSlug, current)
			live, _ = s.served(tc.prefix, newSlug)
			s.True(live)
		})
	}
}

// The release and label slug triggers sit beside the page_refresh_queue
// triggers on the same tables: one retitle writes both the former slug and a
// refresh fact naming it.
func (s *EntityFormerSlugsSuite) TestSlugTriggersCoexistWithPageRefreshFacts() {
	for _, tc := range []struct {
		table  string
		create func(slug string) uint
	}{
		{"releases", func(slug string) uint { return s.createRelease(slug).ID }},
		{"labels", func(slug string) uint { return s.createLabel(slug).ID }},
	} {
		s.Run(tc.table, func() {
			entityType := entityTypeOfPrefix[tc.table]
			oldSlug, newSlug := s.slug("old"), s.slug("new")
			id := tc.create(oldSlug)
			s.setSlug(tc.table, id, newSlug)

			s.Equal(id, s.formerRow(entityType, oldSlug))
			var facts int64
			s.Require().NoError(s.db.Raw(
				`SELECT COUNT(*) FROM page_refresh_queue WHERE entity_type = ? AND entity_id = ? AND former_slug = ?`,
				entityType, id, oldSlug).Scan(&facts).Error)
			s.EqualValues(1, facts, "the retitle records one refresh fact carrying the old slug")
		})
	}
}

// formerSlugFamilies, the table's CHECK and the triggers name the same
// families; one that drifted from the others would record slugs nothing reads,
// or read slugs nothing records. This suite's families() and
// entityTypeOfPrefix name them too, so every family runs every behaviour test
// here, Exists included.
func (s *EntityFormerSlugsSuite) TestFamiliesMatchTheSchema() {
	var check string
	s.Require().NoError(s.db.Raw(`
		SELECT pg_get_constraintdef(oid) FROM pg_constraint
		 WHERE conname = 'entity_former_slugs_entity_type_check'`).Scan(&check).Error)
	s.Require().NotEmpty(check)
	allowed := strings.Count(check, "'") / 2
	s.Equalf(len(formerSlugFamilies), allowed, "the CHECK allows %d values, the code keeps %d families: %s",
		allowed, len(formerSlugFamilies), check)

	for entity, family := range formerSlugFamilies {
		s.Containsf(check, "'"+string(entity)+"'", "the CHECK does not admit %s", entity)
		for _, event := range []string{"insert", "update"} {
			var def string
			s.Require().NoError(s.db.Raw(`
				SELECT pg_get_triggerdef(t.oid) FROM pg_trigger t
				  JOIN pg_class c ON c.oid = t.tgrelid
				 WHERE c.relname = ? AND t.tgname = ?`,
				family.table, family.table+"_track_former_slug_on_"+event).Scan(&def).Error)
			s.Containsf(def, "entity_former_slugs_track('"+string(entity)+"')",
				"%s has no %s trigger recording %s former slugs", family.table, event, entity)
		}
		s.Equalf(entity, formerSlugEntityByPrefix[family.table],
			"the probe prefix %s does not name %s", family.table, entity)
	}
	s.Len(formerSlugEntityByPrefix, len(formerSlugFamilies))

	tested := s.families()
	s.Lenf(tested, len(formerSlugEntityByPrefix), "families() tests %d families, the code keeps %d",
		len(tested), len(formerSlugEntityByPrefix))
	s.Len(entityTypeOfPrefix, len(formerSlugEntityByPrefix))
	for _, f := range tested {
		entity, kept := formerSlugEntityByPrefix[f.prefix]
		s.Truef(kept, "families() tests %s, which keeps no former slugs", f.prefix)
		s.Equalf(string(entity), entityTypeOfPrefix[f.prefix],
			"entityTypeOfPrefix names the wrong type for %s", f.prefix)
	}
}

// ──────────────────────────────────────────────
// Deletes with no successor
// ──────────────────────────────────────────────

func (s *EntityFormerSlugsSuite) TestDeletedEntitiesLoseTheirFormerSlugs() {
	for _, f := range s.families() {
		s.Run(f.prefix, func() {
			entityType := entityTypeOfPrefix[f.prefix]
			former := s.slug("old")
			id := f.create(former)
			s.setSlug(f.table, id, s.slug("new"))
			s.Require().Equal(id, s.formerRow(entityType, former))

			s.Require().NoError(f.remove(id))

			s.Zero(s.formerRow(entityType, former), "the delete keeps no row")
			live, current := s.served(f.prefix, former)
			s.False(live)
			s.Empty(current, "the former slug answers 404")
		})
	}
}

// ──────────────────────────────────────────────
// The migration's backfill
// ──────────────────────────────────────────────

// formerSlugBackfillStatements returns the backfill migration's statements:
// every INSERT INTO entity_former_slugs that starts a line.
func (s *EntityFormerSlugsSuite) formerSlugBackfillStatements() []string {
	raw, err := os.ReadFile("../../../db/migrations/20261122202832_entity_former_slugs_backfill.up.sql")
	s.Require().NoError(err)
	const head = "\nINSERT INTO entity_former_slugs"
	text := string(raw)
	var stmts []string
	for {
		start := strings.Index(text, head)
		if start < 0 {
			break
		}
		text = text[start+1:]
		end := strings.Index(text, ";")
		s.Require().Positive(end)
		stmts = append(stmts, text[:end])
		text = text[end:]
	}
	s.Require().Len(stmts, 2, "the migration backfills the migration-merged pairs and the audited merges")
	return stmts
}

// The backfill writes exactly the slugs a record kept: the two pairs migration
// 20260727021004 merged, and every merged slug an audit row names, against a
// survivor that still exists, never over a live slug, latest merge winning.
func (s *EntityFormerSlugsSuite) TestMigrationBackfillWritesOnlyRecordedSlugs() {
	seventh := s.createVenue("7th-street-entry-minneapolis-mn")
	kept := s.createVenue(s.slug("audited-kept"))
	later := s.createVenue(s.slug("audited-later"))
	live := s.createVenue(s.slug("audited-live"))
	band := s.createArtist(s.slug("audited-band"))
	audit := func(action, entityType string, entityID uint, key, slug string, at time.Time) {
		s.Require().NoError(s.db.Exec(
			`INSERT INTO audit_logs (action, entity_type, entity_id, metadata, created_at)
			 VALUES (?, ?, ?, jsonb_build_object(?::text, ?::text), ?)`,
			action, entityType, entityID, key, slug, at).Error)
	}
	now := time.Now().UTC()
	merged := s.slug("audited-merged-room")
	audit("merge_venues", "venue", kept.ID, "merged_venue_slug", merged, now.Add(-2*time.Hour))
	audit("merge_venues", "venue", later.ID, "merged_venue_slug", merged, now.Add(-time.Hour))
	audit("merge_venues", "venue", kept.ID, "merged_venue_slug", *live.Slug, now)
	audit("merge_venues", "venue", 2147483000, "merged_venue_slug", s.slug("gone-survivor"), now)
	mergedBand := s.slug("audited-merged-band")
	audit("merge_artists", "artist", band.ID, "merged_artist_slug", mergedBand, now)
	audit("merge_artists", "artist", band.ID, "merged_artist_name", "name only", now)
	audit("merge_artists", "artist", band.ID, "merged_artist_slug", "(none)", now)
	audit("merge_venues", "venue", kept.ID, "merged_venue_slug", "two words", now)

	for _, stmt := range s.formerSlugBackfillStatements() {
		s.Require().NoError(s.db.Exec(stmt).Error)
	}

	var rows []struct {
		EntityType string
		FormerSlug string
		EntityID   uint
	}
	s.Require().NoError(s.db.Raw(
		"SELECT entity_type, former_slug, entity_id FROM entity_former_slugs ORDER BY entity_type, former_slug").Scan(&rows).Error)
	// The audited live slug, the audit row whose survivor is gone, the audit
	// row that names no slug, the values that are not slug-shaped ("(none)",
	// "two words"), and the migration pair whose survivor does not exist
	// (metro-baltimore-baltimore-md) write nothing.
	s.Require().Len(rows, 3, "%+v", rows)
	s.Equal([]any{"artist", mergedBand, band.ID}, []any{rows[0].EntityType, rows[0].FormerSlug, rows[0].EntityID})
	s.Equal([]any{"venue", "7th-st-entry-minneapolis-mn", seventh.ID},
		[]any{rows[1].EntityType, rows[1].FormerSlug, rows[1].EntityID}, "a migration pair whose survivor resolves")
	s.Equal([]any{"venue", merged, later.ID},
		[]any{rows[2].EntityType, rows[2].FormerSlug, rows[2].EntityID}, "the latest merge of a slug wins")
}

// A row whose entity is gone without the sweep (a bare delete) names nothing:
// the lookup joins the live entity.
func (s *EntityFormerSlugsSuite) TestAFormerSlugOfAMissingEntityNamesNothing() {
	former := s.slug("orphan")
	s.Require().NoError(s.db.Exec(
		"INSERT INTO entity_former_slugs (entity_type, former_slug, entity_id) VALUES ('venue', ?, 2147483000)", former).Error)
	_, current := s.served("venues", former)
	s.Empty(current)
}
