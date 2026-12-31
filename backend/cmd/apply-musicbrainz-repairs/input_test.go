package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadInputRefusesWhatWeWouldNotStore(t *testing.T) {
	const good = `{"id":1,"name":"Nimbus","mbid":"abcdef00-0000-4000-8000-000000000001","releases":[5],"place_before":[null,null,"US"],` +
		`"place_after":["Chicago","IL","United States"],"links":{"website":["https://old.example",null]},"match":"m","why":"w","desc":"d","soon":null,"mixed":true}`
	const second = `{"id":%d,"name":"Cirrus","mbid":"abcdef00-0000-4000-8000-000000000001","releases":%s,"place_before":[null,null,null],"place_after":[null,null,null],"links":{%s}}`
	with := func(releases, links string) string {
		return good + "," + fmt.Sprintf(second, 2, releases, links)
	}
	alone := func(place, links string) string {
		return `{"id":2,"name":"Cirrus","mbid":"abcdef00-0000-4000-8000-000000000001","releases":[],"place_before":[null,null,"XE"],"place_after":` + place + `,"links":{` + links + `}}`
	}
	for name, c := range map[string]struct{ doc, reason string }{
		"good":                    {good, ""},
		"odd country that stays":  {alone(`["Leeds",null,"XE"]`, ``), ""},
		"numbered facebook page":  {alone(`[null,null,"XE"]`, `"facebook":[null,"https://www.facebook.com/profile.php?id=12"]`), ""},
		"unknown field":           {good[:len(good)-1] + `,"note":1}`, "unknown field"},
		"no artist":               {``, "has no artist"},
		"artist twice":            {good + "," + good, "the artist is there twice"},
		"release twice":           {with(`[5]`, ``), "release 5 is already listed for artist 1"},
		"same link for two":       {alone(`[null,null,"XE"]`, `"facebook":[null,"https://facebook.com/x"]`) + "," + fmt.Sprintf(second, 3, `[]`, `"facebook":[null,"https://www.facebook.com/x"]`), "artist 2 would get the same link"},
		"link moves to another":   {alone(`[null,null,"XE"]`, `"facebook":["https://facebook.com/x",null]`) + "," + fmt.Sprintf(second, 3, `[]`, `"facebook":[null,"https://www.facebook.com/x"]`), "artist 3 would get this link"},
		"no releases":             {with(`null`, ``), "it lacks"},
		"no link field":           {with(`[]`, `"city":["a","b"]`), "no link field"},
		"no change":               {with(`[]`, `"website":[null,null]`), "stays the same"},
		"empty string":            {with(`[]`, `"website":["https://a.example",""]`), "is empty or has space"},
		"blank before":            {with(`[]`, `"website":["","https://a.example"]`), "is blank"},
		"link on the wrong field": {with(`[]`, `"spotify":[null,"https://a.example"]`), "Spotify"},
		"query":                   {with(`[]`, `"facebook":[null,"https://www.facebook.com/profile.php?id=12&x=1"]`), "query"},
		"place in part":           {alone(`["Leeds"]`, ``), "a place has to be"},
		"state by name":           {alone(`["Chicago","Illinois","United States"]`, ``), "we store the state"},
		"country by code":         {alone(`["Chicago","IL","US"]`, ``), "we store the country"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "plan.json")
			require.NoError(t, os.WriteFile(path, []byte("["+c.doc+"]"), 0o600))
			in, err := readInput(path)
			if c.reason == "" {
				require.NoError(t, err)
				assert.NotEmpty(t, in.digest)
				return
			}
			assert.ErrorContains(t, err, c.reason)
		})
	}
}

func TestPageOfKnowsANumberedFacebookPage(t *testing.T) {
	want, ok := pageOf("https://www.facebook.com/profile.php?id=12")
	require.True(t, ok)
	for _, link := range []string{"https://facebook.com/profile.php?id=12", "http://m.facebook.com/profile.php?ref=x&id=12", "https://www.facebook.com/profile.php/?id=12"} {
		got, ok := pageOf(link)
		assert.True(t, ok, link)
		assert.Equal(t, want, got, link)
	}
	for _, link := range []string{"https://www.facebook.com/profile.php", "https://www.facebook.com/profile.php?id=x", "https://example.com/profile.php?id=12"} {
		got, _ := pageOf(link)
		assert.NotEqual(t, want, got, link)
	}
}

func TestParseOptions(t *testing.T) {
	for _, c := range []struct {
		args   []string
		reason string
	}{
		{[]string{"--env", "e", "--repairs", "p"}, ""},
		{[]string{"--env", "e", "--undo", "r"}, ""},
		{[]string{"--env", "e"}, "give one of"},
		{[]string{"--env", "e", "--repairs", "p", "--undo", "r"}, "give one of"},
		{[]string{"--env", "e", "--removals", "l"}, ""},
		{[]string{"--env", "e", "--removals", "l", "--undo", "r"}, "give one of"},
		{[]string{"--env", "e", "--removals", "l", "--clear-derived", "players"}, "goes with --repairs"},
		{[]string{"--repairs", "p"}, "--env is required"},
		{[]string{"--env", "e", "--repairs", "p", "--confirm"}, "--expect-plan"},
		{[]string{"--env", "e", "--undo", "r", "--clear-derived", "marks"}, "goes with --repairs"},
		{[]string{"--env", "e", "--repairs", "p", "--clear-derived", "photos"}, "none of players,marks,members"},
	} {
		_, err := parseOptions(c.args)
		if c.reason == "" {
			assert.NoError(t, err, c.args)
		} else {
			assert.ErrorContains(t, err, c.reason, c.args)
		}
	}
	o, err := parseOptions([]string{"--env", "e", "--repairs", "p", "--clear-derived", "members,players"})
	require.NoError(t, err)
	assert.Equal(t, []string{clearPlayers, clearMembers}, o.clear, "one order, so one digest")
}
