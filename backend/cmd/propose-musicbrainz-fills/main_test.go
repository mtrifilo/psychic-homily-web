package main

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

const spotifyA = "https://open.spotify.com/artist/AAAAAAAAAAAAAAAAAAAAAA"

func TestDrawSample(t *testing.T) {
	entriesOf := func(upcoming, others int) []fills.Entry {
		var es []fills.Entry
		at := time.Date(2027, 1, 5, 20, 0, 0, 0, time.UTC)
		for i := range upcoming + others {
			e := fills.Entry{ArtistID: uint(i + 1), Place: fills.Place{Status: fills.Proposed}}
			if i < upcoming {
				e.NextShow = &at
			}
			es = append(es, e)
		}
		return append(es, fills.Entry{ArtistID: 9999, Place: fills.Place{Status: fills.Set}})
	}
	for _, tc := range []struct{ upcoming, others, wantUpcoming, wantOthers int }{
		{200, 200, 25, 25}, {10, 200, 10, 40}, {200, 0, 50, 0}, {200, 10, 40, 10}, {3, 4, 3, 4}, {0, 0, 0, 0},
	} {
		entries := entriesOf(tc.upcoming, tc.others)
		s := drawSample(entries, sampleSize)
		upcoming, seen := 0, map[uint]bool{}
		for _, e := range s.Entries {
			seen[e.ArtistID] = true
			if e.NextShow != nil {
				upcoming++
			}
		}
		assert.Equal(t, tc.wantUpcoming, upcoming, "%+v", tc)
		assert.Len(t, seen, tc.wantUpcoming+tc.wantOthers, "nobody is drawn twice")
		assert.NotContains(t, seen, uint(9999), "an artist without a proposal is not drawn")
		for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
			entries[i], entries[j] = entries[j], entries[i]
		}
		assert.Equal(t, s, drawSample(entries, sampleSize), "another order of shows is the same draw")
	}
}

func TestParseOptions(t *testing.T) {
	opts, err := parseOptions([]string{"--dump", "d", "--out", "o", "--env", "e"})
	require.NoError(t, err)
	assert.Equal(t, options{envFile: "e", dumpDir: "d", outPath: "o"}, opts)
	for want, args := range map[string][]string{
		"--env":               {"--dump", "d", "--out", "o"},
		"--dump":              {"--env", "e", "--out", "o"},
		"--out":               {"--env", "e", "--dump", "d"},
		"unexpected argument": {"--env", "e", "--dump", "d", "stray", "--out", "o"},
		"not defined":         {"--env", "e", "--dump", "d", "--out", "o", "--confirm"},
	} {
		_, err := parseOptions(args)
		assert.ErrorContains(t, err, want)
	}
}
