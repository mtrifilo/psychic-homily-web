package config

import "testing"

// The SeatGeek client id is optional: unset leaves it empty and Load still
// succeeds.
func TestLoadSeatGeekClientID(t *testing.T) {
	for _, want := range []string{"", "client-id"} {
		t.Run("value "+want, func(t *testing.T) {
			t.Setenv(EnvEnvironment, EnvDevelopment)
			t.Setenv(EnvDatabaseURL, "")
			t.Setenv("SEATGEEK_CLIENT_ID", want)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() returned error: %v", err)
			}
			if cfg.SeatGeek.ClientID != want {
				t.Errorf("SeatGeek.ClientID = %q, want %q", cfg.SeatGeek.ClientID, want)
			}
		})
	}
}
