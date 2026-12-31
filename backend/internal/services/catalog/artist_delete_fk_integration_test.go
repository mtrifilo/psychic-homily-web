package catalog

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// Every column with a foreign key to artists has a decision, and the rows that do
// not refuse really go with the artist: the key cascades, or DeleteArtist clears
// them.
func (s *ArtistDeleteRefsSuite) TestEveryArtistForeignKeyHasADeleteDecision() {
	var keys []struct {
		Col      string
		OnDelete string
	}
	s.Require().NoError(s.db.Raw(`
		SELECT rel.relname || '.' || att.attname AS col, con.confdeltype::text AS on_delete
		FROM pg_constraint con
		JOIN pg_class rel ON rel.oid = con.conrelid
		CROSS JOIN LATERAL unnest(con.conkey) AS k(attnum)
		JOIN pg_attribute att ON att.attrelid = con.conrelid AND att.attnum = k.attnum
		WHERE con.contype = 'f' AND con.confrelid = 'artists'::regclass`).Scan(&keys).Error)
	s.Require().NotEmpty(keys)

	onDelete := map[string]string{}
	var schema []string
	for _, k := range keys {
		onDelete[k.Col] = k.OnDelete
		schema = append(schema, k.Col)
	}
	var decided []string
	for _, d := range artistFKDecisions {
		decided = append(decided, d.column)
	}
	s.ElementsMatch(schema, decided, "the columns with a foreign key to artists have changed. "+
		"Give a new one an entry in artistFKDecisions: does a row in it refuse the delete of the "+
		"artist, or may it go with them?")

	for _, d := range artistFKDecisions {
		s.Equal(d.refuseWhen == "", d.has == "", "%s: a refusal needs a name for its rows", d.column)
		if d.refuseWhen == everyRow {
			continue
		}
		want := "c" // ON DELETE CASCADE
		if strings.HasPrefix(d.column, "artist_relationships.") {
			want = "a" // no ON DELETE clause: clearComputedArtistLinks removes them
		}
		s.Equal(want, onDelete[d.column], "%s: what takes the rows that do not refuse?", d.column)
	}
}

// refusingRow seeds a row of column that refuses the delete of the artist.
func (s *ArtistDeleteRefsSuite) refusingRow(column string, artistID uint) {
	exec := func(sql string, args ...any) {
		s.Require().NoErrorf(s.db.Exec(sql, args...).Error, "seed %s", column)
	}
	switch column {
	case "show_artists.artist_id":
		show := &catalogm.Show{EventDate: time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)}
		s.Require().NoError(s.db.Create(show).Error)
		exec(`INSERT INTO show_artists (show_id, artist_id, position) VALUES (?, ?, 0)`, show.ID, artistID)
	case "artist_releases.artist_id":
		exec(`INSERT INTO artist_releases (artist_id, release_id) VALUES (?, ?)`, artistID, s.seedRelease())
	case "artist_labels.artist_id":
		exec(`WITH l AS (INSERT INTO labels (name, slug) VALUES ('Roster', ?) RETURNING id)
			INSERT INTO artist_labels (artist_id, label_id) SELECT ?, id FROM l`, uniqueSlug(), artistID)
	case "festival_artists.artist_id":
		exec(`WITH f AS (
				INSERT INTO festivals (name, slug, series_slug, edition_year, start_date, end_date)
				VALUES ('Fest', ?, ?, 2027, '2027-06-01', '2027-06-03') RETURNING id)
			INSERT INTO festival_artists (festival_id, artist_id) SELECT id, ? FROM f`,
			uniqueSlug(), uniqueSlug(), artistID)
	case "radio_plays.artist_id":
		exec(`UPDATE radio_plays SET artist_id = ?, match_state = 'matched' WHERE id = ?`, artistID, s.seedPlay())
	case "artist_aliases.artist_id":
		exec(`INSERT INTO artist_aliases (artist_id, alias) VALUES (?, ?)`, artistID, uniqueSlug())
	case "artist_relationships.source_artist_id":
		// The artist with the lower id is the source.
		s.link(artistID, s.seedArtist("After "+uniqueSlug()).ID, false)
	case "artist_relationships.target_artist_id":
		var before uint
		s.Require().NoError(s.db.Raw(`SELECT min(id) FROM artists WHERE id <> ?`, artistID).Scan(&before).Error)
		s.Require().Less(before, artistID, "the test needs an artist seeded before this one")
		s.link(before, artistID, false)
	case "artist_reports.artist_id":
		exec(`INSERT INTO artist_reports (artist_id, reported_by, report_type) VALUES (?, ?, 'inaccurate')`,
			artistID, s.seedUser("reporter@test.com").ID)
	case "artist_link_suggestions.artist_id":
		s.linkSuggestion(artistID, catalogm.LinkSuggestionStatusRejected)
	default:
		s.Failf("no seed", "%s refuses a delete, but this test does not know how to write a row of it", column)
	}
}

var slugSeq atomic.Int64

func uniqueSlug() string { return fmt.Sprintf("row-%d", slugSeq.Add(1)) }

func (s *ArtistDeleteRefsSuite) seedRelease() uint {
	var id uint
	s.Require().NoError(s.db.Raw(`INSERT INTO releases (title, slug) VALUES ('Album', ?) RETURNING id`,
		uniqueSlug()).Scan(&id).Error)
	return id
}

// seedPlay writes a radio play that is matched to no artist.
func (s *ArtistDeleteRefsSuite) seedPlay() uint {
	var id uint
	s.Require().NoError(s.db.Raw(`
		WITH st AS (INSERT INTO radio_stations (name, slug) VALUES (?, ?) RETURNING id),
		     sh AS (INSERT INTO radio_shows (station_id, name, slug) SELECT id, 'Hour', ? FROM st RETURNING id),
		     ep AS (INSERT INTO radio_episodes (show_id, air_date) SELECT id, '2026-09-01' FROM sh RETURNING id)
		INSERT INTO radio_plays (episode_id, artist_name) SELECT id, 'Somebody' FROM ep RETURNING id`,
		uniqueSlug(), uniqueSlug(), uniqueSlug()).Scan(&id).Error)
	return id
}

// link writes a link between two artists, with a job as its source when derived
// and an editor when not.
func (s *ArtistDeleteRefsSuite) link(a, b uint, derived bool) {
	src, tgt := catalogm.CanonicalOrder(a, b)
	relType, source := catalogm.RelationshipTypeSimilar, catalogm.ConnectionFactSourceEditor
	if derived {
		relType, source = catalogm.RelationshipTypeSharedBills, catalogm.ConnectionFactSourceShows
	}
	s.Require().NoError(s.db.Exec(`
		INSERT INTO artist_relationships (source_artist_id, target_artist_id, relationship_type, auto_derived)
		VALUES (?, ?, ?, ?)`, src, tgt, relType, derived).Error)
	s.Require().NoError(s.db.Exec(`
		INSERT INTO artist_relationship_assertions (source_artist_id, target_artist_id, relationship_type, source)
		VALUES (?, ?, ?, ?)`, src, tgt, relType, source).Error)
}

func (s *ArtistDeleteRefsSuite) linkSuggestion(artistID uint, status string) {
	s.Require().NoError(s.db.Exec(`
		INSERT INTO artist_link_suggestions (artist_id, platform, url, confidence, status)
		VALUES (?, 'bandcamp', ?, 'high', ?)`,
		artistID, "https://"+uniqueSlug()+".example", status).Error)
}

func (s *ArtistDeleteRefsSuite) countRows(column string, artistID uint) int64 {
	table, col, _ := strings.Cut(column, ".")
	var n int64
	s.Require().NoError(s.db.Table(table).Where(col+" = ?", artistID).Count(&n).Error)
	return n
}

// requireRefusal checks that err is a refusal with this code and returns its
// message.
func (s *ArtistDeleteRefsSuite) requireRefusal(err error, code string) string {
	s.Require().Error(err)
	var artistErr *apperrors.ArtistError
	s.Require().ErrorAs(err, &artistErr)
	s.Equal(code, artistErr.Code)
	return artistErr.Message
}

// Each refusing column refuses on its own, to an admin and to a caller who is
// not one, and the row and the artist stay.
func (s *ArtistDeleteRefsSuite) TestDeleteArtist_RefusesOverEachForeignKey() {
	s.seedArtist("Seeded First")
	caller := s.seedUser("caller@test.com")
	for _, d := range artistFKDecisions {
		if d.refuseWhen == "" {
			continue
		}
		s.Run(d.column, func() {
			artist := s.seedArtist("Holds " + d.column)
			s.refusingRow(d.column, artist.ID)
			s.Require().Equal(int64(1), s.countRows(d.column, artist.ID), "the seed did not land")

			for _, actor := range []contracts.EntityDeleteActor{deleteAsAdmin(), deleteAsUser(caller.ID)} {
				err := s.svc.DeleteArtist(artist.ID, actor)
				if d.column == "show_artists.artist_id" {
					s.requireRefusal(err, apperrors.CodeArtistHasShows)
				} else {
					want := d.has
					if d.adminOnly && !actor.IsAdmin {
						want = adminOnlyRecords
					}
					s.Equal("Cannot delete artist: it still has "+want,
						s.requireRefusal(err, apperrors.CodeArtistHasRecords))
				}
				s.Equal(int64(1), s.countRows(d.column, artist.ID), "the refused delete took the row")
				s.Equal(int64(1), s.countRows("artists.id", artist.ID), "the refused delete took the artist")
			}
		})
	}
}

// Several reasons are named in one message, in list order, each once. A caller who
// is not an admin is not told that reports or verdicts exist.
func (s *ArtistDeleteRefsSuite) TestDeleteArtist_NamesEveryReason() {
	artist := s.seedArtist("Holds Much")
	for _, column := range []string{"artist_reports.artist_id", "festival_artists.artist_id",
		"artist_link_suggestions.artist_id", "artist_releases.artist_id"} {
		s.refusingRow(column, artist.ID)
	}

	err := s.svc.DeleteArtist(artist.ID, deleteAsAdmin())
	s.Equal("Cannot delete artist: it still has releases, festival slots, reports and reviewed link suggestions",
		s.requireRefusal(err, apperrors.CodeArtistHasRecords))

	err = s.svc.DeleteArtist(artist.ID, deleteAsUser(s.seedUser("caller@test.com").ID))
	s.Equal("Cannot delete artist: it still has releases and festival slots",
		s.requireRefusal(err, apperrors.CodeArtistHasRecords))
}

// The rows that do not refuse go with the artist, on either side of a pair, and
// the other artist keeps their own.
func (s *ArtistDeleteRefsSuite) TestDeleteArtist_TakesWhatJobsComputed() {
	before, artist, after := s.seedArtist("Before"), s.seedArtist("Computed"), s.seedArtist("After")
	s.link(before.ID, artist.ID, true)
	s.link(artist.ID, after.ID, true)
	s.link(before.ID, after.ID, true)
	s.linkSuggestion(artist.ID, catalogm.LinkSuggestionStatusPending)
	for _, seed := range []string{
		`INSERT INTO radio_artist_affinity (artist_a_id, artist_b_id) VALUES (@before, @id), (@id, @after)`,
		`INSERT INTO artist_communities (id, label_artist_id, member_count) VALUES (900, @id, 3)`,
		`INSERT INTO artist_release_alert_batch (artist_id, release_id, alert_week) VALUES (@id, @release, '2026-09-07')`,
		`INSERT INTO musicbrainz_artist_rels_last_answers (artist_id, musicbrainz_artist_id, answered_at) VALUES (@id, 'mbid', now())`,
	} {
		s.Require().NoError(s.db.Exec(seed, map[string]any{
			"before": before.ID, "id": artist.ID, "after": after.ID, "release": s.seedRelease(),
		}).Error, seed)
	}
	for _, d := range artistFKDecisions {
		if d.refuseWhen != everyRow && d.column != "show_dedup_keys.artist_id" {
			s.Require().Equal(int64(1), s.countRows(d.column, artist.ID), "%s was not seeded", d.column)
		}
	}

	s.Require().NoError(s.svc.DeleteArtist(artist.ID, deleteAsUser(s.seedUser("caller@test.com").ID)))

	for _, d := range artistFKDecisions {
		s.Zero(s.countRows(d.column, artist.ID), "%s still names the deleted artist", d.column)
	}
	s.Equal(int64(1), s.countRows("artist_relationships.source_artist_id", before.ID),
		"the link between the two other artists must stay")
}

// A vote keeps a link even where the link itself is computed.
func (s *ArtistDeleteRefsSuite) TestDeleteArtist_RefusesOverAVoteOnAComputedLink() {
	artist, other := s.seedArtist("Voted"), s.seedArtist("Partner")
	s.link(artist.ID, other.ID, true)
	s.Require().NoError(s.db.Exec(`
		INSERT INTO artist_relationship_votes (source_artist_id, target_artist_id, relationship_type, user_id, direction)
		VALUES (?, ?, ?, ?, 1)`, artist.ID, other.ID, catalogm.RelationshipTypeSharedBills,
		s.seedUser("voter@test.com").ID).Error)

	s.requireRefusal(s.svc.DeleteArtist(artist.ID, deleteAsAdmin()), apperrors.CodeArtistHasRecords)

	s.Equal(int64(1), s.countRows("artist_relationships.source_artist_id", artist.ID))
	s.Equal(int64(1), s.countRows("artist_relationship_votes.source_artist_id", artist.ID))
}

// startDelete starts an admin's delete of the artist, which must have to wait for
// a transaction that is open.
func (s *ArtistDeleteRefsSuite) startDelete(artistID uint) <-chan error {
	deleted := testutil.StartOnAnotherConnection(s.T(), s.db, func() error {
		return s.svc.DeleteArtist(artistID, deleteAsAdmin())
	})
	s.Require().Empty(deleted, "the delete did not wait for the open write")
	return deleted
}

// A credit that is being written when the delete starts is seen by it.
func (s *ArtistDeleteRefsSuite) TestDeleteArtist_WaitsForACreditBeingAdded() {
	artist := s.seedArtist("Being Credited")
	release := s.seedRelease()

	var deleted <-chan error
	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		err := tx.Exec(`INSERT INTO artist_releases (artist_id, release_id) VALUES (?, ?)`, artist.ID, release).Error
		deleted = s.startDelete(artist.ID)
		return err
	}))

	s.requireRefusal(testutil.AwaitConcurrentWrite(s.T(), deleted), apperrors.CodeArtistHasRecords)
	s.Equal(int64(1), s.countRows("artist_releases.artist_id", artist.ID))
}

// So is a person's fact being added to a computed link. The delete starts once
// the person's transaction holds the link and before it changes the link.
func (s *ArtistDeleteRefsSuite) TestDeleteArtist_WaitsForAPersonJoiningAComputedLink() {
	artist, other := s.seedArtist("Being Linked"), s.seedArtist("Partner")
	s.link(artist.ID, other.ID, true)

	var deleted <-chan error
	hooked, started := testutil.WithWriteBeforeItsFirst(s.T(), s.db, func(*gorm.DB) {
		deleted = s.startDelete(artist.ID)
	}, testutil.BeforeUpdate)
	_, err := NewArtistRelationshipService(hooked).CreateRelationship(artist.ID, other.ID,
		catalogm.RelationshipTypeSharedBills, s.seedUser("linker@test.com").ID)
	s.Require().NoError(err)
	s.Require().True(*started)

	s.requireRefusal(testutil.AwaitConcurrentWrite(s.T(), deleted), apperrors.CodeArtistHasRecords)
	s.Equal(int64(1), s.countRows("artist_relationships.source_artist_id", artist.ID))
}

// So is an admin's verdict on a link suggestion, which writes nothing that locks
// the artist.
func (s *ArtistDeleteRefsSuite) TestDeleteArtist_WaitsForAVerdictOnALinkSuggestion() {
	artist := s.seedArtist("Being Reviewed")
	s.linkSuggestion(artist.ID, catalogm.LinkSuggestionStatusPending)

	var deleted <-chan error
	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		err := tx.Exec(`UPDATE artist_link_suggestions SET status = ? WHERE artist_id = ?`,
			catalogm.LinkSuggestionStatusRejected, artist.ID).Error
		deleted = s.startDelete(artist.ID)
		return err
	}))

	s.requireRefusal(testutil.AwaitConcurrentWrite(s.T(), deleted), apperrors.CodeArtistHasRecords)
	s.Equal(int64(1), s.countRows("artist_link_suggestions.artist_id", artist.ID))
}

// A band membership read from MusicBrainz refuses although a job wrote it.
func (s *ArtistDeleteRefsSuite) TestDeleteArtist_RefusesOverABandMembership() {
	for _, relType := range []string{catalogm.RelationshipTypeMemberOf, catalogm.RelationshipTypeSideProject} {
		s.Run(relType, func() {
			artist, other := s.seedArtist("Player "+relType), s.seedArtist("Band "+relType)
			s.Require().NoError(s.db.Exec(`
				INSERT INTO artist_relationships (source_artist_id, target_artist_id, relationship_type, auto_derived)
				VALUES (?, ?, ?, true)`, artist.ID, other.ID, relType).Error)

			for _, id := range []uint{artist.ID, other.ID} {
				s.requireRefusal(s.svc.DeleteArtist(id, deleteAsAdmin()), apperrors.CodeArtistHasRecords)
			}
			s.Equal(int64(1), s.countRows("artist_relationships.source_artist_id", artist.ID))
		})
	}
}

// An artist that is merged away while a show is being saved is not offered, and
// the save goes through.
func (s *ArtistDeleteRefsSuite) TestShowEditSurvivesAnArtistGoneMeanwhile() {
	gone, stays := s.seedArtist("Gone"), s.seedArtist("Still There")
	show := &catalogm.Show{Title: "Night", EventDate: time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)}
	s.Require().NoError(s.db.Create(show).Error)
	s.Require().NoError(s.db.Exec(`INSERT INTO show_artists (show_id, artist_id, position)
		VALUES (?, ?, 0), (?, ?, 1)`, show.ID, gone.ID, show.ID, stays.ID).Error)

	// The new bill is written after the old one was read.
	hooked, started := testutil.WithWriteBeforeItsFirst(s.T(), s.db, func(inFlight *gorm.DB) {
		s.Require().NoError(inFlight.Session(&gorm.Session{NewDB: true}).
			Exec(`DELETE FROM artists WHERE id = ?`, gone.ID).Error)
	}, testutil.BeforeCreate)
	saved, orphans, err := (&ShowService{db: hooked}).UpdateShowWithRelations(show.ID, &contracts.UpdateShowRequest{}, nil,
		[]contracts.CreateShowArtist{{ID: &stays.ID}}, deleteAsAdmin())

	s.Require().NoError(err)
	s.Require().True(*started)
	s.Empty(orphans)
	s.Len(saved.Artists, 1)
}

// An edit of a show offers exactly the artists the delete would accept from that
// editor.
func (s *ArtistDeleteRefsSuite) TestShowEditOffersOnlyDeletableArtists() {
	editor, stranger := s.seedUser("editor@test.com"), s.seedUser("stranger@test.com")
	for _, tc := range []struct {
		name              string
		seed              func(artistID uint)
		toUser, toAnAdmin bool
	}{
		{"nothing", func(uint) {}, true, true},
		{"a computed link", func(id uint) { s.link(id, s.seedArtist("Billed With "+uniqueSlug()).ID, true) }, true, true},
		{"a release", func(id uint) { s.refusingRow("artist_releases.artist_id", id) }, false, false},
		{"another show", func(id uint) { s.refusingRow("show_artists.artist_id", id) }, false, false},
		{"a follow by the editor", func(id uint) {
			s.seedArtistRefRow("user_bookmarks", id, artistRefFixtures{user: editor})
		}, true, true},
		{"a follow by somebody else", func(id uint) {
			s.seedArtistRefRow("user_bookmarks", id, artistRefFixtures{user: stranger})
		}, false, true},
	} {
		for _, asAdmin := range []bool{false, true} {
			s.Run(fmt.Sprintf("%s, admin %t", tc.name, asAdmin), func() {
				artist, stays := s.seedArtist("Taken Off "+uniqueSlug()), s.seedArtist("Stays "+uniqueSlug())
				show := &catalogm.Show{Title: "Night", EventDate: time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)}
				s.Require().NoError(s.db.Create(show).Error)
				s.Require().NoError(s.db.Exec(`INSERT INTO show_artists (show_id, artist_id, position)
					VALUES (?, ?, 0), (?, ?, 1)`, show.ID, artist.ID, show.ID, stays.ID).Error)
				tc.seed(artist.ID)
				actor := contracts.EntityDeleteActor{UserID: editor.ID, IsAdmin: asAdmin}

				_, orphans, err := (&ShowService{db: s.db}).UpdateShowWithRelations(show.ID, &contracts.UpdateShowRequest{}, nil,
					[]contracts.CreateShowArtist{{ID: &stays.ID}}, actor)
				s.Require().NoError(err)

				want := tc.toUser
				if asAdmin {
					want = tc.toAnAdmin
				}
				if want {
					s.Require().Len(orphans, 1)
					s.Equal(contracts.OrphanedArtist{ID: artist.ID, Name: artist.Name, Slug: *artist.Slug}, orphans[0])
				} else {
					s.Empty(orphans)
				}
				err = s.svc.DeleteArtist(artist.ID, actor)
				s.Equal(want, err == nil, "the edit and the delete disagree: %v", err)
			})
		}
	}
}
