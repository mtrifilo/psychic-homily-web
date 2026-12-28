package catalog

import (
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

func TestParameterEnumTagsMatchAcceptedValues(t *testing.T) {
	testhelpers.AssertEnumTag(t, ListTagsRequest{}, "EntityType", catalogm.TagEntityTypes)
	testhelpers.AssertEnumTag(t, GetChartEntityRankRequest{}, "EntityType", []string{
		string(contracts.ChartRankEntityShow),
		string(contracts.ChartRankEntityArtist),
		string(contracts.ChartRankEntityVenue),
		string(contracts.ChartRankEntityRelease),
	})
}
