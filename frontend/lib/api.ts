/**
 * API Configuration Utility
 *
 * This module provides centralized API configuration that automatically
 * selects the correct backend URL based on the environment.
 *
 * In development, requests go through a Next.js API proxy (/api/*)
 * to handle cookie same-origin requirements.
 *
 * Feature-specific endpoints are defined in their feature modules
 * (e.g., features/artists/api.ts) and re-exported here for backward compat.
 */

import { authLogger } from './utils/authLogger'
import { AuthError, AuthErrorCode, isAbortError } from './errors'
import * as Sentry from '@sentry/nextjs'
import { recordRateLimitHit, toTelemetryPath } from './rate-limit-telemetry'
import { artistEndpoints } from '@/features/artists/api'
import { venueEndpoints } from '@/features/venues/api'
import { showEndpoints } from '@/features/shows/api'
import { releaseEndpoints } from '@/features/releases/api'
import { labelEndpoints } from '@/features/labels/api'
import { festivalEndpoints } from '@/features/festivals/api'
import { chartEndpoints } from '@/features/charts/api'

// Re-export API_BASE_URL from api-base for backward compatibility
export { API_BASE_URL } from './api-base'
import { API_BASE_URL } from './api-base'

// Request ID header name (must match backend middleware)
const REQUEST_ID_HEADER = 'X-Request-ID'

// API endpoint configuration
export const API_ENDPOINTS = {
  // Authentication endpoints
  AUTH: {
    LOGIN: `${API_BASE_URL}/auth/login`,
    LOGOUT: `${API_BASE_URL}/auth/logout`,
    REGISTER: `${API_BASE_URL}/auth/register`,
    PROFILE: `${API_BASE_URL}/auth/profile`,
    REFRESH: `${API_BASE_URL}/auth/refresh`,
    // Email verification endpoints
    VERIFY_EMAIL_SEND: `${API_BASE_URL}/auth/verify-email/send`,
    VERIFY_EMAIL_CONFIRM: `${API_BASE_URL}/auth/verify-email/confirm`,
    // Password management endpoints
    CHANGE_PASSWORD: `${API_BASE_URL}/auth/change-password`,
    SET_PASSWORD: `${API_BASE_URL}/auth/password`,
    // Session management
    SIGN_OUT_EVERYWHERE_ELSE: `${API_BASE_URL}/auth/sessions/sign-out-everywhere-else`,
    // Magic link endpoints
    MAGIC_LINK_SEND: `${API_BASE_URL}/auth/magic-link/send`,
    MAGIC_LINK_VERIFY: `${API_BASE_URL}/auth/magic-link/verify`,
    // Emailed password reset: the signed-out request by address, Settings'
    // send to the signed-in account's own address, and the link's check and
    // completion.
    PASSWORD_RESET_REQUEST: `${API_BASE_URL}/auth/password-reset/request`,
    PASSWORD_RESET_SEND_OWN: `${API_BASE_URL}/auth/password-reset/send-own`,
    PASSWORD_RESET_CHECK: `${API_BASE_URL}/auth/password-reset/check`,
    PASSWORD_RESET_COMPLETE: `${API_BASE_URL}/auth/password-reset/complete`,
    // OAuth endpoints
    OAUTH_LOGIN: (provider: string) => `${API_BASE_URL}/auth/login/${provider}`,
    OAUTH_CALLBACK: (provider: string) =>
      `${API_BASE_URL}/auth/callback/${provider}`,
    OAUTH_ACCOUNTS: `${API_BASE_URL}/auth/oauth/accounts`,
    // The "Create your account" step a new Google identity finishes on.
    // Both read the pending sign-up from an HttpOnly cookie, never the URL.
    OAUTH_PENDING_SIGNUP: `${API_BASE_URL}/auth/oauth/pending-signup`,
    OAUTH_FINISH_SIGNUP: `${API_BASE_URL}/auth/oauth/finish-signup`,
    // The Sign in tab's collision state: a Google address an account already
    // holds. Both read the pending link from an HttpOnly cookie, never the URL.
    OAUTH_PENDING_LINK: `${API_BASE_URL}/auth/oauth/pending-link`,
    OAUTH_LINK_BY_EMAIL: `${API_BASE_URL}/auth/oauth/link-by-email`,
    // Mints the one-time token the /auth/link/{provider} start URL
    // requires. Same-origin and authenticated, which is the property
    // that route cannot establish for itself.
    OAUTH_LINK_TOKEN: `${API_BASE_URL}/auth/oauth/link-token`,
    OAUTH_UNLINK: (provider: string) =>
      `${API_BASE_URL}/auth/oauth/accounts/${provider}`,
    // Passkey credential management (settings → security). Register / login
    // begin-finish flows stay inline in their WebAuthn components; these two
    // back the credential-list read + delete (PSY-1102).
    PASSKEY_CREDENTIALS: `${API_BASE_URL}/auth/passkey/credentials`,
    PASSKEY_CREDENTIAL: (credentialId: number) =>
      `${API_BASE_URL}/auth/passkey/credentials/${credentialId}`,
    // Account deletion endpoints
    DELETION_SUMMARY: `${API_BASE_URL}/auth/account/deletion-summary`,
    DELETE_ACCOUNT: `${API_BASE_URL}/auth/account/delete`,
    // Data export endpoint (GDPR Right to Portability)
    EXPORT_DATA: `${API_BASE_URL}/auth/account/export`,
    // Account recovery endpoints
    RECOVER_ACCOUNT: `${API_BASE_URL}/auth/recover-account`,
    RECOVER_ACCOUNT_REQUEST: `${API_BASE_URL}/auth/recover-account/request`,
    RECOVER_ACCOUNT_CONFIRM: `${API_BASE_URL}/auth/recover-account/confirm`,
    // CLI token generation (admin only)
    CLI_TOKEN: `${API_BASE_URL}/auth/cli-token`,
    // User preferences
    FAVORITE_CITIES: `${API_BASE_URL}/auth/preferences/favorite-cities`,
    // PSY-1423: /charts window + scene landing defaults.
    CHART_DEFAULTS: `${API_BASE_URL}/auth/preferences/chart-defaults`,
    // PSY-386 / PSY-2104: signed-in home section order + visibility. PUT takes
    // the whole document; DELETE restores the shipped default.
    HOME_LAYOUT: `${API_BASE_URL}/auth/preferences/home-layout`,
    // The signed-in home nameplate's motion and pause-button switches. PATCH
    // takes either or both fields.
    NAMEPLATE_PREFERENCES: `${API_BASE_URL}/auth/preferences/nameplate`,
    // The viewer's bottom bar tabs and top bar links. PUT takes the whole
    // document; DELETE restores both bars' defaults.
    NAV_SHORTCUTS: `${API_BASE_URL}/auth/preferences/nav-shortcuts`,
    // One-way stamp: the viewer dismissed the one-time first-save hint.
    FIRST_SAVE_HINT: `${API_BASE_URL}/auth/preferences/first-save-hint`,
    SHOW_REMINDERS: `${API_BASE_URL}/auth/preferences/show-reminders`,
    UNSUBSCRIBE_SHOW_REMINDERS: `${API_BASE_URL}/auth/unsubscribe/show-reminders`,
    // PSY-350 / PSY-515: weekly digest of new items in collections you follow.
    COLLECTION_DIGEST: `${API_BASE_URL}/auth/preferences/collection-digest`,
    SCENE_DIGEST: `${API_BASE_URL}/auth/preferences/scene-digest`,
    // PSY-756 / PSY-807: opt-OUT toggles for tier-change + edit-review emails.
    TIER_EDIT_NOTIFICATIONS: `${API_BASE_URL}/auth/preferences/tier-edit-notifications`,
    // PSY-1907: home area + the account-level alert matrix every follow
    // inherits from. ALERT_PREFERENCES is the single read for both; the two
    // writes each return the same resolved shape.
    ALERT_PREFERENCES: `${API_BASE_URL}/auth/preferences/alerts`,
    HOME_METRO: `${API_BASE_URL}/auth/preferences/home-metro`,
    ALERT_DEFAULTS: `${API_BASE_URL}/auth/preferences/alert-defaults`,
  },

  // Feature module endpoints (defined in features/*/api.ts, re-exported here)
  SHOWS: showEndpoints,
  ARTISTS: artistEndpoints,
  VENUES: venueEndpoints,
  RELEASES: releaseEndpoints,
  LABELS: labelEndpoints,
  FESTIVALS: festivalEndpoints,

  // Calendar feed endpoints
  CALENDAR: {
    TOKEN: `${API_BASE_URL}/calendar/token`,
    // The token status without the feed addresses, for a surface that only
    // says whether a calendar is connected or its link was reset.
    FEED_STATUS: `${API_BASE_URL}/calendar/token/feed-status`,
    // Forgets one calendar client family's reads of the current link, so a
    // calendar the person removed stops being reported as stopped.
    FORGET_READS: (client: string) =>
      `${API_BASE_URL}/calendar/token/reads?client=${encodeURIComponent(client)}`,
    // Emails the signed-in person the steps for adding the calendar to Google
    // on a computer. The email carries no feed address.
    EMAIL_STEPS: `${API_BASE_URL}/calendar/token/email-steps`,
    // One-shot .ics of the signed-in user's upcoming saved shows. It needs the
    // session, unlike the token feed URLs, so a calendar app cannot subscribe
    // to it.
    SAVED_SHOWS_DOWNLOAD: `${API_BASE_URL}/saved-shows/calendar.ics`,
  },

  // Saved shows endpoints
  SAVED_SHOWS: {
    LIST: `${API_BASE_URL}/saved-shows`,
    SAVE: (showId: string | number) => `${API_BASE_URL}/saved-shows/${showId}`,
    UNSAVE: (showId: string | number) =>
      `${API_BASE_URL}/saved-shows/${showId}`,
  },

  // Admin endpoints
  ADMIN: {
    SHOWS: {
      PENDING: `${API_BASE_URL}/admin/shows/pending`,
      REJECTED: `${API_BASE_URL}/admin/shows/rejected`,
      APPROVE: (showId: string | number) =>
        `${API_BASE_URL}/admin/shows/${showId}/approve`,
      REJECT: (showId: string | number) =>
        `${API_BASE_URL}/admin/shows/${showId}/reject`,
      BATCH_APPROVE: `${API_BASE_URL}/admin/shows/batch-approve`,
      BATCH_REJECT: `${API_BASE_URL}/admin/shows/batch-reject`,
      IMPORT_PREVIEW: `${API_BASE_URL}/admin/shows/import/preview`,
      IMPORT_CONFIRM: `${API_BASE_URL}/admin/shows/import/confirm`,
      SET_SOLD_OUT: (showId: string | number) =>
        `${API_BASE_URL}/admin/shows/${showId}/sold-out`,
      SET_CANCELLED: (showId: string | number) =>
        `${API_BASE_URL}/admin/shows/${showId}/cancelled`,
    },
    VENUES: {
      UNVERIFIED: `${API_BASE_URL}/admin/venues/unverified`,
      VERIFY: (venueId: string | number) =>
        `${API_BASE_URL}/admin/venues/${venueId}/verify`,
      PENDING_EDITS: `${API_BASE_URL}/admin/venues/pending-edits`,
      APPROVE_EDIT: (editId: string | number) =>
        `${API_BASE_URL}/admin/venues/pending-edits/${editId}/approve`,
      REJECT_EDIT: (editId: string | number) =>
        `${API_BASE_URL}/admin/venues/pending-edits/${editId}/reject`,
    },
    ARTISTS: {
      UPDATE: (artistId: string | number) =>
        `${API_BASE_URL}/admin/artists/${artistId}`,
      ALIASES: (artistId: string | number) =>
        `${API_BASE_URL}/admin/artists/${artistId}/aliases`,
      DELETE_ALIAS: (artistId: string | number, aliasId: string | number) =>
        `${API_BASE_URL}/admin/artists/${artistId}/aliases/${aliasId}`,
      MERGE: `${API_BASE_URL}/admin/artists/merge`,
      DISCOVER_MUSIC: (artistId: string | number) =>
        `${API_BASE_URL}/admin/artists/${artistId}/discover-music`,
      // Streaming-discovery triage status mutation. Engine seam: the
      // worklist concentrates the state write; the discovery engine
      // itself stays stateless. See StreamingWorklist.tsx.
      STREAMING_DISCOVERY_STATUS: (artistId: string | number) =>
        `${API_BASE_URL}/admin/artists/${artistId}/streaming-discovery-status`,
    },
    // Prioritized triage queue for streaming-link discovery. Returns
    // artists with non-terminal streaming_discovery_status who have at
    // least one upcoming show, ordered by soonest show ASC. Pairs with
    // ADMIN.ARTISTS.STREAMING_DISCOVERY_STATUS for row mutations.
    STREAMING_WORKLIST: {
      LIST: `${API_BASE_URL}/admin/streaming-worklist`,
    },
    // Bulk-backfill music-link suggestion review queue (PSY-1199/1207).
    // The sweep cmd (PSY-1206) pre-computes MusicBrainz Bandcamp/Spotify
    // candidates into artist_link_suggestions; this triage UI lists the
    // pending rows and accepts (writes the link) / rejects them. Every
    // candidate is human-reviewed — auto-apply is ruled out (PSY-1196/1197).
    LINK_SUGGESTIONS: {
      LIST: `${API_BASE_URL}/admin/link-suggestions`,
      ACCEPT: (suggestionId: string | number) =>
        `${API_BASE_URL}/admin/link-suggestions/${suggestionId}/accept`,
      REJECT: (suggestionId: string | number) =>
        `${API_BASE_URL}/admin/link-suggestions/${suggestionId}/reject`,
    },
    REPORTS: {
      LIST: `${API_BASE_URL}/admin/reports`,
      DISMISS: (reportId: string | number) =>
        `${API_BASE_URL}/admin/reports/${reportId}/dismiss`,
      RESOLVE: (reportId: string | number) =>
        `${API_BASE_URL}/admin/reports/${reportId}/resolve`,
    },
    TOKENS: {
      LIST: `${API_BASE_URL}/admin/tokens`,
      CREATE: `${API_BASE_URL}/admin/tokens`,
      REVOKE: (tokenId: string | number) =>
        `${API_BASE_URL}/admin/tokens/${tokenId}`,
    },
    AUDIT_LOGS: {
      LIST: `${API_BASE_URL}/admin/audit-logs`,
    },
    USERS: {
      LIST: `${API_BASE_URL}/admin/users`,
    },
    STATS: `${API_BASE_URL}/admin/stats`,
    ACTIVITY: `${API_BASE_URL}/admin/activity`,
    DISCOVERY: {
      IMPORT: `${API_BASE_URL}/admin/discovery/import`,
    },
    DATA_QUALITY: {
      SUMMARY: `${API_BASE_URL}/admin/data-quality`,
      CATEGORY: (category: string) =>
        `${API_BASE_URL}/admin/data-quality/${category}`,
    },
    ANALYTICS: {
      GROWTH: `${API_BASE_URL}/admin/analytics/growth`,
      ENGAGEMENT: `${API_BASE_URL}/admin/analytics/engagement`,
      COMMUNITY: `${API_BASE_URL}/admin/analytics/community`,
      DATA_QUALITY: `${API_BASE_URL}/admin/analytics/data-quality`,
    },
    PENDING_EDITS: {
      LIST: `${API_BASE_URL}/admin/pending-edits`,
      GET: (editId: string | number) =>
        `${API_BASE_URL}/admin/pending-edits/${editId}`,
      APPROVE: (editId: string | number) =>
        `${API_BASE_URL}/admin/pending-edits/${editId}/approve`,
      REJECT: (editId: string | number) =>
        `${API_BASE_URL}/admin/pending-edits/${editId}/reject`,
    },
    ENTITY_REPORTS: {
      LIST: `${API_BASE_URL}/admin/entity-reports`,
      GET: (reportId: string | number) =>
        `${API_BASE_URL}/admin/entity-reports/${reportId}`,
      RESOLVE: (reportId: string | number) =>
        `${API_BASE_URL}/admin/entity-reports/${reportId}/resolve`,
      DISMISS: (reportId: string | number) =>
        `${API_BASE_URL}/admin/entity-reports/${reportId}/dismiss`,
    },
    // PSY-871: queued entity-creation requests (entity_requests). LIST powers
    // the 4th moderation-queue card type; DECIDE approves (→ creates the
    // entity, PSY-1008) or rejects with a note.
    ENTITY_REQUESTS: {
      LIST: `${API_BASE_URL}/admin/entity-requests`,
      DECIDE: (requestId: string | number) =>
        `${API_BASE_URL}/admin/entity-requests/${requestId}/decide`,
      // PSY-1088: rescue an approved-but-unfulfilled request — fulfill
      // (re-run the catalog create) or void it.
      FULFILL: (requestId: string | number) =>
        `${API_BASE_URL}/admin/entity-requests/${requestId}/fulfill`,
    },
  },

  // Contributor profile endpoints (public)
  USERS: {
    PROFILE: (username: string) => `${API_BASE_URL}/users/${username}`,
    CONTRIBUTIONS: (username: string) =>
      `${API_BASE_URL}/users/${username}/contributions`,
    SECTIONS: (username: string) =>
      `${API_BASE_URL}/users/${username}/sections`,
    ACTIVITY_HEATMAP: (username: string) =>
      `${API_BASE_URL}/users/${username}/activity-heatmap`,
    RANKINGS: (username: string) =>
      `${API_BASE_URL}/users/${username}/rankings`,
    // PSY-1046 public profile list surfaces (privacy-gated per field)
    FOLLOWING: (username: string) =>
      `${API_BASE_URL}/users/${username}/following`,
    FIELD_NOTES: (username: string) =>
      `${API_BASE_URL}/users/${username}/field-notes`,
    // Username-addressed user→user follow (board C). Distinct from
    // /{entity_type}/{id}/follow — the FE never holds a numeric user id here.
    FOLLOW: (username: string) =>
      `${API_BASE_URL}/users/${username}/follow`,
    FOLLOWERS: (username: string) =>
      `${API_BASE_URL}/users/${username}/followers`,
  },

  // Contributor profile endpoints (authenticated)
  CONTRIBUTOR: {
    OWN_PROFILE: `${API_BASE_URL}/auth/profile/contributor`,
    OWN_CONTRIBUTIONS: `${API_BASE_URL}/auth/profile/contributions`,
    // PSY-1087: self-scoped next-tier progress for TierAdvancementCard.
    ADVANCEMENT: `${API_BASE_URL}/auth/profile/advancement`,
    VISIBILITY: `${API_BASE_URL}/auth/profile/visibility`,
    PRIVACY: `${API_BASE_URL}/auth/profile/privacy`,
    OWN_SECTIONS: `${API_BASE_URL}/auth/profile/sections`,
    SECTION: (sectionId: number) =>
      `${API_BASE_URL}/auth/profile/sections/${sectionId}`,
  },

  // Collection endpoints
  COLLECTIONS: {
    LIST: `${API_BASE_URL}/collections`,
    DETAIL: (slug: string) => `${API_BASE_URL}/collections/${slug}`,
    STATS: (slug: string) => `${API_BASE_URL}/collections/${slug}/stats`,
    ITEMS: (slug: string) => `${API_BASE_URL}/collections/${slug}/items`,
    // PSY-823: bulk-add ({items: [...]}) for the AddItemsPicker drawer.
    // Partial-success — valid rows commit even when some are invalid.
    ITEMS_BULK: (slug: string) =>
      `${API_BASE_URL}/collections/${slug}/items/bulk`,
    // PSY-823: paste-URL preview helper. Maps (entity_type, slug) pairs to
    // entity_ids + display metadata.
    RESOLVE_ITEMS: `${API_BASE_URL}/collections/resolve-items`,
    // PSY-997: queue ONE entity-creation request for admin moderation.
    // Auth-gated (rc.Protected). No surface in this app calls it: both
    // collection surfaces file through the batch route below, which applies the
    // same per-item validation and dedup. It is the address of a route that is
    // still served, for an API client that carries one submission.
    ENTITY_REQUESTS: `${API_BASE_URL}/entity-requests`,
    // PSY-2005: file many at once. Same per-item validation and dedup as the
    // single route, one result per item, so a refused line never withholds its
    // siblings.
    ENTITY_REQUESTS_BATCH: `${API_BASE_URL}/entity-requests/batch`,
    // PSY-1992: retract one's own PENDING request. Another user's row and a
    // decided one refuse.
    ENTITY_REQUEST_WITHDRAW: (requestId: number) =>
      `${API_BASE_URL}/entity-requests/${requestId}/withdraw`,
    ITEM: (slug: string, itemId: number) =>
      `${API_BASE_URL}/collections/${slug}/items/${itemId}`,
    UPDATE_ITEM: (slug: string, itemId: number) =>
      `${API_BASE_URL}/collections/${slug}/items/${itemId}`,
    REORDER: (slug: string) =>
      `${API_BASE_URL}/collections/${slug}/items/reorder`,
    SUBSCRIBE: (slug: string) =>
      `${API_BASE_URL}/collections/${slug}/subscribe`,
    FEATURE: (slug: string) => `${API_BASE_URL}/collections/${slug}/feature`,
    // PSY-351: clone/fork an existing public collection.
    CLONE: (slug: string) => `${API_BASE_URL}/collections/${slug}/clone`,
    // PSY-352: like/unlike toggle. POST creates, DELETE removes; both
    // idempotent and return the post-mutation aggregate.
    LIKE: (slug: string) => `${API_BASE_URL}/collections/${slug}/like`,
    // PSY-354: collection-level tag management. Same body shape as the
    // entity-tag endpoints (tag_id OR tag_name + optional category).
    TAGS: (slug: string) => `${API_BASE_URL}/collections/${slug}/tags`,
    TAG: (slug: string, tagId: number) =>
      `${API_BASE_URL}/collections/${slug}/tags/${tagId}`,
    // PSY-366: artist-relationship subgraph for the collection's artist items.
    GRAPH: (slug: string) => `${API_BASE_URL}/collections/${slug}/graph`,
    MY: `${API_BASE_URL}/auth/collections`,
    // PSY-359: which of the user's own collections already contain a given
    // entity (entity_type + entity_id). Single round-trip pre-check that
    // backs the multi-select Add-to-Collection popover.
    CONTAINS: `${API_BASE_URL}/auth/collections/contains`,
    ENTITY: (entityType: string, entityId: number) =>
      `${API_BASE_URL}/collections/entity/${entityType}/${entityId}`,
    USER_PUBLIC: (username: string) =>
      `${API_BASE_URL}/users/${username}/collections`,
  },

  // Request endpoints
  REQUESTS: {
    LIST: `${API_BASE_URL}/requests`,
    GET: (requestId: string | number) =>
      `${API_BASE_URL}/requests/${requestId}`,
    VOTE: (requestId: string | number) =>
      `${API_BASE_URL}/requests/${requestId}/vote`,
    FULFILL: (requestId: string | number) =>
      `${API_BASE_URL}/requests/${requestId}/fulfill`,
    APPROVE_FULFILLMENT: (requestId: string | number) =>
      `${API_BASE_URL}/requests/${requestId}/approve-fulfillment`,
    REJECT_FULFILLMENT: (requestId: string | number) =>
      `${API_BASE_URL}/requests/${requestId}/reject-fulfillment`,
    CLOSE: (requestId: string | number) =>
      `${API_BASE_URL}/requests/${requestId}/close`,
  },

  // Tag endpoints
  TAGS: {
    LIST: `${API_BASE_URL}/tags`,
    SEARCH: `${API_BASE_URL}/tags/search`,
    GET: (idOrSlug: string | number) => `${API_BASE_URL}/tags/${idOrSlug}`,
    DETAIL: (idOrSlug: string | number) =>
      `${API_BASE_URL}/tags/${idOrSlug}/detail`,
    ALIASES: (idOrSlug: string | number) =>
      `${API_BASE_URL}/tags/${idOrSlug}/aliases`,
    DELETE_ALIAS: (tagId: number, aliasId: number) =>
      `${API_BASE_URL}/tags/${tagId}/aliases/${aliasId}`,
    ENTITIES: (idOrSlug: string | number) =>
      `${API_BASE_URL}/tags/${idOrSlug}/entities`,
    // Cross-entity tag intersection (PSY-995). Accepts 1+ comma-separated slugs
    // (PSY-993 drives the single-tag detail sections through this same endpoint).
    INTERSECTION: `${API_BASE_URL}/tags/intersection`,
    ADMIN_ALIASES_ALL: `${API_BASE_URL}/admin/tags/aliases`,
    ADMIN_ALIASES_BULK: `${API_BASE_URL}/admin/tags/aliases/bulk`,
    ADMIN_MERGE: (sourceId: number) =>
      `${API_BASE_URL}/admin/tags/${sourceId}/merge`,
    ADMIN_MERGE_PREVIEW: (sourceId: number, targetId: number) =>
      `${API_BASE_URL}/admin/tags/${sourceId}/merge-preview?target_id=${targetId}`,
    ADMIN_LOW_QUALITY: `${API_BASE_URL}/admin/tags/low-quality`,
    ADMIN_SNOOZE: (tagId: number) =>
      `${API_BASE_URL}/admin/tags/${tagId}/snooze`,
    // Admin bulk action on the low-quality queue (PSY-487).
    ADMIN_LOW_QUALITY_BULK: `${API_BASE_URL}/admin/tags/low-quality/bulk-action`,
    // Admin genre-hierarchy editor (PSY-311).
    ADMIN_HIERARCHY: `${API_BASE_URL}/admin/tags/hierarchy`,
    ADMIN_SET_PARENT: (tagId: number) =>
      `${API_BASE_URL}/admin/tags/${tagId}/parent`,
  },

  // Entity tag endpoints
  ENTITY_TAGS: {
    LIST: (entityType: string, entityId: number) =>
      `${API_BASE_URL}/entities/${entityType}/${entityId}/tags`,
    ADD: (entityType: string, entityId: number) =>
      `${API_BASE_URL}/entities/${entityType}/${entityId}/tags`,
    REMOVE: (entityType: string, entityId: number, tagId: number) =>
      `${API_BASE_URL}/entities/${entityType}/${entityId}/tags/${tagId}`,
    VOTE: (tagId: number, entityType: string, entityId: number) =>
      `${API_BASE_URL}/tags/${tagId}/entities/${entityType}/${entityId}/votes`,
  },

  // Revision history endpoints
  REVISIONS: {
    ENTITY_HISTORY: (entityType: string, entityId: string | number) =>
      `${API_BASE_URL}/revisions/${entityType}/${entityId}`,
    DETAIL: (revisionId: number) => `${API_BASE_URL}/revisions/${revisionId}`,
    USER_REVISIONS: (userId: string | number) =>
      `${API_BASE_URL}/users/${userId}/revisions`,
    ROLLBACK: (revisionId: number) =>
      `${API_BASE_URL}/admin/revisions/${revisionId}/rollback`,
  },

  // Public save-count endpoints (optional auth: count always; is_saved when authed)
  SAVE_COUNTS: {
    SHOW: (showId: number) => `${API_BASE_URL}/shows/${showId}/saves`,
    BATCH: `${API_BASE_URL}/shows/saves/batch`,
  },

  // Follow endpoints
  FOLLOW: {
    // entityId: number for id-keyed entities; a scene SLUG for "scenes"
    // (PSY-1339 — same route shape, slug-addressed).
    ENTITY: (entityType: string, entityId: number | string) =>
      `${API_BASE_URL}/${entityType}/${entityId}/follow`,
    FOLLOWERS: (entityType: string, entityId: number | string) =>
      `${API_BASE_URL}/${entityType}/${entityId}/followers`,
    FOLLOWERS_LIST: (entityType: string, entityId: number) =>
      `${API_BASE_URL}/${entityType}/${entityId}/followers/list`,
    // PSY-1893: the alert subscription carried by the follow itself. GET reads
    // the resolved subscription, PATCH adjusts one axis. Both 404 when the
    // viewer does not follow the entity, 422 for follow types that carry no
    // alert subscription (label, festival, tag, radio show), and 400 for
    // scenes, which are not in the follow-alert entity vocabulary at all.
    ALERTS: (entityType: string, entityId: number | string) =>
      `${API_BASE_URL}/${entityType}/${entityId}/follow/alerts`,
    BATCH: `${API_BASE_URL}/follows/batch`,
    MY_FOLLOWING: `${API_BASE_URL}/me/following`,
    LIBRARY_FOLLOWING: `${API_BASE_URL}/me/library/following`,
    LIBRARY_COUNTS: `${API_BASE_URL}/me/library/following/counts`,
  },

  // Scene endpoints
  SCENES: {
    LIST: `${API_BASE_URL}/scenes`,
    DETAIL: (slug: string) => `${API_BASE_URL}/scenes/${slug}`,
    ARTISTS: (slug: string) => `${API_BASE_URL}/scenes/${slug}/artists`,
    /** The scene roster's most recently LISTED bands, newest first (PSY-1844). */
    NEW_ARTISTS: (slug: string) => `${API_BASE_URL}/scenes/${slug}/new-artists`,
    SHOWS: (slug: string) => `${API_BASE_URL}/scenes/${slug}/shows`,
    GRAPH: (slug: string) => `${API_BASE_URL}/scenes/${slug}/graph`,
    /**
     * Public collections whose members are substantially based in this scene
     * (PSY-1847). 404s on a place that has not cleared the scene venue
     * threshold, unlike NEW_ARTISTS, which answers 200 with an empty list.
     */
    COLLECTIONS: (slug: string) => `${API_BASE_URL}/scenes/${slug}/collections`,
    /**
     * The scene's completeness gap counts (PSY-1845). A SEPARATE route from
     * DETAIL, so a degraded gap count hides one line instead of taking down the
     * scene page. 404s below the scene venue threshold, like COLLECTIONS.
     */
    GAPS: (slug: string) => `${API_BASE_URL}/scenes/${slug}/gaps`,
    /**
     * The crew tags booking in this scene: a tag applied to a show at one of
     * the scene's rooms. Ranked by how many of the scene's shows carry each
     * tag, then by name. Takes no parameters and applies no cap; 404s below
     * the scene venue threshold, like COLLECTIONS and GAPS.
     */
    // Encoded, unlike its neighbours here: a stored city carrying `?`, `#` or
    // `/` reaches the canonical slug unchanged, and this request is sent with
    // credentials, so an unencoded one would splice a query string or an extra
    // segment onto a cookie-bearing call.
    CREWS: (slug: string) =>
      `${API_BASE_URL}/scenes/${encodeURIComponent(slug)}/crews`,
  },

  // Community endpoints (public)
  COMMUNITY: {
    LEADERBOARD: `${API_BASE_URL}/community/leaderboard`,
    /** Homepage global pulse (PSY-1431) — TTL-cached COUNT pair. */
    PULSE: `${API_BASE_URL}/community/pulse`,
  },

  // Charts endpoints (public)
  CHARTS: chartEndpoints,

  // Cross-surface discovery actions. The backend path remains under /explore
  // for compatibility; consumers do not inherit the retired page's namespace.
  DISCOVERY: {
    RANDOM_ARTIST_TARGET: `${API_BASE_URL}/explore/shuffle-target`,
  },

  // System endpoints
  HEALTH: `${API_BASE_URL}/health`,
  OPENAPI: `${API_BASE_URL}/openapi.json`,
  // The consent versions every sign-up path sends. Public and cached.
  LEGAL_VERSIONS: `${API_BASE_URL}/legal/versions`,
} as const

/**
 * Extended error type for API errors
 */
export interface ApiError extends Error {
  status?: number
  statusText?: string
  requestId?: string
  errorCode?: string
  details?: unknown
  /**
   * Seconds until the client may retry. Populated from the `Retry-After`
   * response header per RFC 7231 §7.1.3 (currently only an integer-second
   * Retry-After is parsed; HTTP-date variants are ignored), so the value is
   * always a whole number. Read by the surfaces that render a wait on a 429.
   */
  retryAfter?: number
}

/**
 * Base response type that includes request ID (optional fields for compatibility)
 */
export interface ApiResponse {
  success?: boolean
  message?: string
  error_code?: string
  request_id?: string
  [key: string]: unknown // Allow additional properties
}

/**
 * Make API requests with proper configuration, error handling, and request ID extraction.
 *
 * An abort is an AbortError, or anything thrown once the request's own signal
 * has aborted (`abort(reason)`, an `AbortSignal.timeout` TimeoutError); a
 * TimeoutError while the signal has not aborted is an ordinary failure. An
 * abort before the response arrives, or while a successful response's body is
 * read, is rethrown as it is, unwrapped and unreported: the caller that owns
 * the signal decides what it means. An error response keeps its status even
 * when its body read aborts, because the status is the server's answer.
 */
export const apiRequest = async <T = unknown>(
  endpoint: string,
  options: RequestInit = {}
): Promise<T> => {
  const defaultHeaders: Record<string, string> = {
    'Content-Type': 'application/json',
  }

  const config: RequestInit = {
    credentials: 'include', // Always include cookies for HTTP-only auth
    ...options,
    headers: {
      ...defaultHeaders,
      ...options.headers,
    },
  }

  const endpointPath = endpoint.replace(API_BASE_URL, '')
  const isAuthEndpoint = endpointPath.startsWith('/auth/')
  // `endpointPath` still carries any query string, so it is NOT safe to hand
  // to Sentry as-is. Everything reported below goes through this scrubbed form
  // instead; `authLogger` keeps the raw path because it is console-only.
  const telemetryPath = toTelemetryPath(endpointPath)
  const isRequestAbort = (error: unknown) =>
    isAbortError(error) || config.signal?.aborted === true

  authLogger.debug('API request', {
    endpoint: endpointPath,
    method: config.method || 'GET',
  })

  let response: Response
  try {
    response = await fetch(endpoint, config)
  } catch (networkError) {
    // Network failure (backend unreachable, DNS failure, etc.) or an abort;
    // only the former is an outage signal.
    if (isAuthEndpoint && !isRequestAbort(networkError)) {
      Sentry.captureException(networkError, {
        level: 'error',
        tags: { service: 'auth', error_type: 'network_failure' },
        extra: { endpoint: telemetryPath },
      })
    }
    throw networkError
  }

  // Extract request ID from response headers
  const requestId = response.headers.get(REQUEST_ID_HEADER) || undefined

  if (!response.ok) {
    const errorBody = await response.json().catch(() => ({
      message: `HTTP ${response.status}: ${response.statusText}`,
    }))

    // Extract error message - Huma uses 'detail', standard APIs use 'message'
    const errorMessage =
      errorBody.detail || errorBody.message || response.statusText

    // A 401 to the profile read is the backend's answer that nobody is signed
    // in. Every signed-out visitor gets it on a page whose server render could
    // not seed the profile, such as the not-found page, so it is not an error.
    const readsNoSession =
      response.status === 401 &&
      endpoint.split('?')[0] === API_ENDPOINTS.AUTH.PROFILE &&
      (config.method ?? 'GET') === 'GET'
    if (readsNoSession) {
      authLogger.debug('No session', { endpoint: endpointPath })
    } else {
      // Log the API error with request ID
      authLogger.error(
        'API request failed',
        new Error(errorMessage),
        {
          endpoint: endpointPath,
          status: response.status,
          errorCode: errorBody.error_code,
        },
        requestId || errorBody.request_id
      )
    }

    // Capture 5xx errors on auth endpoints to Sentry (service failures)
    if (response.status >= 500 && isAuthEndpoint) {
      Sentry.captureMessage(`Auth service error: ${response.status}`, {
        level: 'error',
        tags: {
          service: 'auth',
          error_type: 'service_error',
          status: response.status,
        },
        extra: {
          endpoint: telemetryPath,
          errorCode: errorBody.error_code,
          requestId: requestId || errorBody.request_id,
        },
      })
    }

    // Check if this is an auth-related error
    if (response.status === 401 || response.status === 403) {
      throw new AuthError(
        errorMessage || 'Authentication failed',
        errorBody.error_code || AuthErrorCode.UNAUTHORIZED,
        {
          requestId: requestId || errorBody.request_id,
          status: response.status,
        }
      )
    }

    // Create a standard API error
    const apiError: ApiError = new Error(
      errorMessage || `HTTP ${response.status}: ${response.statusText}`
    )
    apiError.status = response.status
    apiError.statusText = response.statusText
    apiError.requestId = requestId || errorBody.request_id
    apiError.errorCode = errorBody.error_code
    apiError.details = errorBody.details || errorBody.errors || errorBody

    // PSY-589: surface Retry-After on 429 so callers can render a
    // countdown ("retry in Ns"). RFC 7231
    // §7.1.3 also allows an HTTP-date form; we only parse the integer
    // delta-seconds variant since every backend rate-limit path emits
    // that form.
    //
    // `retryAfter` is undefined when a 429 omits the header or carries the
    // HTTP-date form. Cross-origin readability is fact (4) in
    // ./query-retry-policy.
    if (response.status === 429) {
      const retryAfterRaw = response.headers.get('Retry-After')
      if (retryAfterRaw) {
        const seconds = parseInt(retryAfterRaw, 10)
        if (Number.isFinite(seconds) && seconds > 0) {
          apiError.retryAfter = seconds
        }
      }

      // Reported here, at the only place that sees EVERY 429, whether or not
      // the caller goes on to retry it successfully. A silently recovered rate
      // limit still means the budget was exhausted, and that is precisely the
      // signal the request-amplification work needs. Sampling and scrubbing
      // are the telemetry module's job.
      recordRateLimitHit({
        endpoint: telemetryPath,
        retryAfter: apiError.retryAfter,
        requestId: apiError.requestId,
      })
    }

    throw apiError
  }

  // Handle 204 No Content responses (e.g., DELETE operations)
  if (response.status === 204) {
    authLogger.debug(
      'API response',
      {
        endpoint: endpointPath,
        success: true,
      },
      requestId
    )
    return undefined as T
  }

  // Parse successful response. A 2xx with a non-JSON body (misconfigured
  // proxy returning HTML, gateway page, truncated stream, etc.) must
  // surface as an ApiError so callers get the same structured envelope as
  // the error path — bare SyntaxError leaks `JSON.parse` internals to the
  // UI with no status/requestId/endpoint context.
  let data: T
  try {
    data = (await response.json()) as T
  } catch (parseError) {
    if (isRequestAbort(parseError)) throw parseError

    const parseMessage =
      parseError instanceof Error ? parseError.message : String(parseError)
    const message = `Invalid JSON in successful response from ${endpointPath} (HTTP ${response.status}): ${parseMessage}`

    authLogger.error(
      'API response parse failed',
      parseError instanceof Error ? parseError : new Error(parseMessage),
      {
        endpoint: endpointPath,
        status: response.status,
      },
      requestId
    )

    const apiError: ApiError = new Error(message)
    apiError.status = response.status
    apiError.statusText = response.statusText
    apiError.requestId = requestId
    apiError.details = parseError
    throw apiError
  }

  // Inject request ID from header if not in response body (if data is an object)
  if (requestId && data && typeof data === 'object') {
    const dataObj = data as Record<string, unknown>
    if (!dataObj.request_id) {
      dataObj.request_id = requestId
    }
  }

  // Log response (safely access success property if it exists)
  const dataObj = data as Record<string, unknown> | null
  authLogger.debug(
    'API response',
    {
      endpoint: endpointPath,
      success: dataObj?.success,
    },
    requestId
  )

  return data
}

/**
 * Environment information for debugging
 */
export const getEnvironmentInfo = () => ({
  apiBaseUrl: API_BASE_URL,
  environment: process.env.NODE_ENV,
  isDevelopment: process.env.NODE_ENV === 'development',
  isProduction: process.env.NODE_ENV === 'production',
})

/**
 * Whether a thrown value carries HTTP status 409.
 *
 * A thrown value is `unknown` to its catcher, so the narrowing lives beside the
 * {@link ApiError} shape it reads rather than being re-declared per feature.
 * Sits next to {@link getRequestIdFromError} for the same reason.
 *
 * It reads `status` and nothing else, so it says only that SOMETHING answered
 * 409 — never which conflict. An endpoint that returns several is not
 * distinguishable here, and a caller that needs to tell them apart needs the
 * server to carry a code.
 */
export function isConflictError(error: unknown): boolean {
  return (
    error !== null &&
    typeof error === 'object' &&
    (error as ApiError).status === 409
  )
}

/**
 * Extract request ID from an error object
 */
export function getRequestIdFromError(error: unknown): string | undefined {
  if (error instanceof AuthError) {
    return error.requestId
  }
  if (error && typeof error === 'object' && 'requestId' in error) {
    return (error as ApiError).requestId
  }
  return undefined
}
