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
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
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
	// removedShows are the shows this run deleted or, in a dry run, would
	// have. A dry run still reads their rows, so later steps skip them to
	// plan what a confirmed run would do.
	removedShows []int64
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

// result prints a scenario's one machine-readable line: space-separated
// key=value pairs after the word "result", for a driver that needs the venue,
// the day or the ids to check without parsing prose. In a dry run, ids of rows
// not yet created are 0.
func (s *seeder) result(scenario string, venue int64, fields ...string) error {
	// The stored slug, not the one the naming rule would give: a venue's slug
	// is never rewritten by the tool, so an older or edited one stays.
	slug := s.in.venueSlug(mainVenue)
	if venue != 0 {
		var stored *string
		if err := s.tx.Raw(`SELECT slug FROM venues WHERE id = ?`, venue).Scan(&stored).Error; err != nil {
			return fmt.Errorf("read the slug of venue %d: %w", venue, err)
		}
		if stored != nil {
			slug = *stored
		}
	}
	line := fmt.Sprintf("result scenario=%s instance=%s dry_run=%t venue_id=%d venue_slug=%s",
		scenario, s.in, s.dryRun, venue, slug)
	for _, f := range fields {
		line += " " + f
	}
	s.printf("%s\n", line)
	return nil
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
// the transaction ends, which keeps the foreign-key half of a reference check
// true through the delete that follows it; remove re-checks the tables with
// no foreign key after deleting. A read-only transaction may not lock, and a
// dry run deletes nothing.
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
// restoring the columns the tool owns if they have drifted. It is found by
// its name or by its slug, which a rename keeps, so a test venue renamed by
// hand is adopted and its name put back. A venue that carries the name or the
// slug but not the tool's markers is someone else's: refused.
func (s *seeder) ensureVenue(role venueRole) (int64, error) {
	name, slug := s.in.venueName(role), s.in.venueSlug(role)
	var rows []struct {
		ID          int64
		Name        string
		City        string
		State       string
		Timezone    *string
		Verified    bool
		SubmittedBy *int64
		DataSource  *string
	}
	if err := s.tx.Raw(`SELECT id, name, city, state, timezone, verified, submitted_by, data_source
		FROM venues WHERE (lower(name) = lower(?) AND lower(city) = lower(?)) OR slug = ?
		ORDER BY id`+s.forUpdate(),
		name, venueCity, slug).Scan(&rows).Error; err != nil {
		return 0, fmt.Errorf("look up venue %q: %w", name, err)
	}
	for _, v := range rows {
		if !s.markedAsTool(v.DataSource, v.SubmittedBy) {
			return 0, fmt.Errorf("refusing: venue %d has the name %q or the slug %s but was not created by this tool", v.ID, name, slug)
		}
	}
	if len(rows) > 1 {
		return 0, fmt.Errorf("refusing: venues %d and %d both claim to be %q; remove one with clean --all", rows[0].ID, rows[1].ID, name)
	}
	if len(rows) == 1 {
		v := rows[0]
		if v.Name != name || v.City != venueCity || v.State != venueState || v.Timezone == nil || *v.Timezone != venueTimezone || v.Verified {
			if err := s.exec(fmt.Sprintf("restore name, place, timezone and verified=false on venue %d", v.ID),
				`UPDATE venues SET name = ?, city = ?, state = ?, timezone = ?, verified = false, updated_at = NOW() WHERE id = ?`,
				name, venueCity, venueState, venueTimezone, v.ID); err != nil {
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
		return fmt.Errorf("refusing: slug %s is a former slug of another %s (if that is a test row renamed by hand, clean removes it)", slug, entityType)
	}
	return nil
}

// ─── Artists ─────────────────────────────────────────────────────────────────

// ensureArtist returns the scenario's n-th test artist in the instance,
// creating it if missing. Its city stays NULL, so no scene counts it as a
// local act.
func (s *seeder) ensureArtist(scenario string, n int) (int64, error) {
	name, slug := s.in.artistName(scenario, n), s.in.artistSlug(scenario, n)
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
	// untitled stores the show with an empty title, the way an ingested
	// listing is stored: nearly every real show is known only by its bill.
	untitled bool
	// partyNight marks a night known by its name. The product counts the mark
	// only while artists is empty.
	partyNight bool
	// nightKind is the kind of night in a source's words, "" when unstated.
	nightKind string
	venue     int64
	// artists is the bill in order; the first one headlines.
	artists []int64
	// textActs are the names on the bill with no artist row.
	textActs []textActSpec
}

// textActSpec is one text-only name. position is its place on the whole bill,
// artists included.
type textActSpec struct {
	name, kind string
	position   int
}

// flags prints the spec's flags for a plan line.
func (spec showSpec) flags() string {
	text := fmt.Sprintf("cancelled=%t", spec.cancelled)
	if spec.partyNight {
		text += ", party night"
	}
	if spec.nightKind != "" {
		text += fmt.Sprintf(", kind=%q", spec.nightKind)
	}
	return text
}

// sameText reports whether a nullable column holds want, "" meaning NULL.
func sameText(have *string, want string) bool {
	if have == nil {
		return want == ""
	}
	return want != "" && *have == want
}

type toolShow struct {
	ID            int64
	SourceEventID string
	Title         *string
	EventDate     time.Time
	Status        string
	IsCancelled   bool
	IsPartyNight  bool
	NightKind     *string
	City          *string
	State         *string
	SubmittedBy   *int64
	DataSource    *string
}

// ensureShows makes the scenario's shows exactly specs: missing ones are
// created, drifted ones restored, and the scenario's other shows removed.
// Returns the show ids in the order of specs.
func (s *seeder) ensureShows(scenario string, specs []showSpec) ([]int64, error) {
	var existing []toolShow
	if err := s.tx.Raw(`SELECT id, source_event_id, title, event_date, status, is_cancelled, is_party_night, night_kind,
			city, state, submitted_by, data_source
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

	wanted := make(map[string]bool, len(specs))
	for _, spec := range specs {
		wanted[s.in.showKey(scenario, spec.key)] = true
	}
	var stale rowSet
	for key, sh := range byKey {
		if !wanted[key] {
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

	// Every kept show must be linked only to tool rows: restoring its links
	// would otherwise remove someone else's row.
	var kept []int64
	var redated []int64
	for _, spec := range specs {
		if sh, ok := byKey[s.in.showKey(scenario, spec.key)]; ok {
			kept = append(kept, sh.ID)
			if !sh.EventDate.Equal(spec.eventDate) {
				redated = append(redated, sh.ID)
			}
		}
	}
	if err := s.checkLinksOwned(owned, kept); err != nil {
		return nil, err
	}
	// A show whose date changes loses its bill first. Dates move together when
	// the scenario's day moves, and a show's new date can be another show's old
	// one; with both billed the unique (artist, venue, date) keys would collide
	// mid-way. ensureShowLinks puts every bill back.
	if len(redated) > 0 {
		if err := s.exec(fmt.Sprintf("unbill %d shows whose date moves", len(redated)),
			`DELETE FROM show_artists WHERE show_id = ANY(?)`, idArray(redated)); err != nil {
			return nil, err
		}
	}

	ids := make([]int64, len(specs))
	created := make([]bool, len(specs))
	for i, spec := range specs {
		key := s.in.showKey(scenario, spec.key)
		title := s.in.showTitle(scenario, spec.key)
		if spec.untitled {
			title = ""
		}
		sh, ok := byKey[key]
		if ok {
			ids[i] = sh.ID
			if sh.Title == nil || *sh.Title != title || !sh.EventDate.Equal(spec.eventDate) ||
				sh.Status != string(catalogm.ShowStatusApproved) || sh.IsCancelled != spec.cancelled ||
				sh.IsPartyNight != spec.partyNight || !sameText(sh.NightKind, spec.nightKind) ||
				sh.City == nil || *sh.City != venueCity || sh.State == nil || *sh.State != venueState {
				if err := s.exec(fmt.Sprintf("restore show %d %s title=%q (%s, %s)", sh.ID, key, title, s.day(spec.eventDate), spec.flags()),
					`UPDATE shows SET title = ?, event_date = ?, status = ?, is_cancelled = ?, is_party_night = ?, night_kind = ?,
						city = ?, state = ?, updated_at = NOW()
					 WHERE id = ?`,
					title, spec.eventDate, string(catalogm.ShowStatusApproved), spec.cancelled, spec.partyNight,
					utils.NilIfEmpty(spec.nightKind), venueCity, venueState, sh.ID); err != nil {
					return nil, err
				}
			}
			continue
		}
		slug := s.in.showSlug(scenario, spec.key)
		if err := s.checkSlugFree("shows", "show", slug); err != nil {
			return nil, err
		}
		id, err := s.insertID(fmt.Sprintf("create show %s title=%q on %s (%s)", key, title, s.day(spec.eventDate), spec.flags()),
			`INSERT INTO shows (title, slug, event_date, city, state, status, is_cancelled, is_party_night, night_kind,
				submitted_by, data_source, source_venue, source_event_id, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NOW(), NOW()) RETURNING id`,
			title, slug, spec.eventDate, venueCity, venueState, string(catalogm.ShowStatusApproved), spec.cancelled,
			spec.partyNight, utils.NilIfEmpty(spec.nightKind), s.admin.ID, toolDataSource, toolShowSource, key)
		if err != nil {
			return nil, err
		}
		ids[i], created[i] = id, true
	}
	if err := s.ensureShowLinks(ids, created, redated, specs); err != nil {
		return nil, err
	}
	return ids, nil
}

// checkLinksOwned refuses when any of shows is linked to a venue or artist, or
// bills a text-only name, that the tool did not create: restoring the show would
// remove someone else's row.
func (s *seeder) checkLinksOwned(owned rowSet, shows []int64) error {
	if len(shows) == 0 {
		return nil
	}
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
	// #nosec G202 -- ownedTextActSQL is a literal condition.
	k, err := count(s.tx, `SELECT count(*) FROM show_text_acts t WHERE t.show_id = ANY(?) AND NOT `+ownedTextActSQL("t"),
		idArray(shows))
	if err != nil {
		return fmt.Errorf("check show text acts: %w", err)
	}
	if n+m+k > 0 {
		return fmt.Errorf("refusing: shows %v are linked to %d venues and %d artists and bill %d text-only names this tool did not create", shows, n, m, k)
	}
	return nil
}

type billRow struct {
	ShowID    int64
	ArtistID  int64
	Position  int
	SetType   *string
	EventDate *time.Time
	VenueID   *int64
}

// onBill reports whether bill, in position order, is exactly the spec's artists,
// stamped as ensureShowLinks writes them.
func (spec showSpec) onBill(bill []billRow) bool {
	return slices.EqualFunc(bill, spec.billRows(), func(have, want billRow) bool {
		return have.ArtistID == want.ArtistID && have.Position == want.Position &&
			have.SetType != nil && *have.SetType == *want.SetType &&
			have.EventDate != nil && have.EventDate.Equal(*want.EventDate) &&
			have.VenueID != nil && *have.VenueID == *want.VenueID
	})
}

// billRows is the spec's bill as rows of show_artists: the first artist
// headlines and the rest take the role the product gives an act whose slot
// nobody stated.
func (spec showSpec) billRows() []billRow {
	rows := make([]billRow, len(spec.artists))
	for i, artist := range spec.artists {
		role := contracts.SetTypeDefault
		if i == 0 {
			role = contracts.SetTypeHeadliner
		}
		rows[i] = billRow{ArtistID: artist, Position: i, SetType: &role, EventDate: &spec.eventDate, VenueID: &spec.venue}
	}
	return rows
}

type textActRow struct {
	ShowID   int64
	ActName  string
	ActKind  *string
	Position int
}

// ensureShowLinks makes each show play exactly its spec's venue with exactly
// its spec's bill, text-only names included, with the denormalized date and
// venue the product's own create path stamps on the artists. A show created in this run
// has no links yet, so its are inserted without reading; the kept shows'
// links are read in three queries for the whole set. redated shows were
// unbilled earlier in the run, which a dry run did not actually do.
func (s *seeder) ensureShowLinks(ids []int64, created []bool, redated []int64, specs []showSpec) error {
	var kept []int64
	for i, id := range ids {
		if !created[i] {
			kept = append(kept, id)
		}
	}
	venuesOf := map[int64][]int64{}
	billOf := map[int64][]billRow{}
	textActsOf := map[int64][]textActRow{}
	if len(kept) > 0 {
		var links []struct{ ShowID, VenueID int64 }
		if err := s.tx.Raw(`SELECT show_id, venue_id FROM show_venues WHERE show_id = ANY(?) ORDER BY show_id, venue_id`,
			idArray(kept)).Scan(&links).Error; err != nil {
			return fmt.Errorf("read show venues: %w", err)
		}
		for _, l := range links {
			venuesOf[l.ShowID] = append(venuesOf[l.ShowID], l.VenueID)
		}
		var bills []billRow
		if err := s.tx.Raw(`SELECT show_id, artist_id, position, set_type, event_date, venue_id
			FROM show_artists WHERE show_id = ANY(?) ORDER BY show_id, position, artist_id`, idArray(kept)).Scan(&bills).Error; err != nil {
			return fmt.Errorf("read show bills: %w", err)
		}
		for _, b := range bills {
			if !slices.Contains(redated, b.ShowID) {
				billOf[b.ShowID] = append(billOf[b.ShowID], b)
			}
		}
		var acts []textActRow
		if err := s.tx.Raw(`SELECT show_id, act_name, act_kind, position
			FROM show_text_acts WHERE show_id = ANY(?) ORDER BY show_id, position, id`, idArray(kept)).Scan(&acts).Error; err != nil {
			return fmt.Errorf("read show text acts: %w", err)
		}
		for _, a := range acts {
			textActsOf[a.ShowID] = append(textActsOf[a.ShowID], a)
		}
	}

	for i, spec := range specs {
		id := ids[i]
		if id == 0 {
			// A dry run's new show; its venue or artist may be new too. The
			// confirmed run makes the same writes.
			s.change(fmt.Sprintf("link the new show %q to venue %d", spec.key, spec.venue))
			for _, artist := range spec.artists {
				s.change(fmt.Sprintf("bill artist %d on the new show %q", artist, spec.key))
			}
			for _, act := range spec.textActs {
				s.change(fmt.Sprintf("bill the name %q on the new show %q", act.name, spec.key))
			}
			continue
		}
		venues := venuesOf[id]
		if !slices.Equal(venues, []int64{spec.venue}) {
			if len(venues) > 0 {
				if err := s.exec(fmt.Sprintf("unlink show %d from venues other than %d", id, spec.venue),
					`DELETE FROM show_venues WHERE show_id = ? AND venue_id <> ?`, id, spec.venue); err != nil {
					return err
				}
			}
			if !slices.Contains(venues, spec.venue) {
				if err := s.exec(fmt.Sprintf("link show %d to venue %d", id, spec.venue),
					`INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)`, id, spec.venue); err != nil {
					return err
				}
			}
		}
		if bill := billOf[id]; !spec.onBill(bill) {
			if len(bill) > 0 {
				if err := s.exec(fmt.Sprintf("clear the bill of show %d", id),
					`DELETE FROM show_artists WHERE show_id = ?`, id); err != nil {
					return err
				}
			}
			for _, b := range spec.billRows() {
				if err := s.exec(fmt.Sprintf("bill artist %d on show %d", b.ArtistID, id),
					`INSERT INTO show_artists (show_id, artist_id, position, set_type, event_date, venue_id)
					 VALUES (?, ?, ?, ?, ?, ?)`, id, b.ArtistID, b.Position, *b.SetType, *b.EventDate, *b.VenueID); err != nil {
					return err
				}
			}
		}
		if err := s.ensureTextActs(id, textActsOf[id], spec.textActs); err != nil {
			return err
		}
	}
	return nil
}

// ensureTextActs makes the text-only names on a show's bill exactly specs, given
// in bill order. have is what the show holds, in the same order, and
// checkLinksOwned has shown every one of those names to be the tool's.
func (s *seeder) ensureTextActs(show int64, have []textActRow, specs []textActSpec) error {
	if slices.EqualFunc(have, specs, func(a textActRow, want textActSpec) bool {
		return a.ActName == want.name && sameText(a.ActKind, want.kind) && a.Position == want.position
	}) {
		return nil
	}
	if len(have) > 0 {
		// #nosec G202 -- ownedTextActSQL is a literal condition.
		if err := s.exec(fmt.Sprintf("clear the text-only names of show %d", show),
			`DELETE FROM show_text_acts t WHERE t.show_id = ? AND `+ownedTextActSQL("t"), show); err != nil {
			return err
		}
	}
	for _, act := range specs {
		if err := s.exec(fmt.Sprintf("bill the name %q on show %d", act.name, show),
			`INSERT INTO show_text_acts (show_id, act_name, act_kind, position) VALUES (?, ?, ?, ?)`,
			show, act.name, utils.NilIfEmpty(act.kind), act.position); err != nil {
			return err
		}
	}
	return nil
}

// day prints an instant as its venue-local date.
func (s *seeder) day(t time.Time) string {
	return t.In(s.loc).Format(time.DateOnly)
}

// ─── Bookmarks ───────────────────────────────────────────────────────────────

// ensureBookmarks gives the test user a bookmark of entityType with action on
// each of ids, as the product's follow and save write it (no settings).
// Bookmarks of a show the scenario drops go with the show (see remove).
func (s *seeder) ensureBookmarks(entityType engagementm.BookmarkEntityType, action engagementm.BookmarkAction, ids []int64) error {
	var have []int64
	if err := s.tx.Raw(`SELECT entity_id FROM user_bookmarks
		WHERE user_id = ? AND entity_type = ? AND action = ? AND entity_id = ANY(?)`,
		s.user.ID, string(entityType), string(action), idArray(ids)).Scan(&have).Error; err != nil {
		return fmt.Errorf("read %s %s bookmarks: %w", entityType, action, err)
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
		venueQ += ` AND (name IN (?, ?) OR slug IN (?, ?))`
		venueArgs = append(venueArgs, in.venueName(mainVenue), in.venueName(annexVenue),
			in.venueSlug(mainVenue), in.venueSlug(annexVenue))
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
	s.removedShows = append(s.removedShows, doomed.shows...)
	owned, err := s.ownedRows(nil)
	if err != nil {
		return err
	}
	for _, kind := range doomed.byKind() {
		for _, id := range kind.ids {
			if !slices.Contains(owned.idsFor(kind.table), id) {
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
	for _, ref := range userRefs(doomed) {
		args := append(slices.Clone(ref.args), users)
		// #nosec G201 -- table and where come from userRefs' literals.
		n, err := count(s.tx, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s AND user_id = ANY(?)", ref.table, ref.where), args...)
		if err != nil {
			return fmt.Errorf("count the test accounts' %s: %w", ref.label, err)
		}
		if n == 0 {
			continue
		}
		// #nosec G201 -- as above.
		if err := s.exec(fmt.Sprintf("remove %d of the test accounts' rows from %s", n, ref.label),
			fmt.Sprintf("DELETE FROM %s WHERE %s AND user_id = ANY(?)", ref.table, ref.where), args...); err != nil {
			return err
		}
	}
	for _, table := range selfRefTables {
		for _, kind := range doomed.byKind() {
			if len(kind.ids) == 0 {
				continue
			}
			// #nosec G201 -- table is a literal of selfRefTables.
			n, err := count(s.tx, fmt.Sprintf("SELECT count(*) FROM %s WHERE entity_type = ? AND entity_id = ANY(?)", table),
				kind.entityType, idArray(kind.ids))
			if err != nil {
				return fmt.Errorf("count %s of %s: %w", table, kind.table, err)
			}
			if n == 0 {
				continue
			}
			// #nosec G201 -- as above.
			if err := s.exec(fmt.Sprintf("remove %d %s rows naming %s", n, table, kind.table),
				fmt.Sprintf("DELETE FROM %s WHERE entity_type = ? AND entity_id = ANY(?)", table),
				kind.entityType, idArray(kind.ids)); err != nil {
				return err
			}
		}
	}
	if err := s.removeArtistLinks(doomed.artists, owned.artists); err != nil {
		return err
	}
	// Shows first: their delete cascades to show_venues, show_artists,
	// show_text_acts, show_dedup_keys, venue_show_alert_batch and
	// venue_address_lookups, all proven to be tool rows.
	for _, kind := range slices.Backward(doomed.byKind()) {
		if len(kind.ids) == 0 {
			continue
		}
		desc := fmt.Sprintf("delete %d %s %v", len(kind.ids), kind.table, kind.ids)
		s.change(desc)
		if s.dryRun {
			continue
		}
		// #nosec G201 -- table is one of the three catalogue literals.
		res := s.tx.Exec(fmt.Sprintf("DELETE FROM %s WHERE id = ANY(?)", kind.table), pq.Int64Array(kind.ids))
		if res.Error != nil {
			return fmt.Errorf("%s: %w", desc, res.Error)
		}
		if res.RowsAffected != int64(len(kind.ids)) {
			return fmt.Errorf("%s: deleted %d rows, expected %d", desc, res.RowsAffected, len(kind.ids))
		}
	}
	if s.dryRun {
		return nil
	}
	// The row locks stop new foreign-key references, not rows in the tables
	// with none. SHARE locks on those tables wait for any writer still in
	// flight and keep new ones out until this transaction ends, so the check
	// below sees every row that will ever name a deleted id. Anything it finds,
	// the test accounts' own rows included, was written during this run: roll
	// the run back.
	for _, table := range polymorphicTables() {
		// #nosec G201 -- table names are literals from the catalog inventory
		// and this file.
		if err := s.tx.Exec(fmt.Sprintf("LOCK TABLE %s IN SHARE MODE", table)).Error; err != nil {
			return fmt.Errorf("lock %s for the final reference check: %w", table, err)
		}
	}
	late, err := polymorphicRefs(s.tx, doomed, nil)
	if err != nil {
		return err
	}
	if len(late) > 0 {
		return fmt.Errorf("refusing: rows naming the deleted test rows were written during the run (%s); nothing was deleted, run it again", describeRefs(late))
	}
	return nil
}

// removeArtistLinks deletes the derived links of doomed artists, whose foreign
// key to artists has no cascade. foreignRefs has proven every link of theirs to
// be one ownedArtistLink accepts; the delete repeats the condition, so a link
// somebody claims meanwhile stays, and the artist delete then fails and rolls
// the run back.
func (s *seeder) removeArtistLinks(doomed, owned []int64) error {
	if len(doomed) == 0 {
		return nil
	}
	own := ownedArtistLink("r", owned)
	where := "(r.source_artist_id = ANY(?) OR r.target_artist_id = ANY(?)) AND " + own.sql
	args := append([]any{idArray(doomed), idArray(doomed)}, own.args...)
	// #nosec G202 -- where is built from literals; values are bound.
	n, err := count(s.tx, "SELECT count(*) FROM artist_relationships r WHERE "+where, args...)
	if err != nil {
		return fmt.Errorf("count the test artists' links: %w", err)
	}
	if n == 0 {
		return nil
	}
	return s.exec(fmt.Sprintf("remove %d links derived between test artists", n),
		"DELETE FROM artist_relationships r WHERE "+where, args...)
}
