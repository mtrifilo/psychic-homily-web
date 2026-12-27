package community

import (
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	communitym "psychic-homily-backend/internal/models/community"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

func TestParameterEnumTagsMatchAcceptedValues(t *testing.T) {
	testhelpers.AssertEnumTag(t, GetUserCollectionsContainingHandlerRequest{}, "EntityType", communitym.AllCollectionEntityTypes)
	testhelpers.AssertEnumTag(t, GetEntityCollectionsHandlerRequest{}, "EntityType", communitym.AllCollectionEntityTypes)
	testhelpers.AssertEnumTag(t, AdminListEntityRequestsRequest{}, "EntityType", []string{
		communitym.EntityRequestArtist,
		communitym.EntityRequestRelease,
		communitym.EntityRequestLabel,
		communitym.EntityRequestShow,
		communitym.EntityRequestVenue,
		communitym.EntityRequestFestival,
	})
	testhelpers.AssertEnumTag(t, AdminListEntityRequestsRequest{}, "State", []string{
		string(communitym.EntityRequestStatePending),
		string(communitym.EntityRequestStateApproved),
		string(communitym.EntityRequestStateRejected),
		string(communitym.EntityRequestStateWithdrawn),
	})
	testhelpers.AssertEnumTag(t, GetUserFollowingRequest{}, "Type", []string{
		string(engagementm.BookmarkEntityArtist),
		string(engagementm.BookmarkEntityVenue),
		string(engagementm.BookmarkEntityLabel),
		string(engagementm.BookmarkEntityFestival),
		string(engagementm.BookmarkEntityTag),
		string(engagementm.BookmarkEntityScene),
		"all",
	})
}
