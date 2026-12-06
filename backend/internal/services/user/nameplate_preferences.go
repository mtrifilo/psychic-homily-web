package user

import (
	"fmt"

	authm "psychic-homily-backend/internal/models/auth"
)

// SetNameplatePreferences writes whichever nameplate preferences the update
// names and returns both as stored.
//
// The row is ensured first, so a user with no preferences row gets one whose
// every column (the unsent nameplate preference included) holds its default,
// never a Go zero value. That ensure is a GORM struct Create, which sends each
// column's gorm tag default rather than leaving it to the DDL, so the gorm
// default tags on UserPreferences must match the migration's defaults; a test
// pins both layers. The UPDATE then changes only
// the named columns: COALESCE keeps the stored value for a nil field. Two first
// writes racing both land, because the ensure cannot fail on the other's row
// and each UPDATE leaves the other's column alone.
//
// SQL rather than a GORM struct write: GORM treats false as "unset" on a column
// whose tag carries a default, so a struct Create of false on these default-TRUE
// columns would store true.
//
// An update naming neither preference is an error rather than a no-op: the
// handler rejects it first, so reaching here with one is a caller defect.
func (s *UserService) SetNameplatePreferences(
	userID uint,
	update authm.NameplatePreferencesUpdate,
) (authm.NameplatePreferences, error) {
	if s.db == nil {
		return authm.NameplatePreferences{}, fmt.Errorf("database not initialized")
	}
	if update.SetsNothing() {
		return authm.NameplatePreferences{}, fmt.Errorf("no nameplate preference to set")
	}

	if err := ensureUserPreferencesRow(s.db, userID); err != nil {
		return authm.NameplatePreferences{}, err
	}

	var stored authm.NameplatePreferences
	err := s.db.Raw(`
		UPDATE user_preferences SET
			nameplate_motion = COALESCE(?, nameplate_motion),
			nameplate_pause_button = COALESCE(?, nameplate_pause_button),
			updated_at = NOW()
		WHERE user_id = ?
		RETURNING nameplate_motion, nameplate_pause_button`,
		update.Motion, update.PauseButton, userID,
	).Row().Scan(&stored.Motion, &stored.PauseButton)
	if err != nil {
		return authm.NameplatePreferences{}, fmt.Errorf("failed to set nameplate preferences: %w", err)
	}
	return stored, nil
}
