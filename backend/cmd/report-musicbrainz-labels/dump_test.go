package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
	"psychic-homily-backend/internal/services/pipeline"
)

const (
	mbChelseaOld  = "00000000-0000-4000-8000-0000000000b1"
	mbUnknown     = "00000000-0000-4000-8000-0000000000b2"
	rgCrimesOld   = "00000000-0000-4000-8000-0000000000b3"
	rgUnknown     = "00000000-0000-4000-8000-0000000000b4"
	rgNoPressings = "00000000-0000-4000-8000-0000000000b5"
)

// forbidRequests fails the test on any request through the transport every
// MusicBrainz client of this command uses.
func forbidRequests(t *testing.T) {
	t.Helper()
	previous := http.DefaultTransport
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		t.Errorf("a request was sent: %s", r.URL)
		return nil, errors.New("no request is allowed")
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
}

// dumpOfAnswers writes the releases standardAnswers serves as a download.
func dumpOfAnswers(t *testing.T) string {
	t.Helper()
	d := mbdumptest.Dump{
		Artists: map[int]string{}, Names: map[int]string{}, Albums: map[int]string{},
		Merged: map[string]int{}, MergedAlbums: map[string]int{},
	}
	next := 0
	rows := map[string]int{}
	rowOf := func(mbid string) (row int, isNew bool) {
		if row, ok := rows[mbid]; ok {
			return row, false
		}
		next++
		rows[mbid] = next
		return next, true
	}
	for album, rg := range map[string]string{"hiss-spun": rgHissSpun, "bloodmoon": rgBloodmoon, "marked-for-death": rgMarked, "may-our-chambers": rgChambers, "for-my-crimes": rgCrimes} {
		group, _ := rowOf(rg)
		d.Albums[group] = rg
		raw, err := json.Marshal(fixtureReleases(t, album, rg))
		require.NoError(t, err)
		var releases []pipeline.MBLabelRelease
		require.NoError(t, json.Unmarshal(raw, &releases))
		for _, r := range releases {
			id, _ := rowOf(r.ID)
			row := mbdumptest.Release{ID: id, MBID: r.ID, Title: r.Title, Album: group}
			switch r.Status {
			case "Official":
				row.Status = mbdumptest.Official
			case "Promotion":
				row.Status = mbdumptest.Promotion
			case "":
			default:
				t.Fatalf("the fixture has no status %q", r.Status)
			}
			for _, c := range r.ArtistCredit {
				artist, _ := rowOf(c.Artist.ID)
				d.Artists[artist], d.Names[artist] = c.Artist.ID, c.Artist.Name
				row.Credits = append(row.Credits, artist)
			}
			for _, li := range r.LabelInfo {
				entry := mbdumptest.ReleaseLabel{}
				if li.CatalogNumber != nil {
					entry.CatalogNumber = *li.CatalogNumber
				}
				if li.Label != nil {
					label, isNew := rowOf(li.Label.ID)
					entry.Label = label
					if isNew {
						types := map[string]int{"": 0, "Original Production": mbdumptest.OriginalProduction}
						typ, ok := types[li.Label.Type]
						if !ok {
							// Types the fixture lacks; labelTypes writes them.
							typ = 100 + len(li.Label.Type)
						}
						d.Labels = append(d.Labels, mbdumptest.Label{ID: label, MBID: li.Label.ID, Name: li.Label.Name, Type: typ, Comment: li.Label.Disambiguation})
					}
				}
				row.Labels = append(row.Labels, entry)
			}
			d.Releases = append(d.Releases, row)
		}
	}
	d.Merged[mbChelseaOld] = rows[mbChelsea]
	d.MergedAlbums[rgCrimesOld] = rows[rgCrimes]
	empty, _ := rowOf(rgNoPressings)
	d.Albums[empty] = rgNoPressings
	for _, mbid := range []string{mbEmma, mbMarissa} {
		artist, _ := rowOf(mbid)
		d.Artists[artist] = mbid
	}
	dir := mbdumptest.Write(t, d)
	types := mbdumptest.ReadTable(t, dir, "label_type")
	for _, name := range []string{"Production", "Imprint", "Distributor", "Holding"} {
		types += strconv.Itoa(100+len(name)) + "\t" + name + "\t\\N\t0\t\\N\t\\N\n"
	}
	mbdumptest.WriteTable(t, dir, "label_type", types)
	return dir
}

// ourSide is a snapshot of three artists and four albums. Hiss Spun and
// Bloodmoon come from an artist; the other two from their release group, since
// the saved pressings do not credit mbEmma or mbMarissa.
func ourSide() *snapshot {
	snap := &snapshot{
		Order:          labelreport.OrderByID,
		Artists:        []labelreport.Artist{{ID: 1, Name: "Chelsea Wolfe", MBID: mbChelsea}, {ID: 2, Name: "Emma Ruth Rundle", MBID: mbEmma}, {ID: 3, Name: "Marissa Nadler", MBID: mbMarissa}},
		Albums:         map[uint]*labelreport.Album{},
		AlbumsByArtist: map[uint][]uint{},
		ReleaseGroups:  map[string]bool{},
		Labels:         []labelreport.LabelHere{{ID: 7, Name: "Sargent House"}, {ID: 8, Name: "Nobody's Label"}},
	}
	addAlbum(snap, 11, 1, rgHissSpun)
	addAlbum(snap, 12, 1, rgBloodmoon)
	addAlbum(snap, 13, 2, rgChambers)
	addAlbum(snap, 14, 3, rgCrimes)
	return snap
}

func addAlbum(snap *snapshot, id, artist uint, releaseGroup string) {
	snap.Albums[id] = &labelreport.Album{ReleaseID: id, Title: "Album", ReleaseGroupID: releaseGroup, ArtistIDs: []uint{artist}, LabelIDsHere: []uint{}}
	snap.AlbumsByArtist[artist] = append(snap.AlbumsByArtist[artist], id)
	snap.ReleaseGroups[releaseGroup] = true
}

func dumpRun(t *testing.T, snap *snapshot, dir string, args ...string) (string, labelreport.Report) {
	t.Helper()
	return dumpRunFrom(t, func() (*snapshot, string, error) { return snap, "test", nil }, dir, args...)
}

func dumpRunFrom(t *testing.T, load snapshotSource, dir string, args ...string) (string, labelreport.Report) {
	t.Helper()
	forbidRequests(t)
	opts, err := parseFlags(append([]string{"--dump", dir, "--out", filepath.Join(t.TempDir(), "report.json")}, args...))
	require.NoError(t, err)
	opts, err = validateOptions(opts)
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, runDumpReport(context.Background(), load, opts, &out), out.String())
	return out.String(), readReport(t, opts.outPath)
}

func readReport(t *testing.T, path string) labelreport.Report {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var report labelreport.Report
	require.NoError(t, json.Unmarshal(raw, &report))
	return report
}

// The same facts give the same report from a download as from MusicBrainz's
// service, the run's own figures, countries, dates and credited names aside.
// The second Bloodmoon pressing credits Converge alone, so neither gives it for
// an album of Chelsea Wolfe's.
func TestDump_SameReportAsMusicBrainz(t *testing.T) {
	answers := map[string]any{
		pageKey(browseByArtist, mbChelsea, 0):        pageBody(t, 6, 0, fixtureReleases(t, "hiss-spun", rgHissSpun), fixtureReleases(t, "bloodmoon", rgBloodmoon)[:1]),
		pageKey(browseByArtist, mbEmma, 0):           pageBody(t, 0, 0),
		pageKey(browseByArtist, mbMarissa, 0):        pageBody(t, 0, 0),
		pageKey(browseByReleaseGroup, rgChambers, 0): pageBody(t, 6, 0, fixtureReleases(t, "may-our-chambers", "")),
		pageKey(browseByReleaseGroup, rgCrimes, 0):   pageBody(t, 5, 0, fixtureReleases(t, "for-my-crimes", "")),
	}
	cache, err := openPageCache(filepath.Join(t.TempDir(), "cache"), fakeSource, &bytes.Buffer{})
	require.NoError(t, err)
	fake := &fakePages{answers: answers}
	livePath := filepath.Join(t.TempDir(), "live.json")
	_, err = publish(collect(context.Background(), ourSide(), 0, fake.pages(), cache, &bytes.Buffer{}), time.Now(), livePath, &bytes.Buffer{})
	require.NoError(t, err)
	live := readReport(t, livePath)
	require.Equal(t, 4, live.Albums.WithLabel)
	require.Equal(t, 2, live.Albums.FoundByAlbumBrowse)

	text, got := dumpRun(t, ourSide(), dumpOfAnswers(t))
	assert.Zero(t, got.Run.HTTPRequests)
	assert.Contains(t, text, "HTTP requests sent:          0 ")

	comparable := func(r labelreport.Report) labelreport.Report {
		r.Run = labelreport.RunStats{}
		for i := range r.AlbumDetail {
			for j := range r.AlbumDetail[i].Pressings {
				p := &r.AlbumDetail[i].Pressings[j]
				p.Country, p.Date = "", ""
				for k := range p.Credits {
					p.Credits[k].Name = ""
				}
			}
		}
		return r
	}
	assert.Equal(t, comparable(live), comparable(got))
	assert.Equal(t, live.Run.ArtistsDone, got.Run.ArtistsDone)
	assert.Equal(t, live.Run.AlbumBrowsesNeeded, got.Run.AlbumBrowsesNeeded)
	assert.Equal(t, live.Run.CoveredArtistIDs, got.Run.CoveredArtistIDs)
}

func TestDump_FollowsMergedIDsAndCountsUnknownOnes(t *testing.T) {
	snap := ourSide()
	snap.Artists[0].MBID = mbChelseaOld
	snap.Artists[1].MBID = mbUnknown
	snap.Albums[14].ReleaseGroupID = rgCrimesOld
	snap.ReleaseGroups[rgCrimesOld] = true
	addAlbum(snap, 15, 3, rgUnknown)
	addAlbum(snap, 16, 3, rgNoPressings)

	text, got := dumpRun(t, snap, dumpOfAnswers(t))
	lookups := map[uint]labelreport.Lookup{}
	for _, a := range got.AlbumDetail {
		lookups[a.ReleaseID] = a.Lookup
	}
	assert.Equal(t, map[uint]labelreport.Lookup{
		11: labelreport.LookupArtistBrowse, 12: labelreport.LookupArtistBrowse, 13: labelreport.LookupAlbumBrowse,
		14: labelreport.LookupAlbumBrowse, 15: labelreport.LookupFailed, 16: labelreport.LookupAlbumBrowse,
	}, lookups)
	assert.Equal(t, 1, got.Albums.Failed, "an id the download lacks is not an album without pressings")
	assert.Equal(t, 1, got.Albums.NotFound)
	assert.Equal(t, 4, got.Albums.WithLabel)
	require.Len(t, got.Run.ArtistsFailed, 1)
	assert.Equal(t, uint(2), got.Run.ArtistsFailed[0].ArtistID)
	require.NotNil(t, got.Run.Download)
	assert.Equal(t, 1, got.Run.Download.MergedArtistIDs)
	assert.Equal(t, 1, got.Run.Download.MergedReleaseGroupIDs)
	assert.Contains(t, text, "a rerun with it changes nothing")
	assert.NotContains(t, text, "--cache-dir")
}

// The merged ids counted are those of the artists covered.
func TestDump_LimitLeavesOutOtherArtistsMergedIDs(t *testing.T) {
	snap := ourSide()
	snap.Artists[0].MBID = mbChelseaOld
	snap.Albums[14].ReleaseGroupID = rgCrimesOld
	_, got := dumpRun(t, snap, dumpOfAnswers(t), "--limit", "2")
	assert.Equal(t, 3, got.Albums.WithLabel)
	assert.Equal(t, 1, got.Run.Download.MergedArtistIDs)
	assert.Zero(t, got.Run.Download.MergedReleaseGroupIDs)
}

func TestNewMusicBrainzAPI_RefusesADumpRun(t *testing.T) {
	_, _, err := newMusicBrainzAPI(options{dumpDir: "d"}, &pipeline.DeclineStats{})
	assert.ErrorContains(t, err, "--dump sends nothing")
}

// An earlier report stands in for the database: the second run covers the same
// artists and albums, in the same order, and says how much it leaves out.
func TestDump_FromAnEarlierReport(t *testing.T) {
	dir := dumpOfAnswers(t)
	snap := ourSide()
	snap.Artists[0], snap.Artists[2] = snap.Artists[2], snap.Artists[0]
	snap.Order, snap.RankedAt = labelreport.OrderByNextShow, time.Date(2026, 12, 24, 1, 2, 3, 0, time.UTC)
	snap.Upcoming = map[uint]bool{1: true, 3: true}
	snap.AlbumsWithoutBrowsableArtist = 4
	first := filepath.Join(t.TempDir(), "first.json")
	_, direct := dumpRun(t, snap, dir, "--limit", "2", "--order", "next-show")
	direct.Run.Database = "db\x1b[2J\nforged"
	raw, err := json.Marshal(direct)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(first, raw, 0o644))

	text, again := dumpRunFrom(t, reportSource(first), dir, "--from-report", first)
	assert.Equal(t, []uint{3, 2}, again.Run.CoveredArtistIDs)
	assert.Equal(t, 3, again.Run.ArtistsWithMBID)
	assert.Zero(t, again.Run.ArtistsBeyondLimit, "no --limit was given")
	assert.Equal(t, 1, again.Run.ArtistsNotInEarlierReport)
	assert.True(t, again.Partial)
	assert.Equal(t, direct.Run.ArtistOrder, again.Run.ArtistOrder)
	assert.Equal(t, direct.Run.NextShowRankedAt, again.Run.NextShowRankedAt)
	assert.Equal(t, 4, again.Run.AlbumsWithoutBrowsableArtist)
	require.NotNil(t, direct.Run.ArtistsWithUpcomingShow)
	assert.Equal(t, direct.Run.ArtistsWithUpcomingShow, again.Run.ArtistsWithUpcomingShow)
	assert.Equal(t, direct.Run.CoveredArtistsWithUpcomingShow, again.Run.CoveredArtistsWithUpcomingShow)
	assert.Contains(t, text, "forged, as the report of ")
	assert.NotContains(t, text, "\x1b", "an earlier report's text cannot drive the terminal")
	assert.NotContains(t, text, "\nforged")
	direct.Run, again.Run = labelreport.RunStats{}, labelreport.RunStats{}
	assert.Equal(t, direct, again)

	for name, content := range map[string]string{"not JSON": "artists", "another JSON": `{"artists":[]}`} {
		bad := filepath.Join(t.TempDir(), "bad.json")
		require.NoError(t, os.WriteFile(bad, []byte(content), 0o644))
		_, _, err := reportSource(bad)()
		assert.ErrorContains(t, err, bad, name)
	}
}

func TestDumpFlags(t *testing.T) {
	for args, wantErr := range map[string]string{
		"--dump d":                                 "",
		"--dump d --limit 5 --order next-show":     "",
		"--dump d --env .env.x":                    "",
		"--dump d --from-report r.json":            "",
		"--dump=":                                  "--dump needs the directory",
		"--dump= --cache-dir c":                    "--dump needs the directory",
		"--dump d --from-report=":                  "--from-report needs the JSON file",
		"--from-report r.json --cache-dir c":       "--from-report goes with --dump",
		"--dump d --cache-dir c":                   "--cache-dir does not go with --dump",
		"--dump d --pace 5s":                       "--pace does not go with --dump",
		"--dump d --musicbrainz-base-url=":         "--musicbrainz-base-url does not go with --dump",
		"--dump d --from-report r.json --limit 0":  "--limit does not go with --from-report",
		"--dump d --from-report r.json --order id": "--order does not go with --from-report",
		"--dump d --from-report r.json --env e":    "--env does not go with --from-report",
		"dump d --cache-dir c":                     "unexpected argument",
		"--limit 5":                                "--cache-dir <directory> is required",
	} {
		opts, err := parseFlags(append([]string{"--out", "o.json"}, strings.Fields(args)...))
		if err == nil {
			_, err = validateOptions(opts)
		}
		if wantErr == "" {
			assert.NoError(t, err, args)
		} else {
			assert.ErrorContains(t, err, wantErr, args)
		}
	}
}

// A run over a download reads the database as a run against MusicBrainz does
// and changes no row.
func (s *ReportSuite) TestDump_FromTheDatabase() {
	sd := s.seed()
	before := s.rowCounts()
	_, got := dumpRunFrom(s.T(), databaseSource(s.db, labelreport.OrderByID, "test db"), dumpOfAnswers(s.T()))
	s.Equal("test db", got.Run.Database)
	s.Equal([]uint{sd.chelsea, sd.emma, sd.marissa, sd.converge}, got.Run.CoveredArtistIDs)
	s.Equal(6, got.Albums.Covered)
	s.Equal(6, got.Albums.WithLabel)
	s.False(got.Partial)
	s.Equal(before, s.rowCounts(), "no row changed")
}
