'use client'

import { Pause, Play } from 'lucide-react'
import { cn } from '@/lib/utils'

/**
 * The nameplate's pause control (Product Designs, Home, "Chosen design"
 * 2384:6321; states in "Local parts" 2373:6195): icon only, 24px square,
 * sitting on the hairline with the page's background so the rule stops at it.
 *
 * Its accessible name says what it does next, "Pause animation" or "Play
 * animation". Because the name changes with the state, it sets no
 * `aria-pressed` (ARIA Authoring Practices, button pattern).
 *
 * Hover follows the outline Button: accent on light; on dark, input at 50%
 * mixed over the background rather than laid over it, so the hairline never
 * shows through the button.
 */
export function NameplatePauseButton({
  running,
  onToggle,
  saveFailed,
  className,
}: {
  /** The nameplate is moving by itself: the button pauses it. */
  running: boolean
  onToggle: () => void
  /** The account did not take the last change. Shown under the button. */
  saveFailed: boolean
  className?: string
}) {
  const Icon = running ? Pause : Play
  return (
    <div className={cn('relative', className)}>
      <button
        type="button"
        aria-label={running ? 'Pause animation' : 'Play animation'}
        onClick={onToggle}
        className={cn(
          'flex size-6 items-center justify-center rounded-md border border-border bg-background text-muted-foreground',
          'outline-none transition-colors hover:border-muted-foreground hover:bg-accent hover:text-foreground',
          'dark:hover:bg-[color-mix(in_oklab,var(--input)_50%,var(--background))]',
          'focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50'
        )}
      >
        <Icon aria-hidden className="size-3.5" />
      </button>
      {saveFailed ? (
        <div
          role="alert"
          className="absolute right-0 top-full z-50 mt-2 whitespace-nowrap rounded-md bg-destructive px-3 py-1.5 text-xs text-destructive-foreground shadow-sm"
        >
          Failed to save to your account
        </div>
      ) : null}
    </div>
  )
}
