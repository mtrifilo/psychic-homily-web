package errors

import (
	"fmt"
	"strings"
)

// Artist error codes
const (
	CodeArtistNotFound = "ARTIST_NOT_FOUND"
	CodeArtistHasShows = "ARTIST_HAS_SHOWS"
	// CodeArtistHasRecords indicates a delete of an artist that releases, labels,
	// festival slots, radio plays or something a person recorded still refer to.
	// It refuses admins too.
	CodeArtistHasRecords = "ARTIST_HAS_RECORDS"
	// CodeArtistHasOtherUsersEngagement indicates a NON-ADMIN tried to delete an
	// artist that other people have followed, tagged, saved or subscribed to.
	// Deleting it would destroy those rows, so only an admin may.
	CodeArtistHasOtherUsersEngagement = "ARTIST_HAS_OTHER_USERS_ENGAGEMENT"
	// CodeArtistExists indicates an artist with the same name already exists.
	CodeArtistExists = "ARTIST_EXISTS"
	// CodeArtistAliasExists indicates the alias collides with an existing alias
	// or artist name.
	CodeArtistAliasExists = "ARTIST_ALIAS_EXISTS"
	// CodeArtistAliasNotFound indicates the alias to remove does not exist.
	CodeArtistAliasNotFound = "ARTIST_ALIAS_NOT_FOUND"
	// CodeArtistMergeSelf indicates an attempt to merge an artist into itself.
	CodeArtistMergeSelf = "ARTIST_MERGE_SELF"

	// CodeArtistPlaceholderName indicates a name that is a placeholder credit
	// ("Various Artists", "TBA"), given where an artist or an alias is created.
	CodeArtistPlaceholderName = "ARTIST_PLACEHOLDER_NAME"

	// CodeArtistInvalidField indicates a field value the service refused. It
	// exists so a service-layer validation refusal reaches the caller as a 422
	// carrying its own message, rather than as the generic 500 every
	// non-ArtistError maps to, which would swallow the one sentence that tells
	// the submitter how to fix the value.
	CodeArtistInvalidField = "ARTIST_INVALID_FIELD"
	// CodeArtistRelationshipNotFound indicates the artist pair has no
	// connection of the kind the caller addressed. Provenance looks for a
	// stored or query-time connection of any type; a vote looks only for a
	// stored row of the requested type.
	CodeArtistRelationshipNotFound = "ARTIST_RELATIONSHIP_NOT_FOUND"
	// CodeArtistRelationshipComputed indicates a vote addressed a computed
	// (auto_derived) link. Votes are accepted only on hand-made links, so that
	// a vote never writes the score the derive jobs write for computed links.
	CodeArtistRelationshipComputed = "ARTIST_RELATIONSHIP_COMPUTED"
	// CodeArtistRelationshipVoteNotFound indicates the caller has no vote on
	// the link they asked to remove a vote from.
	CodeArtistRelationshipVoteNotFound = "ARTIST_RELATIONSHIP_VOTE_NOT_FOUND"
	// CodeArtistRelationshipExists indicates a person tried to add a link that
	// is already hand-made. The artist page's suggest form recognises this
	// refusal by the words "already exists" in its message.
	CodeArtistRelationshipExists = "ARTIST_RELATIONSHIP_EXISTS"
)

// ArtistError represents an artist-related error with additional context.
type ArtistError struct {
	Code      string
	Message   string
	Internal  error
	RequestID string
	ArtistID  uint
}

// Error implements the error interface.
func (e *ArtistError) Error() string {
	if e.Internal != nil {
		return fmt.Sprintf("%s: %s (internal: %v)", e.Code, e.Message, e.Internal)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap returns the internal error for errors.Is/As compatibility.
func (e *ArtistError) Unwrap() error {
	return e.Internal
}

// ErrArtistNotFound creates an artist not found error.
func ErrArtistNotFound(artistID uint) *ArtistError {
	return &ArtistError{
		Code:     CodeArtistNotFound,
		Message:  "Artist not found",
		ArtistID: artistID,
	}
}

// ErrArtistHasShows creates an artist-has-shows error.
func ErrArtistHasShows(artistID uint, count int64) *ArtistError {
	return &ArtistError{
		Code:     CodeArtistHasShows,
		Message:  fmt.Sprintf("Cannot delete artist: associated with %d shows", count),
		ArtistID: artistID,
	}
}

// ErrArtistHasRecords creates the refusal to delete an artist that still has the
// records named in has, such as "releases" and "festival slots". has must not be
// empty.
func ErrArtistHasRecords(artistID uint, has []string) *ArtistError {
	list := has[len(has)-1]
	if len(has) > 1 {
		list = strings.Join(has[:len(has)-1], ", ") + " and " + list
	}
	return &ArtistError{
		Code:     CodeArtistHasRecords,
		Message:  "Cannot delete artist: it still has " + list,
		ArtistID: artistID,
	}
}

// ErrArtistHasOtherUsersEngagement creates the refusal a non-admin gets for an
// artist that is not inert.
//
// The message names the SHAPE of the engagement rather than the tables that held
// it: the caller's next move is the same either way (ask an admin), and the
// table list goes to the log where an operator can act on it.
//
// It stays general on purpose. The gate refuses on seven tables, and the ones a
// short list would leave out are real (a comment subscription, a read cursor on
// the artist's thread, a tag vote), so naming three of them would tell some
// callers a reason that is not their reason.
func ErrArtistHasOtherUsersEngagement(artistID uint) *ArtistError {
	return &ArtistError{
		Code: CodeArtistHasOtherUsersEngagement,
		Message: "Cannot delete artist: other people have engaged with it, by saving, " +
			"tagging or following its comments. Ask an admin to delete it.",
		ArtistID: artistID,
	}
}

// ErrArtistExists creates an artist-already-exists error.
func ErrArtistExists(name string) *ArtistError {
	return &ArtistError{
		Code:    CodeArtistExists,
		Message: fmt.Sprintf("artist with name '%s' already exists", name),
	}
}

// ErrArtistPlaceholderName creates the refusal of a placeholder credit as an
// artist name or alias.
func ErrArtistPlaceholderName(name string) *ArtistError {
	return &ArtistError{
		Code:    CodeArtistPlaceholderName,
		Message: fmt.Sprintf("'%s' is a placeholder credit, not an artist name", name),
	}
}

// ErrArtistAliasExists creates an alias-conflict error. The message describes
// whether the alias collided with another alias or an existing artist name.
func ErrArtistAliasExists(message string) *ArtistError {
	return &ArtistError{
		Code:    CodeArtistAliasExists,
		Message: message,
	}
}

// ErrArtistAliasNotFound creates an alias-not-found error.
func ErrArtistAliasNotFound() *ArtistError {
	return &ArtistError{
		Code:    CodeArtistAliasNotFound,
		Message: "alias not found",
	}
}

// ErrArtistRelationshipNotFound creates a no-relationship-between-pair error.
func ErrArtistRelationshipNotFound() *ArtistError {
	return &ArtistError{
		Code:    CodeArtistRelationshipNotFound,
		Message: "No relationship found between these artists",
	}
}

// ErrArtistRelationshipComputed creates the refusal for a vote on a computed
// link.
func ErrArtistRelationshipComputed() *ArtistError {
	return &ArtistError{
		Code:    CodeArtistRelationshipComputed,
		Message: "This link is computed automatically and cannot be voted on",
	}
}

// ErrArtistRelationshipExists creates the refusal for adding a link that is
// already hand-made. The message keeps the words "already exists".
func ErrArtistRelationshipExists(sourceID, targetID uint, relType string) *ArtistError {
	return &ArtistError{
		Code:    CodeArtistRelationshipExists,
		Message: fmt.Sprintf("relationship already exists between artists %d and %d (type: %s)", sourceID, targetID, relType),
	}
}

// ErrArtistRelationshipVoteNotFound creates the error for removing a vote the
// caller never cast.
func ErrArtistRelationshipVoteNotFound() *ArtistError {
	return &ArtistError{
		Code:    CodeArtistRelationshipVoteNotFound,
		Message: "No vote found on this link",
	}
}

// ErrArtistMergeSelf creates a merge-into-self error.
// ErrArtistInvalidField wraps a validation failure raised inside the service.
// The message is the validator's own, so the wording a curator sees is the same
// whichever layer refused the value.
func ErrArtistInvalidField(err error) *ArtistError {
	return &ArtistError{
		Code:    CodeArtistInvalidField,
		Message: err.Error(),
	}
}

func ErrArtistMergeSelf() *ArtistError {
	return &ArtistError{
		Code:    CodeArtistMergeSelf,
		Message: "cannot merge an artist with itself",
	}
}
