'use client'

import { useId } from 'react'
import { Check } from 'lucide-react'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { InlineErrorBanner } from '@/components/shared/InlineErrorBanner'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { useAutoDismissBanner } from '@/lib/hooks/common/useAutoDismissBanner'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'
import {
  useSaveNameplatePreference,
  useShownNameplatePreferences,
  type NameplatePreference,
} from '@/features/home/hooks/useNameplatePreferences'

// How long "Saved" stays up, the same as the Navigation style card's.
const SAVED_DISMISS_MS = 3000

const SAVE_FAILED_MESSAGE = 'Failed to save to your account'

const SWITCHES: readonly {
  preference: NameplatePreference
  label: string
  help: string
}[] = [
  {
    preference: 'motion',
    label: 'Animate the nameplate',
    help: 'The lights breathe. On larger screens they also take a strike every few seconds.',
  },
  {
    preference: 'pauseButton',
    label: 'Show the pause button',
    help: 'Keep a pause button beside the nameplate on larger screens. A phone has no button: pause with the switch above.',
  },
]

/**
 * The signed-in home nameplate's two account preferences (Product Designs
 * XakQQ0nYGqnt77PrHKO9IE, Settings 2385:6354 and Phones 2459:7287): whether
 * it animates by itself, and whether its pause button shows.
 *
 * Each switch shows what the home shows (useShownNameplatePreferences): the
 * person's unconfirmed choice if there is one, else the account's. A change
 * applies at once and saves in the background. A failed save keeps the
 * choice for the tab, here and on the home, and the card says so until that
 * switch is changed again or the page reloads. The card keeps no copy of
 * either choice and no failure state of its own: both are read live from the
 * caches, so a save that settles while a navigation has the page hidden, when
 * no per-call callback fires, still shows correctly.
 *
 * The switches stay enabled while a save is in flight: each switch's saves go
 * one at a time, in the order its changes were made, and the two switches save
 * independently, as each save names only its own field. They are disabled
 * only until the profile has named the viewer, as a change made before then
 * would be saved against a profile the card has not read.
 *
 * The reduced-motion line depends on a media query the server cannot read,
 * so it shows only once the client has read it, and no space is kept for it.
 * The feedback sits last, so nothing above it moves when it appears.
 */
export function HomePageMotionCard() {
  const shown = useShownNameplatePreferences()
  const reducedMotion = useReducedMotion()
  const saveMotion = useSaveNameplatePreference('motion')
  const savePauseButton = useSaveNameplatePreference('pauseButton')
  const saves = { motion: saveMotion, pauseButton: savePauseButton }
  const {
    value: saved,
    show: showSaved,
    clear: clearSaved,
  } = useAutoDismissBanner<true>(SAVED_DISMISS_MS)
  const idPrefix = useId()

  const change = (preference: NameplatePreference, checked: boolean) => {
    clearSaved()
    // The confirmation is a passing courtesy: one missed while the page was
    // hidden (no per-call callback fires then) loses nothing, as the
    // switches and the failure box are derived from the caches.
    saves[preference].mutate(checked, { onSuccess: () => showSaved(true) })
  }

  const saveFailed = shown.known && shown.saveFailed

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-lg">Home page motion</CardTitle>
        <CardDescription>
          Your choices are saved to your account and follow you across devices.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {SWITCHES.map(({ preference, label, help }) => {
          const switchId = `${idPrefix}-${preference}`
          const helpId = `${switchId}-help`
          return (
            <div key={preference} className="flex items-center justify-between gap-4">
              <div className="space-y-0.5">
                <Label htmlFor={switchId}>{label}</Label>
                <p id={helpId} className="text-sm text-muted-foreground">
                  {help}
                </p>
              </div>
              <Switch
                {...replayOnHydrate}
                id={switchId}
                aria-describedby={helpId}
                checked={shown.known ? shown[preference] : true}
                onCheckedChange={checked => change(preference, checked)}
                disabled={!shown.known}
              />
            </div>
          )
        })}

        {reducedMotion && (
          <p className="text-sm text-muted-foreground">
            Your system is set to reduce motion, so the nameplate stays still on this device.
          </p>
        )}

        {saveFailed && <InlineErrorBanner>{SAVE_FAILED_MESSAGE}</InlineErrorBanner>}

        {saved && !saveFailed && (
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
  )
}
