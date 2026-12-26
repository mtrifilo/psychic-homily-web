package admin

import (
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// The artist pass creates no placeholder artist; the show pass still puts one
// on the bill, and a later artist pass reports the stored row as a duplicate.
func (suite *DataSyncServiceIntegrationTestSuite) TestImport_PlaceholderActs() {
	req := contracts.DataImportRequest{
		Artists: []contracts.ExportedArtist{{Name: "TBA"}},
		Shows: []contracts.ExportedShow{{
			Title: "Bill With TBA", EventDate: "2026-11-20T03:00:00Z", Status: "approved",
			Venues:  []contracts.ExportedVenue{{Name: "Sync Room", City: "Phoenix", State: "AZ"}},
			Artists: []contracts.ExportedShowArtist{{Name: "Sync Headliner", Position: 0}, {Name: "TBA", Position: 1}},
		}},
	}
	result, err := suite.service.ImportData(req)
	suite.Require().NoError(err)
	suite.Equal(0, result.Artists.Imported)
	suite.Contains(result.Artists.Messages[0], "placeholder credit")
	suite.Equal(1, result.Shows.Imported, "messages: %v", result.Shows.Messages)

	var acts []string
	suite.Require().NoError(suite.db.Table("show_artists sa").Joins("JOIN artists a ON a.id = sa.artist_id").
		Order("sa.position").Pluck("a.name", &acts).Error)
	suite.Equal([]string{"Sync Headliner", "TBA"}, acts)

	result, err = suite.service.ImportData(contracts.DataImportRequest{Artists: req.Artists})
	suite.Require().NoError(err)
	suite.Equal(1, result.Artists.Duplicates)
	var n int64
	suite.Require().NoError(suite.db.Model(&catalogm.Artist{}).Where("name = 'TBA'").Count(&n).Error)
	suite.Equal(int64(1), n)
}
