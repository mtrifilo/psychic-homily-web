package mbtool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/testutil/netguard"
	"psychic-homily-backend/internal/utils"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

func TestAccountOf(t *testing.T) {
	for _, same := range [][]string{
		{"https://luna.bandcamp.com", "http://Luna.bandcamp.com/", "https://luna.bandcamp.com/music"},
		{"https://open.spotify.com/artist/4QtHE540?si=x", "https://open.spotify.com/intl-de/artist/4QtHE540/", "https://open.spotify.com/embed/artist/4QtHE540"},
		{"https://www.instagram.com/Luna/", "https://instagram.com/luna?hl=en"},
		{"https://twitter.com/luna", "https://x.com/Luna/status/1"},
		{"https://www.facebook.com/luna", "https://m.facebook.com/Luna/", "https://www.facebook.com/pg/luna/about"},
		{"https://www.youtube.com/@Luna", "https://youtube.com/@luna/videos"},
		{"https://www.luna.example/", "http://luna.example?utm_source=x&fbclid=y"},
		{"https://luna.example/artist?b=2&a=1", "https://luna.example/artist?a=1&b=2"},
	} {
		want, ok := AccountOf(same[0])
		require.True(t, ok, same[0])
		for _, link := range same[1:] {
			got, ok := AccountOf(link)
			require.True(t, ok, link)
			assert.Equal(t, want, got, link)
		}
	}
	for _, different := range [][2]string{
		{"https://open.spotify.com/artist/4QtHE540", "https://open.spotify.com/artist/4qthe540"},
		{"https://luna.bandcamp.com", "https://lunaband.bandcamp.com"},
		{"https://luna.example/us", "https://luna.example/uk"},
		{"https://site.example/artist.php?id=5", "https://site.example/artist.php?id=9"},
	} {
		a, _ := AccountOf(different[0])
		b, _ := AccountOf(different[1])
		assert.NotEqual(t, a, b, different[0])
	}
	for _, nobody := range []string{
		"", "luna", "javascript:alert(1)", "https://", "https://bandcamp.com/luna",
		"https://alabel.bandcamp.com/album/luna", "https://open.spotify.com/album/4QtHE540", "https://open.spotify.com/",
		"https://open.spotify.com/user/artist/playlist/x",
		"https://www.instagram.com/p/abc/", "https://www.instagram.com/", "https://www.instagram.com/accounts/login/", "https://www.facebook.com/pg/", "https://www.facebook.com/profile.php?id=1",
		"https://youtu.be/abc", "https://www.youtube.com/watch?v=abc", "https://music.youtube.com/channel/UCabc",
	} {
		_, ok := AccountOf(nobody)
		assert.False(t, ok, nobody)
	}
}

func TestLoadNamedEnv_MustNameTheDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", "the shell's")
	t.Setenv("ENVIRONMENT", "")
	file := filepath.Join(t.TempDir(), "env")
	require.NoError(t, os.WriteFile(file, []byte("ENVIRONMENT=stage\n"), 0o600))
	assert.ErrorContains(t, LoadNamedEnv(file, "DATABASE_URL"), "sets no DATABASE_URL")
	assert.Empty(t, os.Getenv("ENVIRONMENT"), "a refused file changes nothing")

	require.NoError(t, os.WriteFile(file, []byte("DATABASE_URL=the-file's\nENVIRONMENT=stage\n"), 0o600))
	require.NoError(t, LoadNamedEnv(file, "DATABASE_URL"))
	assert.Equal(t, "the-file's", os.Getenv("DATABASE_URL"))
}

func TestLoadNamedEnv_NeedsEveryRequiredValue(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://shell/db")
	t.Setenv("ENVIRONMENT", "development")
	dir := t.TempDir()
	load := func(path string) error { return LoadNamedEnv(path, "DATABASE_URL", "ENVIRONMENT") }
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	require.Error(t, load(filepath.Join(dir, "none")))
	require.ErrorContains(t, load(write("no-url", "ENVIRONMENT=test\n")), "sets no DATABASE_URL")
	require.ErrorContains(t, load(write("no-env", "DATABASE_URL=postgres://file/db\n")), "sets no ENVIRONMENT")
	assert.NotContains(t, load(write("bad", "s3cret value without equals\n")).Error(), "s3cret")
	require.NoError(t, load(write("good", "DATABASE_URL=postgres://file/db\nENVIRONMENT=production\n")))
	assert.Equal(t, "postgres://file/db", os.Getenv("DATABASE_URL"), "the named file wins")
	assert.Equal(t, "production", os.Getenv("ENVIRONMENT"))
}

func TestWriteReport_ShowsInvisibleCharacters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	name := "A\u202eB\u0085C\U000e0041"
	require.NoError(t, WriteReport(path, map[string]string{"name": name}))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `A\u202eB\u0085C\udb40\udc41`)
	var back map[string]string
	require.NoError(t, json.Unmarshal(raw, &back))
	assert.Equal(t, name, back["name"])
}

func TestWriteReport_LeavesNothingBehindWhenItFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	require.Error(t, WriteReport(path, func() {}), "a function cannot be written as JSON")
	assert.NoFileExists(t, path)

	require.NoError(t, os.WriteFile(path, []byte("kept"), 0o600))
	require.Error(t, WriteReport(path, "new"))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "kept", string(raw), "a file that exists is never overwritten")
}

func TestCheckOutPath(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, CheckOutPath(filepath.Join(dir, "new.json")))
	existing := filepath.Join(dir, "old.json")
	require.NoError(t, os.WriteFile(existing, nil, 0o600))
	assert.ErrorContains(t, CheckOutPath(existing), "already exists")
	assert.ErrorContains(t, CheckOutPath(filepath.Join(dir, "none", "new.json")), "does not exist")
}

func TestCountryDiffers(t *testing.T) {
	for _, tc := range []struct {
		ours Place
		iso  string
		want bool
	}{
		{Place{Country: "Germany"}, "DE", false},
		{Place{Country: "Germany"}, "US", true},
		{Place{City: "Portland", State: "OR"}, "CA", true},
		{Place{City: "Portland"}, "CA", false},
		{Place{City: "Saskatoon", State: "sk"}, "CA", false},
		{Place{City: "Bratislava", State: "SK", Country: "Slovakia"}, "CA", true},
		{Place{City: "Ponce", Country: "US"}, "PR", false},
		{Place{City: "Ponce", State: "PR", Country: "US"}, "US", false},
		{Place{City: "Ponce", State: "PR"}, "DO", true},
		{Place{City: "Portland", State: "OR", Country: "US"}, "PR", true},
	} {
		assert.Equal(t, tc.want, CountryDiffers(tc.ours, tc.iso), "%+v", tc)
	}
}

func TestLinkColumns(t *testing.T) {
	handle, blank, broken := " @luna ", "  ", "no address"
	columns := map[string]LinkColumn{}
	for _, c := range LinkColumns(catalogm.Social{Instagram: &handle, Spotify: &blank, Bandcamp: &broken}) {
		columns[c.Field] = c
	}
	require.Len(t, columns, len(utils.SocialFieldLabels), "every link column of an artist")
	assert.Equal(t, LinkColumn{Field: "instagram", Value: "@luna", URL: "https://instagram.com/luna"}, columns["instagram"])
	assert.Equal(t, LinkColumn{Field: "spotify"}, columns["spotify"], "a blank value is empty")
	assert.Equal(t, LinkColumn{Field: "bandcamp", Value: "no address"}, columns["bandcamp"])
}
