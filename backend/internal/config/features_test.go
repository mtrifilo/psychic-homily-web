package config

import "testing"

// Each hidden-feature switch is off unless the environment turns it on; a
// value that is not a boolean leaves it off, and one switch never moves the
// other.
func TestLoadHiddenFeatureSwitches(t *testing.T) {
	cases := []struct {
		discussions, fieldNotes string
		want                    FeaturesConfig
	}{
		{"", "", FeaturesConfig{}},
		{"false", "not-a-bool", FeaturesConfig{}},
		{"true", "", FeaturesConfig{Discussions: true}},
		{"", "1", FeaturesConfig{FieldNotes: true}},
		{"TRUE", "t", FeaturesConfig{Discussions: true, FieldNotes: true}},
	}
	for _, c := range cases {
		t.Run(c.discussions+"/"+c.fieldNotes, func(t *testing.T) {
			t.Setenv(EnvEnvironment, EnvDevelopment)
			t.Setenv(EnvDatabaseURL, "")
			t.Setenv(EnvDiscussionsEnabled, c.discussions)
			t.Setenv(EnvFieldNotesEnabled, c.fieldNotes)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() returned error: %v", err)
			}
			if cfg.Features != c.want {
				t.Errorf("%s=%q %s=%q: Features = %+v, want %+v",
					EnvDiscussionsEnabled, c.discussions, EnvFieldNotesEnabled, c.fieldNotes, cfg.Features, c.want)
			}
		})
	}
}
