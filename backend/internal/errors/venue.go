package errors

import (
	"fmt"
)

// Venue error codes
const (
	CodeVenueNotFound     = "VENUE_NOT_FOUND"
	CodeVenueExists       = "VENUE_EXISTS"
	CodeVenueHasShows     = "VENUE_HAS_SHOWS"
	CodeVenueMergeInvalid = "VENUE_MERGE_INVALID"
)

// VenueError represents a venue-related error with additional context.
type VenueError struct {
	Code      string
	Message   string
	Internal  error
	RequestID string
	VenueID   uint
}

// Error implements the error interface.
func (e *VenueError) Error() string {
	if e.Internal != nil {
		return fmt.Sprintf("%s: %s (internal: %v)", e.Code, e.Message, e.Internal)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap returns the internal error for errors.Is/As compatibility.
func (e *VenueError) Unwrap() error {
	return e.Internal
}

// ErrVenueNotFound creates a venue not found error.
func ErrVenueNotFound(venueID uint) *VenueError {
	return &VenueError{
		Code:    CodeVenueNotFound,
		Message: "Venue not found",
		VenueID: venueID,
	}
}

// ErrVenueExists creates the refusal for a venue whose name is taken in its
// city. Message is caller-facing.
func ErrVenueExists(name, city string) *VenueError {
	return &VenueError{
		Code:    CodeVenueExists,
		Message: fmt.Sprintf("venue with name '%s' already exists in %s", name, city),
	}
}

// ErrVenueHasShows creates a venue-has-shows error.
func ErrVenueHasShows(venueID uint, count int64) *VenueError {
	return &VenueError{
		Code:    CodeVenueHasShows,
		Message: fmt.Sprintf("Cannot delete venue: associated with %d shows", count),
		VenueID: venueID,
	}
}

// ErrVenueMergeInvalid creates an error for a venue merge that cannot proceed
// (missing ids, merge-into-self). Reason is caller-facing.
func ErrVenueMergeInvalid(reason string) *VenueError {
	return &VenueError{
		Code:    CodeVenueMergeInvalid,
		Message: reason,
	}
}
