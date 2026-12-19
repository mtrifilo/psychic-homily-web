'use client'

import { Check, ChevronLeft, ChevronRight, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { InlineErrorBanner } from '@/components/shared'
import type { MoveDirection } from './barEdits'

// 24px square, the smallest target WCAG 2.5.8 allows: the tools sit side by
// side under a tab, and a mis-tap on a smaller one moves or removes the wrong
// way and saves it.
const TOOL_BUTTON_CLASS =
  'h-6 w-6 p-0 text-muted-foreground hover:text-primary disabled:opacity-30'

type ControlRef = (node: HTMLElement | null) => void

/**
 * A double-click acts once. After the first click the tool under the pointer
 * belongs to the tab or link that took this one's place, so a second click
 * there would move or remove that one. `detail` counts the clicks of one
 * multi-click and is 0 for a keyboard press, which is never held back.
 */
const oncePerMultiClick = (act: () => void) => (event: React.MouseEvent) => {
  if (event.detail > 1) return
  act()
}

/**
 * One of the two arrows under a tab or link. At the end of the bar it is
 * disabled, not removed: a control that disappears moves the ones beside it
 * and takes the focus that was on it.
 */
export function MoveButton({
  ref,
  direction,
  name,
  disabled,
  onClick,
}: {
  ref: ControlRef
  direction: MoveDirection
  name: string
  disabled: boolean
  onClick: () => void
}) {
  const Icon = direction === 'left' ? ChevronLeft : ChevronRight
  return (
    <Button
      ref={ref}
      type="button"
      variant="ghost"
      size="sm"
      onClick={oncePerMultiClick(onClick)}
      disabled={disabled}
      aria-label={`Move ${name} ${direction}`}
      className={TOOL_BUTTON_CLASS}
    >
      <Icon className="h-3.5 w-3.5" aria-hidden="true" />
    </Button>
  )
}

/** The x under a top bar link. */
export function RemoveButton({
  ref,
  name,
  disabled,
  onClick,
}: {
  ref: ControlRef
  name: string
  disabled: boolean
  onClick: () => void
}) {
  return (
    <Button
      ref={ref}
      type="button"
      variant="ghost"
      size="sm"
      onClick={oncePerMultiClick(onClick)}
      disabled={disabled}
      aria-label={`Remove ${name}`}
      className={TOOL_BUTTON_CLASS}
    >
      <X className="h-3.5 w-3.5" aria-hidden="true" />
    </Button>
  )
}

/**
 * The end of a bar's card: what the last save did, the way back to the
 * default, and the line a screen reader hears after a move.
 */
export function BarEditorFooter({
  canReset,
  onReset,
  saved,
  failed,
  announcement,
}: {
  /** Whether the account stores a list for this bar. A bar already on its default has nothing to reset. */
  canReset: boolean
  onReset: () => void
  saved: boolean
  failed: boolean
  announcement: string
}) {
  return (
    <>
      {failed && (
        <InlineErrorBanner>
          Could not save your change. The bar is back to how it was.
        </InlineErrorBanner>
      )}
      <div className="flex min-h-6 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <Button
          type="button"
          variant="link"
          size="sm"
          onClick={onReset}
          disabled={!canReset}
          className="h-auto p-0 text-sm text-muted-foreground no-underline hover:text-link"
        >
          Reset to default
        </Button>
        {/* Both status regions are always mounted, and filled when there is
            something to say: a region added together with its text is not
            reliably announced. */}
        <p
          role="status"
          className="flex items-center gap-1 text-sm text-green-600 dark:text-green-400"
        >
          {saved && !failed && (
            <>
              <Check className="h-4 w-4" aria-hidden="true" />
              Saved
            </>
          )}
        </p>
      </div>
      <span className="sr-only" role="status">
        {announcement}
      </span>
    </>
  )
}
