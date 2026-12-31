package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbtool"
	"psychic-homily-backend/internal/testutil"
)

const photoOf = "https://upload.wikimedia.org/x.jpg"

// importedTraces are what keeps an imported release that nobody has reviewed.
const importedTraces = "added by an admin (1), tagged by that admin (2), put on a label by an admin (1), label set by a person (1), added by a person (1), tag voted on by that admin (1)"

func (s *RepairSuite) removal(list removals) options { return options{removalsPath: s.file(list)} }

// photo gives an artist a photo with everything that belongs to it.
func (s *RepairSuite) photo(artist uint) {
	s.exec(`UPDATE artists SET image_url = ?, image_source = 'commons', image_source_url = 'https://commons.wikimedia.org/wiki/File:X.jpg',
		image_license = 'CC BY 4.0', image_author = 'Somebody', image_enrich_attempted_at = ? WHERE id = ?`, photoOf, longAgo, artist)
}

// imported stores a release as an admin's import leaves it: in the admin log, with
// two tags, one of them made on the way, and on a label.
func (s *RepairSuite) imported(title string, artist uint) uint {
	id := s.release(title, artist)
	s.exec(`UPDATE releases SET data_source = 'editor', musicbrainz_release_group_id = NULL WHERE id = ?`, id)
	s.exec(`INSERT INTO audit_logs (actor_id, action, entity_type, entity_id, created_at) VALUES (?, 'create_release', 'release', ?, ?)`, s.user, id, longAgo)
	s.exec(`INSERT INTO tags (name, slug, category, usage_count, created_at, updated_at) VALUES ('noise', 'noise', 'genre', 5, @then, @then), ('lathe', 'lathe', 'other', 1, @then, @then)
		ON CONFLICT DO NOTHING`, map[string]any{"then": longAgo})
	s.exec(`INSERT INTO entity_tags (tag_id, entity_type, entity_id, added_by_user_id, created_at) SELECT id, 'release', ?, ?, ? FROM tags ORDER BY id`, id, s.user, longAgo)
	s.exec(`INSERT INTO tag_votes (tag_id, entity_type, entity_id, user_id, vote, created_at) SELECT id, 'release', ?, ?, 1, ? FROM tags WHERE name = 'lathe'`, id, s.user, longAgo)
	label := s.id(`INSERT INTO labels (name, slug) VALUES (@name, @name) RETURNING id`, map[string]any{"name": "label of " + title})
	s.exec(`INSERT INTO release_labels (release_id, label_id, catalog_number) VALUES (?, ?, 'CAT-9')`, id, label)
	s.exec(`DELETE FROM release_label_assertions WHERE release_id = ?`, id)
	s.exec(`INSERT INTO release_label_assertions (release_id, label_id, source, asserted_by_user_id, created_at) VALUES (?, ?, 'editor', ?, ?)`, id, label, s.user, longAgo)
	s.exec(`INSERT INTO audit_logs (actor_id, action, entity_type, entity_id, metadata, created_at)
		VALUES (?, 'add_release_to_label', 'label', ?, jsonb_build_object('release_id', CAST(? AS int)), ?)`, s.user, label, id, longAgo)
	return id
}

// reviewed stores an artist for each kind of entry, and lists them all.
func (s *RepairSuite) reviewed() removals {
	page := "https://cirrus.bandcamp.com"
	player := s.artist("Cirrus", mbid(1), func(a *catalogm.Artist) { a.Social.Bandcamp = &page })
	wrong := s.release("Of another act", player)
	s.exec(`UPDATE releases SET musicbrainz_release_group_id = NULL, release_year = NULL WHERE id = ?`, wrong)
	s.exec(`UPDATE artists SET bandcamp_embed_url = ?, bandcamp_embed_source = 'release_derived' WHERE id = ?`, albumOf(wrong), player)
	photo := s.artist("Stratus", "", func(a *catalogm.Artist) {
		a.Social.Spotify = testutil.Ptr("https://open.spotify.com/artist/BBBBBBBBBBBBBBBBBBBBBB")
	})
	s.photo(photo)
	other := s.artist("Cumulus", mbid(3), nil)
	release := s.imported("Imported", other)
	s.play(other, release, "matcher")
	return removals{
		Players:  []valueRemoval{{player, "Cirrus", albumOf(wrong)}},
		Photos:   []valueRemoval{{photo, "Stratus", photoOf}},
		Releases: []releaseRemoval{{release, "Imported", other, true}},
	}
}

func (s *RepairSuite) TestRemovesWhatWasReviewedAndPutsItBack() {
	list := s.reviewed()
	player, photo, release := list.Players[0].ArtistID, list.Photos[0].ArtistID, list.Releases[0].ID
	start := s.everything()
	opts := s.removal(list)

	out, digest := s.dryRun(opts)
	s.Regexp(`^removal3-releases1-skip0-`, digest)
	for _, want := range []string{
		"To change: 3 artists\n", "releases to delete              1, linked to 1 radio plays",
		fmt.Sprintf(`album player: "release_derived" %q -> empty empty`, list.Players[0].Now),
		`photo: "Somebody" "CC BY 4.0" "commons" "https://commons.wikimedia.org/wiki/File:X.jpg" "` + photoOf + `" -> empty empty empty empty empty`,
		fmt.Sprintf(`delete release %d "Imported", 1 plays; reviewed, though `+importedTraces, release),
		`labels ["label of Imported"], tags ["lathe" "noise"]`,
		fmt.Sprintf(`"Cirrus", Bandcamp page "https://cirrus.bandcamp.com": the rule gives %q`, list.Players[0].Now),
		`"Of another act", no year,`, "without a MusicBrainz id, GAVE THE PLAYER THAT GOES\n",
		`"Stratus": last looked up by the sweep 2025-01-02, links that can keep out the photo of a namesake ["https://open.spotify.com/artist/BBBBBBBBBBBBBBBBBBBBBB"]`,
		"The admin log keeps its entries about a deleted release",
	} {
		s.Contains(out, want)
	}
	s.NotContains(out, "bring the wrong match back")

	record := s.apply(opts)
	s.Nil(s.of(player, "bandcamp_embed_url"))
	s.Nil(s.of(player, "bandcamp_embed_source"))
	s.Equal(mbid(1), *s.of(player, "musicbrainz_artist_id"))
	s.Equal("https://cirrus.bandcamp.com", *s.of(player, "bandcamp"))
	s.Equal(1, s.count("artists", `id = ? AND num_nonnulls(image_url, image_source, image_source_url, image_license, image_author) = 0 AND image_enrich_attempted_at IS NOT NULL`, photo))
	s.Equal(0, s.count("releases", "id = ?", release))
	s.Equal(0, s.count("entity_tags", "true")+s.count("tag_votes", "true")+s.count("release_labels", "true"))
	s.Equal(1, s.count("tags", "name = 'noise' AND usage_count = 4"))
	s.Equal(1, s.count("tags", "name = 'lathe' AND usage_count = 0"))
	s.Equal(2, s.count("audit_logs", "true"), "the admin log stays")
	s.Equal(1, s.count("radio_plays", "release_id IS NULL"))

	again, digest := s.dryRun(opts)
	s.Contains(again, skipDone+": 2\n")
	s.Contains(again, skipDoneGone+": 1\n")
	_, err := s.run(s.confirmed(opts, digest))
	s.ErrorContains(err, "the plan changes nothing")

	s.apply(options{undoPath: record})
	s.Equal(start, s.everything())
	out, _ = s.dryRun(options{undoPath: record})
	s.Contains(out, "To put back: 0 artists\n")
}

// A repair and a removal of the same artist, undone one after the other.
func (s *RepairSuite) TestEachRecordIsUndoneByItself() {
	for _, laterFirst := range []bool{true, false} {
		s.TearDownTest()
		s.SetupTest()
		e, own := s.full()
		s.photo(e.ArtistID)
		extra := s.imported("Extra", e.ArtistID)
		start := s.everything()
		repair := s.apply(options{repairsPath: s.file([]entry{e})})
		between := s.everything()
		removal := s.apply(s.removal(removals{
			Players:  []valueRemoval{{e.ArtistID, "Nimbus", albumOf(e.Releases[1])}},
			Photos:   []valueRemoval{{e.ArtistID, "Nimbus", photoOf}},
			Releases: []releaseRemoval{{extra, "Extra", e.ArtistID, true}},
		}))
		s.Equal(1, s.count("releases", "true"))
		if laterFirst {
			s.apply(options{undoPath: removal})
			s.Equal(between, s.everything())
			s.apply(options{undoPath: repair})
		} else {
			s.apply(options{undoPath: repair})
			s.Equal(strings.ToUpper(mbid(1)), *s.of(e.ArtistID, "musicbrainz_artist_id"))
			s.Nil(s.of(e.ArtistID, "image_url"))
			s.apply(options{undoPath: removal})
		}
		s.Equal(start, s.everything())
		s.Equal(1, s.count("releases", "id = ?", own))
	}
}

// "reviewed" lifts what the import left. Everything else that names the release
// keeps it, one table at a time.
func (s *RepairSuite) TestReviewedLiftsTheImportAlone() {
	nimbus, other := s.artist("Nimbus", mbid(1), nil), s.artist("Other", "", nil)
	stranger := s.id(`INSERT INTO users (email, username) VALUES ('stranger@example.com', 'stranger') RETURNING id`)
	kept := map[string]uint{}
	keep := func(meaning string, leave func(uint)) {
		kept[meaning] = s.imported(meaning, nimbus)
		leave(kept[meaning])
	}
	keep("credited to somebody else", func(r uint) {
		s.exec(`INSERT INTO artist_releases (artist_id, release_id, role) VALUES (?, ?, 'featured')`, other, r)
	})
	keep(traceMeaning["radio_plays"], func(r uint) { s.play(nimbus, r, "admin") })
	keep(traceMeaning[tagTable], func(r uint) {
		s.exec(`UPDATE entity_tags SET added_by_user_id = ? WHERE entity_id = ? AND tag_id = (SELECT id FROM tags WHERE name = 'noise')`, stranger, r)
	})
	keep(traceMeaning[voteTable], func(r uint) {
		s.exec(`INSERT INTO tag_votes (tag_id, entity_type, entity_id, user_id, vote) SELECT id, 'release', ?, ?, -1 FROM tags WHERE name = 'lathe'`, r, stranger)
	})
	for _, ref := range catalog.EntityRefColumns() {
		if ref.Table != imageQueue && ref.Table != tagTable && ref.Table != voteTable {
			// In the admin log this is an entry of another kind.
			keep(traceMeaning[ref.Table], func(r uint) { s.bareRow(ref.Table, ref.IDColumn, r) })
		}
	}
	s.Greater(len(kept), 12)
	free := s.imported("Free", nimbus)

	var list removals
	for meaning, id := range kept {
		list.Releases = append(list.Releases, releaseRemoval{id, meaning, nimbus, true})
	}
	list.Releases = append(list.Releases, releaseRemoval{free, "Free", nimbus, true})
	opts := s.removal(list)
	out, _ := s.dryRun(opts)
	for meaning, id := range kept {
		detail := fmt.Sprintf("%q: %s (1))", meaning, meaning)
		if meaning == "credited to somebody else" {
			detail = fmt.Sprintf("%q, artists [", meaning)
		}
		s.Contains(out, fmt.Sprintf("release %d (%s", id, detail))
	}
	s.apply(opts)
	s.Equal(len(kept), s.count("releases", "true"))
	s.Equal(0, s.count("releases", "id = ?", free))

	unreviewed := s.imported("Unreviewed", nimbus)
	out, _ = s.dryRun(s.removal(removals{Releases: []releaseRemoval{{unreviewed, "Unreviewed", nimbus, false}}}))
	s.Contains(out, skipTouched+": 1\n")
	s.Contains(out, `"Unreviewed": `+importedTraces)
}

func (s *RepairSuite) TestRemovesOnlyWhatIsStillAsReviewed() {
	list := s.reviewed()
	list.Players = append(list.Players, valueRemoval{999999, "Gone", "x"}, valueRemoval{list.Releases[0].ArtistID, "Cumulus", "x"})
	list.Photos = append(list.Photos, valueRemoval{list.Players[0].ArtistID, "Old name", "x"})
	s.exec(`UPDATE artists SET bandcamp_embed_url = 'https://cirrus.bandcamp.com/album/right', bandcamp_embed_source = 'manual' WHERE id = ?`, list.Players[0].ArtistID)
	s.exec(`UPDATE artists SET image_url = 'https://example.com/right.jpg' WHERE id = ?`, list.Photos[0].ArtistID)
	s.exec(`UPDATE releases SET title = 'Right' WHERE id = ?`, list.Releases[0].ID)
	out, _ := s.dryRun(s.removal(list))
	for _, want := range []string{
		"To change: 0 artists\n", skipNotJudged + ": 2\n", `"https://cirrus.bandcamp.com/album/right"`, `"https://example.com/right.jpg"`,
		skipRetitled + ": 1\n", `("Right")`, skipGone + ": 1\n", skipDone + ": 1\n", skipRenamed + ": 1\n",
	} {
		s.Contains(out, want)
	}
}

// The API's deletion takes the tags out of their count and gives the artist the
// next album player, or none.
func (s *RepairSuite) TestRemovesAReleaseAsTheAPIDoes() {
	for _, another := range []bool{true, false} {
		left := func(remove func(release, artist uint)) map[string][]string {
			s.TearDownTest()
			s.SetupTest()
			group = 7000
			artist := s.artist("Cumulus", mbid(3), nil)
			release := s.imported("Imported", artist)
			if another {
				s.release("Another", artist)
			}
			s.exec(`UPDATE artists SET bandcamp_embed_url = ?, bandcamp_embed_source = 'release_derived' WHERE id = ?`, albumOf(release), artist)
			remove(release, artist)
			s.Equal(another, s.of(artist, "bandcamp_embed_url") != nil)
			all := map[string][]string{}
			for table, rows := range s.everything() {
				switch table {
				case "artists", "releases", "artist_releases", "release_external_links", "release_labels", "release_label_assertions", "audit_logs", "tags", "entity_tags", "tag_votes":
					all[table] = rows
				}
			}
			return all
		}
		byAPI := left(func(release, _ uint) {
			s.Require().NoError(catalog.NewReleaseService(s.db).DeleteRelease(release))
		})
		s.Equal(byAPI, left(func(release, artist uint) {
			s.apply(s.removal(removals{Releases: []releaseRemoval{{release, "Imported", artist, true}}}))
		}))
	}
}

// What comes between the plan and the deletion rolls it back, even where a review
// lifted the same kind of trace.
func (s *RepairSuite) TestATraceDuringTheRunRollsARemovalBack() {
	list := s.reviewed()
	release := list.Releases[0].ID
	now, err := loadForRemovals(s.db, list)
	s.Require().NoError(err)
	p := planRemovals(list, now)
	for _, statement := range []string{
		`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action) VALUES (@user, 'release', @release, 'save')`,
		`INSERT INTO audit_logs (action, entity_type, entity_id) VALUES ('create_release', 'release', @release)`,
		`WITH t AS (INSERT INTO tags (name, slug, category) VALUES ('new', 'new', 'genre') RETURNING id) INSERT INTO entity_tags (tag_id, entity_type, entity_id, added_by_user_id) SELECT id, 'release', @release, @user FROM t`,
		`DELETE FROM entity_tags WHERE entity_id = @release`,
	} {
		tx := s.db.Begin()
		s.Require().NoError(tx.Error)
		s.Require().NoError(tx.Exec(statement, map[string]any{"user": s.user, "release": release}).Error, statement)
		s.ErrorIs(p.Write(tx), errChanged, statement)
		s.Require().NoError(tx.Rollback().Error)
	}
	s.Require().NoError(s.db.Transaction(p.Write), "and without it the plan goes through")
}

// An account that is closed in between leaves what it would have left without the
// removal: the tags and the label without a name, and no vote.
func (s *RepairSuite) TestUndoOfARemovalAfterAnAccountIsClosed() {
	closeAccount := func() {
		s.exec(`UPDATE audit_logs SET actor_id = NULL`)
		s.exec(`DELETE FROM users WHERE id = ?`, s.user)
	}
	state := func(between func(removals)) map[string][]string {
		s.TearDownTest()
		s.SetupTest()
		group = 8000
		between(s.reviewed())
		all := s.everything()
		return map[string][]string{"tags": all["tags"], "entity_tags": all["entity_tags"], "tag_votes": all["tag_votes"],
			"assertions": all["release_label_assertions"], "releases": all["releases"]}
	}
	want := state(func(removals) { closeAccount() })
	s.Len(want["entity_tags"], 2)
	s.Empty(want["tag_votes"])
	s.Equal(want, state(func(list removals) {
		record := s.apply(s.removal(list))
		closeAccount()
		s.apply(options{undoPath: record})
	}))
}

// Whoever deletes something with the same tag holds the tag and then waits for the
// artists, so both runs take the tag before they close the artists.
func (s *RepairSuite) TestWaitsForATagBeforeItClosesTheArtists() {
	list := s.reviewed()
	run := func(opts options) options {
		_, digest := s.dryRun(opts)
		opts = s.confirmed(opts, digest)
		writer := s.db.Begin()
		s.Require().NoError(writer.Error)
		defer writer.Rollback()
		s.Require().NoError(writer.Exec(`SELECT 1 FROM tags WHERE name = 'noise' FOR UPDATE`).Error)
		done := testutil.StartOnAnotherConnection(s.T(), s.db, func() error {
			_, err := s.run(opts)
			return err
		})
		s.Require().NoError(writer.Exec(`SET LOCAL lock_timeout = '1s'`).Error)
		s.Require().NoError(writer.Exec(`UPDATE artists SET updated_at = now() WHERE id = ?`, list.Photos[0].ArtistID).Error)
		s.Require().NoError(writer.Commit().Error)
		s.Require().NoError(testutil.AwaitConcurrentWrite(s.T(), done))
		return opts
	}
	run(options{undoPath: run(s.removal(list)).RecordPath})
	s.Equal(1, s.count("releases", "id = ?", list.Releases[0].ID))
}

func (s *RepairSuite) TestUndoOfARemovalNeedsTheTagsAndLabels() {
	list := s.reviewed()
	record := s.apply(s.removal(list))
	for table, statement := range map[string]string{
		"tags": `DELETE FROM tags WHERE name = 'noise'`, "labels": `DELETE FROM labels`,
	} {
		tx := s.db.Begin()
		s.Require().NoError(tx.Error)
		s.Require().NoError(tx.Exec(statement).Error)
		saved, _, err := mbtool.ReadSaved(record, checkSaved)
		s.Require().NoError(err)
		now, err := loadStoredForUndo(tx, saved.Changes)
		s.Require().NoError(err)
		p := planUndo(saved.Changes, now)
		s.Require().Len(p.Skips, 1, table)
		s.Equal(skipNoNamed, p.Skips[0].Reason)
		s.Contains(p.Skips[0].Detail, table+", id ")
		s.Len(p.Changes, 2, "the player and the photo come back")
		s.Require().NoError(tx.Rollback().Error)
	}
}

func (s *RepairSuite) TestUndoRefusesARemovalWithSomethingElse() {
	raw, err := os.ReadFile(s.apply(s.removal(s.reviewed())))
	s.Require().NoError(err)
	for old, changed := range map[string]string{
		`"mbid":""`: `"mbid":"` + mbid(1) + `"`,
		`"after":{`: `"after":{"website":null,`,
	} {
		doc := strings.Replace(string(raw), old, changed, 1)
		if old != `"mbid":""` {
			doc = strings.Replace(doc, `"before":{`, `"before":{"website":null,`, 1)
		}
		s.NotEqual(string(raw), doc)
		path := filepath.Join(s.T().TempDir(), "record.jsonl")
		s.Require().NoError(os.WriteFile(path, []byte(doc), 0o600))
		_, err := s.run(options{undoPath: path})
		s.ErrorContains(err, "it has something that no removal takes away")
	}
}

func TestReadRemovalsRefusesAnIncompleteList(t *testing.T) {
	for name, c := range map[string]struct{ doc, reason string }{
		"good":              {`{"players":[{"id":1,"name":"Cirrus","now":"x"}],"photos":[{"id":1,"name":"Cirrus","now":"x"}]}`, ""},
		"release":           {`{"releases":[{"id":1,"title":"One","artist_id":2,"reviewed":true}]}`, ""},
		"nothing":           {`{"players":[]}`, "lists nothing"},
		"unknown field":     {`{"releases":[{"id":1,"title":"One","artist_id":2,"review":true}]}`, "unknown field"},
		"player twice":      {`{"players":[{"id":1,"name":"Cirrus","now":"x"},{"id":1,"name":"Cirrus","now":"y"}]}`, "players, artist 1"},
		"photo without now": {`{"photos":[{"id":1,"name":"Cirrus"}]}`, "photos, artist 1"},
		"release twice":     {`{"releases":[{"id":1,"title":"One","artist_id":2},{"id":1,"title":"One","artist_id":2}]}`, "release 1"},
		"release of nobody": {`{"releases":[{"id":1,"title":"One"}]}`, "release 1"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "list.json")
			require.NoError(t, os.WriteFile(path, []byte(c.doc), 0o600))
			in, err := readRemovals(path)
			if c.reason == "" {
				require.NoError(t, err)
				assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{16}$`), in.digest)
				return
			}
			assert.ErrorContains(t, err, c.reason)
		})
	}
}
