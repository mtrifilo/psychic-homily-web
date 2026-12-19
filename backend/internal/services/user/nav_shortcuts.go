package user

import (
	"encoding/json"
	"fmt"

	authm "psychic-homily-backend/internal/models/auth"
)

// Nav shortcuts persistence. The document shape and its rules live in
// models/auth/nav_shortcuts.go; this file owns storage only.

// SetNavShortcuts replaces the user's stored nav shortcuts and returns the
// stored document. Nothing is normalised today, so the returned document
// equals the argument; it is returned rather than echoed by the caller so the
// response follows this function if that ever stops being true.
//
// REPLACE, not merge: each bar is an ordered list, and the document says
// "default" for a bar by leaving it out. A merge could not tell "leave this
// bar alone" from "put this bar back to its default".
//
// Validation runs here, not only in the handler, so the rule has one home for
// every caller of the interface. Rejections wrap authm.ErrInvalidNavShortcuts,
// which is how the handler tells a bad document from a failed write, and
// nothing reaches the column until they pass.
func (s *UserService) SetNavShortcuts(userID uint, shortcuts *authm.NavShortcuts) (*authm.NavShortcuts, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}
	if err := shortcuts.Validate(); err != nil {
		return nil, err
	}

	encoded, err := json.Marshal(shortcuts)
	if err != nil {
		return nil, fmt.Errorf("failed to encode nav shortcuts: %w", err)
	}
	raw := json.RawMessage(encoded)

	if err := s.upsertPreference(userID, "nav_shortcuts", &raw, func(prefs *authm.UserPreferences) {
		prefs.NavShortcuts = &raw
	}); err != nil {
		return nil, err
	}
	return shortcuts, nil
}

// ClearNavShortcuts resets both bars to their shipped defaults by setting the
// column back to NULL.
//
// updatePreference rather than upsertPreference: a user with no preferences
// row is already at the defaults, so creating one would store a row that says
// what its absence already says. Zero rows affected is success here.
func (s *UserService) ClearNavShortcuts(userID uint) error {
	if s.db == nil {
		return fmt.Errorf("database not initialized")
	}

	var null *json.RawMessage
	_, err := s.updatePreference(userID, "nav_shortcuts", null)
	return err
}
