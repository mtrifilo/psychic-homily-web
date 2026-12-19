package stageguard

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"psychic-homily-backend/internal/config"
)

const (
	testSigningKey   = "test-signing-key-0123456789abcdef"
	testDBPassword   = "test-db-password"
	stageTestDBURL   = "postgres://postgres:" + testDBPassword + "@stage-db.example.test:34056/railway"
	backendTestDBURL = "postgres://postgres:" + testDBPassword + "@postgres.railway.internal:5432/railway"
	prodTestDBURL    = "postgres://postgres:" + testDBPassword + "@shuttle.proxy.rlwy.net:24983/railway"
	testPrivateHost  = "postgres.railway.internal"
	testProxyHost    = "stage-db.example.test"
	testProxyPort    = "34056"
)

func stageTarget() Target {
	return Target{
		Environment:                "stage",
		BackendRailwayEnvironment:  "stage",
		DatabaseRailwayEnvironment: "stage",
		FrontendURL:                StageFrontendURL,
		DatabaseURL:                stageTestDBURL,
		BackendDatabaseURL:         backendTestDBURL,
		DatabasePrivateHost:        testPrivateHost,
		DatabaseProxyHost:          testProxyHost,
		DatabaseProxyPort:          testProxyPort,
	}
}

func TestCheckTarget_AcceptsStage(t *testing.T) {
	assert.NoError(t, checkTarget(stageTarget()))
}

func TestCheckTarget_RefusesNonStage(t *testing.T) {
	cases := map[string]func(*Target){
		"backend says production":          func(t *Target) { t.Environment = "production" },
		"backend environment unset":        func(t *Target) { t.Environment = "" },
		"backend from production railway":  func(t *Target) { t.BackendRailwayEnvironment = "production" },
		"database from production railway": func(t *Target) { t.DatabaseRailwayEnvironment = "production" },
		"frontend is production":           func(t *Target) { t.FrontendURL = "https://www.psychichomily.com" },
		"frontend unset":                   func(t *Target) { t.FrontendURL = "" },
		"backend uses another database": func(t *Target) {
			t.BackendDatabaseURL = "postgres://u:p@other.railway.internal:5432/railway"
		},
		"database private host unset": func(t *Target) { t.DatabasePrivateHost = "" },
		"backend database url unset":  func(t *Target) { t.BackendDatabaseURL = "" },
		"database proxy unset":        func(t *Target) { t.DatabaseProxyHost = "" },
		"url dials another host": func(t *Target) {
			t.DatabaseURL = "postgres://u:p@other-db.example.test:34056/railway"
		},
		"url dials another port":   func(t *Target) { t.DatabaseProxyPort = "5432" },
		"query host overrides url": func(t *Target) { t.DatabaseURL = stageTestDBURL + "?host=other-db.example.test" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			tgt := stageTarget()
			mutate(&tgt)
			assert.Error(t, checkTarget(tgt))
		})
	}
}

// The production host is refused on any port and in any spelling, even when
// every environment name claims stage.
func TestCheckTarget_RefusesProductionDatabaseHost(t *testing.T) {
	for _, raw := range productionURLs() {
		tgt := stageTarget()
		tgt.DatabaseURL = raw
		err := checkTarget(tgt)
		require.Error(t, err, raw)
		assert.True(t, strings.Contains(err.Error(), "production") || strings.Contains(err.Error(), "more than one host"), err.Error())
	}
}

func productionURLs() []string {
	return []string{
		prodTestDBURL,
		"postgres://u:p@shuttle.proxy.rlwy.net:5432/railway",
		"postgres://u:p@SHUTTLE.PROXY.RLWY.NET:24983/railway",
		"postgres://u:p@shuttle.proxy.rlwy.net.:24983/railway",
		// pgx dials the query's host and port, not the authority's.
		"postgres://u:p@stage-db.example.test:34056/railway?host=shuttle.proxy.rlwy.net&port=24983",
		// pgx dials a comma-separated host list in turn.
		"postgres://u:p@stage-db.example.test:34056,shuttle.proxy.rlwy.net:24983/railway",
	}
}

func TestCheckTarget_RefusesUnparseableDatabaseURL(t *testing.T) {
	for _, raw := range []string{"", "not a url", "host=shuttle.proxy.rlwy.net port=24983"} {
		tgt := stageTarget()
		tgt.DatabaseURL = raw
		assert.Error(t, checkTarget(tgt), raw)
	}
}

// OpenDatabase refuses production's host before dialling, so a caller that
// skipped checkTarget still cannot open it.
func TestOpenDatabase_RefusesProductionBeforeDialling(t *testing.T) {
	for _, raw := range append(productionURLs(), "", "not a url") {
		conn, err := OpenDatabase(raw)
		require.Error(t, err, raw)
		assert.Nil(t, conn)
		assert.Contains(t, err.Error(), "refusing")
		assert.NotContains(t, err.Error(), testDBPassword)
	}
}

func fakeVariables(backend, database map[string]string) VariableSource {
	return func(service string) (map[string]string, error) {
		switch service {
		case BackendService:
			return backend, nil
		case DatabaseService:
			return database, nil
		}
		return nil, errors.New("unknown service")
	}
}

func stageVariables() (map[string]string, map[string]string) {
	backend := map[string]string{
		config.EnvEnvironment:     "stage",
		RailwayEnvironmentNameVar: "stage",
		config.EnvFrontendURL:     StageFrontendURL,
		config.EnvJWTSecretKey:    testSigningKey,
		config.EnvDatabaseURL:     backendTestDBURL,
	}
	database := map[string]string{
		RailwayEnvironmentNameVar: "stage",
		DatabasePublicURLVar:      stageTestDBURL,
		RailwayPrivateDomainVar:   testPrivateHost,
		TCPProxyDomainVar:         testProxyHost,
		TCPProxyPortVar:           testProxyPort,
	}
	return backend, database
}

func TestResolve_AcceptsStageAndListsEverySecret(t *testing.T) {
	backend, database := stageVariables()
	s, err := Resolve(fakeVariables(backend, database))
	require.NoError(t, err)
	assert.Equal(t, stageTestDBURL, s.Target.DatabaseURL)
	assert.Subset(t, s.Secrets(), []string{testSigningKey, testDBPassword, stageTestDBURL, backendTestDBURL})
	for _, secret := range []string{testSigningKey, testDBPassword} {
		assert.NotContains(t, s.Describe(), secret)
	}
}

// A refusal still returns what was read, so the caller can scrub the error.
func TestResolve_RefusalCarriesSecretsToScrub(t *testing.T) {
	backend, database := stageVariables()
	database[DatabasePublicURLVar] = prodTestDBURL
	s, err := Resolve(fakeVariables(backend, database))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "refusing")
	assert.Contains(t, s.Secrets(), testSigningKey)
	assert.NotContains(t, Scrub("dial "+prodTestDBURL+" key "+testSigningKey, s.Secrets()), testDBPassword)
	assert.NotContains(t, Scrub("dial "+prodTestDBURL+" key "+testSigningKey, s.Secrets()), testSigningKey)
}

// Stage's backend derives its own API origin from its frontend; the constant
// commands call must be that origin.
func TestStageAPIOrigin_IsWhatStageResolves(t *testing.T) {
	assert.Equal(t, StageAPIOrigin, config.ResolveBackendOrigin(StageFrontendURL, "", ""))
	backend, database := stageVariables()
	s, err := Resolve(fakeVariables(backend, database))
	require.NoError(t, err)
	origin, err := s.APIOrigin()
	require.NoError(t, err)
	assert.Equal(t, StageAPIOrigin, origin)

	backend[config.EnvBackendPublicURL] = "https://api.psychichomily.com"
	s, err = Resolve(fakeVariables(backend, database))
	require.NoError(t, err)
	_, err = s.APIOrigin()
	require.Error(t, err, "a backend that says its API is elsewhere is refused")
	assert.Contains(t, err.Error(), "refusing")
}

func TestCheckAPIOrigin(t *testing.T) {
	assert.NoError(t, CheckAPIOrigin(StageAPIOrigin))
	assert.NoError(t, CheckAPIOrigin("http://127.0.0.1:43210"), "a test's loopback server")
	assert.NoError(t, CheckAPIOrigin("http://[::1]:43210"))
	for _, origin := range []string{
		"https://stage-api.example",
		"https://passionate-art-production.up.railway.app",
		"http://10.0.0.5:8080",
		"https://127.0.0.1:43210",
		"http://localhost:43210",
		"http://127.0.0.1:43210/auth",
		"https://api.psychichomily.com",
		"https://API.psychichomily.com.",
		"https://psychichomily.com",
		"https://www.psychichomily.com",
		"https://stage.psychichomily.com",
		"http://stage.api.psychichomily.com",
		"https://stage.api.psychichomily.com:8443",
		"https://stage.api.psychichomily.com/x",
		"https://stage.api.psychichomily.com?x=1",
		"https://user:pw@stage.api.psychichomily.com",
		"ftp://stage.api.psychichomily.com",
		"stage.api.psychichomily.com",
		"",
	} {
		assert.Error(t, CheckAPIOrigin(origin), origin)
	}
}

func TestResolve_StopsOnRailwayError(t *testing.T) {
	failing := func(string) (map[string]string, error) { return nil, errors.New("railway is down") }
	_, err := Resolve(failing)
	assert.Error(t, err)
}

func TestCloseDatabase_AcceptsNil(t *testing.T) {
	CloseDatabase((*gorm.DB)(nil))
}
