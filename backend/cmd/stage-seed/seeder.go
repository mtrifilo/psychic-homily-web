package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

// seedLockKey serializes every run of this tool against one database, so two
// agents seeding at once cannot both decide a row is missing and create it
// twice. It is a transaction-scoped advisory lock: a crash releases it.
const seedLockKey int64 = 0x7374616765736564

// seeder converges tool rows inside one transaction. In a dry run the
// transaction is READ ONLY, so Postgres itself refuses any write the code
// might attempt; every write method then reports what it would do instead.
type seeder struct {
	tx     *gorm.DB
	dryRun bool
	out    io.Writer
	in     instance
	user   *authm.User
	admin  *authm.User
	loc    *time.Location
	now    time.Time

	// changes counts the writes this run made or, in a dry run, would make.
	changes int
}

// errDryRun rolls back a dry run's transaction after it has printed its plan.
var errDryRun = errors.New("dry run")

// inTransaction runs body in one transaction that commits only on a confirmed
// run. Statement and lock timeouts keep a slow or contended stage database
// from holding the tool, or anyone it waits on, indefinitely.
func inTransaction(conn *gorm.DB, dryRun bool, body func(tx *gorm.DB) error) error {
	err := conn.Transaction(func(tx *gorm.DB) error {
		if dryRun {
			if err := tx.Exec("SET TRANSACTION READ ONLY").Error; err != nil {
				return fmt.Errorf("start a read-only transaction: %w", err)
			}
		}
		for _, stmt := range []string{
			"SET LOCAL statement_timeout = '60s'",
			"SET LOCAL lock_timeout = '15s'",
		} {
			if err := tx.Exec(stmt).Error; err != nil {
				return fmt.Errorf("%s: %w", stmt, err)
			}
		}
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", seedLockKey).Error; err != nil {
			return fmt.Errorf("take the seeding lock: %w", err)
		}
		if err := body(tx); err != nil {
			return err
		}
		if dryRun {
			return errDryRun
		}
		return nil
	})
	if errors.Is(err, errDryRun) {
		return nil
	}
	return err
}

func (s *seeder) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(s.out, format, args...)
}

// change reports one write, made or planned.
func (s *seeder) change(desc string) {
	s.changes++
	verb := "  "
	if s.dryRun {
		verb = "  would "
	}
	s.printf("%s%s\n", verb, desc)
}

// exec makes one write, or in a dry run only reports it.
func (s *seeder) exec(desc, query string, args ...any) error {
	s.change(desc)
	if s.dryRun {
		return nil
	}
	if err := s.tx.Exec(query, args...).Error; err != nil {
		return fmt.Errorf("%s: %w", desc, err)
	}
	return nil
}

// insertID inserts one row and returns its id; 0 in a dry run, where nothing
// later in the run can find the row anyway.
func (s *seeder) insertID(desc, query string, args ...any) (int64, error) {
	s.change(desc)
	if s.dryRun {
		return 0, nil
	}
	var id int64
	if err := s.tx.Raw(query, args...).Scan(&id).Error; err != nil {
		return 0, fmt.Errorf("%s: %w", desc, err)
	}
	if id == 0 {
		return 0, fmt.Errorf("%s: no id returned", desc)
	}
	return id, nil
}

// forUpdate locks the rows a read selects, on a confirmed run. Locking a
// parent row FOR UPDATE also blocks any new foreign-key reference to it until
// the transaction ends, which is what keeps a reference check true through
// the delete that follows it. A read-only transaction may not lock, and a dry
// run deletes nothing.
func (s *seeder) forUpdate() string {
	if s.dryRun {
		return ""
	}
	return " FOR UPDATE"
}

// testUsers is the two test accounts' ids: the only users whose rows the tool
// writes or removes.
func (s *seeder) testUsers() []int64 {
	return []int64{int64(s.user.ID), int64(s.admin.ID)}
}

// ─── Venues ──────────────────────────────────────────────────────────────────

// ensureVenue returns the instance's venue in role, creating it if missing and
// restoring the columns the tool owns if they have drifted. A venue that
// carries the name but not the tool's markers is someone else's: refused.
func (s *seeder) ensureVenue(role venueRole) (int64, error) {
	name, slug := s.in.venueName(role), s.in.venueSlug(role)
	var rows []struct {
		ID          int64
		Slug        *string
		State       string
		Timezone    *string
		Verified    bool
		SubmittedBy *int64
		DataSource  *string
	}
	if err := s.tx.Raw(`SELECT id, slug, state, timezone, verified, submitted_by, data_source
		FROM venues WHERE lower(name) = lower(?) AND lower(city) = lower(?)`+s.forUpdate(),
		name, venueCity).Scan(&rows).Error; err != nil {
		return 0, fmt.Errorf("look up venue %q: %w", name, err)
	}
	if len(rows) > 1 {
		return 0, fmt.Errorf("refusing: more than one venue named %q in %s", name, venueCity)
	}
	if len(rows) == 1 {
		v := rows[0]
		if !s.markedAsTool(v.DataSource, v.SubmittedBy) {
			return 0, fmt.Errorf("refusing: venue %d is named %q but was not created by this tool", v.ID, name)
		}
		if v.State != venueState || v.Timezone == nil || *v.Timezone != venueTimezone || v.Verified {
			if err := s.exec(fmt.Sprintf("restore state, timezone and verified=false on venue %d", v.ID),
				`UPDATE venues SET state = ?, timezone = ?, verified = false, updated_at = NOW() WHERE id = ?`,
				venueState, venueTimezone, v.ID); err != nil {
				return 0, err
			}
		}
		return v.ID, nil
	}
	if err := s.checkSlugFree("venues", "venue", slug); err != nil {
		return 0, err
	}
	// verified stays false: the scene pages and the weekly scene digest list
	// only verified venues, so an unverified test venue never reaches a real
	// follower's digest email. No address: the street geocode sweep then has
	// nothing to look up.
	return s.insertID(fmt.Sprintf("create venue %q (%s, %s, %s)", name, venueCity, venueState, slug),
		`INSERT INTO venues (name, slug, city, state, timezone, verified, submitted_by, data_source, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, false, ?, ?, NOW(), NOW()) RETURNING id`,
		name, slug, venueCity, venueState, venueTimezone, s.admin.ID, toolDataSource)
}

// markedAsTool reports whether a venue or show carries both of the tool's
// markers: its data source and the admin test account as submitter.
func (s *seeder) markedAsTool(dataSource *string, submittedBy *int64) bool {
	return dataSource != nil && *dataSource == toolDataSource &&
		submittedBy != nil && *submittedBy == int64(s.admin.ID)
}

// checkSlugFree refuses a slug another row holds, and a slug that is another
// row's former slug: inserting it would make the slug trigger delete that
// row's redirect.
func (s *seeder) checkSlugFree(table, entityType, slug string) error {
	// #nosec G201 -- table is one of the three literal catalogue tables.
	n, err := count(s.tx, fmt.Sprintf("SELECT count(*) FROM %s WHERE slug = ?", table), slug)
	if err != nil {
		return fmt.Errorf("check slug %s: %w", slug, err)
	}
	if n > 0 {
		return fmt.Errorf("refusing: slug %s is taken in %s by a row this tool does not recognise", slug, table)
	}
	n, err = count(s.tx, "SELECT count(*) FROM entity_former_slugs WHERE entity_type = ? AND former_slug = ?", entityType, slug)
	if err != nil {
		return fmt.Errorf("check former slug %s: %w", slug, err)
	}
	if n > 0 {
		return fmt.Errorf("refusing: slug %s is a former slug of another %s", slug, entityType)
	}
	return nil
}

// ─── Artists ─────────────────────────────────────────────────────────────────

// ensureArtist returns the instance's n-th test artist, creating it if
// missing. Its city stays NULL, so no scene counts it as a local act.
func (s *seeder) ensureArtist(n int) (int64, error) {
	name, slug := s.in.artistName(n), s.in.artistSlug(n)
	var rows []struct {
		ID                        int64
		DataSource                *string
		ImageEnrichAttemptedAt    *time.Time
		LocationEnrichAttemptedAt *time.Time
		LinksEnrichAttemptedAt    *time.Time
		DiscographySyncedAt       *time.Time
		StreamingDiscoveryStatus  string
		StreamingDiscoveryReason  *string
		MusicbrainzArtistID       *string `gorm:"column:musicbrainz_artist_id"`
	}
	if err := s.tx.Raw(`SELECT id, data_source, image_enrich_attempted_at, location_enrich_attempted_at,
			links_enrich_attempted_at, discography_synced_at, streaming_discovery_status,
			streaming_discovery_reason, musicbrainz_artist_id
		FROM artists WHERE lower(name) = lower(?)`+s.forUpdate(), name).Scan(&rows).Error; err != nil {
		return 0, fmt.Errorf("look up artist %q: %w", name, err)
	}
	if len(rows) == 1 {
		a := rows[0]
		if a.DataSource == nil || *a.DataSource != toolDataSource {
			return 0, fmt.Errorf("refusing: artist %d is named %q but was not created by this tool", a.ID, name)
		}
		if a.MusicbrainzArtistID != nil && *a.MusicbrainzArtistID != "" {
			return 0, fmt.Errorf("refusing: test artist %d has a MusicBrainz id, so an enrichment job reached it; check what it wrote before seeding again", a.ID)
		}
		if !sameTime(a.ImageEnrichAttemptedAt, futureAttempt) || !sameTime(a.LocationEnrichAttemptedAt, futureAttempt) ||
			!sameTime(a.LinksEnrichAttemptedAt, futureAttempt) || !sameTime(a.DiscographySyncedAt, futureAttempt) ||
			a.StreamingDiscoveryStatus != string(catalogm.StreamingDiscoveryStatusSkipped) ||
			a.StreamingDiscoveryReason == nil || *a.StreamingDiscoveryReason != testArtistReason {
			if err := s.exec(fmt.Sprintf("restore the enrichment fences on artist %d", a.ID),
				`UPDATE artists SET image_enrich_attempted_at = ?, location_enrich_attempted_at = ?,
					links_enrich_attempted_at = ?, discography_synced_at = ?,
					streaming_discovery_status = ?, streaming_discovery_reason = ?, updated_at = NOW()
				 WHERE id = ?`,
				futureAttempt, futureAttempt, futureAttempt, futureAttempt,
				string(catalogm.StreamingDiscoveryStatusSkipped), testArtistReason, a.ID); err != nil {
				return 0, err
			}
		}
		return a.ID, nil
	}
	if err := s.checkSlugFree("artists", "artist", slug); err != nil {
		return 0, err
	}
	return s.insertID(fmt.Sprintf("create artist %q (%s)", name, slug),
		`INSERT INTO artists (name, slug, data_source, image_enrich_attempted_at, location_enrich_attempted_at,
			links_enrich_attempted_at, discography_synced_at, streaming_discovery_status,
			streaming_discovery_reason, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NOW(), NOW()) RETURNING id`,
		name, slug, toolDataSource, futureAttempt, futureAttempt, futureAttempt, futureAttempt,
		string(catalogm.StreamingDiscoveryStatusSkipped), testArtistReason)
}

// testArtistReason is the admin note on a test artist's streaming-discovery
// state. Skipped keeps it off the admin review worklist, which would
// otherwise rank it by its upcoming shows.
const testArtistReason = "Stage test data created by stage-seed; not a real act."

func sameTime(t *time.Time, want time.Time) bool {
	return t != nil && t.Equal(want)
}

// ─── Shows ───────────────────────────────────────────────────────────────────

// showSpec is one show a scenario wants, keyed within the scenario.
type showSpec struct {
	key       string
	eventDate time.Time
	cancelled bool
	venue     int64
	artist    int64
}

type toolShow struct {
	ID            int64
	SourceEventID string
	Title         *string
	EventDate     time.Time
	Status        string
	IsCancelled   bool
	City          *string
	State         *string
	SubmittedBy   *int64
	DataSource    *string
}

// ensureShows makes the scenario's shows exactly specs: missing ones are
// created, drifted ones restored, and the scenario's other shows removed.
// Returns each spec's show id by key.
func (s *seeder) ensureShows(scenario string, specs []showSpec) (map[string]int64, error) {
	var existing []toolShow
	if err := s.tx.Raw(`SELECT id, source_event_id, title, event_date, status, is_cancelled, city, state,
			submitted_by, data_source
		FROM shows WHERE source_venue = ? AND source_event_id LIKE ?
		ORDER BY id`+s.forUpdate(),
		toolShowSource, s.in.showKeyPattern(scenario)).Scan(&existing).Error; err != nil {
		return nil, fmt.Errorf("look up %s shows: %w", scenario, err)
	}
	byKey := make(map[string]toolShow, len(existing))
	for _, sh := range existing {
		if !s.markedAsTool(sh.DataSource, sh.SubmittedBy) {
			return nil, fmt.Errorf("refusing: show %d carries this tool's key %q but not its markers", sh.ID, sh.SourceEventID)
		}
		byKey[sh.SourceEventID] = sh
	}

	wanted := make(map[string]showSpec, len(specs))
	for _, spec := range specs {
		wanted[s.in.showKey(scenario, spec.key)] = spec
	}
	var stale rowSet
	for key, sh := range byKey {
		if _, ok := wanted[key]; !ok {
			stale.shows = append(stale.shows, sh.ID)
		}
	}
	slices.Sort(stale.shows)
	if err := s.remove(stale); err != nil {
		return nil, err
	}
	owned, err := s.ownedRows(nil)
	if err != nil {
		return nil, err
	}

	// A show whose date changes loses its bill first. Dates move together when
	// the scenario's day moves, and a show's new date can be another show's old
	// one; with both billed the unique (artist, venue, date) keys would collide
	// mid-way. ensureShowLinks puts every bill back.
	var redated []int64
	for key, spec := range wanted {
		if sh, ok := byKey[key]; ok && !sh.EventDate.Equal(spec.eventDate) {
			redated = append(redated, sh.ID)
		}
	}
	if len(redated) > 0 {
		slices.Sort(redated)
		if err := s.checkLinksOwned(owned, redated); err != nil {
			return nil, err
		}
		if err := s.exec(fmt.Sprintf("unbill %d shows whose date moves", len(redated)),
			`DELETE FROM show_artists WHERE show_id = ANY(?)`, idArray(redated)); err != nil {
			return nil, err
		}
	}

	ids := make(map[string]int64, len(specs))
	for _, spec := range specs {
		key := s.in.showKey(scenario, spec.key)
		title := s.in.showTitle(scenario, spec.key)
		sh, ok := byKey[key]
		var id int64
		if ok {
			id = sh.ID
			if sh.Title == nil || *sh.Title != title || !sh.EventDate.Equal(spec.eventDate) ||
				sh.Status != string(catalogm.ShowStatusApproved) || sh.IsCancelled != spec.cancelled ||
				sh.City == nil || *sh.City != venueCity || sh.State == nil || *sh.State != venueState {
				if err := s.exec(fmt.Sprintf("restore show %d %q (%s, cancelled=%t)", id, title, s.day(spec.eventDate), spec.cancelled),
					`UPDATE shows SET title = ?, event_date = ?, status = ?, is_cancelled = ?, city = ?, state = ?, updated_at = NOW()
					 WHERE id = ?`,
					title, spec.eventDate, string(catalogm.ShowStatusApproved), spec.cancelled, venueCity, venueState, id); err != nil {
					return nil, err
				}
			}
		} else {
			slug := s.in.showSlug(scenario, spec.key)
			if err := s.checkSlugFree("shows", "show", slug); err != nil {
				return nil, err
			}
			created, err := s.insertID(fmt.Sprintf("create show %q on %s (cancelled=%t)", title, s.day(spec.eventDate), spec.cancelled),
				`INSERT INTO shows (title, slug, event_date, city, state, status, is_cancelled, submitted_by,
					data_source, source_venue, source_event_id, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NOW(), NOW()) RETURNING id`,
				title, slug, spec.eventDate, venueCity, venueState, string(catalogm.ShowStatusApproved), spec.cancelled,
				s.admin.ID, toolDataSource, toolShowSource, key)
			if err != nil {
				return nil, err
			}
			id = created
		}
		if err := s.ensureShowLinks(owned, id, spec); err != nil {
			return nil, err
		}
		ids[spec.key] = id
	}
	return ids, nil
}

// checkLinksOwned refuses when any of shows is linked to a venue or artist
// the tool did not create: unlinking it would remove someone else's row.
func (s *seeder) checkLinksOwned(owned rowSet, shows []int64) error {
	n, err := count(s.tx, `SELECT count(*) FROM show_venues WHERE show_id = ANY(?) AND NOT (venue_id = ANY(?))`,
		idArray(shows), idArray(owned.venues))
	if err != nil {
		return fmt.Errorf("check show venues: %w", err)
	}
	m, err := count(s.tx, `SELECT count(*) FROM show_artists WHERE show_id = ANY(?) AND NOT (artist_id = ANY(?))`,
		idArray(shows), idArray(owned.artists))
	if err != nil {
		return fmt.Errorf("check show artists: %w", err)
	}
	if n+m > 0 {
		return fmt.Errorf("refusing: shows %v are linked to %d venues and %d artists this tool did not create", shows, n, m)
	}
	return nil
}

// ensureShowLinks makes the show play exactly spec.venue with exactly
// spec.artist as its only act, with the denormalized date and venue the
// product's own create path stamps on the bill.
func (s *seeder) ensureShowLinks(owned rowSet, showID int64, spec showSpec) error {
	if showID == 0 {
		// A dry run's new show: it has no links to compare, and its venue or
		// artist may be new too.
		s.change(fmt.Sprintf("link the new show to venue %d and artist %d", spec.venue, spec.artist))
		return nil
	}
	if err := s.checkLinksOwned(owned, []int64{showID}); err != nil {
		return err
	}
	var venues []int64
	if err := s.tx.Raw(`SELECT venue_id FROM show_venues WHERE show_id = ? ORDER BY venue_id`, showID).Scan(&venues).Error; err != nil {
		return fmt.Errorf("read venues of show %d: %w", showID, err)
	}
	if !slices.Equal(venues, []int64{spec.venue}) {
		if err := s.exec(fmt.Sprintf("set show %d's venue to %d", showID, spec.venue),
			`DELETE FROM show_venues WHERE show_id = ? AND venue_id <> ?`, showID, spec.venue); err != nil {
			return err
		}
		if !slices.Contains(venues, spec.venue) {
			if err := s.exec(fmt.Sprintf("link show %d to venue %d", showID, spec.venue),
				`INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)`, showID, spec.venue); err != nil {
				return err
			}
		}
	}

	var bill []struct {
		ArtistID  int64
		Position  int
		SetType   *string
		EventDate *time.Time
		VenueID   *int64
	}
	if err := s.tx.Raw(`SELECT artist_id, position, set_type, event_date, venue_id FROM show_artists WHERE show_id = ?`,
		showID).Scan(&bill).Error; err != nil {
		return fmt.Errorf("read the bill of show %d: %w", showID, err)
	}
	ok := len(bill) == 1 && bill[0].ArtistID == spec.artist && bill[0].Position == 0 &&
		bill[0].SetType != nil && *bill[0].SetType == headlinerSetType &&
		bill[0].EventDate != nil && bill[0].EventDate.Equal(spec.eventDate) &&
		bill[0].VenueID != nil && *bill[0].VenueID == spec.venue
	if ok {
		return nil
	}
	if len(bill) > 0 {
		if err := s.exec(fmt.Sprintf("clear the bill of show %d", showID),
			`DELETE FROM show_artists WHERE show_id = ?`, showID); err != nil {
			return err
		}
	}
	return s.exec(fmt.Sprintf("bill artist %d on show %d", spec.artist, showID),
		`INSERT INTO show_artists (show_id, artist_id, position, set_type, event_date, venue_id)
		 VALUES (?, ?, 0, ?, ?, ?)`, showID, spec.artist, headlinerSetType, spec.eventDate, spec.venue)
}

const headlinerSetType = "headliner"

// day prints an instant as its venue-local date.
func (s *seeder) day(t time.Time) string {
	return t.In(s.loc).Format(dayLayout)
}

const dayLayout = "2006-01-02"

// ─── Bookmarks ───────────────────────────────────────────────────────────────

// ensureBookmarks makes the test user's bookmarks of entityType with action
// exactly ids, among the candidates (the scenario's own rows): missing ones
// are added as the product's follow and save write them (no settings), and
// the user's other bookmarks of those candidates are removed.
func (s *seeder) ensureBookmarks(entityType engagementm.BookmarkEntityType, action engagementm.BookmarkAction, ids, candidates []int64) error {
	var have []int64
	if err := s.tx.Raw(`SELECT entity_id FROM user_bookmarks
		WHERE user_id = ? AND entity_type = ? AND action = ? AND entity_id = ANY(?) ORDER BY entity_id`,
		s.user.ID, string(entityType), string(action), idArray(candidates)).Scan(&have).Error; err != nil {
		return fmt.Errorf("read %s %s bookmarks: %w", entityType, action, err)
	}
	for _, id := range have {
		if !slices.Contains(ids, id) {
			if err := s.exec(fmt.Sprintf("remove the test user's %s of %s %d", action, entityType, id),
				`DELETE FROM user_bookmarks WHERE user_id = ? AND entity_type = ? AND action = ? AND entity_id = ?`,
				s.user.ID, string(entityType), string(action), id); err != nil {
				return err
			}
		}
	}
	for _, id := range ids {
		if id != 0 && slices.Contains(have, id) {
			continue
		}
		if err := s.exec(fmt.Sprintf("add the test user's %s of %s %d", action, entityType, id),
			`INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
			 VALUES (?, ?, ?, ?, NOW()) ON CONFLICT DO NOTHING`,
			s.user.ID, string(entityType), id, string(action)); err != nil {
			return err
		}
	}
	return nil
}

// ─── Ownership and removal ───────────────────────────────────────────────────

// ownedRows is every tool row in the database, or only one instance's when in
// is not nil, locked on a confirmed run.
func (s *seeder) ownedRows(in *instance) (rowSet, error) {
	var r rowSet
	venueQ := `SELECT id FROM venues WHERE data_source = ? AND submitted_by = ?`
	venueArgs := []any{toolDataSource, s.admin.ID}
	showQ := `SELECT id FROM shows WHERE data_source = ? AND submitted_by = ? AND source_venue = ?`
	showArgs := []any{toolDataSource, s.admin.ID, toolShowSource}
	artistQ := `SELECT id FROM artists WHERE data_source = ?`
	artistArgs := []any{toolDataSource}
	if in != nil {
		venueQ += ` AND name IN (?, ?)`
		venueArgs = append(venueArgs, in.venueName(mainVenue), in.venueName(annexVenue))
		showQ += ` AND source_event_id LIKE ?`
		showArgs = append(showArgs, in.showKeyPattern(""))
		artistQ += ` AND name LIKE ?`
		artistArgs = append(artistArgs, in.artistNamePattern())
	}
	for _, q := range []struct {
		query string
		args  []any
		into  *[]int64
	}{
		{venueQ, venueArgs, &r.venues},
		{artistQ, artistArgs, &r.artists},
		{showQ, showArgs, &r.shows},
	} {
		if err := s.tx.Raw(q.query+` ORDER BY id`+s.forUpdate(), q.args...).Scan(q.into).Error; err != nil {
			return rowSet{}, fmt.Errorf("find tool rows: %w", err)
		}
	}
	return r, nil
}

// remove deletes doomed and the rows that hang off them, all of them tool rows
// or the test accounts' own, after foreignRefs proves nothing else points at
// them. A count that does not match what was found aborts the transaction.
func (s *seeder) remove(doomed rowSet) error {
	if doomed.empty() {
		return nil
	}
	owned, err := s.ownedRows(nil)
	if err != nil {
		return err
	}
	for _, kind := range doomed.byKind() {
		mine := map[string][]int64{"venues": owned.venues, "artists": owned.artists, "shows": owned.shows}[kind.table]
		for _, id := range kind.ids {
			if !slices.Contains(mine, id) {
				return fmt.Errorf("refusing: %s %d is not a row this tool created", kind.table, id)
			}
		}
	}
	refs, err := foreignRefs(s.tx, doomed, owned, s.testUsers())
	if err != nil {
		return err
	}
	if len(refs) > 0 {
		return fmt.Errorf("refusing to delete: rows this tool did not create point at its rows (%s); remove or repoint them by hand first", describeRefs(refs))
	}

	users := idArray(s.testUsers())
	for _, kind := range doomed.byKind() {
		if len(kind.ids) == 0 {
			continue
		}
		if err := s.exec(fmt.Sprintf("remove the test accounts' bookmarks of %d %s", len(kind.ids), kind.table),
			`DELETE FROM user_bookmarks WHERE user_id = ANY(?) AND entity_type = ? AND entity_id = ANY(?)`,
			users, kind.entityType, idArray(kind.ids)); err != nil {
			return err
		}
	}
	if len(doomed.venues) > 0 {
		if err := s.exec(fmt.Sprintf("remove the test accounts' venue alerts for %d venues", len(doomed.venues)),
			`DELETE FROM notification_log WHERE user_id = ANY(?) AND entity_type = ? AND entity_id = ANY(?)`,
			users, venueAlertType, idArray(doomed.venues)); err != nil {
			return err
		}
	}
	// Shows first: their delete cascades to show_venues, show_artists,
	// show_dedup_keys and venue_show_alert_batch, all proven to be tool rows.
	for _, kind := range []struct {
		table string
		ids   []int64
	}{{"shows", doomed.shows}, {"artists", doomed.artists}, {"venues", doomed.venues}} {
		if len(kind.ids) == 0 {
			continue
		}
		desc := fmt.Sprintf("delete %d %s %v", len(kind.ids), kind.table, kind.ids)
		s.change(desc)
		if s.dryRun {
			continue
		}
		// #nosec G201 -- table is one of the three literals above.
		res := s.tx.Exec(fmt.Sprintf("DELETE FROM %s WHERE id = ANY(?)", kind.table), pq.Int64Array(kind.ids))
		if res.Error != nil {
			return fmt.Errorf("%s: %w", desc, res.Error)
		}
		if res.RowsAffected != int64(len(kind.ids)) {
			return fmt.Errorf("%s: deleted %d rows, expected %d", desc, res.RowsAffected, len(kind.ids))
		}
	}
	return nil
}
