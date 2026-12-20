package sourceregistry

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	adminm "psychic-homily-backend/internal/models/admin"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type SourceConfigIntegrationTestSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	svc    *SourceConfigService
}

func (s *SourceConfigIntegrationTestSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	s.svc = NewSourceConfigService(s.testDB.DB)
}

func (s *SourceConfigIntegrationTestSuite) TearDownSuite() {
	s.testDB.Cleanup()
}

func (s *SourceConfigIntegrationTestSuite) TearDownTest() {
	s.db.Exec("DELETE FROM source_configs")
}

func TestSourceConfigIntegrationSuite(t *testing.T) {
	suite.Run(t, new(SourceConfigIntegrationTestSuite))
}

// The registry is polymorphic with no FK on entity_id, so arbitrary IDs are fine.
func ptr(s string) *string { return &s }

// --- CreateOrUpdate ---

func (s *SourceConfigIntegrationTestSuite) TestCreateOrUpdate_NewConfig() {
	cfg := &adminm.SourceConfig{
		EntityType: adminm.SourceEntityLabel,
		EntityID:   1,
		SourceURL:  ptr("https://sacredbonesrecords.com/pages/artists"),
	}
	out, err := s.svc.CreateOrUpdate(cfg)
	s.NoError(err)
	s.Require().NotNil(out)
	s.Equal(adminm.SourceEntityLabel, out.EntityType)
	s.Equal(uint(1), out.EntityID)
	s.Equal("https://sacredbonesrecords.com/pages/artists", *out.SourceURL)
	s.Equal(0, out.ConsecutiveFailures)
	s.Nil(out.LastRefreshedAt)
}

func (s *SourceConfigIntegrationTestSuite) TestCreateOrUpdate_UpsertsExisting() {
	_, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{
		EntityType: adminm.SourceEntityVenue, EntityID: 7, SourceURL: ptr("https://old.example.com"),
	})
	s.Require().NoError(err)

	out, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{
		EntityType: adminm.SourceEntityVenue, EntityID: 7, SourceURL: ptr("https://new.example.com"),
	})
	s.NoError(err)
	s.Require().NotNil(out)
	s.Equal("https://new.example.com", *out.SourceURL)

	// Exactly one row for that (entity_type, entity_id).
	var count int64
	s.db.Model(&adminm.SourceConfig{}).Where("entity_type = ? AND entity_id = ?", adminm.SourceEntityVenue, 7).Count(&count)
	s.Equal(int64(1), count)
}

func (s *SourceConfigIntegrationTestSuite) TestCreateOrUpdate_RejectsInvalidEntityType() {
	_, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{EntityType: "artist", EntityID: 1})
	s.Error(err)
}

func (s *SourceConfigIntegrationTestSuite) TestCreateOrUpdate_RejectsZeroEntityID() {
	_, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{EntityType: adminm.SourceEntityLabel, EntityID: 0})
	s.Error(err)
}

// --- GetByEntity ---

func (s *SourceConfigIntegrationTestSuite) TestGetByEntity_NilWhenMissing() {
	out, err := s.svc.GetByEntity(adminm.SourceEntityLabel, 999)
	s.NoError(err)
	s.Nil(out)
}

// --- IsRegistered ---

// A bare row (no URL, never refreshed) registers its entity, and only its
// entity: the same id under the other type is a different entity.
func (s *SourceConfigIntegrationTestSuite) TestIsRegistered_RowOfThatTypeAndID() {
	s.Require().NoError(s.db.Create(&adminm.SourceConfig{
		EntityType: adminm.SourceEntityVenue,
		EntityID:   7,
	}).Error)

	cases := []struct {
		entityType string
		entityID   uint
		want       bool
	}{
		{adminm.SourceEntityVenue, 7, true},
		{adminm.SourceEntityLabel, 7, false},
		{adminm.SourceEntityVenue, 8, false},
	}
	for _, tc := range cases {
		got, err := IsRegistered(s.db, tc.entityType, tc.entityID)
		s.Require().NoError(err)
		s.Equal(tc.want, got, "%s %d", tc.entityType, tc.entityID)
	}
}

// --- RecordRefresh ---

func (s *SourceConfigIntegrationTestSuite) TestRecordRefresh_StampsAndResetsFailures() {
	_, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{EntityType: adminm.SourceEntityLabel, EntityID: 2, SourceURL: ptr("https://x.com")})
	s.Require().NoError(err)
	s.Require().NoError(s.svc.IncrementFailures(adminm.SourceEntityLabel, 2, nil))

	err = s.svc.RecordRefresh(adminm.SourceEntityLabel, 2, ptr("deadbeef"))
	s.NoError(err)

	out, err := s.svc.GetByEntity(adminm.SourceEntityLabel, 2)
	s.NoError(err)
	s.Require().NotNil(out)
	s.Require().NotNil(out.LastRefreshedAt)
	s.Equal(0, out.ConsecutiveFailures)
	s.Require().NotNil(out.LastContentHash)
	s.Equal("deadbeef", *out.LastContentHash)
}

func (s *SourceConfigIntegrationTestSuite) TestRecordRefresh_ErrorsWhenMissing() {
	err := s.svc.RecordRefresh(adminm.SourceEntityLabel, 12345, nil)
	s.Error(err)
}

// --- IncrementFailures ---

func (s *SourceConfigIntegrationTestSuite) TestIncrementFailures_Bumps() {
	_, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{EntityType: adminm.SourceEntityVenue, EntityID: 3})
	s.Require().NoError(err)
	s.Require().NoError(s.svc.IncrementFailures(adminm.SourceEntityVenue, 3, nil))
	s.Require().NoError(s.svc.IncrementFailures(adminm.SourceEntityVenue, 3, nil))

	out, err := s.svc.GetByEntity(adminm.SourceEntityVenue, 3)
	s.NoError(err)
	s.Require().NotNil(out)
	s.Equal(2, out.ConsecutiveFailures)
}

func (s *SourceConfigIntegrationTestSuite) TestIncrementFailures_ErrorsWhenMissing() {
	err := s.svc.IncrementFailures(adminm.SourceEntityVenue, 999, nil)
	s.Error(err)
}

// --- ListStale ---

func (s *SourceConfigIntegrationTestSuite) seedRefreshedAt(entityType string, id uint, t *time.Time) {
	_, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{EntityType: entityType, EntityID: id})
	s.Require().NoError(err)
	if t != nil {
		s.Require().NoError(s.db.Model(&adminm.SourceConfig{}).
			Where("entity_type = ? AND entity_id = ?", entityType, id).
			Update("last_refreshed_at", *t).Error)
	}
}

func (s *SourceConfigIntegrationTestSuite) TestListStale_OrdersNeverRefreshedFirstThenOldest() {
	old := time.Now().Add(-72 * time.Hour)
	recent := time.Now().Add(-1 * time.Hour)
	s.seedRefreshedAt(adminm.SourceEntityVenue, 100, &recent) // recent
	s.seedRefreshedAt(adminm.SourceEntityLabel, 200, nil)     // never (stalest)
	s.seedRefreshedAt(adminm.SourceEntityVenue, 300, &old)    // old

	out, err := s.svc.ListStale(0, 0)
	s.NoError(err)
	s.Require().Len(out, 3)
	s.Equal(uint(200), out[0].EntityID) // never-refreshed first
	s.Equal(uint(300), out[1].EntityID) // then oldest
	s.Equal(uint(100), out[2].EntityID) // then most recent
}

func (s *SourceConfigIntegrationTestSuite) TestListStale_RespectsLimit() {
	s.seedRefreshedAt(adminm.SourceEntityLabel, 1, nil)
	s.seedRefreshedAt(adminm.SourceEntityLabel, 2, nil)
	s.seedRefreshedAt(adminm.SourceEntityLabel, 3, nil)

	out, err := s.svc.ListStale(2, 0)
	s.NoError(err)
	s.Len(out, 2)
}

func (s *SourceConfigIntegrationTestSuite) TestListStale_ExcludesCircuitBroken() {
	s.seedRefreshedAt(adminm.SourceEntityLabel, 1, nil)
	// id 2 has hit the failure threshold.
	_, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{EntityType: adminm.SourceEntityLabel, EntityID: 2})
	s.Require().NoError(err)
	for i := 0; i < 5; i++ {
		s.Require().NoError(s.svc.IncrementFailures(adminm.SourceEntityLabel, 2, nil))
	}

	out, err := s.svc.ListStale(0, 5)
	s.NoError(err)
	s.Require().Len(out, 1)
	s.Equal(uint(1), out[0].EntityID)
}

// --- Fetch recipe ---

func raw(s string) *json.RawMessage {
	m := json.RawMessage(s)
	return &m
}

func (s *SourceConfigIntegrationTestSuite) register(entityType string, id uint, url string) {
	_, err := s.svc.CreateOrUpdate(&adminm.SourceConfig{EntityType: entityType, EntityID: id, SourceURL: ptr(url)})
	s.Require().NoError(err)
}

func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_StoredAndReadBack() {
	s.register(adminm.SourceEntityVenue, 10, "https://venue.example.com/calendar")
	before := time.Now().Add(-time.Second)

	s.Require().NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 10, "test_kind_a", raw(`{"path": "/api/events", "rooms": {"main": 10}}`)))

	out, err := s.svc.GetByEntity(adminm.SourceEntityVenue, 10)
	s.Require().NoError(err)
	s.Require().NotNil(out)
	s.Require().NotNil(out.FetchKind)
	s.Equal("test_kind_a", *out.FetchKind)
	s.Require().NotNil(out.FetchConfig)
	s.JSONEq(`{"path": "/api/events", "rooms": {"main": 10}}`, string(*out.FetchConfig))
	s.Require().NotNil(out.RecipeCheckedAt)
	s.True(out.RecipeCheckedAt.After(before))

	listed, err := s.svc.ListStale(0, 0)
	s.Require().NoError(err)
	s.Require().Len(listed, 1)
	s.Require().NotNil(listed[0].FetchKind)
	s.Equal("test_kind_a", *listed[0].FetchKind)
}

// A recipe write replaces the whole recipe: no config stores NULL.
func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_ReplacesWholeRecipe() {
	s.register(adminm.SourceEntityVenue, 11, "https://venue.example.com")
	s.Require().NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 11, "test_kind_a", raw(`{"a": 1}`)))
	s.Require().NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 11, "test_kind_b", nil))

	out, err := s.svc.GetByEntity(adminm.SourceEntityVenue, 11)
	s.Require().NoError(err)
	s.Require().NotNil(out)
	s.Equal("test_kind_b", *out.FetchKind)
	s.Nil(out.FetchConfig)

	s.Require().NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 11, "test_kind_b", raw(`null`)))
	out, err = s.svc.GetByEntity(adminm.SourceEntityVenue, 11)
	s.Require().NoError(err)
	s.Nil(out.FetchConfig)
}

func (s *SourceConfigIntegrationTestSuite) TestCreateOrUpdate_ReRegisterKeepsRecipeAndFailureState() {
	s.register(adminm.SourceEntityVenue, 12, "https://venue.example.com")
	s.Require().NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 12, "test_kind_a", raw(`{"a": 1}`)))
	s.Require().NoError(s.svc.IncrementFailures(adminm.SourceEntityVenue, 12, ptr("timeout")))

	s.register(adminm.SourceEntityVenue, 12, "https://venue.example.com")

	out, err := s.svc.GetByEntity(adminm.SourceEntityVenue, 12)
	s.Require().NoError(err)
	s.Require().NotNil(out)
	s.Require().NotNil(out.FetchKind)
	s.Equal("test_kind_a", *out.FetchKind)
	s.Require().NotNil(out.FetchConfig)
	s.JSONEq(`{"a": 1}`, string(*out.FetchConfig))
	s.NotNil(out.RecipeCheckedAt)
	s.Equal(1, out.ConsecutiveFailures)
	s.Require().NotNil(out.LastFailureReason)
	s.Equal("timeout", *out.LastFailureReason)
}

func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_RejectsBadKind() {
	s.register(adminm.SourceEntityVenue, 13, "https://venue.example.com")
	for _, kind := range []string{"", "Ticketmaster", "has space", "dots.not.ok", strings.Repeat("a", MaxFetchKindLength+1)} {
		err := s.svc.SetRecipe(adminm.SourceEntityVenue, 13, kind, nil)
		s.Require().Error(err, "kind %q", kind)
		s.True(errors.Is(err, ErrInvalidInput), "kind %q", kind)
	}
	s.NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 13, strings.Repeat("a", MaxFetchKindLength), nil))
}

func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_RejectsConfigThatIsNotAnObject() {
	s.register(adminm.SourceEntityVenue, 14, "https://venue.example.com")
	for _, cfg := range []string{`[1, 2]`, `"text"`, `42`, `true`, `{"unclosed": `} {
		err := s.svc.SetRecipe(adminm.SourceEntityVenue, 14, "test_kind_a", raw(cfg))
		s.Require().Error(err, "config %s", cfg)
		s.True(errors.Is(err, ErrInvalidInput), "config %s", cfg)
	}

	out, err := s.svc.GetByEntity(adminm.SourceEntityVenue, 14)
	s.Require().NoError(err)
	s.Nil(out.FetchKind, "a rejected recipe writes nothing")
}

func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_BoundsConfigSize() {
	s.register(adminm.SourceEntityVenue, 15, "https://venue.example.com")
	// {"k":"<pad>"} is 8 bytes of framing plus the padding.
	atBound := `{"k":"` + strings.Repeat("x", MaxFetchConfigBytes-8) + `"}`
	s.Require().Len(atBound, MaxFetchConfigBytes)
	s.NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 15, "test_kind_a", raw(atBound)))

	overBound := `{"k":"` + strings.Repeat("x", MaxFetchConfigBytes-7) + `"}`
	err := s.svc.SetRecipe(adminm.SourceEntityVenue, 15, "test_kind_a", raw(overBound))
	s.Require().Error(err)
	s.True(errors.Is(err, ErrInvalidInput))
	s.NotContains(err.Error(), "xxxx", "errors never quote the config")
}

func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_ErrorsWhenMissing() {
	err := s.svc.SetRecipe(adminm.SourceEntityVenue, 999, "test_kind_b", nil)
	s.Require().Error(err)
	s.False(errors.Is(err, ErrInvalidInput))
}

// --- Failure reason ---

func (s *SourceConfigIntegrationTestSuite) TestIncrementFailures_StoresLatestReason() {
	s.register(adminm.SourceEntityVenue, 20, "https://venue.example.com")

	s.Require().NoError(s.svc.IncrementFailures(adminm.SourceEntityVenue, 20, ptr("  HTTP 403 from the calendar  ")))
	out, err := s.svc.GetByEntity(adminm.SourceEntityVenue, 20)
	s.Require().NoError(err)
	s.Equal(1, out.ConsecutiveFailures)
	s.Require().NotNil(out.LastFailureReason)
	s.Equal("HTTP 403 from the calendar", *out.LastFailureReason)

	// A later failure without a reason clears the older one.
	s.Require().NoError(s.svc.IncrementFailures(adminm.SourceEntityVenue, 20, ptr("   ")))
	out, err = s.svc.GetByEntity(adminm.SourceEntityVenue, 20)
	s.Require().NoError(err)
	s.Equal(2, out.ConsecutiveFailures)
	s.Nil(out.LastFailureReason)
}

func (s *SourceConfigIntegrationTestSuite) TestIncrementFailures_RejectsOverlongReason() {
	s.register(adminm.SourceEntityVenue, 21, "https://venue.example.com")
	s.NoError(s.svc.IncrementFailures(adminm.SourceEntityVenue, 21, ptr(strings.Repeat("é", MaxFailureReasonLength))))

	err := s.svc.IncrementFailures(adminm.SourceEntityVenue, 21, ptr(strings.Repeat("é", MaxFailureReasonLength+1)))
	s.Require().Error(err)
	s.True(errors.Is(err, ErrInvalidInput))

	out, err := s.svc.GetByEntity(adminm.SourceEntityVenue, 21)
	s.Require().NoError(err)
	s.Equal(1, out.ConsecutiveFailures, "a rejected failure is not counted")
}

func (s *SourceConfigIntegrationTestSuite) TestRecordRefresh_ClearsFailureCountAndReason() {
	s.register(adminm.SourceEntityLabel, 22, "https://label.example.com")
	s.Require().NoError(s.svc.SetRecipe(adminm.SourceEntityLabel, 22, "test_kind_b", nil))
	s.Require().NoError(s.svc.IncrementFailures(adminm.SourceEntityLabel, 22, ptr("page moved")))

	s.Require().NoError(s.svc.RecordRefresh(adminm.SourceEntityLabel, 22, nil))

	out, err := s.svc.GetByEntity(adminm.SourceEntityLabel, 22)
	s.Require().NoError(err)
	s.Equal(0, out.ConsecutiveFailures)
	s.Nil(out.LastFailureReason)
	s.Require().NotNil(out.FetchKind, "a refresh keeps the recipe")
	s.Equal("test_kind_b", *out.FetchKind)
}

// Every config accepted here must be one Postgres jsonb accepts, so a bad
// config fails as invalid input rather than as a storage error.
func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_RejectsConfigJsonbWouldRefuse() {
	s.register(adminm.SourceEntityVenue, 16, "https://venue.example.com")
	cases := map[string]string{
		"NUL in a value":        `{"k": "a\u0000b"}`,
		"NUL in a key":          `{"a\u0000": 1}`,
		"NUL in a nested array": `{"k": [{"n": "\u0000"}]}`,
		"invalid UTF-8":         "{\"k\": \"\xff\"}",
		"trailing data":         `{"k": 1} {"j": 2}`,
		"exponent too small":    `{"n": 1e-20000}`,
		"exponent too large":    `{"n": 1e999999}`,
		"exponent just over":    `{"n": [1.5E65]}`,
		"exponent overflows":    `{"n": 1e99999999999999999999}`,
	}
	for name, cfg := range cases {
		err := s.svc.SetRecipe(adminm.SourceEntityVenue, 16, "test_kind_a", raw(cfg))
		s.Require().Error(err, name)
		s.True(errors.Is(err, ErrInvalidInput), "%s: %v", name, err)
	}
}

func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_StoresConfigJsonbAccepts() {
	s.register(adminm.SourceEntityVenue, 17, "https://venue.example.com")
	// A lone surrogate escape decodes to U+FFFD; large numbers keep their digits;
	// HTML characters are stored as themselves.
	s.Require().NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 17, "test_kind_a",
		raw(`{"lone": "\ud800", "big": 12345678901234567890, "html": "<a&b>"}`)))

	out, err := s.svc.GetByEntity(adminm.SourceEntityVenue, 17)
	s.Require().NoError(err)
	s.Require().NotNil(out.FetchConfig)
	s.JSONEq(`{"lone": "�", "big": 12345678901234567890, "html": "<a&b>"}`, string(*out.FetchConfig))
}

func (s *SourceConfigIntegrationTestSuite) TestWrites_NotFoundIsErrSourceNotFound() {
	s.True(errors.Is(s.svc.SetRecipe(adminm.SourceEntityVenue, 998, "test_kind_a", nil), ErrSourceNotFound))
	s.True(errors.Is(s.svc.IncrementFailures(adminm.SourceEntityVenue, 998, nil), ErrSourceNotFound))
	s.True(errors.Is(s.svc.RecordRefresh(adminm.SourceEntityVenue, 998, nil), ErrSourceNotFound))
}

func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_AcceptsExponentsAtTheBound() {
	s.register(adminm.SourceEntityVenue, 18, "https://venue.example.com")
	s.NoError(s.svc.SetRecipe(adminm.SourceEntityVenue, 18, "test_kind_a", raw(`{"a": 1e64, "b": 2.5E-64, "c": 1e+3}`)))
}

// U+2028 is 3 bytes in and 6 bytes once encoded, so a config under the bound
// as sent can be over it as stored.
func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_BoundsConfigSizeOnceEncoded() {
	s.register(adminm.SourceEntityVenue, 19, "https://venue.example.com")
	cfg := `{"k":"` + strings.Repeat("\u2028", 3000) + `"}`
	s.Require().Less(len(cfg), MaxFetchConfigBytes)

	err := s.svc.SetRecipe(adminm.SourceEntityVenue, 19, "test_kind_a", raw(cfg))
	s.Require().Error(err)
	s.True(errors.Is(err, ErrInvalidInput))
}

// The SQL logger prints statements with their values filled in; the recipe
// write must not hand it the config, even at the level that logs everything.
func (s *SourceConfigIntegrationTestSuite) TestSetRecipe_ConfigNeverReachesTheSQLLogger() {
	var logged bytes.Buffer
	verbose := gormlogger.New(log.New(&logged, "", 0), gormlogger.Config{LogLevel: gormlogger.Info})
	svc := NewSourceConfigService(s.db.Session(&gorm.Session{Logger: verbose}))

	_, err := svc.CreateOrUpdate(&adminm.SourceConfig{EntityType: adminm.SourceEntityVenue, EntityID: 23, SourceURL: ptr("https://venue.example.com")})
	s.Require().NoError(err)
	s.Require().Contains(logged.String(), "source_configs", "the logger in this test must be logging statements")

	s.Require().NoError(svc.SetRecipe(adminm.SourceEntityVenue, 23, "test_kind_a", raw(`{"page_key": "never-log-this-value"}`)))
	s.NotContains(logged.String(), "never-log-this-value")
}
