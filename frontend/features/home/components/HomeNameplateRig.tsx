'use client'

import { useState, type ReactNode } from 'react'
import { useAutoDismissBanner } from '@/lib/hooks/common/useAutoDismissBanner'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'
import {
  useNameplatePreferences,
  useSaveNameplateMotion,
  useUnconfirmedMotion,
} from '../hooks/useNameplatePreferences'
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
 * A press applies at once and is saved to the account. Once the save is
 * confirmed the account rules again, so a later change made elsewhere shows.
 * A failed save says so under the button and leaves the page as the person
 * set it: it never restarts motion they paused, on this visit or a later one
 * in the tab, and it never carries over to another viewer.
 *
 * Under reduced motion the wordmark is still and the button is not drawn: by
 * CSS before hydration, and not rendered once the hook knows. The button is
 * placed absolutely on the hairline, so whether it shows never changes the
 * height.
 */
export function HomeNameplateRig({ dateline }: { dateline: ReactNode }) {
  const preferences = useNameplatePreferences()
  const reducedMotion = useReducedMotion()
  const viewerId = preferences.known ? preferences.viewerId : undefined
  // A press on this visit, kept until its save is confirmed. It paints at
  // once, before the mutation cache reports the write.
  const [press, setPress] = useState<{ motion: boolean; viewerId: unknown } | null>(null)
  // A press from an earlier visit in this tab whose save is pending or failed.
  const carriedOver = useUnconfirmedMotion(viewerId)
  const pressedHere = press && press.viewerId === viewerId ? press.motion : null
  const saveMotion = useSaveNameplateMotion()
  const {
    value: saveFailed,
    show: showSaveFailed,
    clear: clearSaveFailed,
  } = useAutoDismissBanner<true>(SAVE_ERROR_DISMISS_MS)

  const running = preferences.known && (pressedHere ?? carriedOver ?? preferences.motion)
  const showButton = preferences.known && preferences.pauseButton && !reducedMotion

  const toggle = () => {
    const next = !running
    setPress({ motion: next, viewerId })
    clearSaveFailed()
    // Per-call callbacks fire for this visit's latest press only.
    saveMotion.mutate(next, {
      onSuccess: () => setPress(null),
      onError: () => showSaveFailed(true),
    })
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
