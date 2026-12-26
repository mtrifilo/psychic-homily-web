package main

import "testing"

// Entries the service would refuse must fail before anything is written.
func TestValidateLineupInput_Entries(t *testing.T) {
	cases := []struct {
		name  string
		entry LineupArtistInput
		ok    bool
	}{
		{"text only", LineupArtistInput{Artist: "Jane Doe", TextOnly: true}, true},
		{"text only with a kind", LineupArtistInput{Artist: "Jane Doe", TextOnly: true, ActKind: "Comedy"}, true},
		{"text only with no name", LineupArtistInput{Artist: " ", TextOnly: true}, false},
		{"a kind on an artist", LineupArtistInput{Artist: "Some Band", ActKind: "Comedy"}, false},
		{"cancelled with a source", LineupArtistInput{Artist: "Some Band", CancelledSourceURL: "https://example.com/news"}, true},
		{"cancelled with no real URL", LineupArtistInput{Artist: "Some Band", CancelledSourceURL: "the news"}, false},
		{"cancelled with a blank source", LineupArtistInput{Artist: "Some Band", CancelledSourceURL: " "}, false},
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

func TestLineupRequest_CarriesTheCancelledMark(t *testing.T) {
	const source = "https://example.com/news"
	req := lineupRequest(7, LineupArtistInput{Artist: "Some Band", CancelledSourceURL: source})
	if req.CancelledSourceURL == nil || *req.CancelledSourceURL != source {
		t.Errorf("CancelledSourceURL = %v, want %q", req.CancelledSourceURL, source)
	}
	if req := lineupRequest(7, LineupArtistInput{Artist: "Some Band"}); req.CancelledSourceURL != nil {
		t.Errorf("an act with no mark is sent %q", *req.CancelledSourceURL)
	}
}
