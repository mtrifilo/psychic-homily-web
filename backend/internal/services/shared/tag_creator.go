package shared

import (
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// PublicTagCreator returns the creator an anonymous reader may be shown for a
// tag, or nil. tag must have CreatedBy loaded and carry the VISIBLE usage count.
//
// A contributor creates a tag only by applying it, so naming one beside no
// visible use would tie them to a private collection or a hidden show. An admin
// can create a tag without applying it, so theirs says nothing of the kind. A
// person who hides their contributions is named in neither case.
func PublicTagCreator(tag *catalogm.Tag) *authm.User {
	creator := tag.CreatedBy
	if creator == nil || (tag.UsageCount == 0 && !creator.IsAdmin) {
		return nil
	}
	if ResolvePublicContributorCredit(creator).Name == "" {
		return nil
	}
	return creator
}
