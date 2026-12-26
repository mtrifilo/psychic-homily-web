package pipeline

import (
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// A scraped bill keeps an unannounced act, creating the artist the first time.
func (suite *DiscoveryIntegrationTestSuite) TestImportEvents_KeepsPlaceholderActs() {
	date := func(days int) string { return time.Now().AddDate(0, 1, days).Format("2006-01-02") }
	result, err := suite.svc.ImportEvents([]contracts.DiscoveredEvent{
		suite.makeEvent("evt-tba-1", "Wednesday", "valley-bar", date(0), []string{"Wednesday", "TBA"}),
		suite.makeEvent("evt-tba-2", "TBA", "valley-bar", date(1), []string{"TBA"}),
	}, false, false, catalogm.ShowStatusApproved)
	suite.Require().NoError(err)
	suite.Equal(2, result.Imported, "messages: %v", result.Messages)
	suite.Equal(0, result.Errors)

	var acts int64
	suite.Require().NoError(suite.db.Table("show_artists sa").
		Joins("JOIN artists a ON a.id = sa.artist_id").
		Joins("JOIN shows s ON s.id = sa.show_id").
		Where("a.name = 'TBA' AND s.source_event_id IN ?", []string{"evt-tba-1", "evt-tba-2"}).
		Count(&acts).Error)
	suite.Equal(int64(2), acts)
}
