/**
 * The viewer's two nameplate preferences, resolved. This module is the ONLY
 * place that knows how an unstored preference reads; every surface that shows
 * the nameplate or its switches reads through `resolveNameplatePreferences`
 * rather than off the profile payload.
 *
 * ISOMORPHIC ON PURPOSE: no `'use client'`, and nothing here may import a
 * client module or anything under `components/scrying-grid` (the nameplate's
 * rendering code). Any surface, a server component included, can then call
 * it without pulling a component graph in behind it. Only type imports.
 *
 * The field names and types are DERIVED from the generated API contract, so a
 * rename on the backend fails the build here instead of silently reading as
 * the default.
 */

import type { components } from '@/types/api'

type StoredNameplatePreferences = Pick<
  components['schemas']['UserPreferences'],
  'nameplate_motion' | 'nameplate_pause_button'
>

/**
 * The part of the `/auth/profile` payload the resolver reads. Every level may
 * be missing: the backend omits `preferences` for an account that has never
 * stored one, and a profile that has not loaded is no profile at all.
 *
 * The preferences hang off `user.preferences`, NOT off the user. Reading one
 * level too high resolves to `undefined` for every viewer, which here would
 * look exactly like "never set" and so hide nothing a viewer turned off.
 */
export interface ProfileWithNameplatePreferences {
  user?: {
    preferences?: {
      [K in keyof StoredNameplatePreferences]?: StoredNameplatePreferences[K] | null
    } | null
  } | null
}

export interface ResolvedNameplatePreferences {
  /** The nameplate animates by itself. */
  motion: boolean
  /** The pause button shows beside the nameplate. */
  pauseButton: boolean
}

/**
 * Both nameplate preferences, each fully resolved.
 *
 * Only an explicit `false` turns a preference off. Anything else (no profile,
 * no or null `preferences`, an absent or null field) reads as `true`, because
 * both are things the person takes away rather than things they opt into:
 * the nameplate moves unless they paused it, and the pause button shows unless
 * they hid it. Reading "unknown" as off would hide the one control that stops
 * the motion from someone who never chose to hide it.
 *
 * The two are independent: neither value is ever derived from the other.
 *
 * A profile that has not loaded yet also resolves to on, so this function
 * cannot tell "still loading" from "never stored". A surface that must not
 * start motion before the viewer's own answer arrives gates on the profile
 * query's readiness itself, as useHomeLayout does, and calls this once it has
 * a payload.
 */
export function resolveNameplatePreferences(
  profile: ProfileWithNameplatePreferences | null | undefined
): ResolvedNameplatePreferences {
  const stored = profile?.user?.preferences
  return {
    motion: stored?.nameplate_motion !== false,
    pauseButton: stored?.nameplate_pause_button !== false,
  }
}
