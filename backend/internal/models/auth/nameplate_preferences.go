package auth

// NameplatePreferencesUpdate is a partial write to the two nameplate
// preferences. A nil field leaves that preference as stored, which is what lets
// one switch change without the caller knowing the other's value.
type NameplatePreferencesUpdate struct {
	Motion      *bool
	PauseButton *bool
}

// SetsNothing reports an update that names neither preference.
func (u NameplatePreferencesUpdate) SetsNothing() bool {
	return u.Motion == nil && u.PauseButton == nil
}

// NameplatePreferences is the stored state of both nameplate preferences.
type NameplatePreferences struct {
	Motion      bool
	PauseButton bool
}
