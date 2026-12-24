package routes

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	communityh "psychic-homily-backend/internal/api/handlers/community"
	"psychic-homily-backend/internal/api/middleware"
)

// declareCollectionUpdateNoContent documents PUT /collections/{slug}'s second
// success status.
//
// The handler chooses its status at runtime through the output struct's Status
// field, which huma reads but does not document, so the operation would
// otherwise publish only the 200 that its body type implies. A status a client
// can receive and the spec does not name is a contract the generated frontend
// types cannot describe.
//
// Registered on both the canonical and the legacy path, because both are the
// same handler and a spec that documented one and not the other would say the
// two behave differently.
func declareCollectionUpdateNoContent(o *huma.Operation) {
	if o.Responses == nil {
		o.Responses = map[string]*huma.Response{}
	}
	o.Responses["204"] = &huma.Response{
		Description: "The update was applied and the caller may not read the result. " +
			"Reached by an admin whose update leaves a collection private.",
	}
	// THE ERROR CODES HAVE TO BE NAMED ONCE A SECOND SUCCESS IS. huma emits its
	// catch-all `default` error response only for an operation with exactly one
	// declared response and no explicit error list, so declaring the 204 above
	// silently removes the ErrorModel from this operation's document unless the
	// codes are listed here.
	//
	// 422 and 500 are NOT listed: huma appends both itself to any operation that
	// declares errors and takes a path parameter or a body, and this one takes
	// both.
	o.Errors = []int{
		http.StatusUnauthorized, // no session
		http.StatusForbidden,    // visible, not editable
		http.StatusNotFound,     // never used, or gated
	}
}

// setupCollectionRoutes configures collection endpoints.
// Both /collections/ and /crates/ paths are registered for backward compatibility.
// Public endpoints use optional auth (for private collection access checks).
// CRUD, item management, and subscription endpoints require authentication.
func setupCollectionRoutes(rc RouteContext) {
	collectionHandler := communityh.NewCollectionHandler(rc.SC.Collection, rc.SC.AuditLog, rc.SC.ShowVisibility)

	// Public collection endpoints with optional auth
	optionalAuthGroup := huma.NewGroup(rc.API, "")
	optionalAuthGroup.UseMiddleware(middleware.OptionalHumaJWTMiddleware(rc.SC.JWT))

	// Canonical /collections/ paths
	huma.Get(optionalAuthGroup, "/collections", collectionHandler.ListCollectionsHandler)
	huma.Get(optionalAuthGroup, "/collections/{slug}", collectionHandler.GetCollectionHandler)
	huma.Get(optionalAuthGroup, "/collections/{slug}/stats", collectionHandler.GetCollectionStatsHandler)
	// PSY-366: artist-relationship subgraph for collection's artist items.
	huma.Get(optionalAuthGroup, "/collections/{slug}/graph", collectionHandler.GetCollectionGraphHandler)

	// Legacy /crates/ paths (backward compat)
	huma.Get(optionalAuthGroup, "/crates", collectionHandler.ListCollectionsHandler)
	huma.Get(optionalAuthGroup, "/crates/{slug}", collectionHandler.GetCollectionHandler)
	huma.Get(optionalAuthGroup, "/crates/{slug}/stats", collectionHandler.GetCollectionStatsHandler)
	huma.Get(optionalAuthGroup, "/crates/{slug}/graph", collectionHandler.GetCollectionGraphHandler)

	// Protected collection endpoints — canonical /collections/ paths
	huma.Post(rc.Protected, "/collections", collectionHandler.CreateCollectionHandler)
	huma.Put(rc.Protected, "/collections/{slug}", collectionHandler.UpdateCollectionHandler,
		declareCollectionUpdateNoContent)
	huma.Delete(rc.Protected, "/collections/{slug}", collectionHandler.DeleteCollectionHandler)
	// Clone/fork (PSY-351). Auth required, no trust-tier gate.
	huma.Post(rc.Protected, "/collections/{slug}/clone", collectionHandler.CloneCollectionHandler)

	// Protected collection endpoints — legacy /crates/ paths (backward compat)
	huma.Post(rc.Protected, "/crates", collectionHandler.CreateCollectionHandler)
	huma.Put(rc.Protected, "/crates/{slug}", collectionHandler.UpdateCollectionHandler,
		declareCollectionUpdateNoContent)
	huma.Delete(rc.Protected, "/crates/{slug}", collectionHandler.DeleteCollectionHandler)
	huma.Post(rc.Protected, "/crates/{slug}/clone", collectionHandler.CloneCollectionHandler)

	// Collection item management — canonical /collections/ paths
	huma.Post(rc.Protected, "/collections/{slug}/items", collectionHandler.AddItemHandler)
	// PSY-823: bulk-add ({items: [...]}) with partial-success semantics. Used
	// by the AddItemsPicker drawer for canon-list curation (e.g. "the 200
	// best albums of the 2010s").
	huma.Post(rc.Protected, "/collections/{slug}/items/bulk", collectionHandler.BulkAddItemsHandler)
	huma.Patch(rc.Protected, "/collections/{slug}/items/{item_id}", collectionHandler.UpdateItemHandler)
	huma.Delete(rc.Protected, "/collections/{slug}/items/{item_id}", collectionHandler.RemoveItemHandler)
	huma.Put(rc.Protected, "/collections/{slug}/items/reorder", collectionHandler.ReorderItemsHandler)
	// PSY-823: paste-URL preview helper. Maps canonical PH slugs to entity
	// ids + display metadata in one round-trip so the picker's per-row chips
	// render without per-row fetches.
	huma.Post(rc.Protected, "/collections/resolve-items", collectionHandler.ResolveCollectionItemsHandler)

	// Collection item management — legacy /crates/ paths (backward compat)
	huma.Post(rc.Protected, "/crates/{slug}/items", collectionHandler.AddItemHandler)
	huma.Post(rc.Protected, "/crates/{slug}/items/bulk", collectionHandler.BulkAddItemsHandler)
	huma.Patch(rc.Protected, "/crates/{slug}/items/{item_id}", collectionHandler.UpdateItemHandler)
	huma.Delete(rc.Protected, "/crates/{slug}/items/{item_id}", collectionHandler.RemoveItemHandler)
	huma.Put(rc.Protected, "/crates/{slug}/items/reorder", collectionHandler.ReorderItemsHandler)
	huma.Post(rc.Protected, "/crates/resolve-items", collectionHandler.ResolveCollectionItemsHandler)

	// Collection subscription — canonical /collections/ paths
	huma.Post(rc.Protected, "/collections/{slug}/subscribe", collectionHandler.SubscribeHandler)
	huma.Delete(rc.Protected, "/collections/{slug}/subscribe", collectionHandler.UnsubscribeHandler)

	// Collection subscription — legacy /crates/ paths (backward compat)
	huma.Post(rc.Protected, "/crates/{slug}/subscribe", collectionHandler.SubscribeHandler)
	huma.Delete(rc.Protected, "/crates/{slug}/subscribe", collectionHandler.UnsubscribeHandler)

	// PSY-352: collection like/unlike. Idempotent — POST creates or no-ops if
	// already liked, DELETE removes or no-ops if not liked. Returns the
	// post-mutation aggregate count + caller's like state.
	collectionLikeHandler := communityh.NewCollectionLikeHandler(rc.SC.Collection)
	huma.Post(rc.Protected, "/collections/{slug}/like", collectionLikeHandler.LikeCollectionHandler)
	huma.Delete(rc.Protected, "/collections/{slug}/like", collectionLikeHandler.UnlikeCollectionHandler)
	huma.Post(rc.Protected, "/crates/{slug}/like", collectionLikeHandler.LikeCollectionHandler)
	huma.Delete(rc.Protected, "/crates/{slug}/like", collectionLikeHandler.UnlikeCollectionHandler)

	// PSY-354: collection tag management. Same edit-access rule as
	// AddItem (creator OR collaborative-and-authenticated); a removal must also
	// pass TagService.RemoveTagFromEntity's rule. Both /collections/ and /crates/
	// paths registered for backward compat.
	huma.Post(rc.Protected, "/collections/{slug}/tags", collectionHandler.AddCollectionTagHandler)
	huma.Delete(rc.Protected, "/collections/{slug}/tags/{tag_id}", collectionHandler.RemoveCollectionTagHandler)
	huma.Post(rc.Protected, "/crates/{slug}/tags", collectionHandler.AddCollectionTagHandler)
	huma.Delete(rc.Protected, "/crates/{slug}/tags/{tag_id}", collectionHandler.RemoveCollectionTagHandler)

	// Admin: feature/unfeature collections — canonical /collections/ paths
	// (PSY-423: rc.Admin enforces auth + IsAdmin)
	huma.Put(rc.Admin, "/collections/{slug}/feature", collectionHandler.SetFeaturedHandler)

	// Admin: feature/unfeature collections — legacy /crates/ paths (backward compat)
	huma.Put(rc.Admin, "/crates/{slug}/feature", collectionHandler.SetFeaturedHandler)

	// Entity collections — public, find collections containing a given entity
	huma.Get(optionalAuthGroup, "/collections/entity/{entity_type}/{entity_id}", collectionHandler.GetEntityCollectionsHandler)
	huma.Get(optionalAuthGroup, "/crates/entity/{entity_type}/{entity_id}", collectionHandler.GetEntityCollectionsHandler)

	// User's public collections — public, for profile pages
	huma.Get(optionalAuthGroup, "/users/{username}/collections", collectionHandler.GetUserPublicCollectionsHandler)
	huma.Get(optionalAuthGroup, "/users/{username}/crates", collectionHandler.GetUserPublicCollectionsHandler)

	// User's own collections (created + subscribed)
	huma.Get(rc.Protected, "/auth/collections", collectionHandler.GetUserCollectionsHandler)

	// PSY-359: which of the user's own collections already contain a given
	// entity. Backs the multi-select Add-to-Collection popover so it can
	// pre-check rows in a single round-trip (no N+1 contains-check fan-out).
	huma.Get(rc.Protected, "/auth/collections/contains", collectionHandler.GetUserCollectionsContainingHandler)

	// Legacy user collections path (backward compat)
	huma.Get(rc.Protected, "/auth/crates", collectionHandler.GetUserCollectionsHandler)
	huma.Get(rc.Protected, "/auth/crates/contains", collectionHandler.GetUserCollectionsContainingHandler)
}
