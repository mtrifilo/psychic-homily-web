'use client'

import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useShownNameplatePreferences } from '../hooks/useNameplatePreferences'
import type { RigTuning } from './scrying-grid/rigTuning'
import { ScryingGridWordmark } from './scrying-grid/ScryingGridWordmark'
import { WORDMARK_ONE_LINE } from './scrying-grid/wordmarkPresets'

/**
 * The signed-in home's mark in the top bar below `sm`, rendered by TopBar
 * inside the bar's home link: the dot-field wordmark as the rig in its
 * mildest form. The arrival chase and its closing strike play once per tab
 * (the record the nameplate shares), then only the slow breath moves, in
 * place, for as long as the mark shows. No timed strikes, and no control in
 * the bar. A tap strikes down where it lands and the link around the mark
 * still follows.
 *
 * Motion is the value the home nameplate and the Settings card show
 * (useShownNameplatePreferences): the viewer's unconfirmed choice if there is
 * one, else the account's, so the three never disagree. Off, the mark is
 * still and a tap still strikes. Until a profile naming the viewer has
 * answered, the mark holds its still frame, so a viewer who turned motion
 * off never sees it move on load and then stop. Under reduced motion it is
 * still and a tap does nothing (the wordmark's own rule). Nothing saves from
 * here.
 *
 * Down strikes start at the bar's top edge. That distance is measured from
 * the laid-out bar, whose height is `--topbar-height`, rather than kept as a
 * second number that could drift from it, and the rig is held until it is
 * known. A mark with no box (hidden at this breakpoint) is measured once it
 * has one; until then it loads no rig either. Mounted outside a `<header>`,
 * there is no bar to measure: the rig strikes from its default origin, and
 * development says so, rather than holding the mark still for good.
 */
export function HomeBarMark({ className }: { className?: string }) {
  const preferences = useShownNameplatePreferences()
  const wrapperRef = useRef<HTMLSpanElement>(null)
  // null until the origin is known; undefined when there is no bar to measure.
  const [strikeOriginAbove, setStrikeOriginAbove] = useState<number | undefined | null>(null)

  useLayoutEffect(() => {
    const wrapper = wrapperRef.current
    const mark = wrapper?.firstElementChild
    const bar = wrapper?.closest('header')
    const measure = () => {
      if (!mark || !bar) return setStrikeOriginAbove(undefined)
      const box = mark.getBoundingClientRect()
      if (box.height === 0) return
      setStrikeOriginAbove(box.top - bar.getBoundingClientRect().top)
    }
    measure()
    if (!mark || !bar) {
      if (process.env.NODE_ENV !== 'production') {
        console.error('HomeBarMark: no wordmark inside a <header> to measure; striking from the default origin.')
      }
      return
    }
    const boxWatch = new ResizeObserver(measure)
    boxWatch.observe(mark)
    boxWatch.observe(bar)
    return () => boxWatch.disconnect()
  }, [])

  const rigTuning = useMemo<Partial<RigTuning>>(
    () => (strikeOriginAbove == null ? { timedStrikes: false } : { timedStrikes: false, strikeOriginAbove }),
    [strikeOriginAbove]
  )
  const running = preferences.known && preferences.motion

  return (
    // No box of its own: the wordmark stays the link's flex item. It is here
    // to find the mark and the bar it sits in.
    <span ref={wrapperRef} className="contents">
      <ScryingGridWordmark
        preset="bar"
        lines={WORDMARK_ONE_LINE}
        heading={false}
        motion="rig"
        paused={!running}
        rigHeld={!preferences.known || strikeOriginAbove === null}
        rigTuning={rigTuning}
        className={className}
      />
    </span>
  )
}
