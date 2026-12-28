package admin

import (
	"maps"
	"slices"
	"testing"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	adminm "psychic-homily-backend/internal/models/admin"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

func TestParameterEnumTagsMatchAcceptedValues(t *testing.T) {
	testhelpers.AssertEnumTag(t, AdminGetEntityPendingEditsRequest{}, "EntityType", adminm.ValidPendingEditEntityTypes())
	testhelpers.AssertEnumTag(t, GetEntityHistoryRequest{}, "EntityType", slices.Collect(maps.Keys(validEntityTypes)))
	testhelpers.AssertEnumTag(t, AdminListPendingEditsRequest{}, "EntityType", adminm.ValidPendingEditEntityTypes())
	testhelpers.AssertEnumTag(t, AdminListPendingEditsRequest{}, "Status", []string{
		string(adminm.PendingEditStatusPending),
		string(adminm.PendingEditStatusApproved),
		string(adminm.PendingEditStatusRejected),
	})

	showStatuses := []string{
		string(catalogm.ShowStatusPending),
		string(catalogm.ShowStatusApproved),
		string(catalogm.ShowStatusRejected),
		string(catalogm.ShowStatusPrivate),
	}
	testhelpers.AssertEnumTag(t, GetAdminShowsRequest{}, "Status", showStatuses)
	testhelpers.AssertEnumTag(t, ExportShowsRequest{}, "Status", append(showStatuses, "all"))
}
