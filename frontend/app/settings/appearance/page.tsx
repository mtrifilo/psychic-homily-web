'use client'

/**
 * /settings/appearance: user-facing appearance preferences.
 *
 * Hosts the navigation-style switch (top bar, the default, or left sidebar),
 * the editors of a person's own bars (the bottom bar's below `xl`, the top
 * bar's from `xl`, each shown where its bar is on screen), and the home
 * nameplate's motion preferences.
 *
 * This page is auth-gated, so only authenticated users reach it. How a change
 * of navigation style propagates for them:
 *   1. The switch flips at once from a local optimistic override, with no wait
 *      on the network. The layout itself does not move yet.
 *   2. The choice is PATCHed to the account (`nav_mode`), which is what
 *      carries it to the person's other browsers.
 *   3. Once the account has accepted it, the layout moves and this browser
 *      remembers it, both through `setNavMode` (lib/nav-mode.ts). Nothing is
 *      re-rendered on the server: every page's HTML holds both layouts.
 *   4. A failed save changes neither the layout nor the cookie, and the switch
 *      goes back to the account's value.
 */

import { useState } from 'react'
import { Loader2, Check } from 'lucide-react'
import { useAuthContext } from '@/lib/context/AuthContext'
import { useAuthRouteGuard } from '@/lib/hooks/common/useAuthRouteGuard'
import { useUpdateProfile } from '@/features/auth'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { InlineErrorBanner } from '@/components/shared'
import { parseNavMode, setNavMode, type NavMode } from '@/lib/nav-mode'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { useAutoDismissBanner } from '@/lib/hooks/common'
import { BottomBarCard } from '@/features/settings/nav-shortcuts/BottomBarCard'
import { TopBarCard } from '@/features/settings/nav-shortcuts/TopBarCard'
import { HomePageMotionCard } from '@/features/settings/components/HomePageMotionCard'

// How long the "saved ✓" confirmation stays up after a nav-mode save.
const SAVED_DISMISS_MS = 3000

export default function AppearanceSettingsPage() {
  const { user } = useAuthContext()
  const gate = useAuthRouteGuard('redirect')
  const updateProfile = useUpdateProfile()

  // The saved account preference is the source of truth for the control.
  const accountMode = parseNavMode(user?.nav_mode)

  // `optimistic` is a transient override shown between a toggle and the account
  // catching up to it, so the switch gives instant feedback. The displayed mode
  // derives from it — there is no long-lived `mode` state to drift out of sync,
  // and an unrelated profile refetch (same nav_mode, new object ref) cannot
  // clobber an in-flight choice the way a reference-keyed guard would.
  const [optimistic, setOptimistic] = useState<NavMode | null>(null)
  // Shared auto-dismiss primitive rather than a hand-rolled timer, which must
  // not outlive unmount. See useAutoDismissBanner / useDismissTimer (PSY-1664).
  const {
    value: saved,
    show: showSaved,
    clear: clearSaved,
  } = useAutoDismissBanner<true>(SAVED_DISMISS_MS)
  const [error, setError] = useState<string | null>(null)
  const mode = optimistic ?? accountMode

  // Drop the override once the saved account has caught up to it (post-PATCH
  // refetch). Adjust-state-during-render — converges in one pass (clearing the
  // override makes the condition false). A failed save clears it in the catch
  // instead, reverting to the live account value.
  if (optimistic !== null && accountMode === optimistic) {
    setOptimistic(null)
  }

  // Only 'loading' and 'ready' reach here: 'redirect' mode throws.
  if (gate !== 'ready') {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
      </div>
    )
  }

  const handleChange = async (checked: boolean) => {
    const next: NavMode = checked ? 'side' : 'top'

    setError(null)
    clearSaved()
    setOptimistic(next) // instant switch feedback

    try {
      await updateProfile.mutateAsync({ nav_mode: next })
      // Only once the account has accepted the choice: moving the layout or
      // writing the cookie earlier would leave this browser showing, and
      // painting first on the next load, a choice the account never took.
      setNavMode(next)
      showSaved(true)
    } catch (err: unknown) {
      // Clearing the override reverts the switch to the live account value
      // (unchanged, since the save failed). The layout and the cookie were not
      // touched, so there is nothing else to revert.
      setOptimistic(null)
      setError(
        err instanceof Error
          ? err.message
          : 'Failed to update appearance settings'
      )
    }
  }

  return (
    <div className="container mx-auto max-w-3xl px-4 py-6">
      <div className="mb-6">
        <h1 className="text-2xl font-semibold tracking-tight">Appearance</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          Customize how Psychic Homily looks for you.
        </p>
      </div>

      {/* A gap, not margins between siblings: each bar editor is hidden at
          the widths its bar is not shown at, and a hidden card must leave
          no space behind. */}
      <div className="flex flex-col gap-6">
        <BottomBarCard />
        <Card>
          <CardHeader>
            <CardTitle className="text-lg">Navigation style</CardTitle>
            <CardDescription>
              Choose where the primary navigation lives. Your choice is saved to
              your account and follows you across devices. The side navigation
              shows on screens 1280px and wider. Smaller screens keep the bottom
              bar.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex items-center justify-between gap-4">
              <div className="space-y-0.5">
                <Label htmlFor="nav-mode-switch">Side navigation</Label>
                <p className="text-sm text-muted-foreground">
                  Use a left sidebar for navigation instead of the top bar.
                </p>
              </div>
              <Switch
                {...replayOnHydrate}
                id="nav-mode-switch"
                checked={mode === 'side'}
                onCheckedChange={handleChange}
                disabled={updateProfile.isPending}
                aria-label="Use side navigation"
              />
            </div>

            {error && <InlineErrorBanner>{error}</InlineErrorBanner>}

            {saved && !error && (
              <p
                role="status"
                className="flex items-center gap-1 text-sm text-green-600 dark:text-green-400"
              >
                <Check className="h-4 w-4" aria-hidden="true" />
                Saved
              </p>
            )}
          </CardContent>
        </Card>
        {/* Only while the account and the switch agree. Between a toggle and
            its save the layout on screen is still the old one, and the card
            must not say otherwise. */}
        <TopBarCard sideNavigation={accountMode === 'side' && mode === 'side'} />
        <HomePageMotionCard />
      </div>
    </div>
  )
}
