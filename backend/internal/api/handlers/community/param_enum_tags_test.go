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
	testhelpers.AssertEnumTag(t, ListCollectionsHandlerRequest{}, "EntityType", communitym.AllCollectionEntityTypes)
	testhelpers.AssertEnumTag(t, ListRequestsHandlerRequest{}, "EntityType", []string{
		communitym.RequestEntityArtist,
		communitym.RequestEntityRelease,
		communitym.RequestEntityLabel,
		communitym.RequestEntityShow,
		communitym.RequestEntityVenue,
		communitym.RequestEntityFestival,
	})
	testhelpers.AssertEnumTag(t, ListRequestsHandlerRequest{}, "Status", []string{
		communitym.RequestStatusPending,
		communitym.RequestStatusInProgress,
		communitym.RequestStatusPendingFulfillment,
		communitym.RequestStatusFulfilled,
		communitym.RequestStatusRejected,
		communitym.RequestStatusCancelled,
	})
	testhelpers.AssertEnumTag(t, AdminListEntityReportsRequest{}, "EntityType", communitym.ValidEntityReportEntityTypes())
	testhelpers.AssertEnumTag(t, AdminListEntityReportsRequest{}, "Status", []string{
		string(communitym.EntityReportStatusPending),
		string(communitym.EntityReportStatusResolved),
		string(communitym.EntityReportStatusDismissed),
	})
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
	testhelpers.AssertEnumTag(t, GetUserFollowingByTypeRequest{}, "Type", []string{
		string(engagementm.BookmarkEntityArtist),
		string(engagementm.BookmarkEntityVenue),
		string(engagementm.BookmarkEntityLabel),
		string(engagementm.BookmarkEntityFestival),
		string(engagementm.BookmarkEntityTag),
		string(engagementm.BookmarkEntityScene),
		"all",
	})
}
