package catalog

import (
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

func TestParameterEnumTagsMatchAcceptedValues(t *testing.T) {
	testhelpers.AssertEnumTag(t, ListTagsRequest{}, "EntityType", catalogm.TagEntityTypes)
	testhelpers.AssertEnumTag(t, ListTagEntitiesRequest{}, "EntityType", catalogm.TagEntityTypes)
	testhelpers.AssertEnumTag(t, ListEntityTagsRequest{}, "EntityType", catalogm.TagEntityTypes)
	testhelpers.AssertEnumTag(t, ListLabelsRequest{}, "Status", []string{
		string(catalogm.LabelStatusActive),
		string(catalogm.LabelStatusInactive),
		string(catalogm.LabelStatusDefunct),
	})
	testhelpers.AssertEnumTag(t, ListLabelsRequest{}, "Sort", []string{
		string(contracts.LabelListSortName),
		string(contracts.LabelListSortUpcoming),
	})
	testhelpers.AssertEnumTag(t, ListFestivalsRequest{}, "Status", []string{
		string(catalogm.FestivalStatusAnnounced),
		string(catalogm.FestivalStatusConfirmed),
		string(catalogm.FestivalStatusCancelled),
		string(catalogm.FestivalStatusCompleted),
	})
	testhelpers.AssertEnumTag(t, GetRelatedArtistsRequest{}, "Type", []string{
		catalogm.RelationshipTypeSimilar,
		catalogm.RelationshipTypeSharedBills,
		catalogm.RelationshipTypeSharedLabel,
		catalogm.RelationshipTypeSideProject,
		catalogm.RelationshipTypeMemberOf,
		catalogm.RelationshipTypeRadioCooccurrence,
	})
	testhelpers.AssertEnumTag(t, GetChartEntityRankRequest{}, "EntityType", []string{
		string(contracts.ChartRankEntityShow),
		string(contracts.ChartRankEntityArtist),
		string(contracts.ChartRankEntityVenue),
		string(contracts.ChartRankEntityRelease),
	})
}
