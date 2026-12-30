/**
 * Auth, Profile, and Contributor TypeScript types
 *
 * Contributor profile types match the backend API response structures
 * from the PSY-63 contributor profile endpoints.
 * Auth types are used by the auth hooks.
 */

import type { components, operations } from '@/types/api'

// ============================================================================
// Contributor Profile Types
// ============================================================================

export type ProfileVisibility = 'public' | 'private'

export type PrivacyLevel = 'visible' | 'count_only' | 'hidden'

export type UserTier = 'new_user' | 'contributor' | 'trusted_contributor' | 'local_ambassador'

export interface PrivacySettings {
  contributions: PrivacyLevel
  saved_shows: PrivacyLevel
  following: PrivacyLevel
  collections: PrivacyLevel
  last_active: 'visible' | 'hidden'
  profile_sections: 'visible' | 'hidden'
}

export interface ContributionStats {
  // Content creation
  shows_submitted: number
  venues_submitted: number
  venue_edits_submitted: number
  releases_created: number
  labels_created: number
  festivals_created: number
  artists_edited: number
  revisions_made: number
  pending_edits_submitted: number

  // Community participation
  tag_votes_cast: number
  relationship_votes_cast: number
  request_votes_cast: number
  collection_items_added: number
  collection_subscriptions: number

  // Reports
  reports_filed: number
  reports_resolved: number

  // Social
  followers_count: number
  following_count: number

  // Moderation
  moderation_actions: number

  // Computed
  approval_rate?: number
  total_contributions: number
}

export interface PublicProfileResponse {
  username: string
  /** Raw bio markdown source, preserved for the edit form. */
  bio?: string
  /** Bio rendered to server-sanitized HTML (goldmark + bluemonday). Read this
   * for display; falls back to `bio` when absent (e.g. empty bio). */
  bio_html?: string
  avatar_url?: string
  display_name?: string
  first_name?: string
  /** Free-text "City, state" (PSY-1416). Omit/empty → no meta-line segment. */
  location?: string
  profile_visibility: ProfileVisibility
  user_tier: UserTier
  privacy_settings?: PrivacySettings
  joined_at: string
  last_active?: string
  stats?: ContributionStats
  stats_count?: number
  sections?: ProfileSectionResponse[]
}

export interface ContributionEntry {
  id: number
  action: string
  entity_type: string
  entity_id: number
  entity_name?: string
  metadata?: Record<string, unknown>
  created_at: string
  source: string
}

export interface ContributionsResponse {
  contributions: ContributionEntry[]
  total: number
  limit: number
  offset: number
}

export interface ActivityDay {
  date: string  // "2026-03-31"
  count: number
}

export interface ActivityHeatmapResponse {
  days: ActivityDay[]
}

export interface ProfileSectionResponse {
  id: number
  title: string
  /** Raw markdown source, preserved for edit-form round-tripping. */
  content: string
  /**
   * `content` rendered to sanitized HTML (goldmark + bluemonday) by the
   * backend (PSY-747), mirroring tag/collection descriptions. Read this for
   * display; keep `content` for editing. Omitted when `content` is empty.
   */
  content_html?: string
  position: number
  is_visible: boolean
  created_at: string
  updated_at: string
}

export interface ProfileSectionsResponse {
  sections: ProfileSectionResponse[]
}

export interface CreateSectionInput {
  title: string
  content: string
  position: number
}

export interface UpdateSectionInput {
  title?: string
  content?: string
  position?: number
  is_visible?: boolean
}

export interface UpdateVisibilityInput {
  visibility: ProfileVisibility
}

export interface UpdatePrivacyInput {
  contributions?: PrivacyLevel
  saved_shows?: PrivacyLevel
  following?: PrivacyLevel
  collections?: PrivacyLevel
  last_active?: 'visible' | 'hidden'
  profile_sections?: 'visible' | 'hidden'
}

// ============================================================================
// API Token Types (exported from useAuth)
// ============================================================================

// ============================================================================
// Percentile Rankings Types
// ============================================================================

export interface PercentileRanking {
  dimension: string
  label: string
  percentile: number
  value: number
}

export interface PercentileRankings {
  rankings: PercentileRanking[]
  overall_score: number
}

export interface APIToken {
  id: number
  description: string | null
  scope: string
  created_at: string
  expires_at: string
  last_used_at: string | null
  is_expired: boolean
}

// ============================================================================
// Public Profile List Types (PSY-1046 endpoints, consumed by PSY-1045)
// ============================================================================

// Straight from the generated contract, so a backend field change is a compile
// error here.
export type UserFollowingByType = components['schemas']['GetUserFollowingByTypeResponseBody']
export type FollowingTypeGroup = components['schemas']['FollowingTypeGroup']
export type FollowingEntity = components['schemas']['FollowingEntityResponse']

/** The entity types a profile's Following section lists. */
export type ProfileFollowingType = Exclude<
  NonNullable<
    NonNullable<operations['get-users-by-username-following-by-type']['parameters']['query']>['type']
  >,
  'all'
>

// A field note on the author's profile: the comment fields are flattened
// (Go struct embedding) with show_title/show_slug enriched server-side.
export interface AuthoredFieldNote {
  id: number
  entity_type: string
  entity_id: number
  kind: string
  user_id: number | null
  author_name: string
  author_username: string | null
  body: string
  body_html: string
  structured_data?: Record<string, unknown>
  created_at: string
  updated_at: string
  show_title: string
  show_slug?: string
}

export interface UserFieldNotesResponse {
  field_notes: AuthoredFieldNote[]
  total: number
  limit: number
  offset: number
}

// PSY-1087: self-scoped next-tier progress (GET /auth/profile/advancement).
// Numeric requirements include current + threshold; booleans omit both.
export type AdvancementRequirementId =
  | 'approved_edits'
  | 'account_age_days'
  | 'email_verified'
  | 'approval_rate'
  | 'city_edits'

export interface AdvancementRequirement {
  requirement: AdvancementRequirementId | string
  current?: number
  threshold?: number
  met: boolean
}

export interface AdvancementProgress {
  current_tier: UserTier | string
  next_tier?: UserTier | string
  requirements: AdvancementRequirement[]
}
