'use client'

import { useState, useEffect, useId, useMemo, useRef } from 'react'
import Link from 'next/link'
import { Plus, ThumbsUp, ThumbsDown, X, Search, Loader2, ChevronDown, ChevronUp, MoreHorizontal } from 'lucide-react'
import { cn } from '@/lib/utils'
import { useCoarsePointer } from '@/lib/hooks/common/useCoarsePointer'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import {
  HoverCard,
  HoverCardContent,
  HoverCardTrigger,
} from '@/components/ui/hover-card'
import { formatRelativeTime } from '@/lib/formatRelativeTime'
import {
  useEntityTags,
  useAddTagToEntity,
  useVoteOnTag,
  useRemoveTagVote,
  useSearchTags,
} from '../hooks'
import {
  getCategoryChipClasses,
  getTagChipClasses,
  isCrewTagCategory,
  DESCRIPTIVE_TAG_CATEGORIES,
  getCategoryLabel,
} from '../types'
import type { EntityTag, TagListItem } from '../types'
import { canRemoveTag } from '../tagRemoval'
import { findExactTag } from '../exactTagMatch'
import {
  RemoveTagQuestion,
  VISIBLE_OUTLINE,
  type RemoveTagQuestionProps,
} from './RemoveTagQuestion'
import { TagOfficialIndicator } from './TagOfficialIndicator'
import { useAuthContext } from '@/lib/context/AuthContext'
import { TIERS_HELP_PATH } from '@/lib/tiers'

interface EntityTagListProps {
  entityType: string
  entityId: number
  isAuthenticated?: boolean
  /**
   * False withholds the add controls from a signed-in viewer the entity's own
   * rule refuses. Voting is unaffected: it takes only `isAuthenticated`.
   */
  canAddTags?: boolean
  /**
   * Drop crew-category tags from the drawn list, for a page that credits the
   * bookers in a register of their own and would otherwise print them twice.
   *
   * Two consequences the caller is buying: the add flow still sees them, so a
   * crew tag already applied keeps answering "already applied" rather than
   * offering itself again; and an omitted crew tag loses the vote, remove and
   * attribution-card controls a drawn chip carries, since those live on the
   * chip. The surface drawing the crew elsewhere owns whatever it offers there.
   */
  omitCrewTags?: boolean
  /**
   * The viewer created the collection this list is on, which lets them remove
   * tags other people added to it. No other entity's creator has that right.
   */
  isCollectionCreator?: boolean
}

/**
 * Controlled add-tag Dialog. Pages can mount this at page level so a header
 * `[Add tag]` BracketLink (or any other affordance) can trigger the add flow
 * even when `EntityTagList` is hidden (PSY-654 hides the list on tagless
 * entities). Fetches existing tag IDs via `useEntityTags` — same query key as
 * the list, so it cache-hits when both are mounted.
 */
export interface AddTagDialogProps {
  entityType: string
  entityId: number
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function AddTagDialog({
  entityType,
  entityId,
  open,
  onOpenChange,
}: AddTagDialogProps) {
  const { data } = useEntityTags(entityType, entityId)
  const existingTagIds = (data?.tags ?? []).map(t => t.tag_id)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md" aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>Add Tag</DialogTitle>
        </DialogHeader>
        <AddTagForm
          entityType={entityType}
          entityId={entityId}
          existingTagIds={existingTagIds}
          onSuccess={() => onOpenChange(false)}
        />
      </DialogContent>
    </Dialog>
  )
}

// Desktop collapses after 5 pills (preserves pre-PSY-460 behavior). Mobile
// collapses much earlier and defers the rest to a Sheet — 3 pills is the
// sweet spot at 320-414px where a typical pill (~60-120px wide including
// vote buttons) plus the "+ Add" and "Show all" chips still fit on one or
// two rows before the Sheet takes over.
const DEFAULT_VISIBLE_COUNT = 5
const MOBILE_VISIBLE_COUNT = 3

/** The three places one tag's chip can be mounted at once. */
type ChipList = 'mobile' | 'desktop' | 'sheet'

/**
 * The first `count` tags, plus the one whose remove question is open. A refetch
 * can sort that tag past the cut, and unmounting its chip would close the
 * question unanswered.
 */
function visibleTags(tags: EntityTag[], count: number, askedTagId?: number) {
  return tags.filter((tag, index) => index < count || tag.tag_id === askedTagId)
}

export function EntityTagList({
  entityType,
  entityId,
  isAuthenticated,
  canAddTags = true,
  omitCrewTags = false,
  isCollectionCreator = false,
}: EntityTagListProps) {
  const { user } = useAuthContext()
  const showAdd = Boolean(isAuthenticated) && canAddTags
  const { data, isLoading } = useEntityTags(entityType, entityId)
  const voteMutation = useVoteOnTag()
  const removeVoteMutation = useRemoveTagVote()
  const [voteFailedTagId, setVoteFailedTagId] = useState<number | null>(null)
  const [addDialogOpen, setAddDialogOpen] = useState(false)
  const [sheetOpen, setSheetOpen] = useState(false)
  const [expanded, setExpanded] = useState(false)
  const headingRef = useRef<HTMLHeadingElement | null>(null)
  const sheetTitleRef = useRef<HTMLHeadingElement | null>(null)
  const [sheetElement, setSheetElement] = useState<HTMLElement | null>(null)
  // One remove question at a time, on one chip of one list.
  const [question, setQuestion] = useState<{
    tagId: number
    list: ChipList
  } | null>(null)
  const askedTagIdIn = (list: ChipList) =>
    question?.list === list ? question.tagId : undefined

  // Every tag applied to the entity, which is what the add flow has to reason
  // about even where the list below draws only some of them.
  const appliedTags = data?.tags ?? []

  // Kept in the server's order, which ranks by votes and then by how widely a
  // tag is used. The response does not carry the usage, so it cannot be
  // re-derived here.
  const sortedTags = useMemo(
    () =>
      (data?.tags ?? []).filter(
        tag => !(omitCrewTags && isCrewTagCategory(tag.category))
      ),
    [data?.tags, omitCrewTags]
  )

  const hasMoreDesktop = sortedTags.length > DEFAULT_VISIBLE_COUNT
  const desktopVisibleTags = expanded
    ? sortedTags
    : visibleTags(sortedTags, DEFAULT_VISIBLE_COUNT, askedTagIdIn('desktop'))
  const hiddenDesktopCount = sortedTags.length - DEFAULT_VISIBLE_COUNT

  const hasMoreMobile = sortedTags.length > MOBILE_VISIBLE_COUNT
  const mobileVisibleTags = visibleTags(
    sortedTags,
    MOBILE_VISIBLE_COUNT,
    askedTagIdIn('mobile')
  )
  const hiddenMobileCount = sortedTags.length - MOBILE_VISIBLE_COUNT

  if (isLoading) {
    return (
      <div className="py-4">
        <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
      </div>
    )
  }

  // Nothing to draw.
  //
  // A tagless entity renders nothing at all, for anyone: the per-page header
  // linkbox owns the [Add tag] affordance via the exported `<AddTagDialog>`.
  // An entity that HAS tags but draws none of them is the `omitCrewTags` case,
  // and there the section still renders for a viewer who can add, because this
  // component is the only add-tag affordance on some of the pages that mount it
  // and a crew-only entity would otherwise be untaggable. A viewer who cannot
  // add sees no heading over an empty row.
  if (sortedTags.length === 0 && (!showAdd || appliedTags.length === 0)) {
    return null
  }

  const handleVote = (tag: EntityTag, isUpvote: boolean) => {
    if (!isAuthenticated) return
    const currentVote = tag.user_vote ?? 0
    const newVote = isUpvote ? 1 : -1
    const target = { tagId: tag.tag_id, entityType, entityId }

    setVoteFailedTagId(null)
    // The promise, not the mutation's own error: that one follows only the
    // latest vote, so a second vote would hide the first one's failure.
    const saved =
      currentVote === newVote
        ? removeVoteMutation.mutateAsync(target)
        : voteMutation.mutateAsync({ ...target, is_upvote: isUpvote })
    saved.catch(() => setVoteFailedTagId(tag.tag_id))
  }

  // Focus goes to the heading of the list the tag left. A neighbouring chip
  // would open its own card on focus. Removing the last tag takes the whole
  // section with it, so focus goes to the page's main region instead.
  const focusAfterRemoval = (
    removedTagId: number,
    heading: HTMLElement | null
  ) => {
    if (appliedTags.some(tag => tag.tag_id !== removedTagId)) {
      heading?.focus({ preventScroll: true })
      return
    }
    const main = document.getElementById('main-content')
    if (!main) return
    main.tabIndex = -1
    main.focus({ preventScroll: true })
  }

  const handleSheetOpenChange = (nextOpen: boolean) => {
    setSheetOpen(nextOpen)
    if (nextOpen) return
    setQuestion(null)
    setVoteFailedTagId(null)
  }

  const chipProps = (tag: EntityTag, list: ChipList) => ({
    tag,
    entityType,
    entityId,
    isAuthenticated,
    onVote: handleVote,
    canRemove: Boolean(
      isAuthenticated && canRemoveTag(tag, user, isCollectionCreator)
    ),
    isAsking: askedTagIdIn(list) === tag.tag_id,
    onAskingChange: (isAsking: boolean) =>
      setQuestion(isAsking ? { tagId: tag.tag_id, list } : null),
    onRemoved: (mayMoveFocus: boolean) => {
      setQuestion(null)
      setVoteFailedTagId(id => (id === tag.tag_id ? null : id))
      if (!mayMoveFocus) return
      focusAfterRemoval(
        tag.tag_id,
        list === 'sheet' ? sheetTitleRef.current : headingRef.current
      )
    },
  })

  // The Add dialog is rendered once and reused by both the desktop "Add"
  // chip next to the row heading and the sheet-header "Add" action. Lifting
  // it out of the trigger tree keeps a single Dialog instance (one piece of
  // state, one Radix portal) and avoids the "dialog closes when the sheet
  // closes" problem that happens if the trigger unmounts mid-flow.
  const addTagDialog = showAdd ? (
    <Dialog open={addDialogOpen} onOpenChange={setAddDialogOpen}>
      <DialogContent className="sm:max-w-md" aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>Add Tag</DialogTitle>
        </DialogHeader>
        <AddTagForm
          entityType={entityType}
          entityId={entityId}
          existingTagIds={appliedTags.map(t => t.tag_id)}
          onSuccess={() => setAddDialogOpen(false)}
        />
      </DialogContent>
    </Dialog>
  ) : null

  const addTagButton = showAdd ? (
    <button
      onClick={() => setAddDialogOpen(true)}
      className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs text-muted-foreground hover:text-foreground hover:bg-muted transition-colors"
      aria-label="Add tag"
    >
      <Plus className="h-3 w-3" />
      Add
    </button>
  ) : null

  const voteError = sortedTags.some(t => t.tag_id === voteFailedTagId) ? (
    <p role="alert" className="text-sm text-destructive">
      Could not save your vote. Try again.
    </p>
  ) : null

  return (
    <div className="py-4">
      <div className="flex items-center gap-2 mb-3">
        <h3
          ref={headingRef}
          tabIndex={-1}
          className="text-xs font-semibold text-muted-foreground outline-none"
        >
          Tags
        </h3>
        {addTagButton}
      </div>

      {addTagDialog}

      {/* Mobile: first N pills + "Show all" chip that opens a Sheet.
          Hidden at >=sm where the desktop top-5 cap takes over. */}
      <div
        className="flex flex-wrap gap-2 items-center sm:hidden"
        data-testid="entity-tag-list-mobile-row"
      >
        {mobileVisibleTags.map(tag => (
          <TagWithVotes
            key={tag.tag_id}
            {...chipProps(tag, 'mobile')}
          />
        ))}
        {hasMoreMobile && (
          <button
            onClick={() => setSheetOpen(true)}
            data-testid="entity-tag-list-mobile-show-all"
            className="inline-flex items-center gap-1 rounded-full border border-dashed border-border px-2.5 py-1 text-xs text-muted-foreground hover:text-foreground hover:bg-muted transition-colors"
            aria-label={`Show all ${sortedTags.length} tags`}
          >
            <MoreHorizontal className="h-3 w-3" />
            Show all tags ({hiddenMobileCount} more)
          </button>
        )}
      </div>

      {/* Desktop: top 5 with inline expand/collapse. Hidden on narrow
          viewports where the Sheet flow takes over. */}
      <div
        className="hidden sm:flex flex-wrap gap-2 items-center"
        data-testid="entity-tag-list-desktop-row"
      >
        {desktopVisibleTags.map(tag => (
          <TagWithVotes
            key={tag.tag_id}
            {...chipProps(tag, 'desktop')}
          />
        ))}
        {hasMoreDesktop && (
          <button
            onClick={() => setExpanded(!expanded)}
            className="inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-xs text-muted-foreground hover:text-foreground hover:bg-muted transition-colors"
          >
            {expanded ? (
              <>
                <ChevronUp className="h-3 w-3" />
                Show less
              </>
            ) : (
              <>
                <ChevronDown className="h-3 w-3" />
                Show {hiddenDesktopCount} more
              </>
            )}
          </button>
        )}
      </div>

      {/* The open sheet covers the rows, so it shows the message itself. */}
      {!sheetOpen && voteError && <div className="mt-2">{voteError}</div>}

      <Sheet open={sheetOpen} onOpenChange={handleSheetOpenChange}>
        <SheetContent
          ref={setSheetElement}
          // The first control in the sheet can be a chip, which opens its card
          // when focused.
          onOpenAutoFocus={event => {
            event.preventDefault()
            sheetTitleRef.current?.focus()
          }}
          // The question ignores presses outside it, and closing the sheet
          // would take the question with it.
          onInteractOutside={event => {
            if (askedTagIdIn('sheet') !== undefined) event.preventDefault()
          }}
          side="bottom"
          className="max-h-[85vh] overflow-y-auto"
          data-testid="entity-tag-list-mobile-sheet"
        >
          <SheetHeader>
            <SheetTitle
              ref={sheetTitleRef}
              tabIndex={-1}
              className="flex items-center gap-3 outline-none"
            >
              <span>All tags ({sortedTags.length})</span>
              {showAdd && (
                <button
                  onClick={() => {
                    // Close the sheet first so the Add dialog doesn't
                    // stack a second Radix Portal on top of another
                    // Portal — keeps focus-trap + overlay behavior clean.
                    handleSheetOpenChange(false)
                    setAddDialogOpen(true)
                  }}
                  data-testid="entity-tag-list-sheet-add"
                  className="inline-flex items-center gap-1 rounded-full border border-border px-2 py-0.5 text-xs text-muted-foreground hover:text-foreground hover:bg-muted transition-colors"
                  aria-label="Add tag"
                >
                  <Plus className="h-3 w-3" />
                  Add
                </button>
              )}
            </SheetTitle>
          </SheetHeader>
          <div className="px-4 pb-6 pt-2">
            <div className="flex flex-wrap gap-2 items-center">
              {sortedTags.map(tag => (
                <TagWithVotes
                  key={tag.tag_id}
                  {...chipProps(tag, 'sheet')}
                  cardContainer={sheetElement}
                />
              ))}
            </div>
          </div>
          {voteError && (
            <div className="sticky bottom-0 bg-background px-4 pb-4 pt-2">
              {voteError}
            </div>
          )}
        </SheetContent>
      </Sheet>
    </div>
  )
}

// ──────────────────────────────────────────────
// Tag pill with voting
// ──────────────────────────────────────────────

// Mobile browsers don't fire :hover, so a plain <a> pill tap would navigate
// away before the attribution hover card is ever seen. On a coarse primary
// pointer (useCoarsePointer) the pill is a two-tap control instead:
//   tap 1 → open the card (preventDefault the link)
//   tap 2 → navigate (let the link run)
// useCoarsePointer is false on the server snapshot, so the server HTML is the
// fine-pointer rendering.

function TagWithVotes({
  tag,
  entityType,
  entityId,
  isAuthenticated,
  onVote,
  canRemove,
  isAsking,
  onAskingChange,
  onRemoved,
  cardContainer,
}: {
  tag: EntityTag
  entityType: string
  entityId: number
  isAuthenticated?: boolean
  onVote: (tag: EntityTag, isUpvote: boolean) => void
  canRemove: boolean
  /** The remove question is open, in place of the card. */
  isAsking: boolean
  onAskingChange: (isAsking: boolean) => void
  onRemoved: RemoveTagQuestionProps['onRemoved']
  /** The dialog this chip is in, when it is in one. */
  cardContainer?: HTMLElement | null
}) {
  const userVote = tag.user_vote ?? 0
  const score = tag.upvotes - tag.downvotes
  const isCoarsePointer = useCoarsePointer()

  // Controlled open state for the attribution hover card. Radix HoverCard
  // opens on hover and focus out of the box; this state lets us *also* toggle
  // on click/tap so touch users (where :hover doesn't fire) still have a path
  // to the attribution info (PSY-441 mobile fallback).
  const [open, setOpen] = useState(false)

  // Ref to the pill wrapper — used by the HoverCardContent's
  // `onPointerDownOutside` to distinguish "user tapped somewhere truly
  // outside" (should dismiss) from "user tapped the pill itself" (that's
  // the second tap of the two-tap sequence, should not dismiss).
  const triggerRef = useRef<HTMLDivElement | null>(null)

  // PSY-498: tracks whether we're mid-way through a touch two-tap sequence
  // on this pill. Lives in a ref (not state) so it doesn't participate in
  // React's render cycle — touch tap 1 sets it, tap 2 reads-and-clears it
  // synchronously in the same click handler. Explicit dismissals (Escape,
  // click outside the pill + card, focus-outside) clear it via
  // `handleCardDismiss` below.
  const tapOpenedRef = useRef(false)

  const cardRef = useRef<HTMLDivElement | null>(null)
  const removeButtonRef = useRef<HTMLButtonElement | null>(null)
  const ignoreNextFocusRef = useRef(false)

  const handleOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen)
  }

  const handleAskRemove = () => {
    tapOpenedRef.current = false
    onAskingChange(true)
  }

  const handleCancelRemove = () => {
    onAskingChange(false)
    setOpen(true)
    tapOpenedRef.current = isCoarsePointer
    triggerRef.current?.focus()
  }

  const lastChipControl = () =>
    Array.from(
      triggerRef.current?.querySelectorAll<HTMLElement>('a[href], button') ?? []
    ).at(-1)

  // Radix takes everything in a hover card out of the tab order, so Tab is
  // carried by hand: from the chip's last control to the card's Remove tag, and
  // from there on to whatever follows the chip.
  const handleCardKeyDown = (e: React.KeyboardEvent) => {
    if (e.key !== 'Tab' || document.activeElement !== removeButtonRef.current) {
      return
    }
    // Forward is left to the browser, which moves on from the control focused
    // here. Preventing it would leave Tab cycling between the two.
    if (e.shiftKey) e.preventDefault()
    ignoreNextFocusRef.current = !e.shiftKey
    lastChipControl()?.focus()
    if (!e.shiftKey) setOpen(false)
  }

  const handleCardEscape = () => {
    handleCardDismiss()
    if (cardRef.current?.contains(document.activeElement)) {
      ignoreNextFocusRef.current = true
      triggerRef.current?.focus()
    }
  }

  // Explicit dismissal (Escape key, click outside the trigger+content, or
  // focus moved outside) — the two-tap cycle is abandoned and the next tap
  // on the pill must re-open the card, not navigate.
  const handleCardDismiss = () => {
    tapOpenedRef.current = false
  }

  // PSY-498: the Radix DismissableLayer that backs HoverCardContent treats
  // the trigger as "outside" the content, so tapping the trigger while the
  // card is open would normally dismiss it (closing the card before our own
  // click handler runs, breaking the two-tap flow). Intercept the outside-
  // pointerdown: if it originated on OUR trigger, cancel the dismiss by
  // preventDefault-ing the Radix event. Genuine outside taps keep dismissing
  // the card — and also clear the two-tap ref via handleCardDismiss.
  const handlePointerDownOutside = (event: {
    detail: { originalEvent: PointerEvent }
    preventDefault: () => void
  }) => {
    const tapTarget = event.detail.originalEvent.target as Node | null
    if (tapTarget && triggerRef.current?.contains(tapTarget)) {
      event.preventDefault()
      return
    }
    handleCardDismiss()
  }

  // Touch two-tap. The first tap on the chip's link opens the card instead of
  // navigating; the second, flagged as tap-opened in this cycle, goes through.
  //
  // This has to run in the capture phase: next/link navigates from its own
  // click handler, which reads defaultPrevented before the event bubbles here.
  // Radix counts the chip as outside the card. Focus moving within the chip, as
  // a tap on its link does in some browsers, is still the same two-tap cycle.
  const handleFocusOutside = (event: { target: EventTarget | null }) => {
    if (triggerRef.current?.contains(event.target as Node | null)) return
    handleCardDismiss()
  }

  const handleTriggerClickCapture = (e: React.MouseEvent) => {
    if (!isCoarsePointer) return
    const anchor = (e.target as HTMLElement).closest('a')
    if (!anchor?.getAttribute('href')?.startsWith('/tags/')) return
    if (tapOpenedRef.current) {
      tapOpenedRef.current = false
      return
    }
    e.preventDefault()
    tapOpenedRef.current = true
    setOpen(true)
  }

  const handleTriggerClick = (e: React.MouseEvent) => {
    const target = e.target as HTMLElement

    // Touch taps that land on the pill padding (outside the link) also
    // count as "tap 1" of the two-tap cycle: they open the card AND arm
    // the commit flag, so a subsequent link tap navigates without a third
    // interaction. Without this, tapping pill padding first and then the
    // link would require a third tap to commit.
    if (isCoarsePointer && !target.closest('a, button')) {
      tapOpenedRef.current = true
      setOpen(true)
      return
    }

    // Desktop + any click that originated on an inner button (votes) or on
    // a non-pill anchor keeps the pre-PSY-498 behavior: don't toggle the
    // card, let the child handle the click.
    if (target.closest('a, button')) return
    setOpen(v => !v)
  }

  const handleTriggerKeyDown = (e: React.KeyboardEvent) => {
    if (
      e.key === 'Tab' &&
      !e.shiftKey &&
      removeButtonRef.current &&
      e.target === lastChipControl()
    ) {
      e.preventDefault()
      removeButtonRef.current.focus()
      return
    }
    // Enter/Space on the pill wrapper toggles the card — matches the
    // mouse-click affordance and keeps keyboard users on par with pointer
    // users. Radix already opens on focus, so this is an explicit toggle.
    if (e.key === 'Enter' || e.key === ' ') {
      // Only handle keystrokes that land on the wrapper itself; inner
      // focusable elements (the Link, vote buttons) handle their own keys.
      if (e.target !== e.currentTarget) return
      e.preventDefault()
      setOpen(v => !v)
    }
  }

  // Whether the inline (next-to-pill) vote buttons render. On touch devices
  // we move them into the hover card so the pill itself stays a clean tap
  // target and the card becomes the single action surface for the pill.
  const showInlineVotes = isAuthenticated && !isCoarsePointer

  return (
    <HoverCard open={open} onOpenChange={handleOpenChange} openDelay={120} closeDelay={80}>
      {/* Preventing one of these events skips Radix's own open or close. */}
      <HoverCardTrigger
        asChild
        onFocus={e => {
          if (ignoreNextFocusRef.current) e.preventDefault()
          ignoreNextFocusRef.current = false
        }}
        onBlur={e => {
          if (cardRef.current?.contains(e.relatedTarget)) e.preventDefault()
        }}
      >
        <div
          ref={triggerRef}
          role="group"
          tabIndex={0}
          aria-label={`${tag.name} tag details`}
          onClickCapture={handleTriggerClickCapture}
          onClick={handleTriggerClick}
          onKeyDown={handleTriggerKeyDown}
          className={cn(
            'inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs cursor-pointer focus:outline-none focus:ring-2 focus:ring-ring focus:ring-offset-1 focus:ring-offset-background',
            getTagChipClasses(tag)
          )}
        >
          {tag.is_official && (
            <TagOfficialIndicator size="sm" tagName={tag.name} />
          )}
          <Link
            href={`/tags/${tag.slug}`}
            className="font-medium hover:underline"
            title={tag.is_official ? `${tag.name} (Official)` : tag.name}
          >
            {tag.name}
          </Link>

          {(tag.upvotes > 0 || tag.downvotes > 0) && (
            <span className="text-xs opacity-70 tabular-nums">
              {score >= 0 ? `+${score}` : score}
            </span>
          )}

          {showInlineVotes && (
            <span className="inline-flex items-center gap-0.5 ml-0.5">
              <button
                onClick={e => {
                  e.stopPropagation()
                  onVote(tag, true)
                }}
                className={cn(
                  'rounded p-0.5 transition-colors',
                  userVote === 1
                    ? 'text-green-500'
                    : 'text-current opacity-40 hover:opacity-100 hover:text-green-500'
                )}
                title="Upvote"
                aria-label={`Upvote ${tag.name}`}
              >
                <ThumbsUp className="h-3 w-3" />
              </button>
              <button
                onClick={e => {
                  e.stopPropagation()
                  onVote(tag, false)
                }}
                className={cn(
                  'rounded p-0.5 transition-colors',
                  userVote === -1
                    ? 'text-red-500'
                    : 'text-current opacity-40 hover:opacity-100 hover:text-red-500'
                )}
                title="Downvote"
                aria-label={`Downvote ${tag.name}`}
              >
                <ThumbsDown className="h-3 w-3" />
              </button>
            </span>
          )}
        </div>
      </HoverCardTrigger>
      {isAsking ? (
        <RemoveTagQuestion
          tag={tag}
          entityType={entityType}
          entityId={entityId}
          anchorRef={triggerRef}
          largeTargets={isCoarsePointer}
          onCancel={handleCancelRemove}
          onRemoved={onRemoved}
        />
      ) : (
        <HoverCardContent
          ref={cardRef}
          container={cardContainer}
          onKeyDown={handleCardKeyDown}
          align="start"
          side="top"
          className="w-[280px] text-sm"
          data-testid={`tag-attribution-card-${tag.tag_id}`}
          // Reset the two-tap cycle when the user explicitly dismisses:
          // Escape or focus moved outside. Pointer-down-outside
          // has an extra branch to keep the second tap on our own trigger
          // from getting eaten by Radix's dismissable layer (see
          // handlePointerDownOutside).
          onEscapeKeyDown={handleCardEscape}
          onPointerDownOutside={handlePointerDownOutside}
          onFocusOutside={handleFocusOutside}
        >
          <TagAttributionContent
            tag={tag}
            // On coarse-pointer devices we surface vote buttons inside
            // the card (they don't render next-to-pill). Passing the handler +
            // the user's current vote lets the card render a full-sized, tap-
            // friendly Upvote/Downvote pair without the pill itself competing
            // for the tap target.
            showVoteActions={Boolean(isAuthenticated && isCoarsePointer)}
            userVote={userVote}
            onVote={onVote}
            onAskRemove={canRemove ? handleAskRemove : undefined}
            removeButtonRef={removeButtonRef}
            largeTargets={isCoarsePointer}
          />
        </HoverCardContent>
      )}
    </HoverCard>
  )
}

// ──────────────────────────────────────────────
// Attribution hover-card body
// ──────────────────────────────────────────────

// PSY-441 — surfaces who added the tag + vote counts + a direct link to the
// tag detail page. Lives as a separate component so the test suite can assert
// on the rendered content without driving the Radix hover interaction.
//
// PSY-498 — on coarse-pointer devices the pill's inline vote buttons migrate
// into the card (see `showVoteActions`) so the pill stays a clean tap target.
function TagAttributionContent({
  tag,
  showVoteActions = false,
  userVote = 0,
  onVote,
  onAskRemove,
  removeButtonRef,
  largeTargets = false,
}: {
  tag: EntityTag
  showVoteActions?: boolean
  userVote?: number
  onVote?: (tag: EntityTag, isUpvote: boolean) => void
  /** Absent for a viewer who may not remove the tag. */
  onAskRemove?: () => void
  removeButtonRef?: React.Ref<HTMLButtonElement>
  largeTargets?: boolean
}) {
  const removeButton = onAskRemove && (
    <Button
      ref={removeButtonRef}
      variant="outline"
      size="sm"
      className={cn(
        VISIBLE_OUTLINE,
        largeTargets ? 'h-11 w-full' : 'h-7 px-2 text-xs'
      )}
      onClick={onAskRemove}
    >
      Remove tag
    </Button>
  )

  return (
    <div className="space-y-2">
      <div className="flex items-center gap-1.5">
        <Link
          href={`/tags/${tag.slug}`}
          className="font-semibold text-foreground hover:underline"
        >
          #{tag.name}
        </Link>
        {tag.is_official && (
          <TagOfficialIndicator size="sm" tagName={tag.name} />
        )}
      </div>

      {/* Attribution line (PSY-479). Always render so users understand
          provenance — even seed/system-applied tags get a visible footnote.
          - Real user with username  → "Added by @user · 5m ago"
          - User with null username  → "Source: system seed"
          - Closed or deleted account (null user id) → "Added by [deleted]"
          The data-testid lets the EntityTagList test suite assert presence
          without coupling to copy. */}
      <p
        className="text-xs text-muted-foreground"
        data-testid="tag-pill-attribution"
      >
        {tag.added_by_username ? (
          <>
            Added by{' '}
            <Link
              href={`/users/${tag.added_by_username}`}
              className="text-foreground hover:underline"
            >
              @{tag.added_by_username}
            </Link>
            {tag.added_at && (
              <>
                {' · '}
                <span>{formatRelativeTime(tag.added_at)}</span>
              </>
            )}
          </>
        ) : tag.added_by_user_id === null ? (
          <>
            Added by [deleted]
            {tag.added_at && (
              <>
                {' · '}
                <span>{formatRelativeTime(tag.added_at)}</span>
              </>
            )}
          </>
        ) : (
          <>Source: system seed</>
        )}
      </p>

      <p className="text-xs text-muted-foreground">
        <span className="font-medium text-foreground tabular-nums">{tag.upvotes}</span>{' '}
        {tag.upvotes === 1 ? 'upvote' : 'upvotes'}
        {' · '}
        <span className="font-medium text-foreground tabular-nums">{tag.downvotes}</span>{' '}
        {tag.downvotes === 1 ? 'downvote' : 'downvotes'}
      </p>

      {showVoteActions && onVote && (
        // PSY-498: touch-only vote controls. On coarse-pointer devices the
        // inline next-to-pill vote buttons disappear, so the card is the only
        // vote affordance. Buttons are full-width tap targets (44px tall via
        // padding) to comply with WCAG touch-target guidance, and labelled
        // with the tag name so screen readers can disambiguate between pills.
        <div
          className="flex items-stretch gap-2 pt-1"
          data-testid={`tag-pill-card-vote-actions-${tag.tag_id}`}
        >
          <button
            onClick={() => onVote(tag, true)}
            className={cn(
              'flex-1 inline-flex items-center justify-center gap-1.5 rounded-md border px-3 py-2 text-xs font-medium transition-colors',
              userVote === 1
                ? 'border-green-500/40 bg-green-500/10 text-green-600'
                : 'border-input text-muted-foreground hover:text-green-600 hover:border-green-500/40'
            )}
            aria-label={`Upvote ${tag.name}`}
            aria-pressed={userVote === 1}
          >
            <ThumbsUp className="h-3.5 w-3.5" />
            Upvote
          </button>
          <button
            onClick={() => onVote(tag, false)}
            className={cn(
              'flex-1 inline-flex items-center justify-center gap-1.5 rounded-md border px-3 py-2 text-xs font-medium transition-colors',
              userVote === -1
                ? 'border-red-500/40 bg-red-500/10 text-red-600'
                : 'border-input text-muted-foreground hover:text-red-600 hover:border-red-500/40'
            )}
            aria-label={`Downvote ${tag.name}`}
            aria-pressed={userVote === -1}
          >
            <ThumbsDown className="h-3.5 w-3.5" />
            Downvote
          </button>
        </div>
      )}

      {largeTargets && removeButton}

      <div className="flex items-center justify-between gap-2">
        <Link
          href={`/tags/${tag.slug}`}
          className="inline-block text-xs text-link hover:underline"
        >
          View tag details
        </Link>
        {!largeTargets && removeButton}
      </div>
    </div>
  )
}

// ──────────────────────────────────────────────
// Add Tag Form
// ──────────────────────────────────────────────

function AddTagForm({
  entityType,
  entityId,
  existingTagIds,
  onSuccess,
}: {
  entityType: string
  entityId: number
  existingTagIds: number[]
  onSuccess: () => void
}) {
  const addMutation = useAddTagToEntity()
  const { user } = useAuthContext()
  // Only `new_user` tier is blocked from creating new tags server-side
  // (CodeTagCreationForbidden in backend/internal/errors/tag.go). Mirror the
  // same gate client-side so users see a tooltip instead of a dead-end 403.
  // Admins bypass the tier check (PSY-584) — matches the backend short-circuit
  // in createTagInline (`user.UserTier == "new_user" && !user.IsAdmin`).
  const canCreateTags = user?.is_admin || user?.user_tier !== 'new_user'
  const [searchQuery, setSearchQuery] = useState('')
  const [debouncedQuery, setDebouncedQuery] = useState('')
  const [filterCategory, setFilterCategory] = useState<string>('')
  const [createCategory, setCreateCategory] = useState<string>('genre')
  // An id, not a position: a refetch can reorder the results under it.
  const [highlightedId, setHighlightedId] = useState<number | null>(null)
  const inputRef = useRef<HTMLInputElement | null>(null)
  // The text Enter was pressed on before its results arrived. Any later choice
  // or edit withdraws it, and so does a failed search: one that succeeds later
  // must not add a tag unprompted.
  const earlyEnterRef = useRef<string | null>(null)
  const listboxId = useId()
  const createCategoryId = useId()
  const {
    data: searchResults,
    isError: searchErrored,
    refetch: retrySearch,
  } = useSearchTags(
    debouncedQuery,
    10,
    filterCategory || undefined
  )

  // Debounce search input
  useEffect(() => {
    const timer = setTimeout(() => {
      setDebouncedQuery(searchQuery.trim())
    }, 300)
    return () => clearTimeout(timer)
  }, [searchQuery])

  const resetPick = () => {
    setHighlightedId(null)
    earlyEnterRef.current = null
  }

  // Select a filter category and mirror it into the create category, so a
  // newly-created tag defaults to the category the user is filtering by.
  // React 19.2: this interaction-triggered sync lives in the event handler
  // (highest-applicable tier) instead of a cascading effect that mirrored
  // filterCategory → createCategory. Clearing the filter (cat === '') leaves
  // createCategory untouched, matching the prior effect's `if (filterCategory)`
  // guard.
  //
  // The mirror is only sound while both controls read one vocabulary: a chip
  // with no matching option sets a create category the select cannot show and
  // submits it anyway. Both read DESCRIPTIVE_TAG_CATEGORIES.
  const handleSelectFilterCategory = (cat: string) => {
    setFilterCategory(cat)
    resetPick()
    if (cat) {
      setCreateCategory(cat)
    }
  }

  const handleSelectTag = (tag: TagListItem) => {
    addMutation.mutate(
      { entityType, entityId, tag_id: tag.id },
      {
        onSuccess: () => {
          setSearchQuery('')
          setDebouncedQuery('')
          onSuccess()
        },
      }
    )
  }

  const handleCreateTag = () => {
    const name = searchQuery.trim()
    if (!name) return
    addMutation.mutate(
      { entityType, entityId, tag_name: name, category: createCategory },
      {
        onSuccess: () => {
          setSearchQuery('')
          setDebouncedQuery('')
          onSuccess()
        },
      }
    )
  }

  const typedName = searchQuery.trim()
  const isSearching = debouncedQuery.length >= 2
  const allResults = searchResults?.tags ?? []
  const filteredResults = allResults.filter(
    tag => !existingTagIds.includes(tag.id)
  )
  const searchFailed = searchErrored && !searchResults

  const exactMatch = findExactTag(typedName, allResults)
  const appliedMatches = allResults.filter(tag =>
    existingTagIds.includes(tag.id)
  )
  // Said when the typed tag is already applied, or when applied tags are all
  // the search found.
  const alreadyAppliedMatch =
    appliedMatches.find(tag => tag.id === exactMatch?.id) ??
    (filteredResults.length === 0 ? appliedMatches[0] : undefined)

  // Results lag the typing, so an exact match is only known to be absent once
  // they answer the text in the field.
  const resultsAnswerTyped = debouncedQuery === typedName

  const highlightedIndex = filteredResults.findIndex(
    tag => tag.id === highlightedId
  )
  const highlightedTag = filteredResults[highlightedIndex]
  const optionId = (tag: TagListItem) => `${listboxId}-${tag.id}`

  const moveHighlight = (step: 1 | -1) => {
    const count = filteredResults.length
    const from = highlightedIndex === -1 && step === -1 ? 0 : highlightedIndex
    const next = filteredResults[(from + step + count) % count]
    earlyEnterRef.current = null
    setHighlightedId(next.id)
    document
      .getElementById(optionId(next))
      ?.scrollIntoView({ block: 'nearest' })
  }

  const handleKeyDown = (e: React.KeyboardEvent) => {
    // These keys belong to the input method while it is composing. Safari ends
    // the composition before the Enter that accepted it, and marks that Enter
    // only with key code 229.
    if (e.nativeEvent.isComposing || e.keyCode === 229) return

    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      if (!isSearching || filteredResults.length === 0) return
      e.preventDefault()
      moveHighlight(e.key === 'ArrowDown' ? 1 : -1)
      return
    }

    if (e.key !== 'Enter') return
    e.preventDefault()
    if (addMutation.isPending) return

    const picked = highlightedTag ?? exactMatch
    if (picked) {
      if (!existingTagIds.includes(picked.id)) handleSelectTag(picked)
    } else if (!resultsAnswerTyped || (!searchResults && !searchFailed)) {
      earlyEnterRef.current = typedName
      setDebouncedQuery(typedName)
    }
  }

  useEffect(() => {
    if (searchFailed) earlyEnterRef.current = null
    if (!searchResults || !resultsAnswerTyped) return
    const wasEntered = earlyEnterRef.current === typedName
    earlyEnterRef.current = null
    if (wasEntered && exactMatch && !existingTagIds.includes(exactMatch.id)) {
      handleSelectTag(exactMatch)
    }
  })

  return (
    <div className="space-y-4">
      <div className="relative">
        <Search className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
        <Input
          ref={inputRef}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded={isSearching && filteredResults.length > 0}
          aria-controls={listboxId}
          aria-activedescendant={
            isSearching && highlightedTag ? optionId(highlightedTag) : undefined
          }
          autoComplete="off"
          value={searchQuery}
          onChange={e => {
            setSearchQuery(e.target.value)
            resetPick()
          }}
          onKeyDown={handleKeyDown}
          placeholder="Search tags or type a new one..."
          className="pl-9"
          autoFocus
        />
        {searchQuery && (
          <button
            onClick={() => {
              setSearchQuery('')
              setDebouncedQuery('')
              resetPick()
            }}
            className="absolute right-3 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
            aria-label="Clear search"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        )}
      </div>

      <div
        className="flex items-center gap-1.5"
        data-testid="add-tag-category-filter"
      >
        <span className="text-xs text-muted-foreground">Category:</span>
        <button
          onClick={() => handleSelectFilterCategory('')}
          className={cn(
            'rounded-full px-2 py-0.5 text-xs font-medium border transition-colors',
            filterCategory === ''
              ? 'bg-foreground/10 text-foreground border-foreground/20'
              : 'text-muted-foreground border-transparent hover:text-foreground hover:bg-muted'
          )}
        >
          All
        </button>
        {DESCRIPTIVE_TAG_CATEGORIES.map(cat => (
          <button
            key={cat}
            onClick={() => handleSelectFilterCategory(filterCategory === cat ? '' : cat)}
            className={cn(
              'rounded-full px-2 py-0.5 text-xs font-medium border transition-colors',
              filterCategory === cat
                ? getCategoryChipClasses(cat)
                : 'text-muted-foreground border-transparent hover:text-foreground hover:bg-muted'
            )}
          >
            {getCategoryLabel(cat)}
          </button>
        ))}
      </div>

      {addMutation.error && (
        <p className="text-sm text-destructive">
          {addMutation.error instanceof Error
            ? addMutation.error.message
            : 'Failed to add tag'}
          {addMutation.error instanceof Error &&
            /Contributor tier/i.test(addMutation.error.message) && (
              <>
                {' '}
                <Link
                  href={TIERS_HELP_PATH}
                  className="underline hover:no-underline"
                >
                  Learn more
                </Link>
              </>
            )}
        </p>
      )}

      {isSearching && !searchResults && !searchFailed && (
        <div className="flex justify-center py-4">
          <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
        </div>
      )}

      {isSearching && searchFailed && (
        <p role="alert" className="text-sm text-destructive">
          Could not search tags.{' '}
          <button
            type="button"
            onClick={() => {
              inputRef.current?.focus()
              void retrySearch()
            }}
            className="underline hover:no-underline"
          >
            Try again.
          </button>
        </p>
      )}

      {isSearching && searchResults && (
        <div className="space-y-1">
          {filteredResults.length > 0 && (
            <div
              id={listboxId}
              role="listbox"
              aria-label="Tags"
              className="max-h-48 space-y-1 overflow-y-auto"
            >
              {filteredResults.map(tag => (
                <button
                  key={tag.id}
                  id={optionId(tag)}
                  type="button"
                  role="option"
                  aria-selected={tag.id === highlightedId}
                  // The field keeps focus; the arrow keys move the highlight.
                  tabIndex={-1}
                  onClick={() => handleSelectTag(tag)}
                  disabled={addMutation.isPending}
                  // The ring tells it from a row that only has the pointer over
                  // it, which Enter does not add.
                  className="flex items-start gap-2 w-full rounded-md px-3 py-2 text-sm hover:bg-muted aria-selected:bg-muted aria-selected:ring-1 aria-selected:ring-inset aria-selected:ring-ring transition-colors text-left"
                >
                  <span
                    className={cn(
                      'inline-flex items-center rounded-full border px-2 py-0.5 text-xs font-medium shrink-0 mt-0.5',
                      getCategoryChipClasses(tag.category)
                    )}
                  >
                    {getCategoryLabel(tag.category)}
                  </span>
                  <div className="min-w-0 flex-1">
                    <span className="font-medium">{tag.name}</span>
                    {tag.matched_via_alias && (
                      <span
                        className="block text-xs text-muted-foreground truncate"
                        data-testid="tag-autocomplete-matched-alias"
                      >
                        matched &ldquo;{tag.matched_via_alias}&rdquo;
                      </span>
                    )}
                  </div>
                  <span className="ml-auto shrink-0 text-xs text-muted-foreground mt-0.5">
                    {tag.usage_count} {tag.usage_count === 1 ? 'use' : 'uses'}
                  </span>
                </button>
              ))}
            </div>
          )}

          {alreadyAppliedMatch && (
            <div
              className="px-3 py-2"
              data-testid="tag-autocomplete-already-applied"
            >
              <p className="text-sm text-muted-foreground">
                &ldquo;{alreadyAppliedMatch.name}&rdquo; is already applied to
                this {entityType}.
              </p>
              {alreadyAppliedMatch.matched_via_alias && (
                <p
                  className="text-xs text-muted-foreground mt-1"
                  data-testid="tag-autocomplete-matched-alias"
                >
                  matched &ldquo;{alreadyAppliedMatch.matched_via_alias}&rdquo;
                </p>
              )}
            </div>
          )}

          {allResults.length === 0 && (
            <p className="px-3 pt-2 text-sm text-muted-foreground">
              No matching tags found.
            </p>
          )}

          {!exactMatch && canCreateTags && (
            <div className="px-3 py-2">
              <div className="flex items-center gap-2 mb-2">
                <label
                  htmlFor={createCategoryId}
                  className="text-xs text-muted-foreground"
                >
                  Category:
                </label>
                <select
                  id={createCategoryId}
                  value={createCategory}
                  onChange={e => setCreateCategory(e.target.value)}
                  className="text-xs rounded border border-input bg-background px-2 py-1"
                >
                  {DESCRIPTIVE_TAG_CATEGORIES.map(cat => (
                    <option key={cat} value={cat}>
                      {getCategoryLabel(cat)}
                    </option>
                  ))}
                </select>
              </div>
              <Button
                size="sm"
                variant="outline"
                onClick={handleCreateTag}
                disabled={addMutation.isPending || !resultsAnswerTyped}
              >
                {addMutation.isPending ? (
                  <Loader2 className="h-3.5 w-3.5 mr-1.5 animate-spin" />
                ) : (
                  <Plus className="h-3.5 w-3.5 mr-1.5" />
                )}
                Create &quot;{typedName}&quot;
              </Button>
            </div>
          )}

          {/* Prose rather than a disabled Create button, whose reason a touch
              user could not read. */}
          {allResults.length === 0 && !canCreateTags && (
            <p
              className="px-3 pb-2 text-sm text-muted-foreground"
              data-testid="tag-create-tier-gate"
            >
              New tags require Contributor tier.{' '}
              <Link
                href={TIERS_HELP_PATH}
                className="underline hover:no-underline"
              >
                Learn how to become a contributor
              </Link>
            </p>
          )}
        </div>
      )}

      {debouncedQuery.length < 2 && searchQuery.length > 0 && (
        <p className="text-sm text-muted-foreground px-1">
          Type at least 2 characters to search...
        </p>
      )}
    </div>
  )
}
