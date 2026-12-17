import type { NavShortcutsDocument } from '@/components/layout/nav/navShortcuts'

/**
 * A `useProfile` stand-in for suites that render the app chrome with
 * `useAuthContext` mocked. The chrome reads one thing from the profile query
 * that the auth context does not carry: the account's stored nav shortcuts.
 *
 * It replaces the whole `features/auth/hooks/useAuth` module, so it suits only
 * a tree that takes nothing else from that module. The real AuthProvider does,
 * which is why the suite must mock the auth context as well.
 *
 * The chrome reads the stored document only when the profile names the viewer
 * the auth context names, so a suite that stores one gives its signed-in user
 * `id: PROFILE_VIEWER_ID`.
 *
 * The stored document is module state. A suite that sets it resets it with
 * `setStoredNavShortcuts(undefined)`, the state of an account that never
 * chose its own bars.
 *
 * Usage:
 *   vi.mock('@/features/auth/hooks/useAuth', () => import('@/test/mocks/authProfile'))
 */

/** The account the stand-in profile names, as the auth context spells an id. */
export const PROFILE_VIEWER_ID = '7'

let profile = profileStoring(undefined, PROFILE_VIEWER_ID)

// The wire sends the id as a JSON number; the context carries it as a string.
function profileStoring(
  navShortcuts: NavShortcutsDocument | null | undefined,
  viewerId: string
) {
  return {
    data: { user: { id: Number(viewerId), preferences: { nav_shortcuts: navShortcuts } } },
  }
}

/**
 * Store a document on the profile. `viewerId` is the account the profile
 * names: pass another id for a payload left over from a different account.
 */
export function setStoredNavShortcuts(
  navShortcuts: NavShortcutsDocument | null | undefined,
  viewerId: string = PROFILE_VIEWER_ID
): void {
  profile = profileStoring(navShortcuts, viewerId)
}

// The same object until the stored document is set again, as the query cache
// hands a component the same data between renders.
export function useProfile() {
  return profile
}
