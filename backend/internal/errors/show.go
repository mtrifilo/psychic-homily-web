// Package errors provides custom error types for the application.
package errors

import (
	"errors"
	"fmt"
	"time"
)

// Show error codes
const (
	// CodeShowNotFound indicates the show was not found
	CodeShowNotFound = "SHOW_NOT_FOUND"
	// CodeShowCreateFailed indicates show creation failed
	CodeShowCreateFailed = "SHOW_CREATE_FAILED"
	// CodeShowDuplicate indicates a create that repeats an existing show: an act
	// already on a bill at the same venue at the same event_date
	CodeShowDuplicate = "SHOW_DUPLICATE"
	// CodeShowTicketLinkChanged indicates an approval of a ticket link the show
	// does not carry
	CodeShowTicketLinkChanged = "SHOW_TICKET_LINK_CHANGED"
	// CodeShowUpdateFailed indicates show update failed
	CodeShowUpdateFailed = "SHOW_UPDATE_FAILED"
	// CodeShowDeleteFailed indicates show deletion failed
	CodeShowDeleteFailed = "SHOW_DELETE_FAILED"
	// CodeShowDeleteUnauthorized indicates user is not authorized to delete the show
	CodeShowDeleteUnauthorized = "SHOW_DELETE_UNAUTHORIZED"
	// CodeShowUpdateUnauthorized indicates user is not authorized to update the show
	CodeShowUpdateUnauthorized = "SHOW_UPDATE_UNAUTHORIZED"
	// CodeShowInvalidID indicates an invalid show ID
	CodeShowInvalidID = "SHOW_INVALID_ID"
	// CodeShowValidationFailed indicates validation failed
	CodeShowValidationFailed = "SHOW_VALIDATION_FAILED"
	// CodeVenueRequired indicates at least one venue is required
	CodeVenueRequired = "VENUE_REQUIRED"
	// CodeShowArtistOrTitleRequired indicates a show with neither an artist nor a
	// title
	CodeShowArtistOrTitleRequired = "SHOW_ARTIST_OR_TITLE_REQUIRED"
	// CodeInvalidEventDate indicates an invalid event date
	CodeInvalidEventDate = "INVALID_EVENT_DATE"
	// CodeShowEventDateBeyondBound indicates a create dated past the far-future
	// bound without the override
	CodeShowEventDateBeyondBound = "SHOW_EVENT_DATE_BEYOND_BOUND"
	// CodeShowUnpublishUnauthorized indicates user is not authorized to unpublish the show
	CodeShowUnpublishUnauthorized = "SHOW_UNPUBLISH_UNAUTHORIZED"
	// CodeShowMakePrivateUnauthorized indicates user is not authorized to make the show private
	CodeShowMakePrivateUnauthorized = "SHOW_MAKE_PRIVATE_UNAUTHORIZED"
	// CodeShowPublishUnauthorized indicates user is not authorized to publish the show
	CodeShowPublishUnauthorized = "SHOW_PUBLISH_UNAUTHORIZED"
)

// ShowError represents a show-related error with additional context.
type ShowError struct {
	Code      string // Error code (e.g., "SHOW_NOT_FOUND")
	Message   string // User-facing message
	Internal  error  // Original error (logged, not exposed to client)
	RequestID string // Request ID for correlation
	ShowID    uint   // Show ID if applicable
}

// Error implements the error interface.
func (e *ShowError) Error() string {
	if e.Internal != nil {
		return fmt.Sprintf("%s: %s (internal: %v)", e.Code, e.Message, e.Internal)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap returns the internal error for errors.Is/As compatibility.
func (e *ShowError) Unwrap() error {
	return e.Internal
}

// UserMessage returns the user-safe message (without internal details).
func (e *ShowError) UserMessage() string {
	return e.Message
}

// WithRequestID returns a copy of the error with the request ID set.
func (e *ShowError) WithRequestID(requestID string) *ShowError {
	return &ShowError{
		Code:      e.Code,
		Message:   e.Message,
		Internal:  e.Internal,
		RequestID: requestID,
		ShowID:    e.ShowID,
	}
}

// NewShowError creates a new ShowError with the given parameters.
func NewShowError(code, message string, internal error) *ShowError {
	return &ShowError{
		Code:     code,
		Message:  message,
		Internal: internal,
	}
}

// Predefined error constructors for common show errors

// ErrShowNotFound creates a show not found error.
func ErrShowNotFound(showID uint) *ShowError {
	return &ShowError{
		Code:    CodeShowNotFound,
		Message: "Show not found",
		ShowID:  showID,
	}
}

// ErrShowTicketLinkChanged creates an error for approving a ticket link that is
// not the one the show carries.
func ErrShowTicketLinkChanged(showID uint) *ShowError {
	return &ShowError{
		Code:    CodeShowTicketLinkChanged,
		Message: "This show's ticket link is not the one you approved. Reload the show and check the link.",
		ShowID:  showID,
	}
}

// ErrShowCreateFailed creates a show creation failed error.
func ErrShowCreateFailed(internal error) *ShowError {
	return NewShowError(CodeShowCreateFailed, "Failed to create show", internal)
}

// ErrShowDuplicate creates the refusal for a create that repeats an existing
// show. existingShowID is 0 when the existing show was not found.
//
// ShowID is not safe to send as is: the existing show can be private, pending
// or rejected, so a caller must check the viewer before naming it. Message
// says nothing about which show it is for the same reason.
func ErrShowDuplicate(existingShowID uint, internal error) *ShowError {
	return &ShowError{
		Code:     CodeShowDuplicate,
		Message:  "A show with this artist at this venue and time already exists",
		Internal: internal,
		ShowID:   existingShowID,
	}
}

// ErrShowTitleDuplicate is ErrShowDuplicate for a show with no artist, which
// repeats another by its title. The code is the same, and so are the rules for
// ShowID.
func ErrShowTitleDuplicate(existingShowID uint, internal error) *ShowError {
	refusal := ErrShowDuplicate(existingShowID, internal)
	refusal.Message = "This show is already listed at this venue on this date."
	return refusal
}

// ErrShowUpdateFailed creates a show update failed error.
func ErrShowUpdateFailed(showID uint, internal error) *ShowError {
	return &ShowError{
		Code:     CodeShowUpdateFailed,
		Message:  "Failed to update show",
		Internal: internal,
		ShowID:   showID,
	}
}

// ErrShowDeleteFailed creates a show deletion failed error.
func ErrShowDeleteFailed(showID uint, internal error) *ShowError {
	return &ShowError{
		Code:     CodeShowDeleteFailed,
		Message:  "Failed to delete show",
		Internal: internal,
		ShowID:   showID,
	}
}

// ErrShowDeleteUnauthorized creates a show delete unauthorized error.
func ErrShowDeleteUnauthorized(showID uint) *ShowError {
	return &ShowError{
		Code:    CodeShowDeleteUnauthorized,
		Message: "You are not authorized to delete this show",
		ShowID:  showID,
	}
}

// ErrShowUpdateUnauthorized creates a show update unauthorized error.
func ErrShowUpdateUnauthorized(showID uint) *ShowError {
	return &ShowError{
		Code:    CodeShowUpdateUnauthorized,
		Message: "You are not authorized to update this show",
		ShowID:  showID,
	}
}

// ErrShowInvalidID creates an invalid show ID error.
func ErrShowInvalidID(idStr string) *ShowError {
	return NewShowError(CodeShowInvalidID, "Invalid show ID", fmt.Errorf("invalid ID: %s", idStr))
}

// ErrShowValidationFailed creates a validation failed error.
func ErrShowValidationFailed(message string) *ShowError {
	return NewShowError(CodeShowValidationFailed, message, nil)
}

// ErrVenueRequired creates a venue required error.
func ErrVenueRequired() *ShowError {
	return NewShowError(CodeVenueRequired, "At least one venue is required", nil)
}

// ErrShowArtistOrTitleRequired creates the refusal for a show that would have
// neither an artist nor a title, so nothing to be called by. The sentence is
// approved copy.
func ErrShowArtistOrTitleRequired() *ShowError {
	return NewShowError(CodeShowArtistOrTitleRequired, "Add an artist or a show title.", nil)
}

// AsShowArtistOrTitleRequired returns the refusal inside err, if there is one.
func AsShowArtistOrTitleRequired(err error) (*ShowError, bool) {
	return asShowErrorCode(err, CodeShowArtistOrTitleRequired)
}

// ErrInvalidEventDate creates an invalid event date error.
func ErrInvalidEventDate(message string) *ShowError {
	return NewShowError(CodeInvalidEventDate, message, nil)
}

// ShowEventDateBeyondBoundSentence is the refusal a person reads, on every
// surface, when a show is dated past the far-future bound: the web form, the
// admin import, the request fulfiller and the API. The wording is the owner's;
// change it only with the owner. Its indexed verbs are the requested event_date (%[1]s), the bound in
// months (%[2]d) and the latest date accepted (%[3]s); this wording uses only
// the months, so the number cannot drift from the rule. A wording must use at
// least one indexed verb, or fmt reports the unused arguments. Clients that
// know their own way past the bound (the ph CLI) add their hint by recognising
// CodeShowEventDateBeyondBound, not by reading this text.
const ShowEventDateBeyondBoundSentence = "Shows can be listed up to %[2]d months ahead. If this date is right, contact us and we'll add it."

// ErrShowEventDateBeyondBound creates the refusal for a show dated more than
// boundMonths after now, worded by ShowEventDateBeyondBoundSentence.
func ErrShowEventDateBeyondBound(eventDate, bound time.Time, boundMonths int) *ShowError {
	return NewShowError(CodeShowEventDateBeyondBound, fmt.Sprintf(ShowEventDateBeyondBoundSentence,
		eventDate.UTC().Format(time.RFC3339), boundMonths, bound.UTC().Format(time.RFC3339)), nil)
}

// AsShowEventDateBeyondBound finds the far-future refusal anywhere in err's
// chain; see asShowErrorCode.
func AsShowEventDateBeyondBound(err error) (*ShowError, bool) {
	return asShowErrorCode(err, CodeShowEventDateBeyondBound)
}

// AsShowDuplicate finds the duplicate refusal anywhere in err's chain; see
// asShowErrorCode.
func AsShowDuplicate(err error) (*ShowError, bool) {
	return asShowErrorCode(err, CodeShowDuplicate)
}

// asShowErrorCode finds the ShowError carrying code anywhere in err's chain,
// including under an outer ShowError (errors.As stops at the first ShowError,
// which is usually the generic create failure wrapping the one wanted).
func asShowErrorCode(err error, code string) (*ShowError, bool) {
	for e := err; e != nil; {
		var showErr *ShowError
		if !errors.As(e, &showErr) {
			return nil, false
		}
		if showErr.Code == code {
			return showErr, true
		}
		e = showErr.Internal
	}
	return nil, false
}

// ErrShowUnpublishUnauthorized creates a show unpublish unauthorized error.
func ErrShowUnpublishUnauthorized(showID uint) *ShowError {
	return &ShowError{
		Code:    CodeShowUnpublishUnauthorized,
		Message: "You are not authorized to unpublish this show",
		ShowID:  showID,
	}
}

// ErrShowMakePrivateUnauthorized creates a show make-private unauthorized error.
func ErrShowMakePrivateUnauthorized(showID uint) *ShowError {
	return &ShowError{
		Code:    CodeShowMakePrivateUnauthorized,
		Message: "You are not authorized to make this show private",
		ShowID:  showID,
	}
}

// ErrShowPublishUnauthorized creates a show publish unauthorized error.
func ErrShowPublishUnauthorized(showID uint) *ShowError {
	return &ShowError{
		Code:    CodeShowPublishUnauthorized,
		Message: "You are not authorized to publish this show",
		ShowID:  showID,
	}
}

// GetShowErrorMessage returns a user-friendly message for an error code.
func GetShowErrorMessage(code string) string {
	switch code {
	case CodeShowNotFound:
		return "Show not found"
	case CodeShowCreateFailed:
		return "Failed to create show. Please try again."
	case CodeShowDuplicate:
		return "A show with this artist at this venue and time already exists."
	case CodeShowTicketLinkChanged:
		return "This show's ticket link has changed. Reload the show and check the link."
	case CodeShowUpdateFailed:
		return "Failed to update show. Please try again."
	case CodeShowDeleteFailed:
		return "Failed to delete show. Please try again."
	case CodeShowDeleteUnauthorized:
		return "You are not authorized to delete this show."
	case CodeShowUpdateUnauthorized:
		return "You are not authorized to update this show."
	case CodeShowInvalidID:
		return "Invalid show ID"
	case CodeShowValidationFailed:
		return "Validation failed"
	case CodeVenueRequired:
		return "At least one venue is required"
	case CodeShowArtistOrTitleRequired:
		return "Add an artist or a show title."
	case CodeInvalidEventDate:
		return "Invalid event date"
	case CodeShowUnpublishUnauthorized:
		return "You are not authorized to unpublish this show."
	case CodeShowMakePrivateUnauthorized:
		return "You are not authorized to make this show private."
	case CodeShowPublishUnauthorized:
		return "You are not authorized to publish this show."
	default:
		return "An error occurred"
	}
}
