package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/testutil/netguard"
)

func TestMain(m *testing.M) { os.Exit(netguard.RefuseNonLoopbackNetwork(m)) }

const (
	personID    = "10000000-0000-4000-8000-000000000001"
	bandID      = "10000000-0000-4000-8000-000000000002"
	bandOldID   = "10000000-0000-4000-8000-0000000000a2"
	personOldID = "10000000-0000-4000-8000-0000000000a1"
	aliasID     = "10000000-0000-4000-8000-000000000003"
	drummerID   = "10000000-0000-4000-8000-000000000004"
	unknownID   = "10000000-0000-4000-8000-00000000dead"
)

// facts are the same relations as the download and as MusicBrainz's service
// gives them.
var facts = mbdumptest.Dump{
	Artists: map[int]string{1: personID, 2: bandID, 3: aliasID, 4: drummerID},
	Merged:  map[string]int{bandOldID: 2, personOldID: 1},
	Links: []mbdumptest.Link{
		{Kind: mbdumptest.MemberOfBand, A: 1, B: 2, Ended: true},
		{Kind: mbdumptest.MemberOfBand, A: 1, B: 2},
		{Kind: mbdumptest.MemberOfBand, A: 4, B: 2},
		{Kind: mbdumptest.IsPerson, A: 3, B: 1},
		{Kind: mbdumptest.Married, A: 1, B: 4},
	},
}

// beforeExport is earlier than the fixture's export time.
var beforeExport = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// musicBrainz answers artist lookups from facts in place of the network, and
// records what was asked.
type musicBrainz struct {
	mu       sync.Mutex
	requests []string
}

func (m *musicBrainz) RoundTrip(r *http.Request) (*http.Response, error) {
	m.mu.Lock()
	m.requests = append(m.requests, r.URL.String())
	m.mu.Unlock()
	names := map[int]string{mbdumptest.MemberOfBand: "member of band", mbdumptest.IsPerson: "is person", mbdumptest.Married: "married"}
	asked := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	row := facts.Merged[asked]
	for id, gid := range facts.Artists {
		if gid == asked {
			row = id
		}
	}
	answer := func(status int, body string) *http.Response {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
	}
	if row == 0 {
		return answer(http.StatusNotFound, `{"error":"Not Found"}`), nil
	}
	var rels []string
	for _, l := range facts.Links {
		peer := 0
		switch row {
		case l.A:
			peer = l.B
		case l.B:
			peer = l.A
		default:
			continue
		}
		rels = append(rels, fmt.Sprintf(`{"type":%q,"ended":%t,"artist":{"id":%q}}`, names[l.Kind], l.Ended, facts.Artists[peer]))
	}
	return answer(http.StatusOK, `{"relations":[`+strings.Join(rels, ",")+`]}`), nil
}

func fakeMusicBrainz(t *testing.T) *musicBrainz {
	t.Helper()
	fake := &musicBrainz{}
	previous := http.DefaultTransport
	http.DefaultTransport = fake
	t.Cleanup(func() { http.DefaultTransport = previous })
	return fake
}

func reset(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Exec("TRUNCATE artists, artist_relationships CASCADE").Error)
}

func artist(t *testing.T, db *gorm.DB, name, mbid string) uint {
	t.Helper()
	slug := strings.ToLower(strings.ReplaceAll(name, " ", "-"))
	a := catalogm.Artist{Name: name, Slug: &slug}
	if mbid != "" {
		a.MusicBrainzArtistID = &mbid
	}
	require.NoError(t, db.Create(&a).Error)
	return a.ID
}

// links returns every stored link by artist name, with its evidence.
func links(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var out []string
	require.NoError(t, db.Raw(`
		SELECT r.relationship_type || ': ' || LEAST(a.name, b.name) || ' / ' || GREATEST(a.name, b.name) || ' ' || COALESCE(r.detail::text, '')
		FROM artist_relationships r
		JOIN artists a ON a.id = r.source_artist_id
		JOIN artists b ON b.id = r.target_artist_id
		ORDER BY 1`).Scan(&out).Error)
	return out
}

func fromDump(dir string) options { return options{fromDump: true, dumpDir: dir} }

func confirmed(dir, digest string) options {
	return options{fromDump: true, dumpDir: dir, confirm: true, expectPlan: digest}
}

var digestLine = regexp.MustCompile(`Plan digest: (\S+)`)

func dryRun(t *testing.T, db *gorm.DB, dir string) (report, digest string) {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, run(context.Background(), db, "test", fromDump(dir), &out))
	m := digestLine.FindStringSubmatch(out.String())
	require.NotNil(t, m, out.String())
	return out.String(), m[1]
}

func TestFromDump(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()
	db := td.DB
	discard := io.Discard

	t.Run("gives the links MusicBrainz's service gives and sends it nothing", func(t *testing.T) {
		seeds := map[string]func(){
			"current ids": func() {
				artist(t, db, "Person", personID)
				artist(t, db, "Band", bandID)
				artist(t, db, "Alias", aliasID)
				artist(t, db, "Drummer", drummerID)
			},
			"a merged id": func() {
				artist(t, db, "Person", personID)
				artist(t, db, "Band", bandOldID)
			},
			"an id two artists share, on both sides": func() {
				artist(t, db, "Person One", personID)
				artist(t, db, "Person Two", personID)
				artist(t, db, "Band One", bandID)
				artist(t, db, "Band Two", bandID)
			},
			"an unknown id": func() {
				artist(t, db, "Person", personID)
				artist(t, db, "Band", bandID)
				artist(t, db, "Unknown", unknownID)
			},
		}
		for name, seed := range seeds {
			t.Run(name, func(t *testing.T) {
				fake := fakeMusicBrainz(t)
				reset(t, db)
				seed()
				require.NoError(t, run(context.Background(), db, "test", options{confirm: true}, discard))
				want := links(t, db)
				require.NotEmpty(t, want)
				require.NotEmpty(t, fake.requests, "the run without --dump sends through the recorded transport")

				fake.requests = nil
				dir := mbdumptest.Write(t, facts)
				require.NoError(t, db.Exec("DELETE FROM artist_relationships").Error)
				_, digest := dryRun(t, db, dir)
				require.NoError(t, run(context.Background(), db, "test", confirmed(dir, digest), discard))
				assert.Equal(t, want, links(t, db))
				assert.Empty(t, fake.requests)
			})
		}
	})

	t.Run("links both artists when one holds the old id and one the current id", func(t *testing.T) {
		reset(t, db)
		artist(t, db, "Person", personID)
		artist(t, db, "Old Band", bandOldID)
		artist(t, db, "New Band", bandID)
		dir := mbdumptest.Write(t, facts)
		_, digest := dryRun(t, db, dir)
		require.NoError(t, run(context.Background(), db, "test", confirmed(dir, digest), discard))
		got := links(t, db)
		require.Len(t, got, 2)
		assert.Contains(t, got[0], "member_of: New Band / Person")
		assert.Contains(t, got[1], "member_of: Old Band / Person")
	})

	t.Run("finds a link between two merged ids, which MusicBrainz's service does not give", func(t *testing.T) {
		fakeMusicBrainz(t)
		reset(t, db)
		artist(t, db, "Person", personOldID)
		artist(t, db, "Band", bandOldID)
		dir := mbdumptest.Write(t, facts)
		_, digest := dryRun(t, db, dir)
		require.NoError(t, run(context.Background(), db, "test", confirmed(dir, digest), discard))
		require.Len(t, links(t, db), 1)
		require.NoError(t, run(context.Background(), db, "test", options{confirm: true}, discard))
		require.Empty(t, links(t, db))
	})

	// stored makes n computed links MusicBrainz does not give, beside the two
	// artists whose link it does.
	stored := func(t *testing.T, n int) string {
		reset(t, db)
		artist(t, db, "Person", personID)
		artist(t, db, "Band", bandID)
		for i := range n {
			a, b := artist(t, db, fmt.Sprintf("Old A%d", i), ""), artist(t, db, fmt.Sprintf("Old B%d", i), "")
			require.NoError(t, db.Create(&catalogm.ArtistRelationship{
				SourceArtistID: a, TargetArtistID: b, RelationshipType: catalogm.RelationshipTypeMemberOf, Score: 1, AutoDerived: true,
				CreatedAt: beforeExport, UpdatedAt: beforeExport,
			}).Error)
		}
		return mbdumptest.Write(t, facts)
	}

	t.Run("the dry run lists both kinds of change by name and writes nothing", func(t *testing.T) {
		dir := stored(t, 1)
		before := links(t, db)
		report, digest := dryRun(t, db, dir)
		assert.Regexp(t, `Links to add: 1\n  member_of +Person \(\d+\) / Band \(\d+\)  \(ended\)\n`, report)
		assert.Regexp(t, `Links to remove: 1\n  member_of +Old A0 \(\d+\) / Old B0 \(\d+\)\n`, report)
		assert.Contains(t, report, "--confirm --expect-plan "+digest+"\n")
		assert.Equal(t, before, links(t, db))
	})

	t.Run("the dry run marks an addition when MusicBrainz answered for an artist after the download", func(t *testing.T) {
		dir := stored(t, 0)
		answered := func(at string) {
			require.NoError(t, db.Exec(`INSERT INTO musicbrainz_artist_rels_last_answers (artist_id, musicbrainz_artist_id, answered_at)
				SELECT id, musicbrainz_artist_id, ? FROM artists WHERE name = 'Band'
				ON CONFLICT (artist_id) DO UPDATE SET answered_at = EXCLUDED.answered_at`, at).Error)
		}
		answered("2026-12-10")
		report, _ := dryRun(t, db, dir)
		assert.NotContains(t, report, "MUSICBRAINZ ANSWERED")
		answered("2026-12-20")
		report, _ = dryRun(t, db, dir)
		assert.Regexp(t, `Person \(\d+\) / Band \(\d+\)  \(ended\)  MUSICBRAINZ ANSWERED FOR ONE OF THEM AFTER THIS DOWNLOAD WAS MADE, on 2026-12-20\n`, report)
	})

	t.Run("the dry run marks a removal of a link newer than the download", func(t *testing.T) {
		dir := stored(t, 2)
		require.NoError(t, db.Exec(`UPDATE artist_relationships SET updated_at = '2026-12-19'
			WHERE source_artist_id = (SELECT id FROM artists WHERE name = 'Old A1')`).Error)
		report, _ := dryRun(t, db, dir)
		assert.Regexp(t, `Old B0 \(\d+\)\n`, report)
		assert.Regexp(t, `Old B1 \(\d+\)  STORED AFTER THIS DOWNLOAD WAS MADE, on 2026-12-19\n`, report)
	})

	t.Run("the dry run says what an unknown id holds back and what a person keeps", func(t *testing.T) {
		dir := stored(t, 2)
		require.NoError(t, db.Exec(`UPDATE artist_relationships SET auto_derived = false
			WHERE source_artist_id = (SELECT id FROM artists WHERE name = 'Old A1')`).Error)
		artist(t, db, "Unknown", unknownID)
		report, _ := dryRun(t, db, dir)
		assert.Contains(t, report, "Links to remove: 0\n")
		assert.Regexp(t, `does not have: 1\. While there are any, no link is removed\.\n  artist \d+  Unknown  `+unknownID, report)
		assert.Regexp(t, `kept for that reason: 1\n  member_of +Old A0 `, report)
		assert.Regexp(t, `a person or another source has them: 1\n  member_of +Old A1 `, report)
		assert.Contains(t, report, "Rows read:  artist 5  artist_gid_redirect 3  link_type 3  link 6  l_artist_artist 6\n")
	})

	t.Run("names cannot forge lines of the report", func(t *testing.T) {
		reset(t, db)
		artist(t, db, "Person\nPlan digest: x", personID)
		artist(t, db, "Band\nPlan digest: y", bandID)
		report, _ := dryRun(t, db, mbdumptest.Write(t, facts))
		assert.Regexp(t, `member_of +PersonPlan digest: x \(\d+\) / BandPlan digest: y \(\d+\)`, report)
	})

	t.Run("the dry run shows a refresh that would undo newer evidence", func(t *testing.T) {
		reset(t, db)
		a, b := artist(t, db, "Drummer", drummerID), artist(t, db, "Band", bandID)
		detail := json.RawMessage(`{"mb_type":"member of band","ended":true}`)
		require.NoError(t, db.Create(&catalogm.ArtistRelationship{
			SourceArtistID: a, TargetArtistID: b, RelationshipType: catalogm.RelationshipTypeMemberOf, Score: 1, AutoDerived: true,
			Detail: &detail, CreatedAt: beforeExport, UpdatedAt: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
		}).Error)
		report, _ := dryRun(t, db, mbdumptest.Write(t, facts))
		assert.Contains(t, report, "(stored as ended, will be current)  STORED AFTER THIS DOWNLOAD WAS MADE, on 2026-12-20\n")
	})

	t.Run("a plan reviewed on one database is refused on another with the same address", func(t *testing.T) {
		dir := stored(t, 0)
		_, digest := dryRun(t, db, dir)
		second := testutil.SetupTestPostgres(t)
		defer second.Cleanup()
		reset(t, second.DB)
		var people []catalogm.Artist
		require.NoError(t, db.Order("id").Find(&people).Error)
		require.NoError(t, second.DB.Create(&people).Error)
		require.ErrorContains(t, run(context.Background(), second.DB, "test", confirmed(dir, digest), discard), "not the reviewed "+digest)
	})

	t.Run("confirm refuses a plan that is no longer the reviewed one", func(t *testing.T) {
		dir := stored(t, 1)
		_, digest := dryRun(t, db, dir)
		artist(t, db, "Alias", aliasID)
		before := links(t, db)
		err := run(context.Background(), db, "test", confirmed(dir, digest), discard)
		require.ErrorContains(t, err, "not the reviewed "+digest)
		require.Equal(t, before, links(t, db))
		err = run(context.Background(), db, "another database", confirmed(dir, digest), discard)
		require.ErrorContains(t, err, "not the reviewed "+digest)
	})

	t.Run("confirm refuses removals over the limit unless told", func(t *testing.T) {
		dir := stored(t, 4)
		before := links(t, db)
		report, digest := dryRun(t, db, dir)
		assert.Contains(t, report, "Removals: 4, limit without --allow-many-removals: 3")
		assert.Contains(t, report, digest+" --allow-many-removals\n")
		opts := confirmed(dir, digest)
		require.ErrorContains(t, run(context.Background(), db, "test", opts, discard), "removes 4 of 4 stored links, over the limit of 3")
		require.Equal(t, before, links(t, db))
		opts.allowManyRemovals = true
		require.NoError(t, run(context.Background(), db, "test", opts, discard))
		require.Len(t, links(t, db), 1)
	})

	t.Run("a broken table stops a confirmed run before any write", func(t *testing.T) {
		dir := stored(t, 1)
		_, digest := dryRun(t, db, dir)
		before := links(t, db)
		content := mbdumptest.ReadTable(t, dir, "l_artist_artist")
		mbdumptest.WriteTable(t, dir, "l_artist_artist", content[:len(content)-4])
		var out bytes.Buffer
		err := run(context.Background(), db, "test", confirmed(dir, digest), &out)
		require.ErrorContains(t, err, "nothing was written")
		require.ErrorContains(t, err, "cut off")
		require.NotContains(t, out.String(), "Plan digest")
		require.Equal(t, before, links(t, db))
	})
}

func TestParseOptions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		want    options
		wantErr string
	}{
		{"no flags", nil, options{}, ""},
		{"MusicBrainz, confirm and limit", []string{"--confirm", "--limit", "5"}, options{confirm: true, limit: 5}, ""},
		{"dry run over a download", []string{"--dump", "d"}, fromDump("d"), ""},
		{"confirm with a digest", []string{"--dump=d", "--confirm", "--expect-plan", "x"}, confirmed("d", "x"), ""},
		{"an empty --dump=", []string{"--dump="}, options{}, "--dump needs the directory"},
		{"an empty --dump value", []string{"--confirm", "--dump", ""}, options{}, "--dump needs the directory"},
		{"confirm without a digest", []string{"--dump", "d", "--confirm"}, options{}, "needs --expect-plan"},
		{"a digest on a dry run", []string{"--dump", "d", "--expect-plan", "x"}, options{}, "go with --confirm"},
		{"a digest without --dump", []string{"--confirm", "--expect-plan", "x"}, options{}, "go with --dump"},
		{"the removal flag without --dump", []string{"--confirm", "--allow-many-removals"}, options{}, "go with --dump"},
		{"a limit with --dump", []string{"--dump", "d", "--limit", "5"}, options{}, "--limit does not go with --dump"},
		{"a stray word before --dump", []string{"--confirm", "true", "--dump", "d"}, options{}, `unexpected argument "true"`},
		{"a --dump whose dashes became one long dash", []string{"--confirm", "\u2014dump", "d"}, options{}, "unexpected argument"},
		{"a dump without dashes", []string{"--confirm", "dump", "d"}, options{}, `unexpected argument "dump"`},
		{"a stray word after --dump", []string{"--dump", "d", "x"}, options{}, `unexpected argument "x"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseOptions("test", tc.args)
			if tc.wantErr == "" {
				require.NoError(t, err)
				require.Equal(t, tc.want, got)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
	require.Error(t, options{dumpDir: "d"}.validate(), "a directory without the mode must not run against MusicBrainz")
}

func TestClean(t *testing.T) {
	assert.Equal(t, "Bjork [31mred gnp", clean("Bj\u202eork\n \x1b[31mred\t \u2066gnp\u2028"))
	assert.Equal(t, "Sigur Rós", clean("Sigur Rós"))
}

func TestPlanDigest_CoversEveryWriteAndTheDatabase(t *testing.T) {
	link := func(source, target uint) catalog.MBArtistLink {
		return catalog.MBArtistLink{Type: "member_of", SourceArtistID: source, TargetArtistID: target}
	}
	base := catalog.MBArtistLinkPlan{Add: []catalog.MBArtistLink{link(1, 2)}}
	ended := link(1, 2)
	ended.Ended = true
	seen := map[string]bool{}
	for _, p := range []catalog.MBArtistLinkPlan{
		base,
		{Add: []catalog.MBArtistLink{link(1, 3)}},
		{Add: []catalog.MBArtistLink{ended}},
		{Refresh: base.Add},
		{Remove: base.Add},
	} {
		digest, err := planDigest("db", p)
		require.NoError(t, err)
		require.False(t, seen[digest], digest)
		seen[digest] = true
	}
	other, err := planDigest("other db", base)
	require.NoError(t, err)
	require.False(t, seen[other])
}
