package shared

import (
	"gorm.io/gorm"

	"psychic-homily-backend/internal/logger"
	authm "psychic-homily-backend/internal/models/auth"
)

// PublicUserID is the one rule for the account id a public response may carry:
// the id of an open account, and nil for one that is closed, purged or not
// loaded. The id of a closed account would tie everything the person left
// behind back together after their name is gone.
//
// CALLERS USING A COLUMN-RESTRICTED Select MUST LOAD id, is_active and
// deleted_at. Without is_active every account reads as closed.
func PublicUserID(user *authm.User) *uint {
	if user == nil || user.ID == 0 || !user.CanSignIn() {
		return nil
	}
	id := user.ID
	return &id
}

// BatchPublicUserIDs is PublicUserID for stored ids whose accounts the caller
// has not loaded, keyed by the stored id. An id that may not be published is
// absent, so indexing the map gives nil. Zero ids are ignored, which lets a
// caller pass UserIDOrZero of a nullable column.
//
// A failed lookup is logged and withholds every id.
func BatchPublicUserIDs(db *gorm.DB, userIDs []uint) map[uint]*uint {
	public := make(map[uint]*uint)
	seen := make(map[uint]bool, len(userIDs))
	stored := make([]uint, 0, len(userIDs))
	for _, id := range userIDs {
		if id != 0 && !seen[id] {
			seen[id] = true
			stored = append(stored, id)
		}
	}
	if len(stored) == 0 {
		return public
	}

	var users []authm.User
	if err := db.Select("id, is_active, deleted_at").Where("id IN ?", stored).Find(&users).Error; err != nil {
		logger.Default().Error("public_user_ids_lookup_failed", "error", err.Error())
		return public
	}
	for i := range users {
		if id := PublicUserID(&users[i]); id != nil {
			public[users[i].ID] = id
		}
	}
	return public
}
