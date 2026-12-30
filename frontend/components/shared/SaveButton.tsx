'use client'

import { useCallback, useRef, useState } from 'react'
import { Heart } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { BracketLink } from './BracketLink'
import { useSaveShowToggle, useShowSaveCount } from '@/features/shows'
import type { UnsaveSyncMode } from '@/features/shows/hooks/useSavedShows'
import { useAuthContext } from '@/lib/context/AuthContext'
import {
  resolveBatchedSaveData,
  type BatchedSaveData,
} from './batchedSaveData'
import { cn } from '@/lib/utils'
import { tabularNumsIfDigitsOnly } from '@/lib/tabularNums'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { useAutoDismissBanner } from '@/lib/hooks/common'
import { useAuthGatedAction } from '@/lib/hooks/common/useAuthGatedAction'
import { useShouldOpenFirstSaveHint } from '@/features/shows/hooks/useFirstSaveHint'
import { FirstSaveHint } from './FirstSaveHint'
import { GatedActionNote, SavedToLibrary } from './GatedActionNote'

// Loaded when the one-time hint opens, so it is usually ready by the time the
// hint's link is chosen; every list row renders a SaveButton, and none pays
// for the panel otherwise. Concrete module path, not the collections barrel.
import {
  LazySavedShowsCalendarPanel,
  preloadSavedShowsCalendarPanel,
} from '@/features/collections/components/saved-shows-calendar/LazySavedShowsCalendarPanel'

// How long a save failure stays on screen before auto-hiding.
const ERROR_DISMISS_MS = 3000

interface SaveButtonProps {
  showId: number
  variant?: 'default' | 'ghost' | 'outline' | 'bracket'
  size?: 'sm' | 'md' | 'lg'
  showLabel?: boolean
  /**
   * Pre-fetched data from the batch save-count endpoint, avoids an extra
   * request. Bundled (rather than two loose props) so a caller cannot supply
   * the count without the viewer's own saved state — mirrors FollowButton.
   *
   * List surfaces must pass `'pending'` while their batch is in flight (build it
   * with `batchedSaveFor`) — see BatchedSaveData for why omitting it made every
   * card race the batch.
   */
  saveData?: BatchedSaveData
  /**
   * Paint the public save count beside the heart. Off for a surface where the
   * row is already about THIS viewer's save (the signed-in home's saved-shows
   * module), where a second number reads as part of the label. The count stays
   * in the accessible name either way.
   */
  showCount?: boolean
  className?: string
  disabled?: boolean
  /**
   * Which edge of this control the one-time first-save hint lines up with.
   * `end` suits a control at the trailing edge of a row; `start` suits one
   * inline among other verbs, where the hint reads left to right from it.
   */
  hintAlign?: 'start' | 'end'
  /**
   * How an unsave from this control syncs the saved-show lists. Library's own
   * rows pass `patch-infinite` so an unsave removes the row from its loaded
   * pages without refetching every one of them.
   */
  unsaveSync?: UnsaveSyncMode
  /**
   * Where a signed-out viewer who presses this comes back to, when it is not
   * the page they are on: a page that renders this show's Save as well. See
   * `GatedReplay.returnPath`.
   */
  returnPath?: string
  /**
   * The filled heart's colour. `red` everywhere unless a surface's own design
   * says otherwise; the shared show row passes `primary`.
   */
  savedTone?: 'red' | 'primary'
}

/**
 * Filled-heart classes per {@link SaveButtonProps.savedTone}. The primary tone
 * paints the SVG's fill and stroke directly rather than `text-primary`: the
 * heart is an icon, and the text-token rule (lib/primaryTextUsage.lint.test.ts)
 * reserves `text-primary` for icon boxes sized in the same class string.
 */
const SAVED_HEART_CLASS = {
  red: 'fill-red-500 text-red-500',
  primary: 'fill-primary stroke-primary',
} as const

export function SaveButton({
  showId,
  variant = 'ghost',
  size = 'sm',
  showLabel = false,
  saveData,
  showCount = true,
  className,
  disabled = false,
  hintAlign = 'end',
  unsaveSync = 'invalidate',
  savedTone = 'red',
  returnPath,
}: SaveButtonProps) {
  const { isAuthenticated, authStatus, user } = useAuthContext()
  const shouldOpenFirstSaveHint = useShouldOpenFirstSaveHint()
  const [isHintOpen, setIsHintOpen] = useState(false)
  const closeHint = useCallback(() => setIsHintOpen(false), [])
  // Undefined until the hint first opens the calendar panel, then the panel's
  // open state; kept mounted after that so it closes with its own animation
  // and focus return.
  const [isCalendarOpen, setIsCalendarOpen] = useState<boolean>()
  // The panel belongs to the viewer who opened it; it closes the moment the
  // viewer changes (signed out, or another account), so it never acts for an
  // account that did not open it. Adjusted during render, not in an effect.
  const [calendarOpenedBy, setCalendarOpenedBy] = useState<string>()
  if (isCalendarOpen && user?.id !== calendarOpenedBy) setIsCalendarOpen(false)
  const openCalendar = useCallback(() => {
    setCalendarOpenedBy(user?.id)
    setIsCalendarOpen(true)
  }, [user?.id])
  // The hint anchors to this wrapper and renders inside it, right after the
  // control, so it is the next stop in tab and reading order.
  const wrapperRef = useRef<HTMLDivElement>(null)
  // Only the latest click may open the hint: a count read that resolves after
  // a later unsave or re-save answered a question that no longer stands.
  const latestClick = useRef(0)

  // List views pass saveData in from one batched request. Standalone usages
  // (show detail page, library rows) fetch their own. While a batch is in
  // flight the prop is 'pending', which suppresses the per-item request instead
  // of racing it.
  const { value: batched, shouldSelfFetch } = resolveBatchedSaveData(saveData)
  // The unsettled-window gate lives inside the hook, beside the key it
  // protects (see AuthStatus in lib/context/AuthContext).
  const { data: single } = useShowSaveCount(
    showId,
    isAuthenticated,
    shouldSelfFetch,
    user?.id
  )
  const data = batched ?? single

  const isSaved = data?.is_saved ?? false
  // Any settled unsave closes the hint, including one made through another
  // Save control for the same show (home can render two). Keyed on a settled
  // `false`, not a pending `undefined`, so a batch refetch does not close it.
  if (isHintOpen && data?.is_saved === false) setIsHintOpen(false)
  const saveCount = data?.save_count ?? 0

  const { isLoading, toggle, error } = useSaveShowToggle(
    showId,
    isSaved,
    user?.id,
    unsaveSync
  )
  // Disabled while unsettled, as every control in this class is: it ships
  // ENABLED in server HTML with pre-hydration click replay, and a click that
  // lands while the viewer's identity is unknown can only guess. See
  // AuthStatus in lib/context/AuthContext.
  const isDisabled = disabled || isLoading || authStatus === 'pending'
  // Shared auto-dismiss primitive rather than a hand-rolled timer, which must
  // not outlive unmount. See useAutoDismissBanner / useDismissTimer (PSY-1664).
  const {
    value: showError,
    show: showSaveError,
    clear: clearSaveError,
  } = useAutoDismissBanner<true>(ERROR_DISMISS_MS)

  // Opens the first-save hint when the save `click` made calls for it, and
  // says whether it did. The hint is an extra, never part of the save: a
  // failed check shows nothing and must not read as a failed save.
  const openFirstSaveHintIfDue = async (click: number): Promise<boolean> => {
    try {
      const isStillCurrent = () => click === latestClick.current
      if (!(await shouldOpenFirstSaveHint(isStillCurrent))) return false
    } catch {
      return false
    }
    setIsHintOpen(true)
    preloadSavedShowsCalendarPanel()
    return true
  }

  // Rendered for anonymous visitors so the public save count stays visible,
  // which is why the hook's anonymous branch is reachable here at all.
  const { onClick: handleClick, note } = useAuthGatedAction(
    'save',
    async () => {
      if (isDisabled) return

      const click = ++latestClick.current
      const isSaving = !isSaved
      if (!isSaving) setIsHintOpen(false)
      try {
        clearSaveError()
        await toggle()
      } catch {
        showSaveError(true)
        return
      }
      if (isSaving) await openFirstSaveHintIfDue(click)
    },
    {
      target: { entityType: 'show', entityId: showId },
      isReady: data !== undefined && !isDisabled,
      isDone: isSaved,
      // `toggle` can only save here: `run` is never called while `isDone`,
      // which is the same `isSaved` this `toggle` was built from.
      run: async () => {
        const click = ++latestClick.current
        await toggle()
        return (await openFirstSaveHintIfDue(click)) ? 'shown' : 'done'
      },
      anchorRef: wrapperRef,
      returnPath,
    }
  )

  // Gated on `isSaved` as well: the hint opens with "Saved.", which stops
  // being true the moment the show is unsaved.
  const saveFollowUps = (
    <>
      <GatedActionNote
        note={note}
        anchorRef={wrapperRef}
        align={hintAlign}
        done={<SavedToLibrary />}
        failed="Couldn't save this show."
      />
      {isHintOpen && isSaved ? (
        <FirstSaveHint
          anchorRef={wrapperRef}
          align={hintAlign}
          onClose={closeHint}
          onOpenCalendar={openCalendar}
        />
      ) : null}
      {isCalendarOpen !== undefined ? (
        <LazySavedShowsCalendarPanel
          open={isCalendarOpen}
          onOpenChange={setIsCalendarOpen}
          anchorRef={wrapperRef}
          align={hintAlign}
        />
      ) : null}
    </>
  )

  // `authStatus === 'anonymous'`, not `!isAuthenticated`: the sign-in wording
  // is a claim about the viewer, and the unsettled window is not yet entitled
  // to make it. The control is disabled there, so it announces the neutral
  // add/remove name instead.
  // With the visible label on, the accessible name starts with that word so
  // the two agree (WCAG 2.5.3: the visible text must be in the name a voice
  // user speaks); without it the name carries the whole action alone.
  const label =
    authStatus === 'anonymous'
      ? 'Sign in to save'
      : isSaved
        ? showLabel
          ? 'Saved, remove from saved shows'
          : 'Remove from saved shows'
        : 'Save show'

  if (variant === 'bracket') {
    return (
      <div ref={wrapperRef} className="relative inline-flex">
        <BracketLink
          label={isSaved ? 'Saved' : 'Save'}
          active={isSaved}
          onClick={handleClick}
          disabled={isDisabled}
          className={cn('font-data text-xs', className)}
          // Same accessible name the Button variant composes, count suffix
          // included: the bracket shows no visual count, but the PUBLIC save
          // count stays in the announced name (and the save E2E round-trip
          // asserts the exact "(N saved)" form).
          ariaLabel={
            saveCount > 0 ? `${label} (${saveCount} saved)` : label
          }
        />
        {showError && error ? (
          <div className="absolute left-1/2 top-full z-50 mt-2 -translate-x-1/2 whitespace-nowrap rounded-sm bg-destructive px-3 py-1.5 text-xs text-destructive-foreground shadow-sm">
            Failed to {isSaved ? 'remove' : 'save'} show
          </div>
        ) : null}
        {saveFollowUps}
      </div>
    )
  }

  // `size-*`, not `h-* w-*`: Button sizes any svg whose class names no `size-`
  // utility, which would otherwise hold every heart at 16px whatever `size`
  // says, and leave a caller's `[&_svg]:size-*` losing on specificity.
  const iconSize =
    size === 'sm' ? 'size-4' : size === 'md' ? 'size-5' : 'size-6'
  const buttonSize =
    size === 'sm' ? 'h-8 w-8' : size === 'md' ? 'h-10 w-10' : 'h-12 w-12'
  const hasCount = saveCount > 0
  // The accessible name keeps the public count whether or not it is painted:
  // hiding a number is a density call, not a reason to stop announcing it.
  const paintsCount = showCount && hasCount

  return (
    <div ref={wrapperRef} className="relative">
      <Button
        // A dropped Save is the worst case in PSY-1610's table: silent, so the
        // user walks away believing the show is on their list. (The bracket
        // variant above inherits replay from BracketLink.)
        {...replayOnHydrate}
        variant={variant}
        size="icon"
        onClick={handleClick}
        disabled={isDisabled}
        className={cn(
          buttonSize,
          'p-0',
          (showLabel || paintsCount) && 'w-auto px-3 gap-1.5',
          className
        )}
        title={label}
        aria-label={hasCount ? `${label} (${saveCount} saved)` : label}
      >
        <Heart
          className={`${iconSize} transition-all ${
            isSaved
              ? SAVED_HEART_CLASS[savedTone]
              : 'text-muted-foreground hover:text-foreground'
          } ${isLoading ? 'opacity-50' : ''}`}
        />
        {paintsCount && (
          <span className={cn('text-xs text-muted-foreground', tabularNumsIfDigitsOnly(saveCount))}>
            {saveCount}
          </span>
        )}
        {showLabel && (
          <span className="text-sm">{isSaved ? 'Saved' : 'Save'}</span>
        )}
      </Button>

      {/* Error tooltip */}
      {showError && error && (
        <div className="absolute top-full left-1/2 -translate-x-1/2 mt-2 px-3 py-1.5 bg-destructive text-destructive-foreground text-xs rounded-md whitespace-nowrap z-50 shadow-sm">
          Failed to {isSaved ? 'remove' : 'save'} show
        </div>
      )}
      {saveFollowUps}
    </div>
  )
}
