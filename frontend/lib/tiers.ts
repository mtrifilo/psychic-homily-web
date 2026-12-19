import type { UserTier } from '@/features/auth'
import { anyCommentsEnabled } from '@/lib/featureSwitches'

export interface TierRequirement {
  /** Stable id matching backend AdvancementRequirement.requirement */
  id: string
  text: string
}

export interface TierInfo {
  tier: UserTier
  label: string
  summary: string
  permissions: string[]
  /** Listed after `permissions` only while a comment feature is switched on. */
  commentPermissions?: string[]
  // Requirements to ADVANCE to this tier (empty for new_user).
  // Sourced from backend/internal/services/admin/auto_promotion.go constants.
  advancementFrom?: UserTier
  advancementRequirements?: TierRequirement[]
}

// Mirrors promotion thresholds in auto_promotion.go so the UI never drifts
// from the promotion rules that actually run server-side. When those
// constants change, update this file too.
export const TIERS: TierInfo[] = [
  {
    tier: 'new_user',
    label: 'New User',
    summary:
      'Default tier for newly registered accounts. You can apply existing tags, vote, submit shows, and propose edits to existing entities.',
    permissions: [
      'Apply existing tags to shows, artists, venues, and releases',
      'Vote on tags and content',
      'Submit shows for review',
      'Propose edits to existing entities (held for review)',
    ],
    commentPermissions: ['Comment and post field notes (held for review)'],
  },
  {
    tier: 'contributor',
    label: 'Contributor',
    summary:
      'Trusted enough to create new canonical entities and tags directly, without review queues.',
    permissions: [
      'All New User permissions',
      'Create new tags directly from the Add Tag dialog',
    ],
    commentPermissions: ['Comments and field notes publish immediately'],
    advancementFrom: 'new_user',
    advancementRequirements: [
      { id: 'approved_edits', text: '5 approved edits' },
      { id: 'account_age_days', text: 'Account age at least 14 days' },
      { id: 'email_verified', text: 'Verified email address' },
    ],
  },
  {
    tier: 'trusted_contributor',
    label: 'Trusted Contributor',
    summary:
      'Proven accuracy and consistency. Direct edits bypass review and go live immediately.',
    permissions: [
      'All Contributor permissions',
      'Direct edits to existing entities without review',
      'Higher rate limits',
    ],
    advancementFrom: 'contributor',
    advancementRequirements: [
      { id: 'approved_edits', text: '25 approved edits' },
      { id: 'approval_rate', text: 'At least 95% approval rate' },
      { id: 'account_age_days', text: 'Account age at least 60 days' },
    ],
  },
  {
    tier: 'local_ambassador',
    label: 'Local Ambassador',
    summary:
      'Deep local expertise across venues and artists in a given scene. Highest trust tier.',
    permissions: [
      'All Trusted Contributor permissions',
      'Highest trust signal on the platform',
    ],
    advancementFrom: 'trusted_contributor',
    advancementRequirements: [
      { id: 'approved_edits', text: '50 approved edits' },
      { id: 'city_edits', text: '10 approved edits on venues or artists' },
      { id: 'account_age_days', text: 'Account age at least 180 days' },
    ],
  },
]

/** What a tier can do, as the help page lists it. */
export function tierPermissions(tier: TierInfo): string[] {
  if (!anyCommentsEnabled() || !tier.commentPermissions) return tier.permissions
  return [...tier.permissions, ...tier.commentPermissions]
}

export function getTierInfo(tier: UserTier): TierInfo {
  return TIERS.find(t => t.tier === tier) ?? TIERS[0]
}

export function getNextTierInfo(tier: UserTier): TierInfo | undefined {
  return TIERS.find(t => t.advancementFrom === tier)
}

export const TIERS_HELP_PATH = '/help/tiers'

// PSY-358: rank-gated collection creation limits.
//
// Mirrors backend/internal/services/collection.go (collectionTierLimits +
// CollectionForkSoftCap). The create-collection form reads these to
// render "X of Y collections" inline; the backend remains the source of
// truth for enforcement. Update both files together when limits change.
export const COLLECTION_UNLIMITED = -1
export const COLLECTION_FORK_SOFT_CAP = 20
export const COLLECTION_TIER_LIMITS: Record<UserTier, number> = {
  new_user: 2,
  contributor: 5,
  trusted_contributor: 10,
  local_ambassador: COLLECTION_UNLIMITED,
}

// getCollectionLimitForTier returns the per-tier owned-collection cap.
// Falls back to the strictest cap (new_user) for unknown tiers so the UI
// never silently widens the gate.
export function getCollectionLimitForTier(tier: UserTier | undefined): number {
  if (!tier) return COLLECTION_TIER_LIMITS.new_user
  return COLLECTION_TIER_LIMITS[tier] ?? COLLECTION_TIER_LIMITS.new_user
}
