package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"

	notificationm "psychic-homily-backend/internal/models/notification"
)

// The exported view is the inventory itself, entry for entry, so a caller
// outside the package sees exactly the tables the delete path walks.
func TestEntityRefColumns_MirrorsTheDeleteInventory(t *testing.T) {
	refs := entityRefsWalkedOnDelete()
	cols := EntityRefColumns()
	assert.Len(t, cols, len(refs))
	for i, ref := range refs {
		assert.Equal(t, EntityRefColumn{Table: ref.table, IDColumn: ref.idCol}, cols[i])
	}
}

func TestAlertTypes_ExportedListsAreCopies(t *testing.T) {
	assert.Equal(t, []string{notificationm.NotificationEntityVenueShowAlert}, AlertTypesNamingEntity("venue"))
	assert.Equal(t, []string{notificationm.NotificationEntityArtistShowAlert}, AlertTypesNamingEntity("show"))
	assert.Empty(t, AlertTypesNamingEntity("artist"))

	got := AlertTypesNamingEntity("venue")
	got[0] = "changed"
	assert.Equal(t, notificationm.NotificationEntityVenueShowAlert, AlertTypesNamingEntity("venue")[0])

	subjects := AlertTypesWithArtistSubject()
	assert.Equal(t, []string{notificationm.NotificationEntityArtistShowAlert}, subjects)
	subjects[0] = "changed"
	assert.Equal(t, notificationm.NotificationEntityArtistShowAlert, AlertTypesWithArtistSubject()[0])
}
