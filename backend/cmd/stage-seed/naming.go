package main

import (
	"fmt"
	"regexp"
	"time"

	"psychic-homily-backend/internal/utils"
)

// What marks a row as this tool's. Cleanup deletes a catalogue row only when
// every marker of its kind holds, and these markers are columns no product
// path takes from a request:
//   - venues: data_source = toolDataSource and submitted_by = the admin test
//     account;
//   - shows: the same two, plus source_venue = toolShowSource, whose
//     source_event_id is the show's stable key (instance/scenario/key) under
//     the partial unique index on (source_venue, source_event_id);
//   - artists: data_source = toolDataSource (artists record no submitter).
//
// Names and slugs are for people, so the rows read as test data at a glance;
// the venue name is also how an instance finds its own venues again. A row
// renamed by hand stays a tool row and is still removed by clean --all.
const (
	toolDataSource = "stage_seed"
	toolShowSource = "psy-stage-seed"

	namePrefix = "PSY Stage Test"
	slugPrefix = "psy-stage-test"

	// textActPrefix opens every text-only name the tool bills. The name is that
	// row's only marker: show_text_acts records no source.
	textActPrefix = namePrefix + " Act "
)

// The test venue's place. Tucson keeps the rows out of stage's default
// Phoenix lists; America/Phoenix has no daylight saving, so a venue-local day
// is always the same UTC window.
const (
	venueCity     = "Tucson"
	venueState    = "AZ"
	venueTimezone = "America/Phoenix"
)

// futureAttempt is written into every enrichment sweep's last-attempt column
// on a test artist. Each sweep skips an artist attempted after its re-attempt
// cutoff, so a time this far ahead keeps every one of them from looking a test
// artist up at a third party, which they would otherwise do by name.
var futureAttempt = time.Date(2999, 1, 1, 0, 0, 0, 0, time.UTC)

var instancePattern = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

// instance names one independent set of test rows: its own venues, artists
// and shows. Two instances never share a row.
type instance string

func parseInstance(raw string) (instance, error) {
	if !instancePattern.MatchString(raw) {
		return "", fmt.Errorf("instance %q must be 1 to 8 lower-case letters or digits", raw)
	}
	return instance(raw), nil
}

// venueRole is which of an instance's two venues a row belongs to. The annex
// exists so a show can have moved away from the main venue.
type venueRole int

const (
	mainVenue venueRole = iota
	annexVenue
)

func (in instance) venueName(r venueRole) string {
	if r == annexVenue {
		return namePrefix + " Annex " + string(in)
	}
	return namePrefix + " Venue " + string(in)
}

// venueSlug is the product's own slug for the venue's name and place, so the
// venue slug backfill, which rewrites a slug without the place tail, leaves
// it alone.
func (in instance) venueSlug(r venueRole) string {
	return utils.GenerateVenueSlug(in.venueName(r), venueCity, venueState)
}

// artistName names a scenario's n-th artist. Each scenario bills only its own
// artists, so two scenarios never put one artist at one venue on one night, and
// a link the relationship derivation finds between two artists on one bill
// joins test artists only.
func (in instance) artistName(scenario string, n int) string {
	return fmt.Sprintf("%s Artist %s-%s-%d", namePrefix, in, scenario, n)
}

func (in instance) artistSlug(scenario string, n int) string {
	return fmt.Sprintf("%s-artist-%s-%s-%d", slugPrefix, in, scenario, n)
}

// textActName is a scenario's n-th text-only name: a performer with no artist
// row behind it.
func (in instance) textActName(scenario string, n int) string {
	return fmt.Sprintf("%s%s-%s-%d", textActPrefix, in, scenario, n)
}

// artistNamePattern is a LIKE pattern matching exactly this instance's artist
// names: the hyphen after the instance keeps instance "a" from matching "ab".
func (in instance) artistNamePattern() string {
	return namePrefix + " Artist " + string(in) + "-%"
}

// showKey is a show's stable identity, stored in source_event_id.
func (in instance) showKey(scenario, key string) string {
	return string(in) + "/" + scenario + "/" + key
}

// showKeyPattern is a LIKE pattern for every show key of this instance, or of
// one of its scenarios when scenario is not empty.
func (in instance) showKeyPattern(scenario string) string {
	if scenario == "" {
		return string(in) + "/%"
	}
	return string(in) + "/" + scenario + "/%"
}

func (in instance) showSlug(scenario, key string) string {
	return slugPrefix + "-" + string(in) + "-" + scenario + "-" + key
}

func (in instance) showTitle(scenario, key string) string {
	return fmt.Sprintf("%s Show (%s %s) %s", namePrefix, scenario, in, key)
}
