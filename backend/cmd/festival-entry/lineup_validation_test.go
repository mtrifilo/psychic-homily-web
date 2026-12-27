package main

import "testing"

// Entries the service would refuse must fail before anything is written.
func TestValidateLineupInput_TextOnlyEntries(t *testing.T) {
	cases := []struct {
		name  string
		entry LineupArtistInput
		ok    bool
	}{
		{"text only", LineupArtistInput{Artist: "Jane Doe", TextOnly: true}, true},
		{"text only with a kind", LineupArtistInput{Artist: "Jane Doe", TextOnly: true, ActKind: "Comedy"}, true},
		{"text only with no name", LineupArtistInput{Artist: " ", TextOnly: true}, false},
		{"a kind on an artist", LineupArtistInput{Artist: "Some Band", ActKind: "Comedy"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateLineupInput(&FestivalInput{Name: "Fest", Lineup: []LineupArtistInput{tc.entry}})
			if (err == nil) != tc.ok {
				t.Errorf("validateLineupInput = %v, want ok %v", err, tc.ok)
			}
		})
	}
}
