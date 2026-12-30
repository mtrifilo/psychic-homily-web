// Collection types — aligned with backend contracts/collection.go response types.

import type { EntityTag, TagSummary } from '@/features/tags/types'

/**
 * Maximum length, in characters, for collection description and per-item notes.
 * Mirrors backend `contracts.MaxCollectionDescriptionLength` /
 * `MaxCollectionItemNotesLength`, both aliased to `models.MaxCommentBodyLength`.
 * Update both sides together if the comment limit ever changes (PSY-349).
 */
export const MAX_COLLECTION_MARKDOWN_LENGTH = 10000

/**
 * PSY-371: maximum length for `cover_image_url`. The browser address-bar
 * de-facto cap is ~2048 chars; longer URLs almost always indicate
 * pasted-malformed input. We cap on the client to surface the error
 * inline rather than letting the request fail at the backend.
 */
export const MAX_COVER_IMAGE_URL_LENGTH = 2048

/**
 * PSY-371: validate a candidate cover-image URL for the Edit Collection
 * dialog.
 *
 * Returns `null` for valid input (including empty string — empty means
 * "clear the cover" and is always acceptable). Returns a short, human
 * error message otherwise so the form can display it inline.
 *
 * Rules:
 * - empty string → null (clearing is intentional)
 * - must parse as a URL via the WHATWG `URL` constructor
 * - protocol must be `http:` or `https:` (no `data:`, `file:`, `javascript:`)
 * - length must not exceed `MAX_COVER_IMAGE_URL_LENGTH`
 *
 * Server-side sanitization is the source of truth; this is purely UX so
 * curators see the problem before they hit Save.
 */
export function validateCoverImageUrl(value: string): string | null {
  const trimmed = value.trim()
  if (trimmed.length === 0) return null

  if (trimmed.length > MAX_COVER_IMAGE_URL_LENGTH) {
    return `URL is too long (max ${MAX_COVER_IMAGE_URL_LENGTH} characters).`
  }

  // PSY-894 D6: one tightened message for both parse failures and
  // non-http(s) protocols — matches the locked edit-form design copy.
  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    return 'Enter a valid http(s) image URL.'
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return 'Enter a valid http(s) image URL.'
  }

  return null
}

export const COLLECTION_ENTITY_TYPES = [
  'artist',
  'release',
  'label',
  'show',
  'venue',
  'festival',
] as const

export type CollectionEntityType = (typeof COLLECTION_ENTITY_TYPES)[number]

/**
 * Minimal source-collection snapshot returned alongside a forked
 * collection so the frontend can render inline attribution. Always nil
 * when the source has been deleted (FK was set to NULL by ON DELETE
 * SET NULL on the backend). PSY-351.
 */
export interface ForkedFromInfo {
  id: number
  title: string
  slug: string
  creator_id: number
  creator_name: string
}

/**
 * Display mode for a collection.
 * - 'ranked'   → numbered positions, drag-to-reorder
 * - 'unranked' → flat grid/list, no numbers (default)
 */
export const COLLECTION_DISPLAY_MODES = ['ranked', 'unranked'] as const
export type CollectionDisplayMode = (typeof COLLECTION_DISPLAY_MODES)[number]

/**
 * Collection list item (returned by list endpoints, without items array).
 *
 * `description` is the raw markdown source (used to re-populate the editor on
 * Edit). `description_html` is the server-rendered + sanitized HTML produced
 * by goldmark + bluemonday — same allowlist as comments and field notes.
 * Render `description_html` with `dangerouslySetInnerHTML` for display; never
 * render `description` raw (it may contain markdown markers but is safe text).
 */
export interface Collection {
  id: number
  title: string
  slug: string
  description: string
  description_html?: string
  creator_id: number
  creator_name: string
  /**
   * Creator's username, used to link the attribution to /users/:username.
   * Null when the user has not set a username — render the name as plain
   * text in that case (PSY-353).
   */
  creator_username?: string | null
  collaborative: boolean
  cover_image_url?: string | null
  is_public: boolean
  is_featured: boolean
  /**
   * PSY-1500 / PSY-1504: start of the collection's currently-open feature run,
   * folded into the admin/browse list payload so CollectionManagement can render
   * "featured since {date}" without a per-row second fetch. Null / omitted for
   * rows that are not currently featured (no open run). ISO-8601 string on the
   * wire (backend `featured_at,omitempty`).
   */
  featured_at?: string | null
  /**
   * PSY-1500: true when `featured_at` was reconstructed at backfill (from the
   * collection's created_at) rather than observed from an audit event. When set,
   * the UI must present the start as approximate ("featured since before {date}")
   * rather than a fabricated precise date. Null / omitted when `featured_at` is.
   */
  featured_at_estimated?: boolean | null
  display_mode: CollectionDisplayMode
  item_count: number
  subscriber_count: number
  contributor_count: number
  /** Public fork count — number of collections that cloned this one. PSY-351. */
  forks_count: number
  /**
   * The source this collection was cloned from, present only when the viewer
   * may see that source. Absent for an original, for a source that was
   * deleted, and for one the viewer may not read: those three are one answer,
   * so this field cannot be used to decide whether a collection is a fork.
   * PSY-351.
   */
  forked_from_collection_id?: number | null
  /**
   * Whether this collection was created by cloning another, without naming
   * which. Sent only by `GET /auth/collections`, and there only for the
   * caller's own collections; false or absent everywhere else. Use this, not
   * `forked_from_collection_id`, to partition owned originals from forks.
   */
  is_fork?: boolean
  entity_type_counts?: Record<string, number> | null
  /**
   * PSY-350: number of items added to this collection by other users since
   * the viewer's last visit. Only present (>0) for collections the
   * authenticated viewer is subscribed to. Always omitted/zero on public
   * list responses where the viewer has no subscription.
   */
  new_since_last_visit?: number
  /** PSY-352: aggregate count of likes on this collection. */
  like_count: number
  /**
   * PSY-352: whether the authenticated viewer has liked this collection.
   * Always false for anonymous viewers; only meaningfully populated for
   * the public browse list and the detail endpoint.
   */
  user_likes_this?: boolean
  /**
   * PSY-354: tag chips shown on cards. Lightweight TagSummary (no vote
   * counts, no user_vote) — the detail response carries the richer
   * EntityTag for the inline picker. Optional in the type so existing
   * test fixtures don't have to declare it; the server response always
   * includes the field (empty array when no tags).
   */
  tags?: TagSummary[]
  created_at: string
  updated_at: string
}

/** Full collection detail (returned by GET /collections/{slug}) */
export interface CollectionDetail extends Omit<Collection, 'tags'> {
  items: CollectionItem[]
  is_subscribed: boolean
  /**
   * Source-collection snapshot for inline attribution. Absent when the
   * collection wasn't forked OR when the source was deleted. PSY-351.
   */
  forked_from?: ForkedFromInfo | null
  /**
   * PSY-354: full EntityTag list with vote counts + user_vote so the
   * detail page can wire the same EntityTagList component the rest of
   * the entity detail pages use. Optional like Collection.tags so test
   * fixtures don't need to declare it. Differs from Collection.tags
   * (TagSummary) — detail uses EntityTag for the inline picker.
   */
  tags?: EntityTag[]
}

/**
 * PSY-354: response shape for POST /collections/{slug}/tags. Returns the
 * post-mutation tag list so the chip row can update without a follow-up
 * GET.
 */
export interface AddCollectionTagResponse {
  tags: EntityTag[]
}

/**
 * A single item within a collection.
 *
 * `notes` is the raw markdown source. `notes_html` is the server-rendered +
 * sanitized HTML for display. Render via `dangerouslySetInnerHTML`; the
 * sanitizer strips <script>, raw HTML, images, etc. (same policy as comments).
 */
export interface CollectionItem {
  id: number
  entity_type: string
  entity_id: number
  entity_name: string
  entity_slug: string
  /**
   * PSY-360: representative image for the entity. Today only release
   * (cover_art_url) and festival (flyer_url) populate this field; the four
   * other types currently surface as nil and the UI renders a typed Lucide
   * icon as a fallback. May be `null` (DB column null), `undefined`
   * (older response shape) or a non-empty string.
   */
  image_url?: string | null
  position: number
  /** Null when the person who added it closed their account. */
  added_by_user_id: number | null
  added_by_name: string
  notes?: string | null
  notes_html?: string
  created_at: string
}

/** Collection stats response */
export interface CollectionStats {
  item_count: number
  subscriber_count: number
  contributor_count: number
  entity_type_counts: Record<string, number>
}

/** Helper: build entity URL from entity type and slug */
export function getEntityUrl(entityType: string, entitySlug: string): string {
  switch (entityType) {
    case 'artist':
      return `/artists/${entitySlug}`
    case 'venue':
      return `/venues/${entitySlug}`
    case 'show':
      return `/shows/${entitySlug}`
    case 'release':
      return `/releases/${entitySlug}`
    case 'label':
      return `/labels/${entitySlug}`
    case 'festival':
      return `/festivals/${entitySlug}`
    default:
      return '#'
  }
}

/** Helper: get a display label for an entity type */
export function getEntityTypeLabel(entityType: string): string {
  switch (entityType) {
    case 'artist':
      return 'Artist'
    case 'venue':
      return 'Venue'
    case 'show':
      return 'Show'
    case 'release':
      return 'Release'
    case 'label':
      return 'Label'
    case 'festival':
      return 'Festival'
    default:
      return entityType
  }
}

// =============================================================================
// Collection graph types — mirror the backend contracts exactly.
//
// PSY-366: artist-only graph (origin).
// PSY-555: extended to multi-type — every collection item becomes a node.
// =============================================================================

export interface CollectionGraphInfo {
  slug: string
  name: string
  /**
   * Distinct artist nodes in the response. PSY-366 backwards-compat field;
   * equivalent to `entity_counts.artist`. The frontend prefers
   * `entity_counts` for the multi-type subtitle.
   */
  artist_count: number
  edge_count: number
  /**
   * PSY-555: per-type breakdown of nodes ("artist", "venue", "show",
   * "release", "label", "festival" → count). Always non-nil from the
   * server; the type allows undefined for older fixtures.
   */
  entity_counts?: Record<string, number>
  /**
   * PSY-1475 / PSY-1477: full collection item count (all entity types),
   * not the post-build or post-payload-cap node count. Mirrors the venue
   * graph's `artist_total` "not a silent cap" disclosure — a pre-build
   * ceiling or the 150-node payload cap both surface via
   * `nodes_truncated` when the collection is larger than the returned
   * graph. Optional for older fixtures; always populated by the server.
   */
  node_total?: number
  /**
   * PSY-1475: true when `node_total` exceeds the returned node count
   * (pre-build ceiling and/or payload cap). PSY-1476 renders this as the
   * collection graph header's "top N of M items" cue (and matching canvas
   * aria-label / caption) via the shared `truncatedCountPhrase` — see
   * features/collections/components/CollectionGraph.tsx.
   */
  nodes_truncated?: boolean
}

export interface CollectionGraphNode {
  /**
   * Stable node ID, unique within the response. PSY-555: this is the
   * underlying `collection_item.id` rather than the entity's own DB ID,
   * so artist 5 and venue 5 in the same collection don't collide.
   * Treat as opaque on the frontend — link source/target reference it,
   * but routing uses `entity_type` + `slug`.
   */
  id: number
  /**
   * PSY-555: one of "artist", "venue", "show", "release", "label",
   * "festival". Frontend uses this to pick the node icon/color and the
   * route prefix on click. Optional in the type so older fixtures still
   * compile; the server response always populates it.
   */
  entity_type?: string
  name: string
  slug: string
  city?: string
  state?: string
  /** Meaningful only for artist nodes; 0 for non-artist nodes. */
  upcoming_show_count: number
  /**
   * True when the node has zero in-set edges (post type-filter, and post
   * node cap since PSY-1475 — a kept node whose only partners were
   * truncated by the cap is re-marked as an isolate).
   */
  is_isolate: boolean
}

export interface CollectionGraphLink {
  source_id: number
  target_id: number
  /**
   * Edge type. Stored artist-relationship grammar plus PSY-555 derived
   * types: "played_at" (artist↔venue), "discography" (artist↔release),
   * "signed_to" (artist↔label), "lineup" (artist↔festival),
   * "show_lineup" (show↔artist), "show_venue" (show↔venue).
   */
  type: string
  score: number
  detail?: Record<string, unknown>
}

export interface CollectionGraphResponse {
  collection: CollectionGraphInfo
  nodes: CollectionGraphNode[]
  links: CollectionGraphLink[]
}
