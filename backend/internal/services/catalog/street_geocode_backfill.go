package catalog

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/geo"
)

// PSY-1536: reconcile the street-level geocode columns on venues
// (street_latitude/street_longitude/geocode_precision/geocoded_address) from
// venues.address via the network AddressGeocoder (Nominatim).
//
// The foreground write paths set these fields inline (applyStreetGeocoding in
// CreateVenue/UpdateVenue); this reconciler is the backstop for everything
// else — bulk creators (FindOrCreateVenue, data-sync import), contribution
// edits (which clear the fields on an address change), and venues that
// predate the feature. A venue already attempted under its current address key
// (streetGeocodeAttempted: a stored hit, or a miss memo recorded under the
// current lookup rules) is skipped without a network call, so a second run
// over unchanged data makes zero requests and a --limit run always makes
// forward progress. Only transport/service ERRORS are left unrecorded
// (retried next run).

// StreetGeocodeOptions configures a backfill run.
type StreetGeocodeOptions struct {
	// DryRun performs the SAME network lookups (so the printed per-venue
	// results are real) but writes nothing.
	DryRun bool
	// Limit caps the number of venues geocoded over the network this run
	// (0 = no limit). Skips and clears don't count against it.
	Limit int
	// Timeout caps a single venue's lookup, including time waiting on the
	// shared 1 req/s limiter and retries. Zero uses a sensible default.
	Timeout time.Duration
}

const defaultStreetGeocodeBackfillTimeout = 30 * time.Second

// minFallbackBudget is how much of the caller's deadline must remain before any
// lookup after the first (geocodeStreetAddress) is attempted. One Nominatim
// call can spend >1s waiting on the shared 1 req/s limiter before it even
// dials, plus retries, so anything under a few seconds is more likely to
// produce a timeout than an answer.
const minFallbackBudget = 5 * time.Second

// Street-geocode backfill actions, one per scanned venue that needed anything.
// Venues that needed nothing (stored key matches, or no address and nothing
// stored) only bump the Unchanged/NoAddress counters — no Change row.
const (
	StreetGeocodeSet         = "set"          // coords were NULL, now populated
	StreetGeocodeUpdated     = "updated"      // address changed since the last geocode; re-resolved
	StreetGeocodeMiss        = "miss"         // address didn't resolve; miss memo recorded
	StreetGeocodeMissCleared = "miss_cleared" // as miss, AND stale coords from a previous address were cleared
	StreetGeocodeCleared     = "cleared"      // address removed/blank; stale fields cleared
	StreetGeocodeError       = "error"        // lookup failed (transport/service); left as-is
)

// StreetGeocodeChange is one venue's outcome in the report.
type StreetGeocodeChange struct {
	VenueID   uint
	Name      string
	City      string
	State     string
	Action    string
	Key       string  // the address key that was (or would be) geocoded
	Latitude  float64 // set/updated only
	Longitude float64 // set/updated only
	Precision string  // set/updated only
	Err       string  // error only
}

// StreetGeocodeReport is the structured outcome of a backfill run.
type StreetGeocodeReport struct {
	Scanned         int
	Set             int
	Updated         int
	Unchanged       int
	Missed          int
	Cleared         int
	NoAddress       int
	LimitHit        bool
	PrecisionCounts map[string]int // precision label -> count among set/updated
	Changes         []StreetGeocodeChange
	Errors          []string
}

// BackfillVenueStreetGeocodes scans every venue and resolves street-level
// coordinates for those whose address key doesn't match their stored geocode.
// Idempotent: a second run over unchanged data performs no lookups and no
// writes.
//
// ctx cancellation stops the run between venues (and aborts an in-flight
// lookup — the Nominatim client is context-aware down to its limiter wait),
// returning the PARTIAL report alongside ctx.Err() so a caller shutting down
// mid-run can still log what was accomplished. The scheduled sweep
// (StreetGeocodeSweep) relies on this so server shutdown never waits behind
// a slow Nominatim round trip.
func BackfillVenueStreetGeocodes(ctx context.Context, db *gorm.DB, ag geo.AddressGeocoder, opts StreetGeocodeOptions) (*StreetGeocodeReport, error) {
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if ag == nil {
		return nil, fmt.Errorf("address geocoder not initialized")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultStreetGeocodeBackfillTimeout
	}

	var venues []catalogm.Venue
	if err := db.WithContext(ctx).Order("id").Find(&venues).Error; err != nil {
		return nil, fmt.Errorf("load venues: %w", err)
	}

	report := &StreetGeocodeReport{PrecisionCounts: make(map[string]int)}
	geocoded := 0
	for i := range venues {
		// Between-venue cancellation gate: without it, a canceled ctx would
		// fail every remaining lookup instantly and flood report.Errors with
		// one context error per venue instead of stopping.
		if err := ctx.Err(); err != nil {
			return report, fmt.Errorf("backfill canceled after %d of %d venues: %w", report.Scanned, len(venues), err)
		}
		v := &venues[i]
		report.Scanned++
		q := streetGeocodeQuery(v)
		key := q.Key()

		// hasCoords: stale street coordinates exist (from a previous address).
		// hasAny: anything at all is stored, including a bare miss memo.
		hasCoords := v.StreetLatitude != nil || v.StreetLongitude != nil
		hasAny := hasCoords || v.GeocodePrecision != nil || v.GeocodedAddress != nil

		if q.Street == "" {
			if hasAny {
				// Address removed after a geocode was stored — clear.
				report.Cleared++
				report.Changes = append(report.Changes, change(v, StreetGeocodeCleared, key))
				if !opts.DryRun {
					if err := clearStreetGeocode(db, v); err != nil {
						report.Errors = append(report.Errors, fmt.Sprintf("venue %d clear: %v", v.ID, err))
					}
				}
			} else {
				report.NoAddress++
			}
			continue
		}

		// Skip anything already attempted for this exact key — a stored hit
		// OR a miss recorded under the current rules. This is what makes
		// --limit runs progress past unresolvable addresses instead of
		// re-burning the budget on them.
		if streetGeocodeAttempted(v) {
			report.Unchanged++
			continue
		}

		if opts.Limit > 0 && geocoded >= opts.Limit {
			report.LimitHit = true
			break
		}
		geocoded++

		res, ok, err := geocodeWithTimeout(ctx, ag, q, derefString(v.Address), timeout)
		if err != nil {
			c := change(v, StreetGeocodeError, key)
			c.Err = err.Error()
			report.Changes = append(report.Changes, c)
			report.Errors = append(report.Errors, fmt.Sprintf("venue %d %q: %v", v.ID, v.Name, err))
			continue
		}
		if !ok {
			report.Missed++
			action := StreetGeocodeMiss
			// Stored coordinates necessarily belong to a DIFFERENT address key
			// (the matching case was skipped above) — they must not survive a
			// miss on the current one. Surfaced as its own action + Cleared
			// count so a dry run discloses the destructive part of this write.
			if hasCoords {
				action = StreetGeocodeMissCleared
				report.Cleared++
			}
			report.Changes = append(report.Changes, change(v, action, key))
			if !opts.DryRun {
				// Record the miss memo (key with NULL coords): clears any stale
				// coords AND stops future runs from re-querying this key.
				if err := recordStreetGeocodeMiss(db, v, key); err != nil {
					report.Errors = append(report.Errors, fmt.Sprintf("venue %d record-miss: %v", v.ID, err))
				}
			}
			continue
		}

		action := StreetGeocodeSet
		if hasCoords {
			action = StreetGeocodeUpdated
			report.Updated++
		} else {
			report.Set++
		}
		report.PrecisionCounts[res.Precision]++
		c := change(v, action, key)
		c.Latitude, c.Longitude, c.Precision = res.Latitude, res.Longitude, res.Precision
		report.Changes = append(report.Changes, c)

		if !opts.DryRun {
			if err := writeStreetGeocode(db, v, res, key); err != nil {
				report.Errors = append(report.Errors, fmt.Sprintf("venue %d write: %v", v.ID, err))
			}
		}
	}
	return report, nil
}

// geocodeWithTimeout bounds ONE VENUE's geocoding (limiter wait + retries
// included, and every rung of geocodeStreetAddress's ladder) while inheriting
// the run ctx, so a canceled run aborts the in-flight lookup immediately rather
// than riding out the per-venue timeout.
func geocodeWithTimeout(ctx context.Context, ag geo.AddressGeocoder, q geo.AddressQuery, rawStreet string, timeout time.Duration) (geo.AddressResult, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return geocodeStreetAddress(ctx, ag, q, rawStreet)
}

// geocodeStreetAddress looks a venue's address up through geo.StreetLookupLadder,
// trying each rung only when every rung before it missed. The ladder owns which
// forms are tried and why the stored form goes first; this owns the budget,
// error and miss semantics the callers memoize on. Key() stays on the expanded
// form, so a future abbreviation table change still invalidates the miss memos
// it could affect; the normalisation never reaches Key() or the stored address.
//
// Request cost, stated precisely because the 1 req/s Nominatim budget is a ToS
// obligation rather than a performance concern: one request per rung tried, so
// ONE for an address that resolves as stored (the overwhelming majority) and
// at most three for any address (see geo.StreetLookupLadder). An unresolvable
// address is then memoized as a miss and not retried until
// geo.StreetLookupRulesVersion changes.
//
// A transport error is NOT a miss and stops the ladder: retrying against a
// service that is already failing just multiplies traffic, and the caller
// retries the whole venue on its next run.
//
// rawStreet is the street exactly as stored; empty means q.Street.
func geocodeStreetAddress(
	ctx context.Context,
	ag geo.AddressGeocoder,
	q geo.AddressQuery,
	rawStreet string,
) (geo.AddressResult, bool, error) {
	for i, rung := range geo.StreetLookupLadder(q, rawStreet) {
		if i > 0 {
			if err := fallbackBudgetError(ctx, i+1); err != nil {
				return geo.AddressResult{}, false, err
			}
		}
		res, ok, err := rung.Run(ctx, ag, q)
		if err != nil || ok {
			return res, ok, err
		}
	}
	return geo.AddressResult{}, false, nil
}

// fallbackBudgetError reports an ERROR when too little of ctx's deadline is
// left for lookup number n, instead of letting the caller return the clean
// miss it holds.
//
// This is the subtle half of stored-first ordering. A later rung is the one
// that actually fixes the venue, so skipping it and returning a miss would
// have the caller memoize that miss, after which streetGeocodeAttempted makes
// the sweep skip the venue until the lookup rules change, with no error and no
// alert. An incomplete attempt is not a miss, and saying so keeps the venue
// retryable: errors are deliberately never memoized.
func fallbackBudgetError(ctx context.Context, n int) error {
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline || time.Until(deadline) >= minFallbackBudget {
		return nil
	}
	return fmt.Errorf("insufficient budget for fallback lookup %d (%s left, need %s); not recording a miss",
		n, time.Until(deadline).Round(time.Millisecond), minFallbackBudget)
}

// streetGeocodeUpdateScope scopes a street-geocode write to the venue row
// ONLY while its address-key columns still match the in-memory snapshot the
// lookup was performed against. The backfill spends ≥1s per venue inside the
// rate-limited lookup, and the scheduled sweep (PSY-1544) runs it alongside
// live venue writes — without this guard, an inline address edit landing in
// that window would be clobbered with the OLD address's result. A skipped
// write (0 rows matched) is the correct outcome: the concurrent writer's
// geocode stands, and if the row is still stale it is retried next run.
// Guarding on raw column equality is stricter than key equality — the safe
// direction (worst case is one extra retry, never a stale overwrite).
func streetGeocodeUpdateScope(db *gorm.DB, v *catalogm.Venue) *gorm.DB {
	scope := db.Model(&catalogm.Venue{}).
		Where("id = ?", v.ID).
		Where("city = ?", v.City).
		Where("state = ?", v.State)
	for _, col := range []struct {
		name string
		val  *string
	}{
		{"address", v.Address},
		{"zipcode", v.Zipcode},
		{"country", v.Country},
	} {
		if col.val == nil {
			scope = scope.Where(col.name + " IS NULL")
		} else {
			scope = scope.Where(col.name+" = ?", *col.val)
		}
	}
	return scope
}

// writeStreetGeocode persists a resolved street geocode and the address key
// it was produced from, skipping silently if the row's address changed since
// v was loaded (see streetGeocodeUpdateScope).
func writeStreetGeocode(db *gorm.DB, v *catalogm.Venue, res geo.AddressResult, key string) error {
	return streetGeocodeUpdateScope(db, v).Updates(streetGeocodeHitColumns(res, key)).Error
}

// streetGeocodeHitColumns is the column set a street-geocode hit stores: the
// point, its precision, and the address key it was produced from.
func streetGeocodeHitColumns(res geo.AddressResult, key string) map[string]interface{} {
	return map[string]interface{}{
		"street_latitude":   res.Latitude,
		"street_longitude":  res.Longitude,
		"geocode_precision": res.Precision,
		"geocoded_address":  key,
	}
}

// streetGeocodeMissColumns is the column set a clean miss stores: the miss
// memo (streetGeocodeMissMemo of the attempted key) with NULL coordinates.
func streetGeocodeMissColumns(key string) map[string]interface{} {
	return map[string]interface{}{
		"street_latitude":   (*float64)(nil),
		"street_longitude":  (*float64)(nil),
		"geocode_precision": (*string)(nil),
		"geocoded_address":  streetGeocodeMissMemo(key),
	}
}

// clearStreetGeocode sets all four street-geocode columns to SQL NULL,
// skipping silently if the row's address changed since v was loaded.
func clearStreetGeocode(db *gorm.DB, v *catalogm.Venue) error {
	return streetGeocodeUpdateScope(db, v).Updates(map[string]interface{}{
		"street_latitude":   (*float64)(nil),
		"street_longitude":  (*float64)(nil),
		"geocode_precision": (*string)(nil),
		"geocoded_address":  (*string)(nil),
	}).Error
}

// recordStreetGeocodeMiss persists a miss memo for the attempted address key,
// with NULL coordinates. The read gate (streetGeocodeFresh) never serves it;
// writers (streetGeocodeAttempted) skip re-querying it. Skips silently if
// the row's address changed since v was loaded.
func recordStreetGeocodeMiss(db *gorm.DB, v *catalogm.Venue, key string) error {
	return streetGeocodeUpdateScope(db, v).Updates(streetGeocodeMissColumns(key)).Error
}

func change(v *catalogm.Venue, action, key string) StreetGeocodeChange {
	return StreetGeocodeChange{
		VenueID: v.ID,
		Name:    v.Name,
		City:    v.City,
		State:   v.State,
		Action:  action,
		Key:     key,
	}
}
