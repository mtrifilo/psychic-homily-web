'use client'

import { useState, type ReactNode } from 'react'
import { useAutoDismissBanner } from '@/lib/hooks/common/useAutoDismissBanner'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'
import { useNameplatePreferences, useSaveNameplateMotion } from '../hooks/useNameplatePreferences'
import { NameplatePauseButton } from './NameplatePauseButton'
import { ScryingGridWordmark } from './scrying-grid/ScryingGridWordmark'
import { WORDMARK_ONE_LINE } from './scrying-grid/wordmarkPresets'

/** How long a failed save stays under the button: the optimistic-write
 *  convention's auto-dismiss window (SaveButton's). */
const SAVE_ERROR_DISMISS_MS = 3000

/** The gap above the wordmark box, which is also where bolts start: the top
 *  bar's bottom edge, in both nav layouts, because neither `main` nor the
 *  home column pads its top. */
const GAP_ABOVE_MARK_PX = 32
const RIG_TUNING_ON_THE_PAGE = { strikeOriginAbove: GAP_ABOVE_MARK_PX }

/** The last press in this tab, kept across remounts of the home: a save that
 *  fails after the person left and came back rolls the cache back, and must
 *  still not restart motion they paused. Keyed to the viewer, so another
 *  account signing in here starts from its own preference. */
let lastPressInTab: { viewerId: unknown; motion: boolean } | null = null

/**
 * The signed-in nameplate from `sm` up: the wordmark as the rig, the dateline
 * the caller renders, and the hairline with the pause button on its right
 * end (Product Designs, Home, "Chosen design" 2384:6321).
 *
 * Motion follows the account's preference, read only through
 * resolveNameplatePreferences. Until a profile naming the viewer has
 * answered, the wordmark holds its still frame and no button shows, so
 * someone who paused never sees it move on load and then stop.
 *
 * A press applies at once, for every visit to the home in this tab, and is
 * saved to the account. A failed save says so under the button and leaves the
 * page as the person set it: it never restarts motion they paused.
 *
 * Under reduced motion the wordmark is still and the button is not drawn: by
 * CSS before hydration, and not rendered once the hook knows. The button is
 * placed absolutely on the hairline, so whether it shows never changes the
 * height.
 */
export function HomeNameplateRig({ dateline }: { dateline: ReactNode }) {
  const preferences = useNameplatePreferences()
  const reducedMotion = useReducedMotion()
  // This tab's choice once the person has pressed the button; null until
  // then, when the account's preference rules.
  const [pressed, setPressed] = useState(lastPressInTab)
  const viewerId = preferences.known ? preferences.viewerId : undefined
  const pageChoice = pressed && pressed.viewerId === viewerId ? pressed.motion : null
  const saveMotion = useSaveNameplateMotion()
  const {
    value: saveFailed,
    show: showSaveFailed,
    clear: clearSaveFailed,
  } = useAutoDismissBanner<true>(SAVE_ERROR_DISMISS_MS)

  const running = preferences.known && (pageChoice ?? preferences.motion)
  const showButton = preferences.known && preferences.pauseButton && !reducedMotion

  const toggle = () => {
    const next = !running
    lastPressInTab = { viewerId, motion: next }
    setPressed(lastPressInTab)
    clearSaveFailed()
    saveMotion.mutate(next, { onError: () => showSaveFailed(true) })
  }

  return (
    // display:none below sm, so a phone's mark has no box and loads no rig.
    <div className="hidden sm:block" style={{ paddingTop: GAP_ABOVE_MARK_PX }}>
      <ScryingGridWordmark
        preset="nameplate"
        lines={WORDMARK_ONE_LINE}
        heading={false}
        motion="rig"
        paused={!running}
        rigHeld={!preferences.known}
        rigTuning={RIG_TUNING_ON_THE_PAGE}
        className="mx-auto h-[clamp(56px,7vw,100px)] max-w-full"
      />
      {dateline}
      <div className="relative mt-4">
        <div aria-hidden className="h-px w-full bg-border" />
        {showButton ? (
          <NameplatePauseButton
            running={running}
            onToggle={toggle}
            saveFailed={saveFailed !== null}
            className="absolute right-0 top-1/2 -translate-y-1/2 motion-reduce:hidden"
          />
        ) : null}
      </div>
    </div>
  )
}
