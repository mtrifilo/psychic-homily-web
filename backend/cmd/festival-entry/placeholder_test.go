package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/testutil"
)

// A lineup keeps an unannounced act, creating the artist the first time.
func TestProcessLineupArtist_KeepsAPlaceholderAct(t *testing.T) {
	testDB := testutil.SetupTestPostgres(t)
	defer testDB.Cleanup()
	defer func(was bool) { dryRun = was }(dryRun)
	dryRun = false

	service := catalog.NewFestivalService(testDB.DB)
	stats := &importStats{}
	festivalID := createFestivalFromInput(testDB.DB, service, &FestivalInput{
		Name: "Placeholder Fest", SeriesSlug: "placeholder-fest", EditionYear: 2026,
		StartDate: "2026-10-01", EndDate: "2026-10-02", LineupOrder: "source",
	}, stats)
	require.NotZero(t, festivalID)

	processLineupArtist(testDB.DB, service, festivalID, LineupArtistInput{Artist: "TBA", BillingTier: "not_stated"}, stats)
	require.Zero(t, stats.errors)
	require.Equal(t, 1, stats.lineupEntriesAdded)

	var names []string
	require.NoError(t, testDB.DB.Model(&catalogm.FestivalArtist{}).
		Joins("JOIN artists ON artists.id = festival_artists.artist_id").Pluck("artists.name", &names).Error)
	require.Equal(t, []string{"TBA"}, names)
}
