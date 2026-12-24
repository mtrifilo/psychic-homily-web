package errors

import (
	"fmt"
)

// Tag error codes
const (
	CodeTagNotFound              = "TAG_NOT_FOUND"
	CodeTagExists                = "TAG_EXISTS"
	CodeTagAliasExists           = "TAG_ALIAS_EXISTS"
	CodeEntityTagExists          = "ENTITY_TAG_EXISTS"
	CodeEntityTagNotFound        = "ENTITY_TAG_NOT_FOUND"
	CodeEntityTagRemoveForbidden = "ENTITY_TAG_REMOVE_FORBIDDEN"
	CodeTagCreationForbidden     = "TAG_CREATION_FORBIDDEN"
	CodeTagCategoryAdminOnly     = "TAG_CATEGORY_ADMIN_ONLY"
	CodeTagCategoryTierOnly      = "TAG_CATEGORY_TIER_ONLY"
	CodeTagNameInvalid           = "TAG_NAME_INVALID"
	CodeTagMergeInvalid          = "TAG_MERGE_INVALID"
	CodeTagMergeAliasConflict    = "TAG_MERGE_ALIAS_CONFLICT"
	CodeTagHierarchyCycle        = "TAG_HIERARCHY_CYCLE"
	CodeTagHierarchyNotGenre     = "TAG_HIERARCHY_NOT_GENRE"
	CodeTagBulkActionInvalid     = "TAG_BULK_ACTION_INVALID"
)

// TagError represents a tag-related error with additional context.
type TagError struct {
	Code     string
	Message  string
	Internal error
}

// Error implements the error interface.
func (e *TagError) Error() string {
	if e.Internal != nil {
		return fmt.Sprintf("%s: %s (internal: %v)", e.Code, e.Message, e.Internal)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap returns the internal error for errors.Is/As compatibility.
func (e *TagError) Unwrap() error {
	return e.Internal
}

// ErrTagNotFound creates a tag not found error.
func ErrTagNotFound(tagID uint) *TagError {
	return &TagError{
		Code:    CodeTagNotFound,
		Message: fmt.Sprintf("Tag %d not found", tagID),
	}
}

// ErrTagNotFoundBySlug creates a tag not found by slug error.
func ErrTagNotFoundBySlug(slug string) *TagError {
	return &TagError{
		Code:    CodeTagNotFound,
		Message: fmt.Sprintf("Tag '%s' not found", slug),
	}
}

// ErrTagExists creates a duplicate tag error.
func ErrTagExists(name string) *TagError {
	return &TagError{
		Code:    CodeTagExists,
		Message: fmt.Sprintf("Tag '%s' already exists", name),
	}
}

// ErrTagAliasExists creates a duplicate alias error.
func ErrTagAliasExists(alias string) *TagError {
	return &TagError{
		Code:    CodeTagAliasExists,
		Message: fmt.Sprintf("Alias '%s' already exists", alias),
	}
}

// ErrEntityTagExists creates a duplicate entity tag error.
func ErrEntityTagExists(tagID uint, entityType string, entityID uint) *TagError {
	return &TagError{
		Code:    CodeEntityTagExists,
		Message: fmt.Sprintf("Tag %d already applied to %s %d", tagID, entityType, entityID),
	}
}

// ErrEntityTagNotFound creates an entity tag not found error.
func ErrEntityTagNotFound(tagID uint, entityType string, entityID uint) *TagError {
	return &TagError{
		Code:    CodeEntityTagNotFound,
		Message: fmt.Sprintf("Tag %d not applied to %s %d", tagID, entityType, entityID),
	}
}

// ErrEntityTagRemoveForbidden is returned when the ownership rule refuses a
// caller removing a tag from an entity. Tier-gated categories refuse with
// ErrTagCategoryTierOnly instead. onCollection is whether the entity is a
// collection, whose creator the rule also admits.
func ErrEntityTagRemoveForbidden(onCollection bool) *TagError {
	message := "Only the person who added this tag or an admin can remove it."
	if onCollection {
		message = "Only the person who added this tag, the collection's creator or an admin can remove it."
	}
	return &TagError{
		Code:    CodeEntityTagRemoveForbidden,
		Message: message,
	}
}

// ErrTagCreationForbidden creates a forbidden error for new users trying to create tags.
func ErrTagCreationForbidden() *TagError {
	return &TagError{
		Code:    CodeTagCreationForbidden,
		Message: "New users can only apply existing tags. Reach Contributor tier to create new tags.",
	}
}

// ErrTagCategoryAdminOnly is returned when a non-admin caller's request would
// MINT a tag in an admin-only category. Applying an existing tag of that
// category is unaffected, and the message says so, because on the entity
// endpoint the two are the same request shape: minting is what happens when the
// name the caller sent matched nothing.
//
// Distinct from ErrTagCreationForbidden, which turns on the caller's trust tier.
// Only admin clears this one.
func ErrTagCategoryAdminOnly(category string) *TagError {
	return &TagError{
		Code:    CodeTagCategoryAdminOnly,
		Message: fmt.Sprintf("Only admins can create %s tags. You can still apply an existing %s tag.", category, category),
	}
}

// ErrTagCategoryTierOnly is returned when a caller below the trusted
// contributor tier APPLIES a tag of a tier-gated category to an entity, or
// REMOVES one.
//
// Distinct from ErrTagCategoryAdminOnly, which turns on who may bring the NAME
// into the vocabulary. This one turns on who may say what the name is attached
// to, so a trusted contributor clears it without being an admin.
func ErrTagCategoryTierOnly(category string) *TagError {
	return &TagError{
		Code:    CodeTagCategoryTierOnly,
		Message: fmt.Sprintf("Only trusted contributors can add or remove %s tags. Reach Trusted Contributor tier to change one.", category),
	}
}

// ErrTagNameInvalid creates a validation error for invalid tag names.
func ErrTagNameInvalid(reason string) *TagError {
	return &TagError{
		Code:    CodeTagNameInvalid,
		Message: fmt.Sprintf("Invalid tag name: %s", reason),
	}
}

// ErrTagMergeInvalid creates an error for invalid merge operations
// (self-merge, merging a tag into one of its aliases, etc.).
func ErrTagMergeInvalid(reason string) *TagError {
	return &TagError{
		Code:    CodeTagMergeInvalid,
		Message: fmt.Sprintf("Invalid tag merge: %s", reason),
	}
}

// ErrTagMergeAliasConflict creates an error when a merge would produce
// an alias collision that cannot be auto-resolved.
func ErrTagMergeAliasConflict(alias string, existingTagID uint) *TagError {
	return &TagError{
		Code:    CodeTagMergeAliasConflict,
		Message: fmt.Sprintf("Cannot merge: alias '%s' already points to tag %d", alias, existingTagID),
	}
}

// ErrTagHierarchyCycle is returned when setting a tag's parent would
// create a cycle (direct self-parent, or proposed parent is a descendant
// of the tag). Maps to HTTP 400.
func ErrTagHierarchyCycle(detail string) *TagError {
	return &TagError{
		Code:    CodeTagHierarchyCycle,
		Message: fmt.Sprintf("Cannot set parent: %s", detail),
	}
}

// ErrTagHierarchyNotGenre is returned when the hierarchy editor is applied
// to a non-genre tag (either as the tag being mutated or the proposed parent).
// Maps to HTTP 400.
func ErrTagHierarchyNotGenre(tagName, category string) *TagError {
	return &TagError{
		Code:    CodeTagHierarchyNotGenre,
		Message: fmt.Sprintf("Tag hierarchy is genre-only; '%s' is category '%s'", tagName, category),
	}
}

// ErrTagBulkActionInvalid is returned when the admin bulk-action endpoint is
// called with an unknown action verb, an empty/oversized tag_ids list, etc.
// Maps to HTTP 400.
func ErrTagBulkActionInvalid(reason string) *TagError {
	return &TagError{
		Code:    CodeTagBulkActionInvalid,
		Message: fmt.Sprintf("Invalid bulk action: %s", reason),
	}
}
