'use client'

import { useEffect, useRef, type RefObject } from 'react'
import { ChevronDown } from 'lucide-react'
import {
  SingleSelectPicker,
  pickerTouchTarget,
} from '@/components/shared/SingleSelectPicker'
import { formatCount } from '@/components/shared/paginationChrome'
import { cn } from '@/lib/utils'
import type { ChartScene } from '../types'

const SCENE_NOUN = { singular: 'scene', plural: 'scenes' }

/** The chart scene filter; `onChange` gets a metro code, or null for all scenes. */
export function SceneSwitcher({
  scenes,
  selectedScene,
  isLoading,
  isError,
  onChange,
  onRetry,
  treatment = 'chip',
  focusOnMountRef,
}: {
  scenes: ChartScene[]
  selectedScene: ChartScene | undefined
  isLoading: boolean
  isError: boolean
  onChange: (scene: string | null) => void
  onRetry: () => void
  treatment?: 'chip' | 'masthead'
  /**
   * Set by a page that swaps one switcher for another when the scene changes,
   * so that focus lands on the new trigger. Read and cleared on mount.
   */
  focusOnMountRef?: RefObject<boolean>
}) {
  const triggerRef = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!focusOnMountRef?.current) return
    focusOnMountRef.current = false
    triggerRef.current?.focus()
  }, [focusOnMountRef])

  const label = isLoading
    ? 'Loading scenes'
    : (selectedScene?.city ?? 'All scenes')
  const triggerClassName = cn(
    'inline-flex items-center transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring aria-disabled:cursor-not-allowed aria-disabled:opacity-60',
    pickerTouchTarget,
    treatment === 'chip'
      ? 'gap-1 rounded-sm border border-border px-2 py-1 font-data text-xs hover:border-foreground/50'
      : // The margins give back what the touch target adds to the 30px title.
        'gap-2 text-left font-display text-3xl font-bold leading-none text-primary hover:underline max-md:-my-[7px] pointer-coarse:-my-[7px]'
  )

  if (isError) {
    return (
      <button
        type="button"
        onClick={onRetry}
        className={triggerClassName}
        aria-label="Retry chart scenes"
      >
        Scenes unavailable · Retry
      </button>
    )
  }

  return (
    <SingleSelectPicker
      options={scenes.map(scene => ({
        value: scene.metro,
        label: [scene.city, scene.state].filter(Boolean).join(', '),
        detail: `${formatCount(scene.show_count)} ${scene.show_count === 1 ? 'show' : 'shows'}`,
      }))}
      value={selectedScene?.metro ?? null}
      onChange={onChange}
      disabled={isLoading}
      noChoiceLabel="All scenes"
      title="Chart scene"
      noun={SCENE_NOUN}
      align={treatment === 'chip' ? 'end' : 'start'}
      popoverClassName="w-80"
    >
      <button
        ref={triggerRef}
        type="button"
        className={triggerClassName}
        aria-label={`Chart scene: ${label}`}
      >
        {label}
        <ChevronDown
          className={treatment === 'chip' ? 'size-3' : 'size-5'}
          aria-hidden
        />
      </button>
    </SingleSelectPicker>
  )
}
