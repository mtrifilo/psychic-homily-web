package catalog

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"log/slog"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"psychic-homily-backend/db"
	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// fnvHash produces a stable int64 advisory-lock key (xact- or session-scoped):
// show.go uses it for pg_advisory_xact_lock; radio_sync.go for a session lock.
func fnvHash(s string) int64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return int64(h.Sum64())
}

// utcOrNil normalizes an optional instant to UTC, preserving nil.
//
// This does not affect what lands in the column: TIMESTAMPTZ stores an instant
// and no offset, so the write is identical either way. What it buys is that
// the in-memory response CreateShow builds inside the transaction renders in
// the same zone as a later read, instead of echoing back whatever offset the
// request happened to use.
func utcOrNil(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

// ShowService handles show-related business logic
type ShowService struct {
	db *gorm.DB
	// geocoder resolves a (city, state) to its centroid coordinates using the
	// same offline GeoNames dataset PSY-985 uses for venues. GetShowCities
	// surfaces the centroid per show-city so the frontend can pick the nearest
	// has-shows city for a new visitor (PSY-981). It's process-wide and
	// stateless, so sharing geo.Default() is safe.
	geocoder geo.Geocoder
}

// NewShowService creates a new show service
func NewShowService(database *gorm.DB) *ShowService {
	if database == nil {
		database = db.GetDB()
	}
	return &ShowService{
		db:       database,
		geocoder: geo.Default(),
	}
}

// CreateShow creates a new show with associated venues and artists.
// Prevents duplicate headliners at the same venue on the same date/time.
// Prevents duplicate venues with the same name in the same city.
// Status is determined based on venue verification and submitter admin status.
func (s *ShowService) CreateShow(req *contracts.CreateShowRequest) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Re-check the show-time order here, mirroring how instagram_handle is
	// handled: the handler's Resolve gives the common path a field-located 422,
	// and this backstops CreateShow callers that never run it. In practice that
	// is the entity-request fulfiller, which validates the same rule earlier at
	// queue-create; this is defense in depth, not the primary gate.
	//
	// Note this is NOT every write path: DataSyncService.importShow builds the
	// row and calls tx.Create directly, below this function, so an import can
	// still land a disordered pair. That is tolerated on purpose, same as a
	// revision rollback restoring one, and the update guard keeps such a row
	// editable.
	//
	// Deliberately NOT mirrored on the update path. There, the equivalent guard
	// runs in the handler and only when the request touches a time, because a
	// row can hold a disordered pair legitimately: revision Rollback restores
	// whatever state was recorded, and a restore must never be refused. Blocking
	// writes on stored disorder would make such a row uneditable.
	if req.DoorsAt != nil && req.MusicAt != nil && req.MusicAt.Before(*req.DoorsAt) {
		return nil, apperrors.ErrShowValidationFailed("music_at cannot be before doors_at")
	}

	// Same defense-in-depth shape as above: the handler's OpenAPI enum rejects a
	// bad set_type with a field-located 422, and this backstops in-process
	// callers (the entity-request fulfiller, the show importer) that never see
	// that schema.
	if err := validateShowArtistSetTypes(req.Artists); err != nil {
		return nil, err
	}

	if err := requireArtistOrTitle(len(req.Artists), req.Title); err != nil {
		return nil, err
	}
	textActs, err := NormalizeShowTextActs(req.TextActs)
	if err != nil {
		return nil, err
	}
	nightKind, err := NormalizeShowNightKind(req.NightKind)
	if err != nil {
		return nil, err
	}

	if err := CheckShowEventDateBound(req.EventDate, time.Now(), req.AllowFarFutureDate && req.SubmitterIsAdmin); err != nil {
		return nil, err
	}

	// One bill for the whole create, resolved once here rather than at
	// associateArtists so every later step reads the same list. The duplicate
	// guard below is deliberately independent of it (see probedHeadlinerNames),
	// so moving this call later would not move the guard. Copied rather than
	// assigned onto req, which the caller owns and may still read.
	createReq := *req
	createReq.Artists = suppressPositionInferenceWhenHeadlinerNamed(req.Artists)
	req = &createReq

	// Use transaction for data consistency
	var response *contracts.ShowResponse
	var resolvedVenueIDs []uint
	err = s.db.Transaction(func(tx *gorm.DB) error {
		// Check for duplicate headliner-venue-date conflicts
		if err := s.checkDuplicateHeadlinerConflicts(tx, req); err != nil {
			return err
		}

		// Determine show status based on venue verification and privacy preference
		status := s.determineShowStatus(tx, req.Venues, req.SubmitterIsAdmin, req.IsPrivate)

		// Create the show
		show := &catalogm.Show{
			Title:          req.Title,
			EventDate:      req.EventDate.UTC(), // Ensure UTC storage
			DoorsAt:        utcOrNil(req.DoorsAt),
			MusicAt:        utcOrNil(req.MusicAt),
			City:           &req.City,
			State:          &req.State,
			Price:          req.Price,
			DoorPrice:      req.DoorPrice,
			AgeRequirement: &req.AgeRequirement,
			Description:    &req.Description,
			ImageURL:       req.ImageURL,
			NightKind:      nightKind,
			IsPartyNight:   req.IsPartyNight,
			Status:         status,
			SubmittedBy:    req.SubmittedByUserID,
		}
		if req.TicketURL != "" {
			show.TicketURL = &req.TicketURL
		}

		if err := tx.Create(show).Error; err != nil {
			return fmt.Errorf("failed to create show: %w", err)
		}

		// Associate venues (pass admin status for venue verification)
		venues, err := s.associateVenues(tx, show.ID, req.Venues, req.SubmitterIsAdmin)
		if err != nil {
			return fmt.Errorf("failed to associate venues: %w", err)
		}
		for _, venue := range venues {
			resolvedVenueIDs = append(resolvedVenueIDs, venue.ID)
		}

		// Associate artists
		bill, err := billUnderTextActs(tx, req.Artists, openingTextActs(textActs))
		if err != nil {
			return err
		}
		artists, err := s.associateArtists(tx, show.ID, bill)
		if err != nil {
			return fmt.Errorf("failed to associate artists: %w", err)
		}
		// Every duplicate rule above names an artist, so a show with none needs
		// its own.
		if len(artists) == 0 {
			if err := CheckDuplicateTitleAtVenues(tx, show); err != nil {
				return err
			}
		}
		textActRows, err := insertShowTextActs(tx, show.ID, textActs)
		if err != nil {
			return err
		}

		// Stamp the denormalized (event_date, venue_id) columns on the
		// just-created show_artists rows so the partial unique index
		// `shows_artist_venue_eventdate_uniq` covers them (PSY-576).
		if err := syncShowArtistDedupColumns(shared.WithDriverErrors(tx), show.ID); err != nil {
			return fmt.Errorf("failed to sync show_artists dedup columns: %w", err)
		}

		// Generate slug after artists and venues are associated. Ranked by the
		// same rule the other slug writers use, off the rows just written.
		slugName := ShowSlugName(ResolveHeadlinerName(storedBillCandidates(artists)), show.Title)
		venueName := "unknown"
		// The venue's own IANA zone is what the slug date is read in; the show's
		// denormalized state is only the fallback for a venue that has none.
		// Both come from the just-associated venue row (PSY-1873).
		var venueTimezone *string
		if len(venues) > 0 {
			venueName = venues[0].Name
			venueTimezone = venues[0].Timezone
		}

		showState := ""
		if show.State != nil {
			showState = *show.State
		}
		baseSlug := utils.GenerateShowSlug(show.EventDate, slugName, venueName, venueTimezone, showState)
		slug := utils.GenerateUniqueSlug(baseSlug, func(candidate string) bool {
			var count int64
			tx.Model(&catalogm.Show{}).Where("slug = ?", candidate).Count(&count)
			return count > 0
		})

		// Update show with slug
		if err := tx.Model(show).Update("slug", slug).Error; err != nil {
			return fmt.Errorf("failed to update show slug: %w", err)
		}

		// Enqueue the follower-notification outbox job for a show that is born
		// publicly visible (PSY-1894). Runs INSIDE this transaction, which is what
		// makes the job and the show it describes commit or vanish together: under
		// ordinary READ COMMITTED visibility no other session can see the row until
		// this transaction commits, and by then the venues, artists, and slug above
		// have committed with it. That matters because MatchAndNotify matches on the
		// show's artists and venues — a job visible ahead of its associations would
		// match an empty bill. (The poller's FOR UPDATE SKIP LOCKED is a separate
		// concern: it stops two pollers claiming the same row, not this.)
		//
		// Best-effort in the other direction: it runs in a SAVEPOINT and never
		// returns an error, so a notification problem cannot roll back the show.
		//
		// SubmitterIsAdmin is what separates INGEST from self-serve here, because
		// this one funnel serves both. It is true for the `ph` CLI (its phk_ token
		// resolves to an admin user), for the admin markdown import, and for the
		// community entity-request fulfiller — the paths PSY-1894 is about. It is
		// false for a self-serve or anonymous POST /shows, which keeps its
		// pre-ticket behaviour of notifying nobody until a human approves it.
		// Without that split, any verified account could email every matching
		// subscriber with unmoderated content. See ShowNotifyTrust.
		trust := ShowNotifyUntrusted
		if req.SubmitterIsAdmin {
			trust = ShowNotifyIngest
		}
		EnqueueShowNotify(tx, show, trust)

		// Build response
		response = &contracts.ShowResponse{
			ID:              show.ID,
			Slug:            slug,
			Title:           show.Title,
			EventDate:       show.EventDate,
			DoorsAt:         show.DoorsAt,
			MusicAt:         show.MusicAt,
			City:            show.City,
			State:           show.State,
			Price:           show.Price,
			DoorPrice:       show.DoorPrice,
			AgeRequirement:  show.AgeRequirement,
			Description:     show.Description,
			TicketURL:       show.TicketURL,
			ShowTicketLink:  show.ShowsTicketLink(),
			ImageURL:        show.ImageURL,
			Status:          string(show.Status),
			SubmittedBy:     show.SubmittedBy,
			RejectionReason: show.RejectionReason,
			Venues:          venues,
			Artists:         artists,
			TextActs:        shared.ShowTextActResponses(textActRows, len(artists)),
			NightKind:       show.NightKind,
			IsPartyNight:    show.IsPartyNight,
			CreatedAt:       show.CreatedAt,
			UpdatedAt:       show.UpdatedAt,
		}

		return nil
	})

	if err != nil {
		if showDedupConstraints[shared.ViolatedConstraint(err)] {
			return nil, apperrors.ErrShowDuplicate(s.findShowHoldingDedupKey(req, resolvedVenueIDs), err)
		}
		return nil, err
	}

	return response, nil
}

// showDedupConstraints are the two unique keys whose violation means the create
// repeats an existing show. They are matched by name because a create can break
// other unique keys that mean something else, such as show_artists' own primary
// key.
//
// The guard in checkDuplicateHeadlinerConflicts refuses most duplicates before
// either key does, so these cover what it does not probe: an act that is
// neither first-billed nor a stated headliner, a venue name that only
// normalizes onto an existing room, and a race it did not serialize.
var showDedupConstraints = map[string]bool{
	"show_dedup_keys_artist_venue_date_uniq": true,
	"shows_artist_venue_eventdate_uniq":      true,
}

// findShowHoldingDedupKey returns the show whose dedup key refused req at one of
// venueIDs, or 0 when it finds none. It runs after the create rolled back, so it
// matches the acts as the create does, by id or lower-cased name. A failed lookup
// also returns 0: the caller already has its refusal, and 0 is the answer that
// tells a non-admin nothing.
func (s *ShowService) findShowHoldingDedupKey(req *contracts.CreateShowRequest, venueIDs []uint) uint {
	onTheBill := s.db.Where("FALSE")
	for _, artist := range req.Artists {
		if artist.ID != nil {
			onTheBill = onTheBill.Or("a.id = ?", *artist.ID)
		} else {
			onTheBill = onTheBill.Or("LOWER(a.name) = LOWER(?)", artist.Name)
		}
	}
	var showIDs []uint
	err := s.db.Table("show_dedup_keys AS k").
		Joins("JOIN artists AS a ON a.id = k.artist_id").
		Where("k.venue_id IN ? AND k.event_date = ?", venueIDs, req.EventDate.UTC()).
		Where(onTheBill).
		Order("k.show_id").Limit(1).Pluck("k.show_id", &showIDs).Error
	if err != nil {
		slog.Default().Warn("show_dedup_key_lookup_failed", "error", err)
	}
	if len(showIDs) == 0 {
		return 0
	}
	return showIDs[0]
}

// determineShowStatus determines whether a show should be approved or private.
// Shows from unverified venues are now approved but display city-only until venue is verified.
// Private shows remain private (user's list only).
func (s *ShowService) determineShowStatus(tx *gorm.DB, venues []contracts.CreateShowVenue, isAdmin bool, isPrivate bool) catalogm.ShowStatus {
	// Private shows stay private regardless of venue status
	if isPrivate {
		return catalogm.ShowStatusPrivate
	}

	// All other shows are approved - unverified venues will show city-only on frontend
	return catalogm.ShowStatusApproved
}

// checkDuplicateHeadlinerConflicts refuses a create when the act this guard
// probes -- the request's stated headliner, or Artists[0] when no act states one
// -- is already on a bill at the same venue at the same exact timestamp. Neither
// side of the match is necessarily a headliner.
// Uses pg_advisory_xact_lock to prevent race conditions where two concurrent
// requests could both pass the check before either commits.
//
// CANONICAL rationale for this predicate; pipeline's checkHeadlinerDuplicate and
// services/catalog/headline_slot.go both point here rather than restating it.
// checkHeadlinerDuplicate is not identical: it also filters out rejected and
// private shows. syncShowArtistDedupColumns below carries the third piece, the
// index's coverage gap, and the two have to move together.
//
// Two things refuse a duplicate here, and NEITHER IS A SUPERSET OF THE OTHER.
// `shows_artist_venue_eventdate_uniq` is UNIQUE (artist_id, venue_id,
// event_date) on show_artists, PARTIAL on
// `WHERE event_date IS NOT NULL AND venue_id IS NOT NULL`, and keyed on IDS;
// syncShowArtistDedupColumns stamps those columns in this same transaction.
// This guard is keyed on LOWER(artists.name) and on the venue identity the save
// TARGETS: by id when the request gave one, otherwise by (lower(name),
// lower(city)). venueDedupTarget records where that is narrower than the
// resolver associateVenues actually uses. So:
//
//   - On one (artist_id, venue_id, event_date) triple the index refuses
//     regardless of set_type or position, and there this guard adds only the
//     message.
//   - Where they resolve to the SAME artist they answer alike:
//     artists_lower_name_uniq makes LOWER(name) a unique identity, so matching a
//     name reaches exactly the row an id reaches. The guard's reach past the
//     index is the bullet below, not a second row for one band.
//   - Where the denorm columns are NULL, or the collision sits at a multi-venue
//     show's non-lowest venue_id, this guard is the only refusal for the acts it
//     probes.
//
// Both sides of this guard read one rule: probedHeadlinerNames builds the
// request side as the mirror of the stored-row match, so the write probes exactly
// the rows it is about to make matchable for the next write. That symmetry is
// what stops position inference and its suppression from moving the guard: they
// decide what an act STORES, not whether this write puts that artist on that
// bill at that venue at that instant.
//
// So the predicate is NOT headlineSlotSQL's and must not be aligned to it. A
// classifier answers "which row tops this bill"; this guard answers "would this
// write collide". The difference that matters is on a CURATED bill: the
// classifier names only rows curated 'headliner', while position 0 here also
// reaches a curated opener. On an UNCURATED bill the two agree, both resolving
// to position 0, so that is not where they diverge.
//
// Narrowing to the classifier was measured: on an index-covered triple it
// refuses nothing new, and on a MULTI-VENUE show it admits a real duplicate,
// because syncShowArtistDedupColumns stamps only the lowest venue_id and the
// index is blind to a collision at any other venue of that show. That is what
// makes the position arm load-bearing rather than redundant.
//
// EXPIRES: that argument rests on the coverage gap documented at
// syncShowArtistDedupColumns. PSY-1979 proposes closing it; if it lands, this
// paragraph and that note have to be revisited together.
//
// Scope, so this is not read as more than it is:
//
//   - Of the paths that create shows, only this one and discovery's import run a
//     guard. admin/data_sync.importShow runs a TITLE-keyed check instead, so an
//     artist collision under a different title falls to the index alone there,
//     and cmd/seed writes show_artists directly.
//   - No update path runs a guard. UpdateShow re-stamps only when event_date
//     changed and cannot touch the bill at all; UpdateShowWithRelations, which
//     is what the update handler calls and the only path that can replace the
//     artists or venues, re-stamps whenever those may have moved. Both leave the
//     index as the sole refusal, with the gap noted above.
//   - The refusal message comes from showDedupProbe.findDuplicate and reaches
//     server logs and in-process callers. The HTTP surface answers with
//     ErrShowDuplicate's fixed sentence, so this copy is not what an API client
//     reads.
//     PreviewShowImport is the exception: it renders that same sentence, under a
//     "Warning: " prefix, in the admin UI, from this same predicate, so a preview
//     verdict cannot disagree with the confirm outcome.
//
// Accepted consequence: a curated OPENER at position 0 still trips the guard.
// The write is refused either way, so the message is what carries the fix, and
// it claims no role for the matched artist.
func (s *ShowService) checkDuplicateHeadlinerConflicts(tx *gorm.DB, req *contracts.CreateShowRequest) error {
	probe, err := newShowDedupProbe(tx, req)
	if err != nil {
		return err
	}

	// Acquire advisory lock keyed on (headliner, venue, exact timestamp) to
	// serialize concurrent inserts of the SAME show. Keying on the full
	// timestamp (not the calendar day) lets matinee + evening inserts proceed
	// in parallel. Uses FNV hash for a stable int64 lock key; auto-released on
	// transaction commit/rollback.
	//
	// The venue half of the key is the identity the CALLER expressed, so two
	// callers naming one venue differently (one by id, one by name and city) do
	// not serialize against each other and fall through to the unique index. The
	// artist half has no such split: the probe resolves an id to the name that id
	// stores, so a bill sent by id and the same bill sent by name take the same
	// key.
	if err := takeAdvisoryLocks(tx, probe.lockKeys()); err != nil {
		return err
	}

	message, existingShowID, err := probe.findDuplicate(tx)
	if err != nil {
		return err
	}
	if message != "" {
		return apperrors.ErrShowDuplicate(existingShowID, errors.New(message))
	}
	return nil
}

// takeAdvisoryLocks takes every key and holds it to the end of the transaction.
// Two saves that need the same keys must pass them in the same order, or they can
// deadlock, so it sorts them itself.
func takeAdvisoryLocks(tx *gorm.DB, keys []int64) error {
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", key).Error; err != nil {
			return fmt.Errorf("failed to acquire advisory lock: %w", err)
		}
	}
	return nil
}

// showDedupProbe is a create request reduced to the question the duplicate guard
// asks: which artist names this write is about to make matchable, at which
// venues, at which instant.
//
// It exists so the guard's two halves cannot disagree. The advisory locks and the
// query that follows them are taken from ONE value, so a create can never lock
// one set of names and then probe another.
//
// The instant is the FULL event_date timestamp (PSY-559): a matinee and an
// evening set at the same venue with the same headliner are distinct shows, not
// duplicates. Both halves match it exactly, mirroring
// shows_artist_venue_eventdate_uniq.
type showDedupProbe struct {
	names     []string
	venues    []venueDedupTarget
	eventDate time.Time
}

// newShowDedupProbe resolves a request into its probe. The artist name lookup is
// the only IO and is read-only; see probedHeadlinerNames for what it resolves and
// why.
func newShowDedupProbe(db *gorm.DB, req *contracts.CreateShowRequest) (showDedupProbe, error) {
	names, err := probedHeadlinerNames(db, req.Artists)
	if err != nil {
		return showDedupProbe{}, err
	}
	return showDedupProbe{
		names:     names,
		venues:    venueDedupTargets(req.Venues),
		eventDate: req.EventDate.UTC(),
	}, nil
}

// lockKeys returns the advisory-lock keys a create must hold, SORTED and
// deduplicated. The order is the point: a bill with more than one probed act
// takes several locks, and two concurrent creates of the same bill listed in
// opposite orders would otherwise take the same keys in opposite orders and
// deadlock, which Postgres resolves by killing one create with a 40P01.
func (p showDedupProbe) lockKeys() []int64 {
	var keys []int64
	for _, headlinerName := range p.names {
		for _, target := range p.venues {
			keys = append(keys,
				fnvHash(strings.ToLower(headlinerName)+"|"+target.lockKey()+"|"+p.eventDate.Format(time.RFC3339Nano)))
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// probedHeadlinerNames returns the acts the duplicate predicate probes: the
// first-billed act, plus every act whose own signal names the headline slot.
//
// The two are the MIRROR of the stored-row half of the guard, which matches
// curated 'headliner' OR position 0. Probing exactly the rows this write will
// make matchable for everyone else is what keeps the guard consistent with
// itself: the position-0 act is probed whatever role it ends up storing, because
// leaving it out would decline to check the one row the write is about to make
// matchable, and on a multi-venue show that is a real duplicate the artist-level
// index cannot see either (syncShowArtistDedupColumns stamps only the lowest
// venue_id).
//
// Because the set is derived from each act's OWN signal plus bill index, it does
// not depend on whether position inference has been suppressed. That is
// deliberate: suppression changes what an act STORES, never whether this write
// puts that artist on that bill at that venue at that instant, which is the only
// question a duplicate guard asks.
//
// An act is probed under the name it will STORE, which for an act given by id is
// the canonical name of that artist row rather than anything the request spelled:
// associateArtists resolves an id to that row and ignores any name beside it, so
// the row this write makes matchable carries that name. The create schema accepts
// an id with no name at all, and the ph CLI sends exactly that for every act it
// resolved, so reading the request's name alone would probe an empty string and
// check nothing.
//
// Resolving to a NAME rather than matching on artist_id keeps ONE probe shape:
// the stored-row half compares LOWER(artists.name), the advisory lock is keyed on
// that name, and the refusal message names an act rather than an id.
// artists_lower_name_uniq makes the two identities equivalent, so this is the
// shape of the check and not a claim about its reach.
//
// An id that addresses no artist contributes no probe name, and neither does an
// act carrying neither id nor name. The create refuses both at associateArtists,
// and an empty name would otherwise probe every artist row whose name is empty.
//
// Names are deduplicated case-insensitively, matching the LOWER() comparison the
// probe runs, so one act cannot take two locks and two queries.
func probedHeadlinerNames(db *gorm.DB, artists []contracts.CreateShowArtist) ([]string, error) {
	probed := probedActs(artists)
	canonical, err := canonicalArtistNames(db, probed)
	if err != nil {
		return nil, err
	}

	var names []string
	seen := map[string]bool{}
	for _, artist := range probed {
		// The id wins over any name beside it, because associateArtists writes the
		// row that id names.
		name := artist.Name
		if artist.ID != nil {
			name = canonical[*artist.ID]
		}
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		names = append(names, name)
	}
	return names, nil
}

// probedActs is the SELECTION half of the probe, kept separate from resolving
// names so the rule lives in one place and only the selected acts are read.
// Duplicates are left in: two acts can resolve to one name, which is deduplicated
// after resolution rather than before it.
func probedActs(artists []contracts.CreateShowArtist) []contracts.CreateShowArtist {
	if len(artists) == 0 {
		return nil
	}
	probed := []contracts.CreateShowArtist{artists[0]}
	for i, artist := range artists {
		if i > 0 && claimsHeadlineSlot(artist) {
			probed = append(probed, artist)
		}
	}
	return probed
}

// canonicalArtistNames reads the names of the artist rows a bill addresses by id,
// in one query, keyed by id because a bill may address one artist twice.
//
// Read-only, and it takes no lock: an id names a row that already exists, and a
// rename racing this read moves the name the guard would have probed either way.
func canonicalArtistNames(db *gorm.DB, artists []contracts.CreateShowArtist) (map[uint]string, error) {
	ids := make([]uint, 0, len(artists))
	for _, artist := range artists {
		if artist.ID != nil {
			ids = append(ids, *artist.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}

	type artistNameRow struct {
		ID   uint   `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	var rows []artistNameRow
	if err := db.Table("artists").Select("id, name").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to resolve artist names for duplicate check: %w", err)
	}

	names := make(map[uint]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, nil
}

// venueDedupTarget is one venue of a create request, identified by id when the
// caller gave one and otherwise by (lower(name), lower(city)), the pair venues
// are unique on. Matching a name alone would reach same-named rooms in other
// cities and refuse saves that collide with none of them.
//
// NARROWER than VenueService.FindOrCreateVenue, which also resolves another
// spelling of a room's name or city to the stored venue (findSameVenue). A
// request spelled that way is not refused here and falls through to
// shows_artist_venue_eventdate_uniq, which CreateShow answers as a duplicate
// naming no show where the index reaches, and not at all where it does not. So
// this is a guard against accidental resubmission rather than an integrity
// boundary.
//
// A venue carrying neither an id nor a name is dropped: associateVenues cannot
// resolve one either, and it would otherwise match every venue whose name is
// empty.
type venueDedupTarget struct {
	id   *uint
	name string
	city string
}

func venueDedupTargets(venues []contracts.CreateShowVenue) []venueDedupTarget {
	targets := make([]venueDedupTarget, 0, len(venues))
	for _, venue := range venues {
		switch {
		// Mirrors associateVenues, which takes its id branch on a non-nil
		// pointer alone and fails the whole create when that id resolves to no
		// row.
		case venue.ID != nil:
			targets = append(targets, venueDedupTarget{id: venue.ID, name: venue.Name})
		case venue.Name != "":
			targets = append(targets, venueDedupTarget{name: venue.Name, city: venue.City})
		}
	}
	return targets
}

// scope narrows a query to the show_venues rows this target identifies, adding
// the venues join only on the branch that reads it.
func (t venueDedupTarget) scope(query *gorm.DB) *gorm.DB {
	if t.id != nil {
		return query.Where("show_venues.venue_id = ?", *t.id)
	}
	return query.
		Joins("JOIN venues ON show_venues.venue_id = venues.id").
		Where("LOWER(venues.name) = LOWER(?) AND LOWER(venues.city) = LOWER(?)", t.name, t.city)
}

// lockKey is the advisory-lock half naming this venue. Distinct per identity
// form, because an id and a name are not comparable without a lookup.
func (t venueDedupTarget) lockKey() string {
	if t.id != nil {
		return fmt.Sprintf("id:%d", *t.id)
	}
	return strings.ToLower(t.name) + "|" + strings.ToLower(t.city)
}

// displayName is what a refusal calls this venue. An id-identified venue may
// carry no name in the request, in which case the id is the only honest label.
func (t venueDedupTarget) displayName() string {
	if t.name != "" {
		return t.name
	}
	return fmt.Sprintf("#%d", *t.id)
}

// findDuplicate is THE create-path duplicate predicate, from a probe to a
// finished refusal message and the id of the show it collides with ("" and 0
// when the request collides with nothing). That show can have any status. The
// create guard turns that message into an error and PreviewShowImport turns it
// into a warning, so the two cannot disagree about whether a file DUPLICATES an
// existing show. Every other way a confirm can fail is that surface's own
// problem, not this one's.
//
// Both sides read the same rule: probedHeadlinerNames mirrors the stored-row
// match below, and neither depends on whether position inference has been
// suppressed, so this answers the same question wherever it is called from.
//
// The stored row matches on curated 'headliner' OR position 0. Do not narrow
// that to headlineSlotSQL; checkDuplicateHeadlinerConflicts records what it was
// measured to break. It reads ids rather than whole rows: the join is not
// deduplicated, so a match can return one row per (show_artist, show_venue) pair
// and only its existence is ever asked about.
func (p showDedupProbe) findDuplicate(db *gorm.DB) (string, uint, error) {
	eventDate := p.eventDate

	for _, artistName := range p.names {
		for _, target := range p.venues {
			query := db.Table("shows").
				Joins("JOIN show_artists ON shows.id = show_artists.show_id").
				Joins("JOIN artists ON show_artists.artist_id = artists.id").
				Joins("JOIN show_venues ON shows.id = show_venues.show_id").
				Where("LOWER(artists.name) = LOWER(?)", artistName).
				Where("(show_artists.set_type = ? OR show_artists.position = 0)", contracts.SetTypeHeadliner).
				Where("shows.event_date = ?", eventDate)

			var conflictingShowIDs []uint
			if err := target.scope(query).Limit(1).Pluck("shows.id", &conflictingShowIDs).Error; err != nil {
				return "", 0, fmt.Errorf("failed to check for duplicate headliner conflicts: %w", err)
			}
			if len(conflictingShowIDs) > 0 {
				// No role claimed for the matched artist: the position arm
				// reaches acts that are not headliners.
				return fmt.Sprintf("'%s' is already performing at venue '%s' on %s",
					artistName, target.displayName(), eventDate.Format("2006-01-02 15:04:05 UTC")), conflictingShowIDs[0], nil
			}
		}
	}
	return "", 0, nil
}

// GetShow retrieves a show by ID with all associations
func (s *ShowService) GetShow(showID uint) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var show catalogm.Show
	err := s.db.Preload("Venues").Preload("Artists").First(&show, showID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrShowNotFound(showID)
		}
		return nil, fmt.Errorf("failed to get show: %w", err)
	}

	resp := s.buildShowResponse(&show)
	s.attachBillLabels(resp)
	s.attachSubmitterAttribution(resp)
	s.attachSceneLink(resp, &show)
	return resp, nil
}

// GetShowBySlug retrieves a show by slug with all associations
func (s *ShowService) GetShowBySlug(slug string) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var show catalogm.Show
	err := s.db.Preload("Venues").Preload("Artists").Where("slug = ?", slug).First(&show).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrShowNotFound(0)
		}
		return nil, fmt.Errorf("failed to get show: %w", err)
	}

	resp := s.buildShowResponse(&show)
	s.attachBillLabels(resp)
	s.attachSubmitterAttribution(resp)
	s.attachSceneLink(resp, &show)
	return resp, nil
}

// GetShows returns one page of approved shows matching filters, plus the
// filter-aware total across all pages.
//
// The page window is what makes this method affordable. Unbounded it loaded
// every approved show ever recorded (past included, since nothing here
// imposes a date floor), and then built a response per show, which then cost
// two queries each. Measured against production 2026-08-08 that was 10,161,875
// bytes and ~1+2N round trips for a single anonymous request, and it grew with
// every show added (PSY-1748). The page bounded N; PSY-1830 then collapsed the
// 2N into a flat two queries via buildShowResponses.
func (s *ShowService) GetShows(filters map[string]interface{}, page contracts.ShowsQuery) ([]*contracts.ShowResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	// A factory rather than one *gorm.DB shared by both reads: the count and
	// the page have to apply exactly the same predicates, and reusing a single
	// builder would carry the first call's clauses into the second. The artist
	// and venue show lists use named base-query methods for the same reason;
	// a closure suffices here, with one caller-pair and no year histogram.
	//
	// No Preload here. Count ignores them, and the page adds its own below, so
	// hanging them on the base would make the count's plan look like it needed
	// associations it never reads.
	baseQuery := func() *gorm.DB {
		query := s.db.Model(&catalogm.Show{}).
			Where("status = ?", catalogm.ShowStatusApproved)

		// Apply filters
		if city, ok := filters["city"].(string); ok && city != "" {
			query = query.Where("city = ?", city)
		}
		if state, ok := filters["state"].(string); ok && state != "" {
			query = query.Where("state = ?", state)
		}
		// Timezone note (PSY-987): from_date/to_date are matched against the stored
		// UTC event_date verbatim — this endpoint does NOT reinterpret a bare
		// calendar date into a venue-local day window. Callers that want a
		// "venue-local calendar day" window must convert the boundaries to UTC
		// themselves before calling, the way the ph CLI's showDedupWindow does
		// (PSY-999): a date-only show is stored at 20:00 venue-local -> UTC, which
		// lands on the next UTC day for US zones, so a naive midnight-UTC window
		// would miss it.
		if fromDate, ok := filters["from_date"].(time.Time); ok {
			query = query.Where("event_date >= ?", fromDate.UTC())
		}
		if toDate, ok := filters["to_date"].(time.Time); ok {
			query = query.Where("event_date <= ?", toDate.UTC())
		}
		if ticketURL, ok := filters["ticket_url"].(string); ok && ticketURL != "" {
			query = query.Where("btrim(ticket_url, "+ticketURLTrimSQL+") = ?", ticketURL)
		}
		if tf, ok := filters["tag_filter"].(TagFilter); ok {
			// PSY-499: Shows are not directly tagged with genre/locale tags — they
			// inherit meaning from the billed artists. Filter shows whose lineup
			// includes artists matching the tag filter.
			//
			// A subquery on shows.id, not a join, so the outer statement stays a
			// plain scan over shows: nothing below needs to disambiguate a column
			// name, and the count cannot double-count a show with two matching
			// artists.
			query = ApplyTransitiveArtistTagFilter(
				query, s.db,
				"show_artists", "show_id", "artist_id",
				"shows.id", tf,
			)
		}
		return query
	}

	var total int64
	if err := baseQuery().Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count shows: %w", err)
	}

	limit, offset := clampPageWindow(page.Limit, page.Offset)

	// `shows.id ASC` is not decoration: event_date alone is not unique, and
	// under OFFSET paging an implementation-defined order among tied rows lets
	// one show appear on two pages while another appears on none. It makes
	// paging safe against TIES only, not against the clock, since a show
	// created or approved between two page requests still shifts the rows after
	// it. The artist and venue lists carry the same tiebreak and the same
	// caveat; closing the second one needs a keyset cursor, which is what
	// /shows/upcoming uses.
	//
	// Columns are table-qualified because the tag filter's subquery references
	// show_artists, and an unqualified event_date would read ambiguously to
	// anyone extending that filter into a join later.
	// No Preload("Artists"): the response builder rebuilds the bill from
	// show_artists ordered by position, which the association would not give,
	// so preloading it is a whole extra join whose result nothing reads. Venues
	// IS read, so it stays. The artist and venue show lists dropped it for the
	// same reason, and as of PSY-1830 so has every list read on this service —
	// nothing reads catalogm.Show.Artists here any more, so preloading it just
	// fetched the page's artist rows a second time alongside fetchBillsForShows.
	// The single-show reads still carry it; that is one wasted query per
	// request rather than one per page, and unwinding it needs its own pass.
	var shows []catalogm.Show
	if err := baseQuery().
		Preload("Venues").
		Order("shows.event_date ASC, shows.id ASC").
		Limit(limit).
		Offset(offset).
		Find(&shows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to get shows: %w", err)
	}

	// Build responses
	responses := s.buildShowResponses(shows)

	return responses, total, nil
}

// GetUserSubmissions returns all shows submitted by a specific user
func (s *ShowService) GetUserSubmissions(userID uint, limit, offset int) ([]contracts.ShowResponse, int, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	// Get total count first
	var total int64
	if err := s.db.Model(&catalogm.Show{}).Where("submitted_by = ?", userID).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count user submissions: %w", err)
	}

	// Query shows with pagination
	var shows []catalogm.Show
	err := s.db.Preload("Venues").
		Where("submitted_by = ?", userID).
		Order("created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&shows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to get user submissions: %w", err)
	}

	// Build responses. This is the one list caller whose contract is a slice of
	// values rather than pointers, so it dereferences what the batch builder
	// returns instead of forking the builder.
	built := s.buildShowResponses(shows)
	responses := make([]contracts.ShowResponse, len(built))
	for i, resp := range built {
		responses[i] = *resp
	}

	return responses, int(total), nil
}

// UpdateShow updates an existing show (basic fields only)
// showUpdatesToMap translates a typed UpdateShowRequest into a GORM update
// map. Only mentioned fields are written so omitted fields stay unchanged.
// EventDate is normalized to UTC before storing so the denormalized
// show_artists.event_date stays in sync downstream; ImageURL is nullable and
// normalizes empty input to SQL NULL. The remaining fields are written
// verbatim to preserve prior handler behavior. A nil req yields an empty map
// (used by the relations path when only associations change).
//
// The four Nullable fields are the ones that can be RETRACTED as well as set,
// so "mentioned" and "has a value" are different questions for them: an absent
// field is skipped, an explicit clear writes a typed nil that lands as SQL NULL,
// and a value is written. See contracts.Nullable for why the distinction exists.
func showUpdatesToMap(req *contracts.UpdateShowRequest) map[string]interface{} {
	updates := map[string]interface{}{}
	if req == nil {
		return updates
	}
	if req.Title != nil {
		updates["title"] = *req.Title
	}
	if req.EventDate != nil {
		updates["event_date"] = req.EventDate.UTC()
	}
	// UTC on the way in, matching EventDate: the column is TIMESTAMPTZ and the
	// show page reads these back in the venue's zone.
	putNullableTime(updates, "doors_at", req.DoorsAt)
	putNullableTime(updates, "music_at", req.MusicAt)
	if req.City != nil {
		updates["city"] = *req.City
	}
	if req.State != nil {
		updates["state"] = *req.State
	}
	putNullableFloat(updates, "price", req.Price)
	putNullableFloat(updates, "door_price", req.DoorPrice)
	if req.AgeRequirement != nil {
		updates["age_requirement"] = *req.AgeRequirement
	}
	if req.Description != nil {
		updates["description"] = *req.Description
	}
	if req.TicketURL != nil {
		updates["ticket_url"] = *req.TicketURL
	}
	if req.ImageURL != nil {
		updates["image_url"] = utils.NilIfEmpty(*req.ImageURL)
	}
	if req.NightKind != nil {
		updates["night_kind"] = utils.NilIfBlank(*req.NightKind)
	}
	if req.IsPartyNight != nil {
		updates["is_party_night"] = *req.IsPartyNight
	}
	return updates
}

// putNullableTime and putNullableFloat write one tri-state field into a GORM
// update map: absent writes nothing, a clear writes a nil pointer, a value
// writes the value.
//
// PRESENCE IN THE MAP is what makes a clear land, and it is the only part that
// is load-bearing. GORM's Updates() builds an assignment for every key in a
// map[string]interface{} with no nil filter (callbacks/update.go), so an
// untyped nil writes SQL NULL just as a typed one does — verified against
// gorm v1.30.0 and by running the clear tests both ways. What must never happen
// is the key being OMITTED, because "absent" is the one state that means leave
// the column alone.
//
// The pointer comes from contracts.Nullable.ValueOrNil, which returns *T. That
// is for the caller's sake rather than the ORM's: one expression covers both
// the value and the clear, so neither helper has a branch that could pick the
// wrong one.
//
// Two functions rather than one generic because the time arm normalizes to UTC
// and the float arm does not; folding them together would need a per-call
// transform argument to save three lines.
func putNullableTime(updates map[string]interface{}, column string, field contracts.Nullable[time.Time]) {
	if !field.Present() {
		return
	}
	at := field.ValueOrNil()
	if at != nil {
		utc := at.UTC()
		at = &utc
	}
	updates[column] = at
}

func putNullableFloat(updates map[string]interface{}, column string, field contracts.Nullable[float64]) {
	if field.Present() {
		updates[column] = field.ValueOrNil()
	}
}

// UpdateShow is UpdateShowWithRelations for a caller that replaces no venue and
// no artist.
func (s *ShowService) UpdateShow(showID uint, req *contracts.UpdateShowRequest) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if _, _, err := s.UpdateShowWithRelations(showID, req, nil, nil, contracts.EntityDeleteActor{}); err != nil {
		return nil, err
	}

	return s.GetShow(showID)
}

// UpdateShowWithRelations updates a show including its artist and venue associations.
// If venues or artists slices are provided (non-nil), they replace the existing associations.
// If nil, the existing associations are preserved. req.TextActs works the same way
// for the text-only names on the bill, so replacing the artists alone leaves them,
// except a name that is now one of the artists (dropTextActsBilledAsArtists).
// A request that changes the title or the artists must leave the show with one or
// the other (checkShowIdentity).
// If editor is an admin, new venues created during update are automatically verified.
// Returns the updated show response and the artists the edit left without a show
// that the editor may delete.
func (s *ShowService) UpdateShowWithRelations(
	showID uint,
	req *contracts.UpdateShowRequest,
	venues []contracts.CreateShowVenue,
	artists []contracts.CreateShowArtist,
	editor contracts.EntityDeleteActor,
) (*contracts.ShowResponse, []contracts.OrphanedArtist, error) {
	if s.db == nil {
		return nil, nil, fmt.Errorf("database not initialized")
	}

	// Validate before the transaction so a bad set_type never partially
	// rebuilds the bill (replaceShowArtists tears the old rows down first).
	if err := validateShowArtistSetTypes(artists); err != nil {
		return nil, nil, err
	}

	// Placed after validation so it only ever transforms a vocabulary-checked
	// bill, but it does NOT depend on that order: statesBillRole tests
	// IsValidSetType, so an out-of-vocabulary value reads as silence either way.
	// The load-bearing ordering constraint here is validation staying BEFORE the
	// transaction, because replaceShowArtists tears the old bill down first.
	artists = suppressPositionInferenceWhenHeadlinerNamed(artists)

	var textActs []contracts.CreateShowTextAct
	replaceTextActs := req != nil && req.TextActs != nil
	if replaceTextActs {
		normalized, err := NormalizeShowTextActs(*req.TextActs)
		if err != nil {
			return nil, nil, err
		}
		textActs = normalized
	}
	if req != nil && req.NightKind != nil {
		if _, err := NormalizeShowNightKind(*req.NightKind); err != nil {
			return nil, nil, err
		}
	}

	// A new artist can take a text-only name off the bill.
	touchesTextActs := replaceTextActs || artists != nil

	updates := showUpdatesToMap(req)
	_, eventDateSent := updates["event_date"]

	var response *contracts.ShowResponse
	var orphanedArtists []contracts.OrphanedArtist
	err := s.db.Transaction(func(tx *gorm.DB) error {
		show, changed, err := s.updateShowFields(tx, showID, updates)
		if err != nil {
			return err
		}

		before, err := loadShowRelations(tx, showID, venues != nil, artists != nil, touchesTextActs)
		if err != nil {
			return err
		}

		venueResponses, err := s.replaceShowVenues(tx, showID, venues, editor.IsAdmin)
		if err != nil {
			return err
		}

		if artists != nil {
			openers := openingTextActs(textActs)
			if !replaceTextActs {
				if openers, err = storedOpeningTextActs(tx, showID); err != nil {
					return err
				}
			}
			if artists, err = billUnderTextActs(tx, artists, openers); err != nil {
				return err
			}
		}
		artistResponses, orphaned, err := s.replaceShowArtists(tx, showID, artists, editor)
		if err != nil {
			return err
		}
		orphanedArtists = orphaned

		if replaceTextActs {
			if err := replaceShowTextActs(tx, showID, textActs); err != nil {
				return err
			}
		} else if artists != nil {
			if _, err := dropTextActsBilledAsArtists(tx, showID); err != nil {
				return err
			}
		}

		after, err := loadShowRelations(tx, showID, venues != nil, artists != nil, touchesTextActs)
		if err != nil {
			return err
		}
		nameChanged := changed["title"] != nil || !slices.Equal(before.bill, after.bill)
		nightChanged := changed["event_date"] != nil || !slices.Equal(before.venueIDs, after.venueIDs)
		edited := *show
		if editor.IsAdmin {
			edited.SubmittedBy = nil
		}
		if err := checkShowIdentity(tx, &edited, nameChanged, nightChanged); err != nil {
			return err
		}
		if !before.equal(after) {
			if err := stampShowUpdatedAt(tx, show); err != nil {
				return err
			}
		}

		// Re-stamp denormalized (event_date, venue_id) on show_artists
		// whenever the show's event_date, venue set, or artist set may
		// have changed. Idempotent — safe to call when nothing changed.
		// Keeps the partial unique index `shows_artist_venue_eventdate_uniq`
		// in sync with the parent rows (PSY-576).
		if venues != nil || artists != nil || eventDateSent {
			if err := syncShowArtistDedupColumns(tx, showID); err != nil {
				return fmt.Errorf("failed to sync show_artists dedup columns: %w", err)
			}
		}

		response, err = s.buildUpdatedShowResponse(tx, show, venues, artists, venueResponses, artistResponses)
		return err
	})

	if err != nil {
		return nil, nil, err
	}

	return response, orphanedArtists, nil
}

// updateShowFields verifies the show exists, applies the scalar-field updates
// that change the row (changedShowColumns), and returns the (reloaded) show
// row with the updates it applied. An associations-only edit reaches it with an
// empty map; UpdateShowWithRelations stamps updated_at itself when the bill or venue rows
// change. The show is always loaded so the caller can build the response.
// Returns ErrShowNotFound when the row is missing so callers map it to a
// 404/422.
//
// The row is read FOR UPDATE. changedShowColumns drops the updates that match
// this read, so a concurrent save committing between the read and the write
// would otherwise turn a real change into a dropped one; the lock makes a
// second save on the same show wait and then compare against the committed
// row. It also serializes the bill and venue snapshots UpdateShowWithRelations
// takes after calling this.
func (s *ShowService) updateShowFields(tx *gorm.DB, showID uint, updates map[string]interface{}) (*catalogm.Show, map[string]interface{}, error) {
	var show catalogm.Show
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&show, showID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, apperrors.ErrShowNotFound(showID)
		}
		return nil, nil, fmt.Errorf("failed to find show: %w", err)
	}

	updates = changedShowColumns(&show, updates)
	if len(updates) > 0 {
		if err := tx.Model(&show).Updates(updates).Error; err != nil {
			return nil, nil, fmt.Errorf("failed to update show: %w", err)
		}
		// Reload show to get updated values
		if err := tx.First(&show, showID).Error; err != nil {
			return nil, nil, fmt.Errorf("failed to reload show: %w", err)
		}
	}

	return &show, updates, nil
}

// replaceShowVenues teardown-and-rebuilds the show's venue associations when
// venues is non-nil, returning the rebuilt venue responses. A nil venues slice
// means "leave associations untouched" and returns (nil, nil) — the caller
// lazy-loads the existing venues for the response in that case.
func (s *ShowService) replaceShowVenues(tx *gorm.DB, showID uint, venues []contracts.CreateShowVenue, isAdmin bool) ([]contracts.VenueResponse, error) {
	if venues == nil {
		return nil, nil
	}

	// Delete existing show-venue associations
	if err := tx.Where("show_id = ?", showID).Delete(&catalogm.ShowVenue{}).Error; err != nil {
		return nil, fmt.Errorf("failed to delete existing show venues: %w", err)
	}

	// Create new associations (pass admin status for venue verification)
	venueResponses, err := s.associateVenues(tx, showID, venues, isAdmin)
	if err != nil {
		return nil, fmt.Errorf("failed to associate venues: %w", err)
	}
	return venueResponses, nil
}

// replaceShowArtists teardown-and-rebuilds the show's artist associations when
// artists is non-nil, returning the rebuilt artist responses plus the artists
// taken off the bill that editor may delete (checkArtistDelete), which leaves out
// any that is on another show. A nil artists slice
// means "leave associations untouched" and returns (nil, nil, nil) — the caller
// lazy-loads the existing artists for the response in that case.
func (s *ShowService) replaceShowArtists(tx *gorm.DB, showID uint, artists []contracts.CreateShowArtist, editor contracts.EntityDeleteActor) ([]contracts.ArtistResponse, []contracts.OrphanedArtist, error) {
	if artists == nil {
		return nil, nil, nil
	}

	// Read the old bill before deleting it
	var oldShowArtists []catalogm.ShowArtist
	if err := tx.Where("show_id = ?", showID).Find(&oldShowArtists).Error; err != nil {
		return nil, nil, fmt.Errorf("failed to fetch old show artists: %w", err)
	}

	// Delete existing show-artist associations
	if err := tx.Where("show_id = ?", showID).Delete(&catalogm.ShowArtist{}).Error; err != nil {
		return nil, nil, fmt.Errorf("failed to delete existing show artists: %w", err)
	}

	// Create new associations
	artistResponses, err := s.associateArtists(tx, showID, artists)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to associate artists: %w", err)
	}

	// Build set of new artist IDs
	newArtistIDs := make(map[uint]bool)
	for _, ar := range artistResponses {
		newArtistIDs[ar.ID] = true
	}

	var orphanedArtists []contracts.OrphanedArtist
	for _, old := range oldShowArtists {
		if newArtistIDs[old.ArtistID] {
			continue // still associated with this show
		}
		refusal, err := checkArtistDelete(tx, old.ArtistID, editor)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to check whether artist %d may be deleted: %w", old.ArtistID, err)
		}
		if refusal != nil {
			continue
		}
		var artist catalogm.Artist
		err = tx.First(&artist, old.ArtistID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue // merged away or deleted since the old bill was read
		}
		if err != nil {
			return nil, nil, fmt.Errorf("failed to load artist %d: %w", old.ArtistID, err)
		}
		slug := ""
		if artist.Slug != nil {
			slug = *artist.Slug
		}
		orphanedArtists = append(orphanedArtists, contracts.OrphanedArtist{
			ID:   artist.ID,
			Name: artist.Name,
			Slug: slug,
		})
	}

	return artistResponses, orphanedArtists, nil
}

// buildUpdatedShowResponse assembles the ShowResponse from the updated show
// row and its associations. venueResponses / artistResponses carry the rebuilt
// associations when the corresponding slice was provided; when it was nil the
// existing associations are lazy-loaded here so the response is always
// complete.
func (s *ShowService) buildUpdatedShowResponse(
	tx *gorm.DB,
	show *catalogm.Show,
	venues []contracts.CreateShowVenue,
	artists []contracts.CreateShowArtist,
	venueResponses []contracts.VenueResponse,
	artistResponses []contracts.ArtistResponse,
) (*contracts.ShowResponse, error) {
	if venues == nil {
		loaded, err := s.loadShowVenueResponses(tx, show.ID)
		if err != nil {
			return nil, err
		}
		venueResponses = loaded
	}

	if artists == nil {
		loaded, err := s.loadShowArtistResponses(tx, show.ID)
		if err != nil {
			return nil, err
		}
		artistResponses = loaded
	}
	textActResponses, err := loadShowTextActResponses(tx, show.ID, len(artistResponses))
	if err != nil {
		return nil, err
	}

	publicIDs := shared.BatchPublicUserIDs(tx, []uint{shared.UserIDOrZero(show.SubmittedBy)})

	// The frontend refreshes the cached show page by this slug after an edit.
	slug := ""
	if show.Slug != nil {
		slug = *show.Slug
	}
	return &contracts.ShowResponse{
		ID:              show.ID,
		Slug:            slug,
		Title:           show.Title,
		EventDate:       show.EventDate,
		DoorsAt:         show.DoorsAt,
		MusicAt:         show.MusicAt,
		City:            show.City,
		State:           show.State,
		Price:           show.Price,
		DoorPrice:       show.DoorPrice,
		AgeRequirement:  show.AgeRequirement,
		Description:     show.Description,
		TicketURL:       show.TicketURL,
		ShowTicketLink:  show.ShowsTicketLink(),
		ImageURL:        show.ImageURL,
		Status:          string(show.Status),
		SubmittedBy:     publicIDs[shared.UserIDOrZero(show.SubmittedBy)],
		RejectionReason: show.RejectionReason,
		Venues:          venueResponses,
		Artists:         artistResponses,
		TextActs:        textActResponses,
		NightKind:       show.NightKind,
		IsPartyNight:    show.IsPartyNight,
		CreatedAt:       show.CreatedAt,
		UpdatedAt:       show.UpdatedAt,
		IsSoldOut:       show.IsSoldOut,
		IsCancelled:     show.IsCancelled,
	}, nil
}

// loadShowVenueResponses batch-loads the existing venue associations for a show
// and maps them to VenueResponse, hiding the address of unverified venues.
func (s *ShowService) loadShowVenueResponses(tx *gorm.DB, showID uint) ([]contracts.VenueResponse, error) {
	var showVenues []catalogm.ShowVenue
	if err := tx.Where("show_id = ?", showID).Find(&showVenues).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch show venues: %w", err)
	}
	if len(showVenues) == 0 {
		return nil, nil
	}

	venueIDs := make([]uint, len(showVenues))
	for i, sv := range showVenues {
		venueIDs[i] = sv.VenueID
	}
	var venueModels []catalogm.Venue
	if err := tx.Where("id IN ?", venueIDs).Find(&venueModels).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch venues: %w", err)
	}
	venueMap := make(map[uint]catalogm.Venue, len(venueModels))
	for _, v := range venueModels {
		venueMap[v.ID] = v
	}

	var venueResponses []contracts.VenueResponse
	for _, sv := range showVenues {
		if venue, ok := venueMap[sv.VenueID]; ok {
			// Slug was omitted here while both peer builders resolve it, so an
			// update response carried venues[].slug == "" against a contract
			// that declares it non-nullable, degrading venue links to plain
			// text for consumers of that response.
			venueSlug := ""
			if venue.Slug != nil {
				venueSlug = *venue.Slug
			}
			venueResponses = append(venueResponses, contracts.VenueResponse{
				ID:        venue.ID,
				Slug:      venueSlug,
				Name:      venue.Name,
				Address:   venue.PublicAddress(),
				City:      venue.City,
				State:     venue.State,
				Timezone:  venue.Timezone,
				Capacity:  venue.Capacity,
				AgePolicy: venue.AgePolicy,
				Verified:  venue.Verified,
			})
		}
	}
	return venueResponses, nil
}

// loadShowArtistResponses batch-loads the existing artist associations for a
// show in position order and maps them to ArtistResponse. Never nil, so an empty
// bill serializes as [].
func (s *ShowService) loadShowArtistResponses(tx *gorm.DB, showID uint) ([]contracts.ArtistResponse, error) {
	var showArtists []catalogm.ShowArtist
	if err := tx.Where("show_id = ?", showID).Order("position ASC").Find(&showArtists).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch show artists: %w", err)
	}
	if len(showArtists) == 0 {
		return []contracts.ArtistResponse{}, nil
	}

	artistIDs := make([]uint, len(showArtists))
	for i, sa := range showArtists {
		artistIDs[i] = sa.ArtistID
	}
	var artistModels []catalogm.Artist
	if err := tx.Where("id IN ?", artistIDs).Find(&artistModels).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch artists: %w", err)
	}
	artistMap := make(map[uint]catalogm.Artist, len(artistModels))
	for _, a := range artistModels {
		artistMap[a.ID] = a
	}

	var artistResponses []contracts.ArtistResponse
	for _, sa := range showArtists {
		if artist, ok := artistMap[sa.ArtistID]; ok {
			isHeadliner := sa.SetType == "headliner"
			isNewArtist := false
			socials := contracts.ShowArtistSocials{
				Instagram:  artist.Social.Instagram,
				Facebook:   artist.Social.Facebook,
				Twitter:    artist.Social.Twitter,
				YouTube:    artist.Social.YouTube,
				Spotify:    artist.Social.Spotify,
				SoundCloud: artist.Social.SoundCloud,
				Bandcamp:   artist.Social.Bandcamp,
				Website:    artist.Social.Website,
			}
			artistResponses = append(artistResponses, contracts.ArtistResponse{
				ID:               artist.ID,
				Name:             artist.Name,
				State:            artist.State,
				City:             artist.City,
				Country:          artist.Country,
				IsHeadliner:      &isHeadliner,
				SetType:          sa.SetType,
				Position:         sa.Position,
				IsNewArtist:      &isNewArtist,
				BandcampEmbedURL: artist.BandcampEmbedURL,
				Socials:          socials,
			})
		}
	}
	return artistResponses, nil
}

// syncShowArtistDedupColumns stamps the denormalized event_date + venue_id
// on every show_artists row for a show so the partial unique index
// `shows_artist_venue_eventdate_uniq` covers them. Mirrors the
// 20260512023704 backfill migration: picks the lowest venue_id when a
// show has multiple show_venues rows (deterministic, matches the
// migration's LATERAL subquery tiebreaker). Idempotent — safe to call
// after Create as well as after any Update that touches the show's
// event_date or venue associations.
//
// This is NOT what enforces the dedup key. A show billed at two venues
// has one show_artists row per artist and therefore room for one venue
// id, so this index covers the lowest venue of such a bill and no other.
// show_dedup_keys holds the key at its real grain, one row per (show,
// artist, venue), maintained by trigger and covering every room.
//
// This index is the narrower statement of the same rule and nothing reads
// the columns behind it any more. Retiring them is a follow-up rather than
// free: the write sites are this function's callers plus the venue merge,
// the seed and admin data sync, and a DROP COLUMN has to be sequenced
// after the last binary that writes them. Until then it costs about one
// statement per show write. The application advisory-lock pre-check in
// checkDuplicateHeadlinerConflicts still provides a user-friendly
// duplicate error before either constraint fires (PSY-576).
//
// COVERAGE GAP: stamping one venue_id per row means a show playing several
// venues is indexed at its lowest venue_id only, so the constraint cannot see
// a collision at any of that show's other venues. On those bills the
// create-path duplicate guards are the only refusal, which is why
// checkDuplicateHeadlinerConflicts and pipeline's checkHeadlinerDuplicate stay
// broader than headlineSlotSQL. Do not narrow either on the assumption that
// this constraint backstops it.
//
// EXPIRES: PSY-1979 proposes covering every venue of a multi-venue show. If it
// lands, this paragraph and the load-bearing argument on
// checkDuplicateHeadlinerConflicts both have to be revisited together.
//
// Package-level so the show-dedup merge path (show_dedup.go) can call
// it too after re-pointing show_artists rows between merged shows.
func syncShowArtistDedupColumns(tx *gorm.DB, showID uint) error {
	return tx.Exec(`
		UPDATE show_artists sa
		SET event_date = s.event_date,
		    venue_id   = pv.venue_id
		FROM shows s
		JOIN LATERAL (
		    SELECT venue_id
		    FROM show_venues
		    WHERE show_id = s.id
		    ORDER BY venue_id
		    LIMIT 1
		) pv ON TRUE
		WHERE sa.show_id = s.id
		  AND s.id = ?
	`, showID).Error
}

// encodeCursor creates a cursor from event_date and show ID
func encodeCursor(eventDate time.Time, id uint) string {
	// Format: base64(timestamp_unix_nano:id)
	cursor := fmt.Sprintf("%d:%d", eventDate.UnixNano(), id)
	return base64.URLEncoding.EncodeToString([]byte(cursor))
}

// decodeCursor parses a cursor into event_date and show ID
func decodeCursor(cursor string) (time.Time, uint, error) {
	decoded, err := base64.URLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("invalid cursor encoding: %w", err)
	}

	parts := strings.Split(string(decoded), ":")
	if len(parts) != 2 {
		return time.Time{}, 0, fmt.Errorf("invalid cursor format")
	}

	unixNano, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("invalid cursor timestamp: %w", err)
	}

	id, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("invalid cursor id: %w", err)
	}

	return time.Unix(0, unixNano), uint(id), nil
}

// contracts.CityStateFilter represents a city+state pair for multi-city filtering

// GetUpcomingShows retrieves the shows whose venue-local calendar day has not
// yet passed, with cursor pagination.
//
// "Today" is each show's OWN venue-local day (shared.VenueTZJoin), not one
// boundary shared by the whole page and emphatically not the reader's. A
// Phoenix date therefore stays listed until midnight in Phoenix however far away
// the reader is, and the canonical list is the same list for every visitor —
// which is what lets /shows be server-rendered once and hydrate without a
// discarding refetch (PSY-1678).
//
// If includeNonApproved is false, only approved shows are returned (public
// view). If includeNonApproved is true, all shows are returned including
// pending/rejected (admin view). Optional filters can be provided to filter by
// city, state and tags. Returns shows, next cursor (nil if no more), the
// filter-aware total size of the full matching set (independent of the page
// cursor), and error.
//
// Deprecated parameter: timezone is accepted and ignored, matching
// GetShowsForArtist / GetShowsForVenue. It used to place the boundary in the
// CALLER's zone, which made the same show upcoming for one reader and past for
// another. Kept in the signature because removing it is a breaking change for
// every caller. Do not add new callers that pass a meaningful value.
func (s *ShowService) GetUpcomingShows(timezone string, cursor string, limit int, includeNonApproved bool, filters *contracts.UpcomingShowsFilter) ([]*contracts.ShowResponse, *string, int64, error) {
	if s.db == nil {
		return nil, nil, 0, fmt.Errorf("database not initialized")
	}

	applyUpcomingFilters := upcomingShowPredicates(s.db, includeNonApproved, filters, contracts.ShowCalendarWindow{})

	// The count and the page run inside ONE repeatable-read transaction, which
	// buys two distinct guarantees that the previous autocommit pair did not
	// have and that this partitioning made necessary.
	//
	// ONE CLOCK. Postgres' now() is transaction_timestamp(), and the venue-local
	// boundary is evaluated per row against it rather than bound from Go, so
	// under autocommit these two statements would each get their own. A request
	// straddling venue-local midnight in some venue's zone would return a page
	// and a total drawn from different partitions, and the count PSY-1653 put on
	// screen would read "51 of 50". The old code could not hit this: it computed
	// one start-of-today instant in Go and bound it into both.
	//
	// ONE SNAPSHOT, which is why the isolation level is explicit. READ COMMITTED
	// takes a FRESH snapshot per statement, so the default would leave the same
	// "51 of 50" reachable by a different route: any approval, unpublish or
	// ingest insert committing between the count and the page. This catalog gets
	// all three continuously. RepeatableRead pins both statements to one
	// snapshot; ReadOnly additionally lets Postgres skip XID assignment, and
	// documents at the call site that nothing in here writes.
	//
	// The cost is a pooled connection held across four round trips (count, page,
	// and the two Preloads) on the hottest read path, and this service takes no
	// context, so an abandoned request cannot cancel it. Bounding that properly
	// means threading ctx through ShowServiceInterface, which is a contract
	// change this ticket does not make; until then the pool's own timeouts are
	// the only bound.
	var total int64
	var shows []catalogm.Show
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Filter-aware total for the full matching set (ignores the page cursor).
		if err := applyUpcomingFilters(tx.Model(&catalogm.Show{})).Count(&total).Error; err != nil {
			return fmt.Errorf("failed to count upcoming shows: %w", err)
		}

		// Build page query. `shows.*` is explicit so the lateral's columns
		// cannot widen the projection: shared.VenueTZJoin's aliases match no
		// Show field, so GORM would ignore them anyway, but naming the source
		// relation keeps that true if the lateral ever projects something else.
		query := applyUpcomingFilters(tx.Preload("Venues").Select("shows.*"))

		// Apply cursor filter if provided (narrows the page, not the total)
		if cursor != "" {
			cursorDate, cursorID, err := decodeCursor(cursor)
			if err != nil {
				return fmt.Errorf("invalid cursor: %w", err)
			}
			// Get shows after the cursor position (same date but higher ID, or later date)
			query = query.Where(
				"(shows.event_date = ? AND shows.id > ?) OR (shows.event_date > ?)",
				cursorDate, cursorID, cursorDate,
			)
		}

		// Order by event_date ASC, then by ID ASC for stable ordering.
		// Fetch one extra to check if there are more results.
		query = query.Order("shows.event_date ASC, shows.id ASC").Limit(limit + 1)

		if err := query.Find(&shows).Error; err != nil {
			return fmt.Errorf("failed to get upcoming shows: %w", err)
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, nil, 0, err
	}

	// Check if there are more results
	var nextCursor *string
	if len(shows) > limit {
		// There are more results, create cursor from the last item we'll return
		shows = shows[:limit] // Trim to requested limit
		lastShow := shows[len(shows)-1]
		encoded := encodeCursor(lastShow.EventDate, lastShow.ID)
		nextCursor = &encoded
	}

	// Build responses
	responses := s.buildShowResponses(shows)

	return responses, nextCursor, total, nil
}

// showCitiesScope keeps the half of an upcoming-list filter set that a per-city
// breakdown may be narrowed by, and drops the place half.
//
// nil in, nil out, so an unfiltered call reaches the applier as an unfiltered
// read rather than as an empty filter set.
func showCitiesScope(filters *contracts.UpcomingShowsFilter) *contracts.UpcomingShowsFilter {
	if filters == nil || len(filters.TagSlugs) == 0 && !filters.ExcludePartyNights {
		return nil
	}
	return &contracts.UpcomingShowsFilter{
		ExcludePartyNights: filters.ExcludePartyNights,
		TagSlugs:           filters.TagSlugs,
		TagMatchAny:        filters.TagMatchAny,
	}
}

// GetShowCities retrieves cities that have upcoming approved shows, with counts,
// under the same tag filter and calendar window the list is reading.
// Returns cities sorted by show count (descending).
//
// "Upcoming" is the SAME venue-local partition GetUpcomingShows lists, read
// through the same applier, so each city's count is the total
// GET /shows/calendar reports for that city under the same tags and window.
//
// The sum over every city equals that total for no city at all EXCEPT for shows
// carrying no city or state: those belong to the list and to no facet row,
// because there is no place to file them under.
//
// Approved only, with no viewer parameter: the route is anonymous, as its list
// siblings are, so both resolve their viewer to the public catalog.
//
// Deprecated parameter: timezone is accepted and ignored — see GetUpcomingShows.
func (s *ShowService) GetShowCities(
	timezone string,
	filters *contracts.UpcomingShowsFilter,
	window contracts.ShowCalendarWindow,
) ([]contracts.ShowCityResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	// Fail closed for the reason GetUpcomingShowsPage states: a half-stated
	// window narrows to nothing in SQL, so an unvalidated one would count the
	// whole upcoming catalog for a caller who asked for one day of it.
	if err := window.Validate(); err != nil {
		return nil, fmt.Errorf("invalid show calendar window: %w", err)
	}

	var results []contracts.ShowCityResponse

	scope := showCitiesScope(filters)
	applyPredicates := upcomingShowPredicates(s.db, false, scope, window)

	// Table-qualified throughout, and the SELECT aliases back to the bare names
	// `contracts.ShowCityResponse` scans into. The venue-local lateral aliases
	// its own columns, so nothing here is ambiguous; the qualification says
	// which relation each column came from now that the query spans two.
	err := applyPredicates(s.db.Model(&catalogm.Show{})).
		Select("shows.city AS city, shows.state AS state, COUNT(*) AS show_count").
		Where("shows.city IS NOT NULL AND shows.city != ''").
		Where("shows.state IS NOT NULL AND shows.state != ''").
		Group("shows.city, shows.state").
		Order("show_count DESC, city ASC").
		Scan(&results).Error

	if err != nil {
		return nil, fmt.Errorf("failed to get show cities: %w", err)
	}

	// Attach each city's geocoded centroid (PSY-981). We resolve from the
	// (city, state) pair via the SAME offline geocoder PSY-985 uses for venue
	// coordinates, rather than joining show_venues -> venues: it's exact to the
	// (city, state) key we already group by (no venue-vs-show city-spelling
	// mismatch), it has no dependency on every venue row being backfilled, and
	// it's an in-memory lookup (no extra query, no N+1). A miss leaves both
	// coords nil — the frontend then falls back to exact city-name matching.
	if s.geocoder != nil {
		for i := range results {
			lat, lng, _ := geo.LookupPointers(s.geocoder, results[i].City, results[i].State, "")
			results[i].Latitude = lat
			results[i].Longitude = lng
		}
	}

	return results, nil
}

// SearchShows returns up to 20 approved shows whose title or any bill artist name
// matches the query (case-insensitive ILIKE substring), ordered by event_date
// DESC.
//
// Match target: shows.title OR any artists.name on the bill (joined through
// show_artists). User explicitly chose this permissive shape for PSY-372: users
// think of shows by artist first. PSY-520.
//
// Headliner resolution: there is no `is_headliner` column on show_artists.
// Headliner = the show_artists row with set_type = 'headliner', falling back to
// the lowest position and then the lowest artist_id. This is a display
// resolver, so it always names an act; it does NOT mirror the duplicate guards,
// whose disjunction answers a different question. headline_slot.go groups the
// sites and owns the rule.
//
// Venue resolution: a show may have multiple venues; we pick the
// lowest-numbered venue_id deterministically as the "primary" — venues array
// ordering isn't currently tracked in show_venues.
//
// Empty query returns []*ShowSearchResult{}, not all shows.
//
// The results are a shared listing, so they do not vary by who asks, admins and
// submitters included (see shared/show_visibility.go). No relevance ranking.
func (s *ShowService) SearchShows(query string) ([]*contracts.ShowSearchResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Empty / whitespace-only queries return no results — never "all shows".
	// The handler also short-circuits before calling here as a defensive
	// boundary; this keeps the service safe if it's ever called directly
	// (e.g. from tests or future internal callers).
	if strings.TrimSpace(query) == "" {
		return []*contracts.ShowSearchResult{}, nil
	}

	pattern := shared.LikePattern(query)
	visible, visibleArgs := shared.VisibleShowPredicateSQL("shows", contracts.ShowViewer{})
	args := append([]interface{}{pattern, pattern, pattern}, visibleArgs...)

	// Single query: select shows whose title matches OR any performer on the
	// bill matches, then resolve headliner/venue via correlated subqueries.
	// DISTINCT on shows.id prevents duplicate rows when both title and
	// multiple artists match.
	rows, err := s.db.Raw(`
		SELECT DISTINCT ON (shows.id)
			shows.id,
			shows.slug,
			shows.title,
			shows.event_date,
			-- Headliner resolution. The filtered arm is NULL-safe by
			-- construction: NULL = 'headliner' is NULL, so an unslotted row
			-- fails the filter rather than sorting ahead of the curated act.
			-- Do NOT collapse these two arms into one ORDER BY on a bare
			-- boolean; that form is NULLS FIRST in Postgres. The trailing
			-- artist_id keeps the winner stable on bills that share a position.
			-- See headline_slot.go.
			COALESCE(
				(SELECT a.name
				 FROM show_artists sa
				 JOIN artists a ON a.id = sa.artist_id
				 WHERE sa.show_id = shows.id
				   AND sa.set_type = 'headliner'
				 ORDER BY sa.position ASC, sa.artist_id ASC
				 LIMIT 1),
				(SELECT a.name
				 FROM show_artists sa
				 JOIN artists a ON a.id = sa.artist_id
				 WHERE sa.show_id = shows.id
				 ORDER BY sa.position ASC, sa.artist_id ASC
				 LIMIT 1),
				-- A show with neither an artist nor a title is known by its
				-- first text-only name.
				(SELECT t.act_name
				 FROM show_text_acts t
				 WHERE t.show_id = shows.id AND TRIM(shows.title) = ''
				 ORDER BY t.position ASC, t.id ASC
				 LIMIT 1),
				''
			) AS headliner_name,
			COALESCE(
				(SELECT v.name
				 FROM show_venues sv
				 JOIN venues v ON v.id = sv.venue_id
				 WHERE sv.show_id = shows.id
				 ORDER BY sv.venue_id ASC
				 LIMIT 1),
				''
			) AS venue_name
		FROM shows
		LEFT JOIN show_artists sa_match ON sa_match.show_id = shows.id
		LEFT JOIN artists a_match ON a_match.id = sa_match.artist_id
		WHERE (shows.title ILIKE ? OR a_match.name ILIKE ?
		       OR EXISTS (SELECT 1 FROM show_text_acts t WHERE t.show_id = shows.id AND t.act_name ILIKE ?))
		  AND `+visible+`
		  AND `+shared.NotPartyNightSQL("shows")+`
	`, args...).Rows()

	if err != nil {
		return nil, fmt.Errorf("failed to search shows: %w", err)
	}
	defer rows.Close() //nolint:errcheck // deferred Close; nothing actionable on failure

	// Two-stage scan: DISTINCT ON requires its expression(s) to lead the
	// ORDER BY. To order results by event_date DESC across the de-duplicated
	// set, materialize the matched rows first then sort + truncate in Go.
	type matchedRow struct {
		ID            uint
		Slug          *string
		Title         string
		EventDate     time.Time
		HeadlinerName string
		VenueName     string
	}
	var matched []matchedRow
	for rows.Next() {
		var r matchedRow
		if err := rows.Scan(&r.ID, &r.Slug, &r.Title, &r.EventDate, &r.HeadlinerName, &r.VenueName); err != nil {
			return nil, fmt.Errorf("failed to scan show search row: %w", err)
		}
		matched = append(matched, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate show search rows: %w", err)
	}

	// Sort by event_date DESC (most-recent first); ties broken by ID DESC for
	// deterministic ordering.
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].EventDate.Equal(matched[j].EventDate) {
			return matched[i].ID > matched[j].ID
		}
		return matched[i].EventDate.After(matched[j].EventDate)
	})

	limit := 20
	if len(matched) < limit {
		limit = len(matched)
	}

	results := make([]*contracts.ShowSearchResult, 0, limit)
	for i := 0; i < limit; i++ {
		r := matched[i]
		slug := ""
		if r.Slug != nil {
			slug = *r.Slug
		}
		results = append(results, &contracts.ShowSearchResult{
			ID:            r.ID,
			Slug:          slug,
			Title:         r.Title,
			HeadlinerName: r.HeadlinerName,
			VenueName:     r.VenueName,
			EventDate:     r.EventDate,
		})
	}

	return results, nil
}

// DeleteShow deletes a show and its associations.
//
// Returns ErrShowNotFound when the show does not exist. Before PSY-1868 this
// method loaded nothing and reported success for any id, including ids that
// never existed, because GORM reports no error for a DELETE matching zero rows.
// That was survivable while the method deleted one row; it is not survivable
// with a reference sweep in front, which would run for an entity that was never
// there. DeleteShowHandler already 404s on its own read before calling this, so
// no API behaviour changes.
func (s *ShowService) DeleteShow(showID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		// The row lock serializes this delete against the show merge and against
		// another concurrent delete of the same show. It does not close the
		// reference-writer race; see DeleteArtist for why, and for what closing it
		// would take.
		var show catalogm.Show
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&show, showID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrShowNotFound(showID)
			}
			return fmt.Errorf("failed to get show: %w", err)
		}

		// Polymorphic references have no FK to shows, so nothing cascades them.
		// This used to sweep user_bookmarks alone; every other table in the
		// inventory carries show ids too, including the alert rows that key on
		// their own discriminator rather than on entity_type='show' (PSY-1868).
		// The full per-table record is in entityRefDeleteDispositions.
		if err := sweepEntityRefsForDelete(tx, entityTypeShow, showID); err != nil {
			return err
		}

		// Delete show associations first (cascade will handle this, but being explicit)
		if err := tx.Where("show_id = ?", showID).Delete(&catalogm.ShowVenue{}).Error; err != nil {
			return fmt.Errorf("failed to delete show venues: %w", err)
		}
		if err := tx.Where("show_id = ?", showID).Delete(&catalogm.ShowArtist{}).Error; err != nil {
			return fmt.Errorf("failed to delete show artists: %w", err)
		}

		// Delete the show
		if err := tx.Delete(&catalogm.Show{}, showID).Error; err != nil {
			return fmt.Errorf("failed to delete show: %w", err)
		}

		return nil
	})
}

// GetPendingShows retrieves shows with pending status for admin review.
// Returns shows, total count, and error.
func (s *ShowService) GetPendingShows(limit, offset int, filters *contracts.PendingShowsFilter) ([]*contracts.ShowResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	// Build base query with optional filters
	countQuery := s.db.Model(&catalogm.Show{}).Where("status = ?", catalogm.ShowStatusPending)
	if filters != nil {
		if filters.VenueID != nil {
			countQuery = countQuery.Joins("JOIN show_venues ON shows.id = show_venues.show_id").
				Where("show_venues.venue_id = ?", *filters.VenueID)
		}
		if filters.Source != nil {
			countQuery = countQuery.Where("source = ?", *filters.Source)
		}
	}

	// Get total count
	var total int64
	if err := countQuery.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count pending shows: %w", err)
	}

	// Get pending shows with pagination
	findQuery := s.db.Preload("Venues").
		Where("status = ?", catalogm.ShowStatusPending)
	if filters != nil {
		if filters.VenueID != nil {
			findQuery = findQuery.Joins("JOIN show_venues ON shows.id = show_venues.show_id").
				Where("show_venues.venue_id = ?", *filters.VenueID)
		}
		if filters.Source != nil {
			findQuery = findQuery.Where("source = ?", *filters.Source)
		}
	}

	var shows []catalogm.Show
	err := findQuery.
		Order("shows.source_venue ASC NULLS LAST, shows.event_date ASC, shows.id ASC").
		Limit(limit).
		Offset(offset).
		Find(&shows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to get pending shows: %w", err)
	}

	// Build responses
	responses := s.buildShowResponses(shows)

	return responses, total, nil
}

// GetPendingShowFilterOptions lists every source and venue that has a pending
// show, so a choice made from it always matches at least one row of the queue.
func (s *ShowService) GetPendingShowFilterOptions() (*contracts.PendingShowFilterOptions, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	options := &contracts.PendingShowFilterOptions{
		Sources: []string{},
		Venues:  []contracts.PendingShowFilterVenue{},
	}
	if err := s.db.Model(&catalogm.Show{}).
		Where("status = ?", catalogm.ShowStatusPending).
		Distinct().
		Order("source").
		Pluck("source", &options.Sources).Error; err != nil {
		return nil, fmt.Errorf("failed to list pending show sources: %w", err)
	}

	pendingVenueIDs := s.db.Table("show_venues").
		Select("show_venues.venue_id").
		Joins("JOIN shows ON shows.id = show_venues.show_id").
		Where("shows.status = ?", catalogm.ShowStatusPending)
	if err := s.db.Model(&catalogm.Venue{}).
		Select("id, name, city, state").
		Where("id IN (?)", pendingVenueIDs).
		Order("LOWER(name) ASC, id ASC").
		Scan(&options.Venues).Error; err != nil {
		return nil, fmt.Errorf("failed to list pending show venues: %w", err)
	}

	return options, nil
}

// GetRejectedShows retrieves shows with rejected status for admin reference.
// Supports optional search by title or rejection reason.
// Returns shows, total count, and error.
func (s *ShowService) GetRejectedShows(limit, offset int, search string) ([]*contracts.ShowResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	// Build base query
	baseQuery := s.db.Model(&catalogm.Show{}).Where("status = ?", catalogm.ShowStatusRejected)

	// Add search filter if provided
	if search != "" {
		searchPattern := shared.LikePattern(search)
		baseQuery = baseQuery.Where("title ILIKE ? OR rejection_reason ILIKE ?", searchPattern, searchPattern)
	}

	// Get total count
	var total int64
	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count rejected shows: %w", err)
	}

	// Get rejected shows with pagination
	var shows []catalogm.Show
	err := s.db.Preload("Venues").
		Where("status = ?", catalogm.ShowStatusRejected).
		Scopes(func(db *gorm.DB) *gorm.DB {
			if search != "" {
				searchPattern := shared.LikePattern(search)
				return db.Where("title ILIKE ? OR rejection_reason ILIKE ?", searchPattern, searchPattern)
			}
			return db
		}).
		Order("updated_at DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&shows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to get rejected shows: %w", err)
	}

	// Build responses
	responses := s.buildShowResponses(shows)

	return responses, total, nil
}

// ApproveShow approves a pending show and optionally verifies its venues.
func (s *ShowService) ApproveShow(showID uint, verifyVenues bool) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var response *contracts.ShowResponse
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Locked so an overlapping change is judged against the committed status.
		var show catalogm.Show
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Venues").First(&show, showID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrShowNotFound(showID)
			}
			return fmt.Errorf("failed to get show: %w", err)
		}

		// Verify the show is pending or rejected
		if show.Status != catalogm.ShowStatusPending && show.Status != catalogm.ShowStatusRejected {
			return fmt.Errorf("show cannot be approved (current status: %s)", show.Status)
		}
		// The duplicate rule for a show with no artist leaves rejected shows out, so
		// the night can have been listed again since.
		if show.Status == catalogm.ShowStatusRejected {
			if err := checkGoingPublic(tx, show); err != nil {
				return err
			}
		}

		// Update show status to approved (clear rejection reason if previously rejected)
		updates := map[string]interface{}{
			"status":           catalogm.ShowStatusApproved,
			"rejection_reason": "",
		}
		if err := tx.Model(&show).Updates(updates).Error; err != nil {
			return fmt.Errorf("failed to approve show: %w", err)
		}

		// Optionally verify the venues
		if verifyVenues {
			for _, venue := range show.Venues {
				if !venue.Verified {
					if err := tx.Model(&venue).Update("verified", true).Error; err != nil {
						return fmt.Errorf("failed to verify venue %d: %w", venue.ID, err)
					}
				}
			}
		}

		// Reload the show to get updated data
		if err := tx.Preload("Venues").Preload("Artists").First(&show, showID).Error; err != nil {
			return fmt.Errorf("failed to reload show: %w", err)
		}

		response = s.buildShowResponse(&show)
		return nil
	})

	if err != nil {
		return nil, err
	}

	return response, nil
}

// RejectShow rejects a pending show with a reason.
func (s *ShowService) RejectShow(showID uint, reason string) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var response *contracts.ShowResponse
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Get the show
		var show catalogm.Show
		if err := tx.First(&show, showID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrShowNotFound(showID)
			}
			return fmt.Errorf("failed to get show: %w", err)
		}

		// Verify the show is pending
		if show.Status != catalogm.ShowStatusPending {
			return fmt.Errorf("show is not pending (current status: %s)", show.Status)
		}

		// Update show status to rejected with reason
		updates := map[string]interface{}{
			"status":           catalogm.ShowStatusRejected,
			"rejection_reason": reason,
		}
		if err := tx.Model(&show).Updates(updates).Error; err != nil {
			return fmt.Errorf("failed to reject show: %w", err)
		}

		// Reload the show to get updated data
		if err := tx.Preload("Venues").Preload("Artists").First(&show, showID).Error; err != nil {
			return fmt.Errorf("failed to reload show: %w", err)
		}

		response = s.buildShowResponse(&show)
		return nil
	})

	if err != nil {
		return nil, err
	}

	return response, nil
}

// BatchApproveShows approves multiple pending shows at once.
func (s *ShowService) BatchApproveShows(showIDs []uint) (*contracts.BatchShowResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	result := &contracts.BatchShowResult{
		Succeeded: make([]uint, 0),
		Errors:    make([]contracts.BatchShowError, 0),
	}

	for _, id := range showIDs {
		_, err := s.ApproveShow(id, false)
		if err != nil {
			result.Errors = append(result.Errors, contracts.BatchShowError{ShowID: id, Error: err.Error()})
		} else {
			result.Succeeded = append(result.Succeeded, id)
		}
	}

	return result, nil
}

// BatchRejectShows rejects multiple pending shows at once with a reason and category.
func (s *ShowService) BatchRejectShows(showIDs []uint, reason string, category string) (*contracts.BatchShowResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	result := &contracts.BatchShowResult{
		Succeeded: make([]uint, 0),
		Errors:    make([]contracts.BatchShowError, 0),
	}

	for _, id := range showIDs {
		_, err := s.RejectShow(id, reason)
		if err != nil {
			result.Errors = append(result.Errors, contracts.BatchShowError{ShowID: id, Error: err.Error()})
		} else {
			// Update rejection_category separately since RejectShow doesn't handle it
			if category != "" {
				s.db.Model(&catalogm.Show{}).Where("id = ?", id).Update("rejection_category", category)
			}
			result.Succeeded = append(result.Succeeded, id)
		}
	}

	return result, nil
}

// refuseStatusChange decides whether a user may change a show's status: nil for
// its submitter and for an admin, unauthorized for anyone else who may see the
// show, and the answer of a missing show for a user who may not see it. It runs
// before the status is judged, because that refusal differs per status.
func refuseStatusChange(show *catalogm.Show, userID uint, isAdmin bool, unauthorized *apperrors.ShowError) error {
	viewer := contracts.ShowViewer{UserID: userID, IsAdmin: isAdmin}
	if !shared.LoadedShowVisibleTo(show.Status, show.SubmittedBy, viewer) {
		slog.Default().Warn("show_edit_not_visible",
			"show_id", show.ID, "status", show.Status, "user_id", userID)
		return apperrors.ErrShowNotFound(show.ID)
	}
	if !isAdmin && (show.SubmittedBy == nil || *show.SubmittedBy != userID) {
		return unauthorized
	}
	return nil
}

// UnpublishShow changes an approved show's status to private.
// Only the submitter or an admin can unpublish a show.
func (s *ShowService) UnpublishShow(showID uint, userID uint, isAdmin bool) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var response *contracts.ShowResponse
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Locked so an overlapping change is judged against the committed status.
		var show catalogm.Show
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&show, showID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrShowNotFound(showID)
			}
			return fmt.Errorf("failed to get show: %w", err)
		}

		if err := refuseStatusChange(&show, userID, isAdmin, apperrors.ErrShowUnpublishUnauthorized(showID)); err != nil {
			return err
		}

		// Verify the show is approved (can only unpublish approved shows)
		if show.Status != catalogm.ShowStatusApproved {
			return fmt.Errorf("can only unpublish approved shows (current status: %s)", show.Status)
		}

		// Update show status to private
		if err := tx.Model(&show).Update("status", catalogm.ShowStatusPrivate).Error; err != nil {
			return fmt.Errorf("failed to unpublish show: %w", err)
		}

		// Reload the show to get updated data
		if err := tx.Preload("Venues").Preload("Artists").First(&show, showID).Error; err != nil {
			return fmt.Errorf("failed to reload show: %w", err)
		}

		response = s.buildShowResponse(&show)
		return nil
	})

	if err != nil {
		return nil, err
	}

	return response, nil
}

// MakePrivateShow changes a pending show's status to private.
// Only the submitter or an admin can make a show private.
func (s *ShowService) MakePrivateShow(showID uint, userID uint, isAdmin bool) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var response *contracts.ShowResponse
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Locked so an overlapping change is judged against the committed status.
		var show catalogm.Show
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&show, showID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrShowNotFound(showID)
			}
			return fmt.Errorf("failed to get show: %w", err)
		}

		if err := refuseStatusChange(&show, userID, isAdmin, apperrors.ErrShowMakePrivateUnauthorized(showID)); err != nil {
			return err
		}

		// Verify the show is pending (can only make private from pending status)
		if show.Status != catalogm.ShowStatusPending {
			return fmt.Errorf("can only make pending shows private (current status: %s)", show.Status)
		}

		// Update show status to private
		if err := tx.Model(&show).Update("status", catalogm.ShowStatusPrivate).Error; err != nil {
			return fmt.Errorf("failed to make show private: %w", err)
		}

		// Reload the show to get updated data
		if err := tx.Preload("Venues").Preload("Artists").First(&show, showID).Error; err != nil {
			return fmt.Errorf("failed to reload show: %w", err)
		}

		response = s.buildShowResponse(&show)
		return nil
	})

	if err != nil {
		return nil, err
	}

	return response, nil
}

// PublishShow changes a private show's status to approved.
// Shows are always approved regardless of venue verification status.
// Unverified venues will display city-only until verified by an admin.
// Only the submitter or an admin can publish a show.
func (s *ShowService) PublishShow(showID uint, userID uint, isAdmin bool) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var response *contracts.ShowResponse
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Locked so an overlapping change is judged against the committed status.
		var show catalogm.Show
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Venues").First(&show, showID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrShowNotFound(showID)
			}
			return fmt.Errorf("failed to get show: %w", err)
		}

		if err := refuseStatusChange(&show, userID, isAdmin, apperrors.ErrShowPublishUnauthorized(showID)); err != nil {
			return err
		}

		// Verify the show is private (can only publish from private status)
		if show.Status != catalogm.ShowStatusPrivate {
			return fmt.Errorf("can only publish private shows (current status: %s)", show.Status)
		}

		// The duplicate rule for a show with no artist leaves private shows out.
		if err := checkGoingPublic(tx, show); err != nil {
			return err
		}

		// Always set status to approved - unverified venues show city-only until verified
		if err := tx.Model(&show).Update("status", catalogm.ShowStatusApproved).Error; err != nil {
			return fmt.Errorf("failed to publish show: %w", err)
		}

		// Reload the show to get updated data
		if err := tx.Preload("Venues").Preload("Artists").First(&show, showID).Error; err != nil {
			return fmt.Errorf("failed to reload show: %w", err)
		}

		response = s.buildShowResponse(&show)
		return nil
	})

	if err != nil {
		return nil, err
	}

	return response, nil
}

// asShowVenueError makes a refused venue a refused show, not a fault. The
// show form answers every refusal with one general text.
func asShowVenueError(err error) error {
	if taken := venueNameTaken(err); taken != nil {
		return apperrors.ErrShowValidationFailed(taken.Message)
	}
	return fmt.Errorf("failed to find or create venue: %w", err)
}

// venueNameTaken returns findSameVenue's refusal, or nil for any other error.
func venueNameTaken(err error) *apperrors.VenueError {
	var venueErr *apperrors.VenueError
	if errors.As(err, &venueErr) && venueErr.Code == apperrors.CodeVenueExists {
		return venueErr
	}
	return nil
}

// associateVenues associates venues with a show, creating new venues if needed.
// Uses VenueService to ensure consistent venue creation logic.
// If isAdmin is true, new venues are automatically verified.
func (s *ShowService) associateVenues(tx *gorm.DB, showID uint, requestVenues []contracts.CreateShowVenue, isAdmin bool) ([]contracts.VenueResponse, error) {
	var venues []contracts.VenueResponse

	// Create venue service for venue operations
	venueService := NewVenueService(s.db)
	listed := make(map[uint]bool, len(requestVenues))

	for _, requestVenue := range requestVenues {
		var venue *catalogm.Venue
		var err error
		isNewVenue := false

		// If ID is provided, try to find existing venue by ID
		if requestVenue.ID != nil {
			var venueModel catalogm.Venue
			err = tx.First(&venueModel, *requestVenue.ID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrShowValidationFailed(fmt.Sprintf("venue with ID %d not found", *requestVenue.ID))
			} else if err != nil {
				return nil, fmt.Errorf("failed to find venue with ID %d: %w", *requestVenue.ID, err)
			}
			venue = &venueModel
		} else {
			// No ID provided, use VenueService to find or create venue (name unique per city).
			// It requires these three fields too, but with an untyped error.
			switch "" {
			case requestVenue.Name:
				return nil, apperrors.ErrShowValidationFailed("venue name is required")
			case requestVenue.City:
				return nil, apperrors.ErrShowValidationFailed("venue city is required")
			case requestVenue.State:
				return nil, apperrors.ErrShowValidationFailed("venue state is required")
			}
			var addressPtr *string
			if requestVenue.Address != "" {
				addressPtr = &requestVenue.Address
			}

			venue, isNewVenue, err = venueService.FindOrCreateVenue(
				requestVenue.Name,
				requestVenue.City,
				requestVenue.State,
				addressPtr,
				nil,     // zipcode
				tx,      // use transaction
				isAdmin, // pass admin status for venue verification
			)
			if err != nil {
				return nil, asShowVenueError(err)
			}
		}

		if listed[venue.ID] {
			return nil, apperrors.ErrShowValidationFailed(fmt.Sprintf("venue '%s' is listed more than once", venue.Name))
		}
		listed[venue.ID] = true

		// Create show-venue association
		showVenue := catalogm.ShowVenue{
			ShowID:  showID,
			VenueID: venue.ID,
		}
		if err := tx.Create(&showVenue).Error; err != nil {
			return nil, fmt.Errorf("failed to create show-venue association: %w", err)
		}

		venueSlug := ""
		if venue.Slug != nil {
			venueSlug = *venue.Slug
		}

		venues = append(venues, contracts.VenueResponse{
			ID:         venue.ID,
			Slug:       venueSlug,
			Name:       venue.Name,
			Address:    venue.PublicAddress(),
			City:       venue.City,
			State:      venue.State,
			Timezone:   venue.Timezone,
			Capacity:   venue.Capacity,
			AgePolicy:  venue.AgePolicy,
			Verified:   venue.Verified,
			IsNewVenue: &isNewVenue,
		})
	}

	return venues, nil
}

// curatedSetType returns the caller's explicitly curated set_type, or "" when
// the caller did not curate this act's slot. Whitespace-only counts as absent.
// The value is returned verbatim, NOT coerced: validateShowArtistSetTypes is
// the single place that decides whether a stated role is acceptable, so this
// helper cannot quietly turn a rejected value into an accepted one.
func curatedSetType(a contracts.CreateShowArtist) string {
	value := derefString(a.SetType)
	if strings.TrimSpace(value) == "" {
		return ""
	}
	// Deliberately NOT trimmed. Only emptiness is forgiving; the value itself
	// is judged exactly as sent, so an in-process caller gets the same verdict
	// on " headliner " that the OpenAPI enum gives an HTTP caller. Trimming
	// here would make the service quietly laxer than its published contract.
	return value
}

// validateShowArtistSetTypes rejects any entry whose curated set_type is
// outside the vocabulary.
//
// Boundary validation: callers run it once, before opening the write
// transaction, so a malformed bill fails whole rather than writing some rows
// and rolling back. Everything downstream may then trust the value.
func validateShowArtistSetTypes(artists []contracts.CreateShowArtist) error {
	for i, a := range artists {
		value := curatedSetType(a)
		if value == "" || contracts.IsValidSetType(value) {
			continue
		}
		return apperrors.ErrShowValidationFailed(fmt.Sprintf(
			"artists[%d].set_type %q is not a valid set type (allowed: %s)",
			i, value, contracts.SetTypeVocabularyCSV(),
		))
	}
	return nil
}

// resolveArtistRole decides the (set_type, is_headliner) pair written for one
// act, in strict precedence order:
//
//  1. A curated set_type wins outright; is_headliner is derived from it.
//  2. Otherwise the legacy is_headliner flag decides headliner vs default.
//  3. Otherwise, with NO signal at all, position 0 is taken as the headliner.
//
// Everything that is not the headliner resolves to SetTypeDefault. It
// deliberately does NOT invent a support role from list order: before PSY-1673
// this function stamped "opener" on every non-headliner, which made the column
// unreadable -- an "(opener)" annotation would have fired on essentially every
// support act on the site regardless of what slot they actually played.
//
// An out-of-vocabulary set_type is treated as absent rather than written
// through; validateShowArtistSetTypes is the enforcement point and runs first.
//
// Rule 3 is a fallback for an act nobody placed, and callers are responsible for
// not letting it fire alongside a headliner somebody DID name: see
// suppressPositionInferenceWhenHeadlinerNamed, which disarms it for the create
// and update paths so one bill cannot end up with an UNSTATED second headliner
// row. Two acts that each state 'headliner' still resolve to two headliner rows;
// nothing here validates headliner count.
func resolveArtistRole(a contracts.CreateShowArtist, position int) (setType string, isHeadliner bool) {
	if value := curatedSetType(a); contracts.IsValidSetType(value) {
		return value, value == contracts.SetTypeHeadliner
	}
	if a.IsHeadliner != nil {
		if *a.IsHeadliner {
			return contracts.SetTypeHeadliner, true
		}
		return contracts.SetTypeDefault, false
	}
	if position == 0 {
		return contracts.SetTypeHeadliner, true
	}
	return contracts.SetTypeDefault, false
}

// statesBillRole reports whether this act carries a signal resolveArtistRole
// will actually act on -- that is, whether its rule 1 or rule 2 applies, leaving
// the act out of reach of the rule 3 position fallback.
//
// The set_type test is IsValidSetType, not merely non-empty, so that an absent,
// whitespace-only, or out-of-vocabulary value all read as silence here exactly
// as they do in resolveArtistRole. On the update path validateShowArtistSetTypes
// has already rejected the out-of-vocabulary case, but agreeing with resolution
// rather than relying on that ordering keeps this predicate correct on its own:
// a bill like [{Earth, set_type:"garbage"}, {Boris, headliner}] would otherwise
// count Earth as "stated", skip it, and let rule 3 promote it to a second
// headliner -- the very defect this file is closing.
func statesBillRole(a contracts.CreateShowArtist) bool {
	return contracts.IsValidSetType(curatedSetType(a)) || a.IsHeadliner != nil
}

// anyPositionPastFirst is a bill position that rule 3 never fires on, so asking
// resolveArtistRole about an act AT this position answers "what did this act's
// own signal say", with the positional fallback held out.
const anyPositionPastFirst = 1

// claimsHeadlineSlot reports whether this act's OWN stated signal puts it in the
// headline slot. Deliberately DERIVED from resolveArtistRole rather than
// restating its precedence (curated set_type outranks the legacy flag): the
// trigger has to agree with the function that actually writes the row, and a
// second hand-maintained copy of that ladder is how the two would drift apart
// the next time a rule is added.
//
// An act that states nothing resolves to (performer, false) at this position, so
// it correctly makes no claim -- which is exactly what rule 3 is a fallback for.
func claimsHeadlineSlot(a contracts.CreateShowArtist) bool {
	_, isHeadliner := resolveArtistRole(a, anyPositionPastFirst)
	return isHeadliner
}

// suppressPositionInferenceWhenHeadlinerNamed returns the bill to write, with
// resolveArtistRole's position-0 fallback disarmed on the acts the caller left
// silent -- but ONLY when some OTHER act on that same bill names itself the
// headliner. A bill on which nobody claims the headline slot is returned
// untouched, so rule 3 still reads position 0 as the headliner.
//
// This is the one inference rule the show CREATE and UPDATE paths share, in one
// sentence: bill position is read as a role only while no act on that bill has
// named a headliner. CreateShow applies it to the request it then writes;
// UpdateShowWithRelations applies it ahead of replaceShowArtists. It decides what
// an act STORES and nothing else: the duplicate guard reads each act's own signal
// plus bill index, so it answers the same whether this has run or not.
//
// The defect it closes: a caller that leaves one act silent beside a curated one,
// {"artists":[{"name":"Earth"},{"name":"Boris","set_type":"headliner"}]},
// otherwise gets TWO rows with set_type='headliner'. Readers that resolve THE one
// headliner of a show break that tie on lowest position, so the act nobody
// designated wins it and the curated one is discarded. headline_slot.go is the
// map of which readers resolve a headliner which way; deliberately not
// re-inventoried here, because a copy of that list rots without anything in CI
// noticing.
//
// An UNSTATED second headliner can only arise when one act claims the slot and a
// silent act is inferred into it, so this trigger closes that exactly. It does
// NOT make two headliner rows unreachable: a caller that states 'headliner' on
// two acts still gets two rows. That bill is the caller's own statement rather
// than an inference, nothing here validates headliner COUNT, and headlineSlotSQL
// reads a curated bill's headline slot as every row curated 'headliner'. Do not
// read this helper as a one-headliner-per-show guarantee.
//
// Both spellings of the claim count, set_type='headliner' and the legacy
// is_headliner=true flag, because the flag produces the identical corruption and
// reading it as silence would leave half the defect live.
//
// NARROWER than community.suppressPositionInference, whose caller arms it as soon
// as any act states a set_type. That wider arming also rewrites a bill that is
// described but names no headliner -- [{Earth}, {Boris, set_type:"opener"}] --
// storing the silent top act as 'performer'. headlineSlotSQL reads such a bill as
// curated with no headline slot and classifies the genuine top act as a SUPPORT
// slot, eligible for Openers to Watch. Under this trigger that bill keeps its top
// act in the headline slot instead. A position-0 act still reaches 'performer'
// two ways: its own caller says so (is_headliner:false or set_type:'performer'),
// or this function pins it because another act named the headliner.
//
// So the two endpoints answer that one bill differently, and that disagreement
// is OPEN rather than settled: PSY-1705 holds that a stated bill is a complete
// statement, PSY-1704 that the resulting headliner-less bill is a write-path
// defect. Settling it needs a decision about what a described bill naming no
// headliner MEANS, taken across every write path at once.
//
// Non-mutating: the input is returned as-is when there is nothing to suppress,
// which also preserves a nil slice (nil means "leave the associations untouched"
// to replaceShowArtists, and an allocated empty slice would wipe the bill).
func suppressPositionInferenceWhenHeadlinerNamed(artists []contracts.CreateShowArtist) []contracts.CreateShowArtist {
	headlinerNamed, anySilent := false, false
	for _, a := range artists {
		if !statesBillRole(a) {
			anySilent = true
			continue
		}
		if claimsHeadlineSlot(a) {
			headlinerNamed = true
		}
	}
	if !headlinerNamed || !anySilent {
		return artists
	}
	return suppressPositionInference(artists)
}

// suppressPositionInference pins every act that stated no role as not the
// headliner. A bill that a text-only name opens needs it too (billUnderTextActs).
func suppressPositionInference(artists []contracts.CreateShowArtist) []contracts.CreateShowArtist {
	suppressed := make([]contracts.CreateShowArtist, len(artists))
	copy(suppressed, artists)
	for i := range suppressed {
		// Acts that stated their own role are never rewritten -- pinning the
		// flag on one that curated set_type='headliner' would erase the very
		// claim that triggered this pass.
		if statesBillRole(suppressed[i]) {
			continue
		}
		noPositionInference := false
		suppressed[i].IsHeadliner = &noPositionInference
	}
	return suppressed
}

// associateArtists associates artists with a show, creating new artists if needed.
// The result is never nil, so an empty bill serializes as [].
func (s *ShowService) associateArtists(tx *gorm.DB, showID uint, requestArtists []contracts.CreateShowArtist) ([]contracts.ArtistResponse, error) {
	artists := make([]contracts.ArtistResponse, 0, len(requestArtists))

	billed := make(map[uint]bool, len(requestArtists))
	for position, requestArtist := range requestArtists {
		var artist catalogm.Artist
		var err error
		isNewArtist := false

		// If ID is provided, try to find existing artist by ID
		if requestArtist.ID != nil {
			err = tx.First(&artist, *requestArtist.ID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrShowValidationFailed(fmt.Sprintf("artist with ID %d not found", *requestArtist.ID))
			} else if err != nil {
				return nil, fmt.Errorf("failed to find artist with ID %d: %w", *requestArtist.ID, err)
			}
		} else {
			// No ID provided, use name to find or create artist
			if strings.TrimSpace(requestArtist.Name) == "" {
				return nil, apperrors.ErrShowValidationFailed("either ID or Name must be provided for artist")
			}

			// PSY-1118: validate + normalize the Instagram handle BEFORE the funnel
			// (apply can't return an error) so it can't reach social.instagram
			// un-anchored — canonical https://instagram.com/<handle>, URL-shaped
			// input rejected. Applied only when a NEW artist is created.
			var igNormalized *string
			if requestArtist.InstagramHandle != nil && *requestArtist.InstagramHandle != "" {
				normalized, nerr := utils.NormalizeInstagramHandle(*requestArtist.InstagramHandle)
				if nerr != nil {
					return nil, apperrors.ErrShowValidationFailed(fmt.Sprintf("artist %s: %v", requestArtist.Name, nerr))
				}
				if normalized != "" {
					igNormalized = &normalized
				}
			}
			// Single artist write path (PSY-1254): dedup + unique slug + insert.
			found, created, ferr := FindOrCreateBillArtistTx(tx, requestArtist.Name, func(a *catalogm.Artist) {
				a.Social.Instagram = igNormalized
			})
			if ferr != nil {
				return nil, ferr
			}
			artist = *found
			isNewArtist = created
		}

		if billed[artist.ID] {
			return nil, apperrors.ErrShowValidationFailed(fmt.Sprintf("artist '%s' is billed more than once", artist.Name))
		}
		billed[artist.ID] = true

		// Determine set type and IsHeadliner flag
		setType, isHeadliner := resolveArtistRole(requestArtist, position)

		// Create show-artist association with position
		showArtist := catalogm.ShowArtist{
			ShowID:   showID,
			ArtistID: artist.ID,
			Position: position,
			SetType:  setType,
		}
		// Driver errors, so CreateShow can tell the show dedup key, which a trigger
		// on this table maintains, from the table's own primary key.
		if err := shared.WithDriverErrors(tx).Create(&showArtist).Error; err != nil {
			return nil, fmt.Errorf("failed to create show-artist association: %w", err)
		}

		// Convert artist socials to response format
		socials := contracts.ShowArtistSocials{
			Instagram:  artist.Social.Instagram,
			Facebook:   artist.Social.Facebook,
			Twitter:    artist.Social.Twitter,
			YouTube:    artist.Social.YouTube,
			Spotify:    artist.Social.Spotify,
			SoundCloud: artist.Social.SoundCloud,
			Bandcamp:   artist.Social.Bandcamp,
			Website:    artist.Social.Website,
		}

		artistSlug := ""
		if artist.Slug != nil {
			artistSlug = *artist.Slug
		}
		artists = append(artists, contracts.ArtistResponse{
			ID:               artist.ID,
			Slug:             artistSlug,
			Name:             artist.Name,
			State:            artist.State,
			City:             artist.City,
			Country:          artist.Country,
			IsHeadliner:      &isHeadliner,
			SetType:          setType,
			Position:         position,
			IsNewArtist:      &isNewArtist,
			BandcampEmbedURL: artist.BandcampEmbedURL,
			Socials:          socials,
		})
	}

	return artists, nil
}

// fetchLabelsForArtists batch-loads the labels for a set of artists, keyed by
// artist ID and ordered by label name ASC to match GetLabelsForArtist. Two
// queries regardless of how many artists are asked for. Artists with no labels
// are absent from the returned map, so callers decide what absence means on
// their wire format.
//
// Returns an error rather than an empty map when a query fails, so callers can
// tell "this artist has no labels" apart from "the lookup broke" and avoid
// publishing the second as the first.
//
// A free function, not a ShowService method: nothing here is show-shaped.
//
// Uses the junction model plus an ID lookup rather than a GORM many2many
// preload: Artist declares no Labels association (it lives on Label), and the
// manual pair keeps the query count fixed and inspectable.
//
// Deliberately does NOT filter labels.status: an inactive or defunct label is
// still a true fact about who put the band's records out, and GetLabelsForArtist
// does not filter either, so the show bill and the artist page agree. Status is
// descriptive metadata here, not a visibility gate.
func fetchLabelsForArtists(db *gorm.DB, artistIDs []uint) (map[uint][]contracts.ShowArtistLabel, error) {
	if len(artistIDs) == 0 {
		return nil, nil
	}

	var artistLabels []catalogm.ArtistLabel
	if err := db.Where("artist_id IN ?", artistIDs).Find(&artistLabels).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch artist_labels: %w", err)
	}
	if len(artistLabels) == 0 {
		return nil, nil
	}

	labelIDs := make([]uint, 0, len(artistLabels))
	seen := make(map[uint]struct{}, len(artistLabels))
	for _, al := range artistLabels {
		if _, dup := seen[al.LabelID]; dup {
			continue
		}
		seen[al.LabelID] = struct{}{}
		labelIDs = append(labelIDs, al.LabelID)
	}

	var labels []catalogm.Label
	if err := db.Where("id IN ?", labelIDs).Order("name ASC, id ASC").Find(&labels).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch labels: %w", err)
	}

	// Keep the name-ASC ordering by walking the sorted label list on the outside
	// and fanning each label out to the artists joined to it.
	artistsByLabel := make(map[uint][]uint, len(labelIDs))
	for _, al := range artistLabels {
		artistsByLabel[al.LabelID] = append(artistsByLabel[al.LabelID], al.ArtistID)
	}

	byArtist := make(map[uint][]contracts.ShowArtistLabel, len(artistIDs))
	for _, label := range labels {
		slug := ""
		if label.Slug != nil {
			slug = *label.Slug
		}
		entry := contracts.ShowArtistLabel{ID: label.ID, Name: label.Name, Slug: slug}
		for _, artistID := range artistsByLabel[label.ID] {
			byArtist[artistID] = append(byArtist[artistID], entry)
		}
	}

	return byArtist, nil
}

// attachBillLabels fills in Labels on an already-built show response, in two
// queries for the whole bill.
//
// Deliberately NOT folded into the show-response builders: this resolves labels
// for ONE bill, so wiring it into the list path would put it back on a per-row
// footing (GetUpcomingShows serves up to 200 shows per request) for a field only
// the show-detail bill renders. Batching it the way fetchBillsForShows batches
// the bill itself would be the price of admission, and nothing on a list card
// reads it. Only the detail reads call this; everyone else leaves Labels nil, so
// omitempty drops the key rather than claiming the bill is unsigned.
//
// The cost this does NOT dodge: the non-bill callers that resolve a show
// through GetShow (the per-show .ics feed, the update/delete ownership
// pre-checks, the admin batch-approve notification loop) each pay the two
// queries for a field they never read. Bounded at two queries per single-show
// request, versus the 400 per request that folding this into buildShowResponse
// would have cost the list path, so it is left alone.
func (s *ShowService) attachBillLabels(resp *contracts.ShowResponse) {
	if resp == nil || len(resp.Artists) == 0 {
		return
	}

	artistIDs := make([]uint, len(resp.Artists))
	for i, artist := range resp.Artists {
		artistIDs[i] = artist.ID
	}

	labelsByArtist, err := fetchLabelsForArtists(s.db, artistIDs)
	if err != nil {
		// Leave Labels nil so the key is omitted. Degrading to [] would tell the
		// client every artist on the bill is unsigned, which is a lie the page
		// would render as fact; an absent key just means "not looked up".
		log.Printf("WARN attachBillLabels: show_id=%d: %v", resp.ID, err)
		return
	}

	for i := range resp.Artists {
		// Every artist gets a non-nil slice: this response HAS looked labels up,
		// so an unsigned artist must read as [] rather than as "not fetched".
		labels := labelsByArtist[resp.Artists[i].ID]
		if labels == nil {
			labels = []contracts.ShowArtistLabel{}
		}
		resp.Artists[i].Labels = &labels
	}
}

// attachSceneLink fills in Scene from the show's first venue, the venue
// buildShowResponse lists first and the show page's venue module renders.
// A detail-read decoration on the same terms as attachBillLabels: GetShow's
// non-page callers pay its queries too.
func (s *ShowService) attachSceneLink(resp *contracts.ShowResponse, show *catalogm.Show) {
	if resp == nil || len(show.Venues) == 0 {
		return
	}
	resp.Scene = venueSceneLink(s.db, s.geocoder, "show", show.ID, &show.Venues[0])
}

// attachSubmitterAttribution fills in SubmittedByName / SubmittedByUsername on
// an already-built show response, in one query.
//
// Sits beside attachBillLabels for the same reason and on the same terms: it is
// a DETAIL-read decoration, called only by GetShow and GetShowBySlug. Folding it
// into the response builders would put a per-row query back on the list paths
// (GetUpcomingShows serves up to 200 shows per request) for a field only the
// show page's provenance byline reads (PSY-1680: buildShowResponse is a hot
// loop). List payloads keep exactly the shape they had.
//
// It inherits attachBillLabels' one unpaid cost without widening it: the
// non-page callers of GetShow (the .ics feed, the update/delete ownership
// pre-checks, the admin batch-approve loop) each pay one more query for a field
// they never read. Same trade that function already makes, for the same reason.
//
// The resolution chain is shared.ResolveUserName / ResolveUserUsername, the
// canonical pair (PSY-612 / PSY-598), narrowed by the public attribution rule
// in shared.ResolvePublicContributorCredit.
//
// The "updated by" half of the same byline now runs the same helper: PSY-1940
// deleted the revisions endpoint's local copy of the chain, which predated
// display_name and so started at username and could make one line read
// "added by Matt T · updated by mtrifilo". If a mismatch ever reappears, fix it
// by pointing both halves at the shared helper — never by copying a chain.
//
// Absences that drop the credit before the privacy gates even run:
//   - No submitter to resolve. A scraped listing never had one, and a
//     hard-deleted account no longer does: shows.submitted_by is `REFERENCES
//     users(id) ON DELETE SET NULL` (migration 000005), so dropping an account
//     nulls the column rather than leaving a dangling id.
//   - The lookup failed. Degrading to omission rather than to "Anonymous" keeps
//     the byline honest — it renders "added Jul 12" and claims nothing about who.
//
// Because of that FK, the not-found branch below is DEFENSIVE, not a live path:
// it covers a future migration that weakens the constraint, not today's data.
// The query-error case it shares is the one that actually happens.
//
// PRIVACY. This byline is a public contribution-attribution surface, so it
// resolves through shared.ResolvePublicContributorCredit — the one definition
// of the fail-closed attribution rule (owner decision 2026-08-29). The three
// gates, and why each drops the credit rather than substituting a placeholder,
// are argued there; do not re-spell them here. The revision byline beside this
// one on the show page runs the same helper (PSY-1940), which is what keeps the
// two halves of "added by … · updated by …" from disagreeing about a person.
//
// Deliberately NOT viewer-dependent (v1): the same public rule applies to
// everyone, submitter included. Threading viewer identity into the detail reads
// is a real API change, and the leaderboard's own gate is likewise viewerless.
// The revisions endpoints DO have viewer plumbing and so grant admins the
// unmasked byline; this one has none to grant.
//
// The Select deliberately does NOT load `email`, departing from the
// load-every-chain-column rule on shared.ResolveUserName. That rule exists so a
// missing column cannot silently disable a tier; here disabling the email tier
// is the POINT, and not loading the column means an email cannot reach a
// response even if the helper's name gate were later removed. Structural, not
// incidental — keep it that way. Every OTHER chain column must stay listed, and
// so must privacy_settings and profile_visibility: a missing privacy column
// unmarshals as the DEFAULTS, which have contributions VISIBLE. is_active and
// deleted_at must stay too: without them every submitter reads as closed and no
// show has a byline.
//
// Nothing here decides WHO may see the byline; the route does. A show the
// caller may not see is 404'd before the response is serialized
// (GetShowHandler's non-approved gate, PSY-1715), so this only ever decorates a
// show already cleared for that viewer.
func (s *ShowService) attachSubmitterAttribution(resp *contracts.ShowResponse) {
	if resp == nil || resp.SubmittedBy == nil {
		return
	}

	var user authm.User
	if err := s.db.Select("id, username, display_name, first_name, last_name, privacy_settings, profile_visibility, is_active, deleted_at").
		First(&user, *resp.SubmittedBy).Error; err != nil {
		// Logged, never fatal: a byline is not worth failing a page read over.
		// Both arms are genuinely unexpected here — a query error, or the
		// ErrRecordNotFound the FK above is supposed to make impossible — so
		// this is a WARN rather than routine noise.
		log.Printf("WARN attachSubmitterAttribution: show_id=%d user_id=%d: %v",
			resp.ID, *resp.SubmittedBy, err)
		return
	}

	credit := shared.ResolvePublicContributorCredit(&user)
	if !credit.Renderable() {
		return
	}
	resp.SubmittedByName = &credit.Name
	resp.SubmittedByUsername = credit.Username
}

// fetchBillsForShows resolves the ordered bill of every show in showIDs, keyed
// by show id, in two queries for the WHOLE set.
//
// Two queries regardless of set size is the whole point. Resolving a bill costs
// one read of show_artists plus one read of artists, and doing that per row cost
// the list endpoints 2N round trips — ~100 for a default 50-row GET /shows page,
// and up to 400 for the 200-show /shows/upcoming window (PSY-1830). Callers
// holding a single show pay exactly the two queries they always did.
//
// Degrades rather than fails, the way the per-show version did: a query error
// logs and yields no bills, so a page still renders instead of 500ing. Absent
// key means "no artists billed"; assembleShowResponse turns that into [] so the
// JSON never claims null.
//
// Batching widens what that degradation covers, and the widening is deliberate:
// a failed read now blanks every lineup on the page where before it blanked one
// row, and an empty-lineup page served as 200 is cacheable downstream. The
// alternative — failing the list outright — trades a transient blip for a dead
// /shows, which is the worse of the two. Both queries are unfiltered reads of
// the page's own ids, so in practice they fail together and for reasons (pool
// exhaustion, timeout) that would have taken every per-show read down anyway.
func (s *ShowService) fetchBillsForShows(showIDs []uint) map[uint][]contracts.ArtistResponse {
	bills := make(map[uint][]contracts.ArtistResponse, len(showIDs))
	if len(showIDs) == 0 {
		return bills
	}

	// show_id leads the ORDER BY so one result set partitions cleanly into
	// per-show bills. position ASC is the contract the bill renders in; artist_id
	// closes the tie that (show_id, position) leaves open, since only
	// (show_id, artist_id) is unique — the per-show query this replaces left tied
	// positions in whatever order the plan produced.
	var showArtists []catalogm.ShowArtist
	if err := s.db.Where("show_id IN ?", showIDs).
		Order("show_id ASC, position ASC, artist_id ASC").
		Find(&showArtists).Error; err != nil {
		log.Printf("WARN fetchBillsForShows: failed to fetch show_artists for show_ids=%v: %v", showIDs, err)
		return bills
	}
	if len(showArtists) == 0 {
		return bills
	}

	// Deduped: one artist plays many shows on the same page, and the IN list is
	// what bounds this query's size.
	artistIDs := make([]uint, 0, len(showArtists))
	seen := make(map[uint]struct{}, len(showArtists))
	for _, sa := range showArtists {
		if _, dup := seen[sa.ArtistID]; dup {
			continue
		}
		seen[sa.ArtistID] = struct{}{}
		artistIDs = append(artistIDs, sa.ArtistID)
	}

	var allArtists []catalogm.Artist
	if err := s.db.Where("id IN ?", artistIDs).Find(&allArtists).Error; err != nil {
		log.Printf("WARN fetchBillsForShows: failed to batch-fetch artists for show_ids=%v: %v", showIDs, err)
		return bills
	}

	artistByID := make(map[uint]*catalogm.Artist, len(allArtists))
	for i := range allArtists {
		artistByID[allArtists[i].ID] = &allArtists[i]
	}

	for _, sa := range showArtists {
		artist, ok := artistByID[sa.ArtistID]
		if !ok {
			continue
		}

		socials := contracts.ShowArtistSocials{
			Instagram:  artist.Social.Instagram,
			Facebook:   artist.Social.Facebook,
			Twitter:    artist.Social.Twitter,
			YouTube:    artist.Social.YouTube,
			Spotify:    artist.Social.Spotify,
			SoundCloud: artist.Social.SoundCloud,
			Bandcamp:   artist.Social.Bandcamp,
			Website:    artist.Social.Website,
		}

		isHeadliner := sa.SetType == "headliner"
		isNewArtist := false

		artistSlug := ""
		if artist.Slug != nil {
			artistSlug = *artist.Slug
		}
		bills[sa.ShowID] = append(bills[sa.ShowID], contracts.ArtistResponse{
			ID:               artist.ID,
			Slug:             artistSlug,
			Name:             artist.Name,
			State:            artist.State,
			City:             artist.City,
			Country:          artist.Country,
			IsHeadliner:      &isHeadliner,
			SetType:          sa.SetType,
			Position:         sa.Position,
			IsNewArtist:      &isNewArtist,
			BandcampEmbedURL: artist.BandcampEmbedURL,
			Socials:          socials,
		})
	}

	return bills
}

// buildShowResponse converts one Show model to contracts.ShowResponse, resolving
// its bill in two queries. Callers holding a whole page must use
// buildShowResponses instead, or they pay those two queries per row.
func (s *ShowService) buildShowResponse(show *catalogm.Show) *contracts.ShowResponse {
	bills := s.fetchBillsForShows([]uint{show.ID})
	publicIDs := shared.BatchPublicUserIDs(s.db, []uint{shared.UserIDOrZero(show.SubmittedBy)})
	textActs := s.textActsForShows([]uint{show.ID})
	return assembleShowResponse(show, bills[show.ID], textActs[show.ID], publicIDs)
}

// buildShowResponses converts a page of Show models to responses, resolving the
// bills for the entire page in two queries rather than two per row (PSY-1830).
//
// Every list endpoint on ShowService funnels through here, and both entry points
// end in assembleShowResponse, so there stays exactly ONE rule for what a
// ShowResponse looks like — batching changed where the bill comes from, never
// how the response is shaped.
//
// Treat an assembled bill as read-only. Distinct shows never share one, since
// they read distinct map keys, but a caller that passed the same show twice
// would hand both copies the same backing array — where the per-show version
// built each a private slice. Nothing mutates a bill after assembly today:
// attachBillLabels is the only writer into resp.Artists and only the two
// single-show detail reads call it. Batching labels onto a list would have to
// reckon with this.
func (s *ShowService) buildShowResponses(shows []catalogm.Show) []*contracts.ShowResponse {
	showIDs := make([]uint, len(shows))
	submitterIDs := make([]uint, len(shows))
	for i := range shows {
		showIDs[i] = shows[i].ID
		submitterIDs[i] = shared.UserIDOrZero(shows[i].SubmittedBy)
	}
	bills := s.fetchBillsForShows(showIDs)
	textActs := s.textActsForShows(showIDs)
	publicIDs := shared.BatchPublicUserIDs(s.db, submitterIDs)

	responses := make([]*contracts.ShowResponse, len(shows))
	for i := range shows {
		responses[i] = assembleShowResponse(&shows[i], bills[shows[i].ID], textActs[shows[i].ID], publicIDs)
	}
	return responses
}

// assembleShowResponse builds the response for one show from data already in
// hand. No queries: the bill arrives pre-resolved from fetchBillsForShows, which
// is what lets the list paths batch. This is the single definition of the
// ShowResponse shape: every producer on ShowService ends here. publicIDs is
// shared.BatchPublicUserIDs over the submitters.
func assembleShowResponse(show *catalogm.Show, artists []contracts.ArtistResponse, textActs []catalogm.ShowTextAct, publicIDs map[uint]*uint) *contracts.ShowResponse {
	// A show with no billed artists must serialize as [], not null: the field
	// carries no omitempty, so a nil slice would tell the client the bill is
	// unknown rather than empty.
	if artists == nil {
		artists = []contracts.ArtistResponse{}
	}

	// Build venue responses
	venues := make([]contracts.VenueResponse, len(show.Venues))
	for i, venue := range show.Venues {
		venueSlug := ""
		if venue.Slug != nil {
			venueSlug = *venue.Slug
		}
		venues[i] = contracts.VenueResponse{
			ID:       venue.ID,
			Slug:     venueSlug,
			Name:     venue.Name,
			Address:  venue.PublicAddress(),
			City:     venue.City,
			State:    venue.State,
			Timezone: venue.Timezone,
			// Carried so a show consumer does not need a second fetch of the
			// venue endpoint for two scalars. Neither is sensitive, so unlike
			// Address they are served for unverified venues too. See the
			// VenueResponse contract for the house-default vs per-event
			// distinction that governs AgePolicy.
			Capacity:  venue.Capacity,
			AgePolicy: venue.AgePolicy,
			Verified:  venue.Verified,
		}
	}

	showSlug := ""
	if show.Slug != nil {
		showSlug = *show.Slug
	}
	return &contracts.ShowResponse{
		ID:                show.ID,
		Slug:              showSlug,
		Title:             show.Title,
		EventDate:         show.EventDate,
		DoorsAt:           show.DoorsAt,
		MusicAt:           show.MusicAt,
		City:              show.City,
		State:             show.State,
		Price:             show.Price,
		DoorPrice:         show.DoorPrice,
		AgeRequirement:    show.AgeRequirement,
		Description:       show.Description,
		TicketURL:         show.TicketURL,
		ShowTicketLink:    show.ShowsTicketLink(),
		ImageURL:          show.ImageURL,
		Status:            string(show.Status),
		SubmittedBy:       publicIDs[shared.UserIDOrZero(show.SubmittedBy)],
		RejectionReason:   show.RejectionReason,
		RejectionCategory: show.RejectionCategory,
		Venues:            venues,
		Artists:           artists,
		TextActs:          shared.ShowTextActResponses(textActs, len(artists)),
		NightKind:         show.NightKind,
		IsPartyNight:      show.IsPartyNight,
		CreatedAt:         show.CreatedAt,
		UpdatedAt:         show.UpdatedAt,
		IsSoldOut:         show.IsSoldOut,
		IsCancelled:       show.IsCancelled,
		Source:            string(show.Source),
		SourceVenue:       show.SourceVenue,
		ScrapedAt:         show.ScrapedAt,
		DuplicateOfShowID: show.DuplicateOfShowID,
	}
}

// ============================================================================
// Show Export/Import Feature
// ============================================================================

// contracts.ExportShowData represents the show data in the markdown frontmatter

// ExportShowToMarkdown exports a show to markdown format
// Returns the markdown content, suggested filename, and error
func (s *ShowService) ExportShowToMarkdown(showID uint) ([]byte, string, error) {
	if s.db == nil {
		return nil, "", fmt.Errorf("database not initialized")
	}

	// Fetch show with preloaded venues and artists
	var show catalogm.Show
	err := s.db.Preload("Venues").Preload("Artists").First(&show, showID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", apperrors.ErrShowNotFound(showID)
		}
		return nil, "", fmt.Errorf("failed to get show: %w", err)
	}

	// Get ordered show artists from junction table
	var showArtists []catalogm.ShowArtist
	s.db.Where("show_id = ?", show.ID).Order("position ASC").Find(&showArtists)

	// Build frontmatter data
	frontmatter := contracts.ExportFrontmatter{
		Version:    "1.0",
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Show: contracts.ExportShowData{
			Title:     show.Title,
			EventDate: show.EventDate.UTC().Format(time.RFC3339),
			Status:    string(show.Status),
		},
	}

	// Add optional show fields
	if show.City != nil {
		frontmatter.Show.City = *show.City
	}
	if show.State != nil {
		frontmatter.Show.State = *show.State
	}
	if show.Price != nil {
		frontmatter.Show.Price = show.Price
	}
	if show.DoorPrice != nil {
		frontmatter.Show.DoorPrice = show.DoorPrice
	}
	if show.AgeRequirement != nil && *show.AgeRequirement != "" {
		frontmatter.Show.AgeRequirement = *show.AgeRequirement
	}
	if show.NightKind != nil {
		frontmatter.Show.NightKind = *show.NightKind
	}
	frontmatter.Show.IsPartyNight = show.IsPartyNight

	// Build venues
	for _, venue := range show.Venues {
		venueData := contracts.ExportVenueData{
			Name:  venue.Name,
			City:  venue.City,
			State: venue.State,
		}
		if venue.Address != nil {
			venueData.Address = *venue.Address
		}
		if venue.Zipcode != nil {
			venueData.Zipcode = *venue.Zipcode
		}
		// Add social links
		if venue.Social.Instagram != nil {
			venueData.Social.Instagram = *venue.Social.Instagram
		}
		if venue.Social.Facebook != nil {
			venueData.Social.Facebook = *venue.Social.Facebook
		}
		if venue.Social.Twitter != nil {
			venueData.Social.Twitter = *venue.Social.Twitter
		}
		if venue.Social.YouTube != nil {
			venueData.Social.YouTube = *venue.Social.YouTube
		}
		if venue.Social.Spotify != nil {
			venueData.Social.Spotify = *venue.Social.Spotify
		}
		if venue.Social.SoundCloud != nil {
			venueData.Social.SoundCloud = *venue.Social.SoundCloud
		}
		if venue.Social.Bandcamp != nil {
			venueData.Social.Bandcamp = *venue.Social.Bandcamp
		}
		if venue.Social.Website != nil {
			venueData.Social.Website = *venue.Social.Website
		}
		frontmatter.Venues = append(frontmatter.Venues, venueData)
	}

	// Batch-fetch all artists
	artistIDs := make([]uint, len(showArtists))
	for i, sa := range showArtists {
		artistIDs[i] = sa.ArtistID
	}
	var allArtists []catalogm.Artist
	s.db.Where("id IN ?", artistIDs).Find(&allArtists)
	artistMap := make(map[uint]*catalogm.Artist, len(allArtists))
	for i := range allArtists {
		artistMap[allArtists[i].ID] = &allArtists[i]
	}

	// Build artists in order
	for _, sa := range showArtists {
		artist, ok := artistMap[sa.ArtistID]
		if !ok {
			continue
		}

		artistData := contracts.ExportArtistData{
			Name:     artist.Name,
			Position: sa.Position,
			SetType:  sa.SetType,
		}
		if artist.City != nil {
			artistData.City = *artist.City
		}
		if artist.State != nil {
			artistData.State = *artist.State
		}
		// Add social links
		if artist.Social.Instagram != nil {
			artistData.Social.Instagram = *artist.Social.Instagram
		}
		if artist.Social.Facebook != nil {
			artistData.Social.Facebook = *artist.Social.Facebook
		}
		if artist.Social.Twitter != nil {
			artistData.Social.Twitter = *artist.Social.Twitter
		}
		if artist.Social.YouTube != nil {
			artistData.Social.YouTube = *artist.Social.YouTube
		}
		if artist.Social.Spotify != nil {
			artistData.Social.Spotify = *artist.Social.Spotify
		}
		if artist.Social.SoundCloud != nil {
			artistData.Social.SoundCloud = *artist.Social.SoundCloud
		}
		if artist.Social.Bandcamp != nil {
			artistData.Social.Bandcamp = *artist.Social.Bandcamp
		}
		if artist.Social.Website != nil {
			artistData.Social.Website = *artist.Social.Website
		}
		frontmatter.Artists = append(frontmatter.Artists, artistData)
	}

	textActs, err := shared.BatchLoadShowTextActs(s.db, []uint{show.ID})
	if err != nil {
		return nil, "", err
	}
	for _, act := range textActs[show.ID] {
		frontmatter.TextActs = append(frontmatter.TextActs, contracts.ExportTextActData{
			Name:     act.ActName,
			Kind:     shared.DerefOrEmpty(act.ActKind),
			Position: act.StatedPosition(),
		})
	}

	// Marshal frontmatter to YAML
	yamlData, err := yaml.Marshal(frontmatter)
	if err != nil {
		return nil, "", fmt.Errorf("failed to marshal frontmatter: %w", err)
	}

	// Build markdown content
	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(yamlData)
	buf.WriteString("---\n\n")

	// Add description as markdown body
	if show.Description != nil && *show.Description != "" {
		buf.WriteString("## Description\n\n")
		buf.WriteString(*show.Description)
		buf.WriteString("\n")
	}

	// Generate filename
	dateStr := show.EventDate.Format("2006-01-02")
	titleSlug := strings.ReplaceAll(strings.ToLower(show.Title), " ", "-")
	// Remove special characters from slug
	titleSlug = regexp.MustCompile(`[^a-z0-9-]`).ReplaceAllString(titleSlug, "")
	filename := fmt.Sprintf("show-%s-%s.md", dateStr, titleSlug)

	return buf.Bytes(), filename, nil
}

// contracts.ParsedShowImport represents the parsed markdown data for import preview

// ParseShowMarkdown parses a markdown file and returns the parsed data
func (s *ShowService) ParseShowMarkdown(content []byte) (*contracts.ParsedShowImport, error) {
	// Split frontmatter and body
	str := string(content)

	// Check for frontmatter delimiters
	if !strings.HasPrefix(str, "---") {
		return nil, apperrors.ErrShowValidationFailed("invalid markdown: missing frontmatter delimiter")
	}

	// Find the closing delimiter
	parts := strings.SplitN(str[3:], "---", 2)
	if len(parts) < 2 {
		return nil, apperrors.ErrShowValidationFailed("invalid markdown: missing closing frontmatter delimiter")
	}

	frontmatterYAML := strings.TrimSpace(parts[0])
	body := strings.TrimSpace(parts[1])

	// Parse frontmatter
	var frontmatter contracts.ExportFrontmatter
	if err := yaml.Unmarshal([]byte(frontmatterYAML), &frontmatter); err != nil {
		return nil, apperrors.ErrShowValidationFailed(fmt.Sprintf("failed to parse frontmatter: %v", err))
	}

	// Extract description from body (look for ## Description section)
	description := ""
	if body != "" {
		scanner := bufio.NewScanner(strings.NewReader(body))
		inDescription := false
		var descLines []string

		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "## Description") {
				inDescription = true
				continue
			}
			if inDescription {
				// Stop at next heading
				if strings.HasPrefix(line, "##") {
					break
				}
				descLines = append(descLines, line)
			}
		}
		description = strings.TrimSpace(strings.Join(descLines, "\n"))
	}

	return &contracts.ParsedShowImport{
		Frontmatter: frontmatter,
		Description: description,
	}, nil
}

// PreviewShowImport previews the import by checking for existing venues and artists
func (s *ShowService) PreviewShowImport(content []byte) (*contracts.ImportPreviewResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Parse the markdown
	parsed, err := s.ParseShowMarkdown(content)
	if err != nil {
		return nil, err
	}

	response := &contracts.ImportPreviewResponse{
		Show:      parsed.Frontmatter.Show,
		Venues:    make([]contracts.VenueMatchResult, 0),
		Artists:   make([]contracts.ArtistMatchResult, 0),
		Warnings:  make([]string, 0),
		CanImport: true,
	}

	// Validate required fields
	if parsed.Frontmatter.Show.EventDate == "" {
		response.Warnings = append(response.Warnings, "Missing event date")
		response.CanImport = false
	}

	if len(parsed.Frontmatter.Venues) == 0 {
		response.Warnings = append(response.Warnings, "No venues specified")
		response.CanImport = false
	}

	if err := requireArtistOrTitle(len(parsed.Frontmatter.Artists), parsed.Frontmatter.Show.Title); err != nil {
		response.Warnings = append(response.Warnings, apperrors.ErrShowArtistOrTitleRequired().Message)
		response.CanImport = false
	}

	// Check venues
	for _, venueData := range parsed.Frontmatter.Venues {
		result := contracts.VenueMatchResult{
			Name:  venueData.Name,
			City:  venueData.City,
			State: venueData.State,
		}

		// VenueService.FindOrCreateVenue requires all three, so a file missing
		// any of them cannot be confirmed. Reported here rather than left to a
		// 422, so CanImport does not promise what the confirm path refuses.
		// Ordered, so one file always warns in the same order.
		for _, required := range []struct{ field, value string }{
			{"name", venueData.Name},
			{"city", venueData.City},
			{"state", venueData.State},
		} {
			if strings.TrimSpace(required.value) == "" {
				// Named by whichever field the file did supply, so a
				// multi-venue file says which entry is short.
				response.Warnings = append(response.Warnings,
					fmt.Sprintf("Venue '%s' is missing %s", venueData.Name, required.field))
				response.CanImport = false
			}
		}

		// The lookup the confirm path creates by, so the two agree on what is new.
		existing, err := findSameVenue(s.db, venueData.Name, utils.VenuePlace{City: venueData.City, State: venueData.State})
		taken := venueNameTaken(err)
		switch {
		case taken != nil:
			response.Warnings = append(response.Warnings, taken.Message)
			response.CanImport = false
		case err != nil:
			return nil, fmt.Errorf("failed to check venue: %w", err)
		case existing != nil:
			result.ExistingID = &existing.ID
		default:
			result.WillCreate = true
		}

		response.Venues = append(response.Venues, result)
	}

	// Check artists.
	//
	// set_type is normalized to exactly what ConfirmShowImport will store, not
	// echoed raw: a preview that shows a value the import will not write is worse
	// than no preview. An unmappable label previews as the neutral default, which
	// is what the import writes. Display only; the duplicate check below reads the
	// frontmatter through showImportCreateRequest rather than these results.
	for _, artistData := range parsed.Frontmatter.Artists {
		previewSetType := contracts.NormalizeSetType(artistData.SetType)
		if previewSetType == "" {
			previewSetType = contracts.SetTypeDefault
		}
		result := contracts.ArtistMatchResult{
			Name:     artistData.Name,
			Position: artistData.Position,
			SetType:  previewSetType,
		}

		// Match by LOWER(name) = ?
		var artist catalogm.Artist
		err := s.db.Where("LOWER(name) = ?", strings.ToLower(artistData.Name)).First(&artist).Error

		if err == nil {
			result.ExistingID = &artist.ID
			result.WillCreate = false
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			result.WillCreate = true
		} else {
			return nil, fmt.Errorf("failed to check artist: %w", err)
		}

		response.Artists = append(response.Artists, result)
	}

	// Duplicate check, run through the SAME predicate the confirm path runs, on a
	// request built by the same function from the same frontmatter, so the two
	// cannot disagree about whether this file duplicates an existing show. Only
	// SubmitterIsAdmin differs, and nothing in the predicate reads it.
	//
	// This is not a general claim that CanImport implies a successful confirm.
	// The checks above cover the venue fields FindOrCreateVenue requires; three
	// shapes still preview clean and fail on confirm: an artist entry with no
	// name (associateArtists refuses it), a venue name that only NORMALIZES onto
	// an existing room (venueDedupTarget records that fall-through), and, in a
	// bulk import, two files that collide with each other rather than with the
	// database, since every preview runs before any confirm.
	importReq, err := showImportCreateRequest(parsed, false)
	if err != nil {
		// The confirm path rejects an unparseable date outright, so the preview
		// must not report the file as importable. An absent date already warned
		// above; this covers a present but malformed one.
		if parsed.Frontmatter.Show.EventDate != "" {
			response.Warnings = append(response.Warnings, "Invalid event date")
			response.CanImport = false
		}
		return response, nil
	}

	if _, err := NormalizeShowTextActs(importReq.TextActs); err != nil {
		response.Warnings = append(response.Warnings, "Invalid text act: "+err.Error())
		response.CanImport = false
		return response, nil
	}
	if _, err := NormalizeShowNightKind(importReq.NightKind); err != nil {
		response.Warnings = append(response.Warnings, "Invalid kind of night: "+err.Error())
		response.CanImport = false
		return response, nil
	}

	probe, err := newShowDedupProbe(s.db, importReq)
	if err != nil {
		return nil, err
	}
	message, _, err := probe.findDuplicate(s.db)
	if err != nil {
		return nil, err
	}
	if len(importReq.Artists) == 0 && strings.TrimSpace(importReq.Title) != "" {
		message, _, err = FindDuplicateTitle(s.db, importReq.Title, importReq.EventDate, importReq.Venues)
		if err != nil {
			return nil, err
		}
	}
	if message != "" {
		response.Warnings = append(response.Warnings, "Warning: "+message)
		response.CanImport = false
	}

	return response, nil
}

// contracts.AdminShowFilters contains filters for GetAdminShows

// GetAdminShows retrieves shows for admin with optional filters (for CLI export)
// Returns shows with all statuses including pending, rejected, and private
func (s *ShowService) GetAdminShows(limit, offset int, filters contracts.AdminShowFilters) ([]*contracts.ShowResponse, int64, error) {
	if s.db == nil {
		return nil, 0, fmt.Errorf("database not initialized")
	}

	// Build base query
	baseQuery := s.db.Model(&catalogm.Show{})

	// Apply status filter
	if filters.Status != "" {
		baseQuery = baseQuery.Where("status = ?", filters.Status)
	}

	// Apply date filters
	if filters.FromDate != "" {
		fromDate, err := time.Parse(time.RFC3339, filters.FromDate)
		if err == nil {
			baseQuery = baseQuery.Where("event_date >= ?", fromDate.UTC())
		}
	}
	if filters.ToDate != "" {
		toDate, err := time.Parse(time.RFC3339, filters.ToDate)
		if err == nil {
			baseQuery = baseQuery.Where("event_date <= ?", toDate.UTC())
		}
	}

	// Apply city filter
	if filters.City != "" {
		baseQuery = baseQuery.Where("city = ?", filters.City)
	}

	// Get total count
	var total int64
	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count shows: %w", err)
	}

	// Get shows with pagination
	var shows []catalogm.Show
	err := s.db.Preload("Venues").
		Scopes(func(db *gorm.DB) *gorm.DB {
			if filters.Status != "" {
				db = db.Where("status = ?", filters.Status)
			}
			if filters.FromDate != "" {
				fromDate, err := time.Parse(time.RFC3339, filters.FromDate)
				if err == nil {
					db = db.Where("event_date >= ?", fromDate.UTC())
				}
			}
			if filters.ToDate != "" {
				toDate, err := time.Parse(time.RFC3339, filters.ToDate)
				if err == nil {
					db = db.Where("event_date <= ?", toDate.UTC())
				}
			}
			if filters.City != "" {
				db = db.Where("city = ?", filters.City)
			}
			return db
		}).
		Order("event_date DESC").
		Limit(limit).
		Offset(offset).
		Find(&shows).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to get shows: %w", err)
	}

	// Build responses
	responses := s.buildShowResponses(shows)

	return responses, total, nil
}

// ConfirmShowImport creates a show from the parsed markdown content
// Admin imports auto-verify venues
func (s *ShowService) ConfirmShowImport(content []byte, isAdmin bool) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// Parse the markdown
	parsed, err := s.ParseShowMarkdown(content)
	if err != nil {
		return nil, err
	}

	req, err := showImportCreateRequest(parsed, isAdmin)
	if err != nil {
		return nil, err
	}

	// Create the show
	return s.CreateShow(req)
}

// showImportCreateRequest builds the create request a markdown import submits.
// PreviewShowImport builds the SAME request so its duplicate warning is computed
// from the bill and venues the confirm path will actually send, rather than from
// a second reading of the frontmatter that could drift from it.
func showImportCreateRequest(parsed *contracts.ParsedShowImport, isAdmin bool) (*contracts.CreateShowRequest, error) {
	eventDate, err := time.Parse(time.RFC3339, parsed.Frontmatter.Show.EventDate)
	if err != nil {
		return nil, apperrors.ErrShowValidationFailed(fmt.Sprintf("invalid event date: %v", err))
	}

	var requestVenues []contracts.CreateShowVenue
	for _, venueData := range parsed.Frontmatter.Venues {
		requestVenues = append(requestVenues, contracts.CreateShowVenue{
			Name:    venueData.Name,
			City:    venueData.City,
			State:   venueData.State,
			Address: venueData.Address,
		})
	}

	// The export frontmatter's set_type is a curated value that a prior export
	// wrote out, so it is passed through rather than collapsed to a boolean --
	// an import used to preserve only "was this the headliner" and silently
	// flattened every other role. Values the vocabulary does not recognize are
	// left off so the import falls back to the default instead of failing a
	// whole file on one stale label.
	var requestArtists []contracts.CreateShowArtist
	for _, artistData := range parsed.Frontmatter.Artists {
		// is_headliner is pinned false for every entry, and that false is the
		// only part still doing work: a curated set_type below already decides
		// the slot and outranks the flag. Pinning it suppresses the position-0
		// headliner inference, because an export that stated ANY label -- even
		// one the vocabulary cannot map -- has already described the bill, and
		// first-in-file is not a second opinion.
		noPositionInference := false
		entry := contracts.CreateShowArtist{
			Name:        artistData.Name,
			IsHeadliner: &noPositionInference,
		}
		if normalized := contracts.NormalizeSetType(artistData.SetType); normalized != "" {
			entry.SetType = &normalized
		}
		requestArtists = append(requestArtists, entry)
	}

	var requestTextActs []contracts.CreateShowTextAct
	for _, act := range parsed.Frontmatter.TextActs {
		requestTextActs = append(requestTextActs, contracts.CreateShowTextAct(act))
	}

	return &contracts.CreateShowRequest{
		Title:            parsed.Frontmatter.Show.Title,
		EventDate:        eventDate,
		City:             parsed.Frontmatter.Show.City,
		State:            parsed.Frontmatter.Show.State,
		Price:            parsed.Frontmatter.Show.Price,
		DoorPrice:        parsed.Frontmatter.Show.DoorPrice,
		AgeRequirement:   parsed.Frontmatter.Show.AgeRequirement,
		Description:      parsed.Description,
		Venues:           requestVenues,
		Artists:          requestArtists,
		TextActs:         requestTextActs,
		NightKind:        parsed.Frontmatter.Show.NightKind,
		IsPartyNight:     parsed.Frontmatter.Show.IsPartyNight,
		SubmitterIsAdmin: isAdmin,
	}, nil
}

// ============================================================================
// Show Status Flag Methods (Admin Only)
// ============================================================================

// SetShowSoldOut sets or clears the is_sold_out flag on a show
func (s *ShowService) SetShowSoldOut(showID uint, isSoldOut bool) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var show catalogm.Show
	if err := s.db.First(&show, showID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrShowNotFound(showID)
		}
		return nil, fmt.Errorf("failed to find show: %w", err)
	}

	if err := s.db.Model(&show).Update("is_sold_out", isSoldOut).Error; err != nil {
		return nil, fmt.Errorf("failed to update show sold out status: %w", err)
	}

	return s.GetShow(showID)
}

// SetShowCancelled sets or clears the is_cancelled flag on a show
func (s *ShowService) SetShowCancelled(showID uint, isCancelled bool) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	var show catalogm.Show
	if err := s.db.First(&show, showID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrShowNotFound(showID)
		}
		return nil, fmt.Errorf("failed to find show: %w", err)
	}

	if err := s.db.Model(&show).Update("is_cancelled", isCancelled).Error; err != nil {
		return nil, fmt.Errorf("failed to update show cancelled status: %w", err)
	}

	return s.GetShow(showID)
}

// ApproveTicketLink lets the show page link ticketURL without a paid referral.
// ticketURL is the link the admin looked at: the approval is refused when the
// show carries a different one by the time it is saved.
func (s *ShowService) ApproveTicketLink(showID uint, ticketURL string) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if ticketURL == "" {
		return nil, apperrors.ErrShowTicketLinkChanged(showID)
	}

	result := s.db.Model(&catalogm.Show{}).
		Where("id = ? AND ticket_url = ?", showID, ticketURL).
		Update("approved_ticket_url", ticketURL)
	if result.Error != nil {
		return nil, fmt.Errorf("failed to approve ticket link: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		if _, err := s.GetShow(showID); err != nil {
			return nil, err
		}
		return nil, apperrors.ErrShowTicketLinkChanged(showID)
	}

	return s.GetShow(showID)
}

// WithdrawTicketLink removes the approval ApproveTicketLink gave.
func (s *ShowService) WithdrawTicketLink(showID uint) (*contracts.ShowResponse, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	if err := s.db.Model(&catalogm.Show{}).
		Where("id = ?", showID).
		Update("approved_ticket_url", nil).Error; err != nil {
		return nil, fmt.Errorf("failed to withdraw ticket link: %w", err)
	}

	return s.GetShow(showID)
}
