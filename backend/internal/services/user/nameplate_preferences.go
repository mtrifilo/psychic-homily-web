package user

import (
	"fmt"
	"strings"

	authm "psychic-homily-backend/internal/models/auth"
)

// SetNameplatePreferences writes whichever nameplate preferences the update
// names and returns both as stored.
//
// One INSERT ... ON CONFLICT statement that names only the columns the update
// sets, so that:
//   - a user with no preferences row gets one, and every column the statement
//     does not name (the other nameplate preference included) takes its DDL
//     default, never a Go zero value;
//   - on an existing row only the named columns change;
//   - two first writes racing to create the row both land, because Postgres
//     resolves the conflict rather than a read-then-write in Go.
//
// Raw SQL, not a GORM struct write: GORM treats false as "unset" on a column
// whose tag carries a default, so a struct Create of false on these default-TRUE
// columns would store true.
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

	// Column names come only from this fixed list, never from the caller, so
	// building the statement text from them cannot inject anything.
	columns := []string{"user_id"}
	args := []any{userID}
	var assignments []string
	for _, field := range []struct {
		column string
		value  *bool
	}{
		{"nameplate_motion", update.Motion},
		{"nameplate_pause_button", update.PauseButton},
	} {
		if field.value == nil {
			continue
		}
		columns = append(columns, field.column)
		args = append(args, *field.value)
		assignments = append(assignments, field.column+" = EXCLUDED."+field.column)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(columns)), ", ")

	query := fmt.Sprintf(`
		INSERT INTO user_preferences (%s)
		VALUES (%s)
		ON CONFLICT (user_id) DO UPDATE SET %s, updated_at = NOW()
		RETURNING nameplate_motion, nameplate_pause_button`,
		strings.Join(columns, ", "), placeholders, strings.Join(assignments, ", "))

	var stored authm.NameplatePreferences
	if err := s.db.Raw(query, args...).Row().Scan(&stored.Motion, &stored.PauseButton); err != nil {
		return authm.NameplatePreferences{}, fmt.Errorf("failed to set nameplate preferences: %w", err)
	}
	return stored, nil
}
