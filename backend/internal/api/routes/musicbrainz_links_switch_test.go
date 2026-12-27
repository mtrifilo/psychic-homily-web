package routes

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/logger"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testlog"
	"psychic-homily-backend/internal/testutil"
)

const (
	musicBrainzLinksSkipLine  = "DISABLE_MUSICBRAINZ_ARTIST_LINKS=1: skipping member_of and side_project links from MusicBrainz; stored links are kept"
	musicBrainzLinksStartLine = "DISABLE_MUSICBRAINZ_ARTIST_LINKS=1: relationship derivation starts without its MusicBrainz client"
)

// fakeMusicBrainz answers every outgoing request as MusicBrainz would for an
// artist who is a member of bandMBID, so nothing leaves the process.
type fakeMusicBrainz struct {
	requests atomic.Int32
	bandMBID string
}

func (f *fakeMusicBrainz) RoundTrip(r *http.Request) (*http.Response, error) {
	f.requests.Add(1)
	body := `{"relations":[]}`
	if r.URL.Host == "musicbrainz.org" && !strings.Contains(r.URL.Path, f.bandMBID) {
		body = `{"relations":[{"type":"member of band","artist":{"id":"` + f.bandMBID + `","name":"Band"}}]}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// skipSignal closes seen when the switch's skip line is logged.
type skipSignal struct {
	slog.Handler
	seen chan struct{}
}

func (h skipSignal) Handle(ctx context.Context, r slog.Record) error {
	err := h.Handler.Handle(ctx, r)
	if r.Message == musicBrainzLinksSkipLine {
		close(h.seen)
	}
	return err
}

// TestMusicBrainzLinksSwitch runs the nightly cycle and the admin-started pass
// of the real container with the switch on and off. The off cases prove that
// the fake transport is the one the server's MusicBrainz client sends through.
func TestMusicBrainzLinksSwitch(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	// The first request would otherwise build this logger and make it slog's
	// default in the middle of a capture.
	logger.Default()
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()
	db := td.DB
	admin := testhelpers.CreateAdminUser(db)
	require.NotZero(t, admin.ID)

	countLinks := func(relType string, a, b uint) int64 {
		src, tgt := catalogm.CanonicalOrder(a, b)
		var n int64
		require.NoError(t, db.Model(&catalogm.ArtistRelationship{}).
			Where("source_artist_id = ? AND target_artist_id = ? AND relationship_type = ?", src, tgt, relType).
			Count(&n).Error)
		return n
	}

	cases := []struct {
		name, value, trigger string
		skipped              bool
	}{
		{"nightly, switch on", "1", "nightly", true},
		{"admin, switch on", "1", "admin", true},
		{"nightly, unset", "", "nightly", false},
		{"admin, unset", "", "admin", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("DISABLE_MUSICBRAINZ_ARTIST_LINKS", c.value)
			require.NoError(t, db.Exec("TRUNCATE artists, shows, labels, artist_relationships CASCADE").Error)
			person, band, other := seedDerivableArtists(t, db)

			// Links an earlier pass stored that MusicBrainz no longer gives.
			src, tgt := catalogm.CanonicalOrder(person, other)
			for _, relType := range []string{catalogm.RelationshipTypeMemberOf, catalogm.RelationshipTypeSideProject} {
				require.NoError(t, db.Create(&catalogm.ArtistRelationship{
					SourceArtistID: src, TargetArtistID: tgt, RelationshipType: relType,
					Score: 1, AutoDerived: true,
				}).Error)
			}
			storedLinks := func() []catalogm.ArtistRelationship {
				var links []catalogm.ArtistRelationship
				require.NoError(t, db.Where("relationship_type IN ?",
					[]string{catalogm.RelationshipTypeMemberOf, catalogm.RelationshipTypeSideProject}).
					Order("relationship_type").Find(&links).Error)
				return links
			}
			before := storedLinks()
			require.Len(t, before, 2)

			fake := &fakeMusicBrainz{bandMBID: "22222222-2222-4222-8222-222222222222"}
			previous := http.DefaultTransport
			http.DefaultTransport = fake
			defer func() { http.DefaultTransport = previous }()

			logs := testlog.Capture(t, func() {
				skipLogged := make(chan struct{})
				slog.SetDefault(slog.New(skipSignal{slog.Default().Handler(), skipLogged}))
				cfg := testConfig()
				sc := services.NewServiceContainer(db, cfg)

				if c.trigger == "nightly" {
					sc.RelationshipDerivation.RunDerivationCycle(context.Background())
					return
				}
				router := chi.NewRouter()
				SetupRoutes(router, sc, cfg)
				require.Equal(t, !c.skipped, startAdminDerive(t, router, sc, admin))
				if c.skipped {
					select {
					case <-skipLogged:
					case <-time.After(10 * time.Second):
						t.Error("the admin-started pass never logged that the switch skipped it")
					}
					return
				}
				require.Eventually(t, func() bool {
					return countLinks(catalogm.RelationshipTypeMemberOf, person, band) == 1
				}, 20*time.Second, 20*time.Millisecond, "the admin-started pass never stored its link")
			})
			t.Log("\n" + logs)

			require.EqualValues(t, 1, countLinks(catalogm.RelationshipTypeSharedBills, person, band))
			require.EqualValues(t, 1, countLinks(catalogm.RelationshipTypeSharedLabel, person, band))
			if c.skipped {
				require.Zero(t, fake.requests.Load())
				require.Equal(t, before, storedLinks())
				require.Equal(t, 1, strings.Count(logs, musicBrainzLinksSkipLine))
				require.Contains(t, logs, musicBrainzLinksStartLine)
				require.NotContains(t, logs, "musicbrainz artist-rels derivation complete")
				return
			}
			require.NotZero(t, fake.requests.Load())
			require.EqualValues(t, 1, countLinks(catalogm.RelationshipTypeMemberOf, person, band))
			require.NotContains(t, logs, "DISABLE_MUSICBRAINZ_ARTIST_LINKS")
			if c.trigger == "nightly" {
				require.Contains(t, logs, "musicbrainz artist-rels derivation complete")
			}
		})
	}
}

// seedDerivableArtists creates a person and a band with MusicBrainz ids who
// share an approved show and a label, and an unrelated artist without an id.
func seedDerivableArtists(t *testing.T, db *gorm.DB) (person, band, other uint) {
	t.Helper()
	create := func(name, mbid string) uint {
		a := testhelpers.CreateArtist(db, name)
		require.NotZero(t, a.ID)
		if mbid != "" {
			require.NoError(t, db.Model(a).Update("musicbrainz_artist_id", mbid).Error)
		}
		return a.ID
	}
	person = create("Switch Person", "11111111-1111-4111-8111-111111111111")
	band = create("Switch Band", "22222222-2222-4222-8222-222222222222")
	other = create("Switch Other", "")

	show := &catalogm.Show{Title: "Shared bill", EventDate: time.Now().UTC(), Status: catalogm.ShowStatusApproved}
	require.NoError(t, db.Create(show).Error)
	slug := "switch-label"
	label := &catalogm.Label{Name: "Switch Label", Slug: &slug}
	require.NoError(t, db.Create(label).Error)
	for _, id := range []uint{person, band} {
		require.NoError(t, db.Exec("INSERT INTO show_artists (show_id, artist_id) VALUES (?, ?)", show.ID, id).Error)
		require.NoError(t, db.Exec("INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", id, label.ID).Error)
	}
	return person, band, other
}

// startAdminDerive calls the admin derive route and returns its
// mb_artist_rels_started.
func startAdminDerive(t *testing.T, router http.Handler, sc *services.ServiceContainer, admin *authm.User) bool {
	t.Helper()
	token, err := sc.JWT.CreateToken(admin)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/admin/artist-relationships/derive", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Started bool `json:"mb_artist_rels_started"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return body.Started
}
