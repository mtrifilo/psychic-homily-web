'use client'

import { useId, useRef, type RefObject } from 'react'
import { AlertCircle } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover'
import { cn } from '@/lib/utils'
import { useRemoveTagFromEntity } from '../hooks'
import type { EntityTag } from '../types'

/** `--input`, the outline button's own dark border, all but matches the popover fill. */
export const VISIBLE_OUTLINE = 'dark:border-separator'

export interface RemoveTagQuestionProps {
  tag: EntityTag
  entityType: string
  entityId: number
  /** The chip the question hangs from. */
  anchorRef: RefObject<HTMLElement | null>
  /** 44px targets, for a finger. */
  largeTargets: boolean
  onCancel: () => void
  /**
   * The tag is off the entity, and the chip this hangs from is about to unmount.
   * `mayMoveFocus` is false when the viewer has moved on to something else on
   * the page while the request ran.
   */
  onRemoved: (mayMoveFocus: boolean) => void
}

/**
 * The question asked before a tag is removed. A Popover rather than the hover
 * card, which closes when the pointer or focus leaves it. Mount it only while
 * the question is open: unmounting is what closes it and clears a failure.
 *
 * A press outside does not dismiss it. Cancel, Escape and Remove tag do.
 */
export function RemoveTagQuestion({
  tag,
  entityType,
  entityId,
  anchorRef,
  largeTargets,
  onCancel,
  onRemoved,
}: RemoveTagQuestionProps) {
  const removeMutation = useRemoveTagFromEntity()
  const contentRef = useRef<HTMLDivElement | null>(null)
  const cancelRef = useRef<HTMLButtonElement | null>(null)
  const questionId = useId()
  const votesId = useId()
  const voteCount = tag.upvotes + tag.downvotes
  const isPending = removeMutation.isPending

  const handleRemove = async () => {
    if (isPending) return
    try {
      // Awaited rather than passed as a mutate callback: the cache write that
      // removes the chip can unmount this component before a callback would run.
      await removeMutation.mutateAsync({
        entityType,
        entityId,
        tagId: tag.tag_id,
      })
    } catch {
      return
    }
    const focused = document.activeElement
    onRemoved(
      !focused ||
        focused === document.body ||
        Boolean(contentRef.current?.contains(focused))
    )
  }

  const handleCancel = () => {
    if (!isPending) onCancel()
  }

  const buttonClasses = cn(
    'aria-disabled:opacity-50',
    largeTargets ? 'h-11 flex-1' : 'h-7 px-2 text-xs'
  )

  return (
    <Popover open>
      {/* Radix types this ref as never null. It is set here: the question opens
          from a press on the mounted chip. */}
      <PopoverAnchor virtualRef={anchorRef as RefObject<HTMLElement>} />
      <PopoverContent
        ref={contentRef}
        side="top"
        align="start"
        className="w-[280px] space-y-2 p-4 text-sm"
        data-testid={`tag-remove-question-${tag.tag_id}`}
        aria-labelledby={questionId}
        aria-describedby={voteCount > 0 ? votesId : undefined}
        onOpenAutoFocus={event => {
          // Cancel, not Remove tag: a held Enter on the button that asked would
          // otherwise repeat into the one that deletes.
          event.preventDefault()
          cancelRef.current?.focus()
        }}
        // The callers of onCancel and onRemoved place focus themselves.
        onCloseAutoFocus={event => event.preventDefault()}
        onInteractOutside={event => event.preventDefault()}
        onEscapeKeyDown={event => {
          event.preventDefault()
          handleCancel()
        }}
      >
        <p id={questionId} className="font-semibold break-words">
          Remove {tag.name} from this {entityType}?
        </p>
        {voteCount > 0 && (
          <p id={votesId} className="text-xs text-muted-foreground">
            {voteCount === 1
              ? 'Its 1 vote will be deleted too.'
              : `Its ${voteCount} votes will be deleted too.`}
          </p>
        )}
        {removeMutation.isError && (
          <p
            role="alert"
            className="flex items-start gap-1.5 text-xs text-destructive"
          >
            <AlertCircle className="mt-0.5 h-3 w-3 shrink-0" aria-hidden="true" />
            <span className="min-w-0 break-words">
              Could not remove {tag.name}. It is still on this {entityType}.
            </span>
          </p>
        )}
        <div className={cn('flex items-center', largeTargets ? 'gap-2 pt-1' : 'gap-1')}>
          {/* aria-disabled, not disabled: a disabled button drops focus, and a
              failure has to leave it here for the retry. */}
          <Button
            variant="destructive"
            size="sm"
            className={buttonClasses}
            aria-disabled={isPending}
            onClick={handleRemove}
          >
            Remove tag
          </Button>
          <Button
            ref={cancelRef}
            variant={largeTargets ? 'outline' : 'ghost'}
            size="sm"
            className={cn(buttonClasses, largeTargets && VISIBLE_OUTLINE)}
            aria-disabled={isPending}
            onClick={handleCancel}
          >
            Cancel
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  )
}
