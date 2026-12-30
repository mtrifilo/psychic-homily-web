package errors

import (
	"fmt"
)

// Festival error codes
const (
	CodeFestivalNotFound = "FESTIVAL_NOT_FOUND"
	CodeFestivalExists   = "FESTIVAL_EXISTS"
	// CodeFestivalArtistNotFound indicates the artist being added to a festival
	// lineup does not exist.
	CodeFestivalArtistNotFound = "FESTIVAL_ARTIST_NOT_FOUND"
	// CodeFestivalArtistNotInLineup indicates the lineup row to update or remove
	// is not on this festival.
	CodeFestivalArtistNotInLineup = "FESTIVAL_ARTIST_NOT_IN_LINEUP"
	// CodeFestivalArtistAlreadyInLineup indicates the act already has a
	// lineup row for that day, or that one of the two rows has no day. It must
	// surface as 409, not 500.
	CodeFestivalArtistAlreadyInLineup = "FESTIVAL_ARTIST_ALREADY_IN_LINEUP"
	// CodeFestivalVenueNotFound indicates the venue being added to a festival
	// does not exist.
	CodeFestivalVenueNotFound = "FESTIVAL_VENUE_NOT_FOUND"
	// CodeFestivalVenueNotInFestival indicates the venue is not associated with
	// the festival (remove target missing).
	CodeFestivalVenueNotInFestival = "FESTIVAL_VENUE_NOT_IN_FESTIVAL"
	// CodeFestivalVenueAlreadyInFestival indicates a duplicate add against
	// UNIQUE(festival_id, venue_id) — must surface as 409, not 500 (PSY-1571).
	CodeFestivalVenueAlreadyInFestival = "FESTIVAL_VENUE_ALREADY_IN_FESTIVAL"
	// CodeFestivalInvalidBillingTier indicates a lineup billing_tier outside
	// catalog.BillingTiers.
	CodeFestivalInvalidBillingTier = "FESTIVAL_INVALID_BILLING_TIER"
	// CodeFestivalInvalidDayDate indicates a lineup day_date that is not a
	// YYYY-MM-DD calendar date.
	CodeFestivalInvalidDayDate = "FESTIVAL_INVALID_DAY_DATE"
	// CodeFestivalArtistDayNotSet indicates a dated lineup row refused because
	// the act's existing row has no day. Not a duplicate: nothing the caller
	// sent is stored, so it must not read as "already in the lineup".
	CodeFestivalArtistDayNotSet = "FESTIVAL_ARTIST_DAY_NOT_SET"
	// CodeFestivalInvalidLineupAct indicates a lineup row that is not exactly one
	// of an artist and a text-only act.
	CodeFestivalInvalidLineupAct = "FESTIVAL_INVALID_LINEUP_ACT"
	// CodeFestivalInvalidLineupOrder indicates a festival lineup_order that is
	// not "source", "set_time" or "unknown".
	CodeFestivalInvalidLineupOrder = "FESTIVAL_INVALID_LINEUP_ORDER"
	// CodeFestivalInvalidStatus indicates a status outside
	// catalog.FestivalStatus.
	CodeFestivalInvalidStatus = "FESTIVAL_INVALID_STATUS"
	// CodeFestivalInvalidCancellation indicates a cancellation with no usable
	// source URL, a source on an edition that is not cancelled, or a cancelled
	// day outside the festival's dates.
	CodeFestivalInvalidCancellation = "FESTIVAL_INVALID_CANCELLATION"
	// CodeFestivalDayNotCancelled indicates the day to restore has no cancelled
	// mark.
	CodeFestivalDayNotCancelled = "FESTIVAL_DAY_NOT_CANCELLED"
)

// FestivalError represents a festival-related error with additional context.
type FestivalError struct {
	Code       string
	Message    string
	Internal   error
	RequestID  string
	FestivalID uint
}

// Error implements the error interface.
func (e *FestivalError) Error() string {
	if e.Internal != nil {
		return fmt.Sprintf("%s: %s (internal: %v)", e.Code, e.Message, e.Internal)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap returns the internal error for errors.Is/As compatibility.
func (e *FestivalError) Unwrap() error {
	return e.Internal
}

// ErrFestivalNotFound creates a festival not found error.
func ErrFestivalNotFound(festivalID uint) *FestivalError {
	return &FestivalError{
		Code:       CodeFestivalNotFound,
		Message:    "Festival not found",
		FestivalID: festivalID,
	}
}

// ErrFestivalExists creates a festival-already-exists error.
func ErrFestivalExists(name string) *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalExists,
		Message: fmt.Sprintf("Festival with name '%s' already exists", name),
	}
}

// ErrFestivalArtistNotFound creates a festival-artist-not-found error.
func ErrFestivalArtistNotFound() *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalArtistNotFound,
		Message: "artist not found",
	}
}

// ErrFestivalArtistNotInLineup creates a lineup-row-not-found error.
func ErrFestivalArtistNotInLineup() *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalArtistNotInLineup,
		Message: "lineup entry not found in festival",
	}
}

// ErrFestivalArtistDayNotSet creates the error for a dated row refused because
// the artist's existing row has no day.
func ErrFestivalArtistDayNotSet() *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalArtistDayNotSet,
		Message: "artist already in festival lineup with no day: set the day on that entry first",
	}
}

// ErrFestivalArtistAlreadyInLineup creates a duplicate lineup-link error.
func ErrFestivalArtistAlreadyInLineup() *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalArtistAlreadyInLineup,
		Message: "artist already in festival lineup",
	}
}

// ErrFestivalVenueNotFound creates a festival-venue-not-found error.
func ErrFestivalVenueNotFound() *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalVenueNotFound,
		Message: "venue not found",
	}
}

// ErrFestivalVenueNotInFestival creates a venue-not-in-festival error.
func ErrFestivalVenueNotInFestival() *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalVenueNotInFestival,
		Message: "venue not found in festival",
	}
}

// ErrFestivalVenueAlreadyInFestival creates a duplicate festival-venue-link error.
func ErrFestivalVenueAlreadyInFestival() *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalVenueAlreadyInFestival,
		Message: "venue already linked to festival",
	}
}

// ErrFestivalInvalidBillingTier creates an unknown-billing-tier error.
func ErrFestivalInvalidBillingTier(tier string) *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalInvalidBillingTier,
		Message: fmt.Sprintf("invalid billing_tier %q: must be headliner, not_stated, dj or host", tier),
	}
}

// ErrFestivalInvalidDayDate creates a malformed-day error.
func ErrFestivalInvalidDayDate(day string) *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalInvalidDayDate,
		Message: fmt.Sprintf("invalid day_date %q: must be a date as YYYY-MM-DD", day),
	}
}

// ErrFestivalInvalidLineupAct creates the error for a lineup row that is not
// exactly one of an artist and a text-only act.
func ErrFestivalInvalidLineupAct(reason string) *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalInvalidLineupAct,
		Message: "invalid lineup entry: " + reason,
	}
}

// ErrFestivalInvalidLineupOrder creates an unknown-lineup-order error.
func ErrFestivalInvalidLineupOrder(order string) *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalInvalidLineupOrder,
		Message: fmt.Sprintf("invalid lineup_order %q: must be source, set_time or unknown", order),
	}
}

// ErrFestivalInvalidStatus creates an error for an unknown festival status.
func ErrFestivalInvalidStatus(status string) *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalInvalidStatus,
		Message: fmt.Sprintf("invalid status %q: give announced, confirmed, cancelled or completed", status),
	}
}

// ErrFestivalInvalidCancellation creates the error for a cancellation that
// cannot be recorded.
func ErrFestivalInvalidCancellation(reason string) *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalInvalidCancellation,
		Message: "invalid cancellation: " + reason,
	}
}

// ErrFestivalDayNotCancelled creates the error for restoring a day that is not
// marked cancelled.
func ErrFestivalDayNotCancelled(day string) *FestivalError {
	return &FestivalError{
		Code:    CodeFestivalDayNotCancelled,
		Message: fmt.Sprintf("%s is not marked cancelled", day),
	}
}
