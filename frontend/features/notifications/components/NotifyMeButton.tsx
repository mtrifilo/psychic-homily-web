'use client'

import { useRef, useState } from 'react'
import { AlertCircle, Bell, BellRing, Loader2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { BracketLink } from '@/components/shared/BracketLink'
import { GatedActionNote } from '@/components/shared/GatedActionNote'
import { useAuthContext } from '@/lib/context/AuthContext'
import { useAuthGatedAction } from '@/lib/hooks/common/useAuthGatedAction'
import {
  useNotificationFilterCheck,
  useQuickCreateFilter,
  useDeleteFilter,
} from '../hooks'
import type { NotifyEntityType } from '../types'
import { cn } from '@/lib/utils'

interface NotifyMeButtonProps {
  entityType: NotifyEntityType
  entityId: number
  entityName: string
  /** Compact mode for tighter layouts */
  compact?: boolean
  /**
   * Rendering style. `button` (default) is the shadcn Button. `bracket`
   * renders a `<BracketLink>` for dense entity-page header linkboxes
   * (PSY-641) — `[Notify me]` toggling to `[Notifications on]`.
   */
  variant?: 'button' | 'bracket'
  /**
   * The bracket variant's words while no alert is set, for a page that names
   * what the alert does.
   */
  bracketLabel?: string
  /** The bracket variant's words once the alert is set; pairs with `bracketLabel`. */
  bracketActiveLabel?: string
  /**
   * What the control's words call the thing it turns on, for the note that
   * reports a refusal; pairs with `bracketActiveLabel`.
   */
  noun?: string
}

const entityLabels: Record<NotifyEntityType, string> = {
  artist: 'Notify me about',
  venue: 'Notify me about shows at',
  label: 'Notify me about',
  tag: 'Notify me about',
}

export function NotifyMeButton({
  entityType,
  entityId,
  entityName,
  compact = false,
  variant = 'button',
  bracketLabel = 'Notify me',
  bracketActiveLabel = 'Notifications on',
  noun = 'notifications',
}: NotifyMeButtonProps) {
  const { isAuthenticated, authStatus } = useAuthContext()
  const [isHovering, setIsHovering] = useState(false)

  // No fetch-side guard is needed here: `useNotificationFilters` enables on
  // `isAuthenticated`, which is true only for a SETTLED authenticated viewer,
  // so neither an anonymous viewer nor the unsettled window issues a request.
  const {
    data: matchingFilter,
    hasFilter,
    isLoading: checkLoading,
    isSuccess: filtersKnown,
  } = useNotificationFilterCheck(entityType, entityId)

  const quickCreate = useQuickCreateFilter()
  const deleteFilter = useDeleteFilter()

  const isMutating = quickCreate.isPending || deleteFilter.isPending
  const isUnsettled = authStatus === 'pending'

  // Both renders below route through this one handler, so the sign-in
  // affordance and the toggle cannot drift into two destinations.
  const controlRef = useRef<HTMLButtonElement>(null)
  const { onClick: handleClick, note } = useAuthGatedAction(
    'notify',
    () => {
      if (isMutating) return

      if (hasFilter && matchingFilter) {
        deleteFilter.mutate(matchingFilter.id)
      } else {
        quickCreate.mutate({ entityType, entityId })
      }
    },
    {
      target: { entityType, entityId },
      isReady: isAuthenticated && filtersKnown && !isMutating,
      isDone: hasFilter,
      // Reset on a refusal: the note reports it, so the inline error must not.
      run: () =>
        quickCreate.mutateAsync({ entityType, entityId }).catch(error => {
          quickCreate.reset()
          throw error
        }),
      anchorRef: controlRef,
    }
  )
  // `position: fixed`, so it takes no room in the row it renders in.
  const notifyNote = (
    <GatedActionNote
      note={note}
      anchorRef={controlRef}
      done={`${bracketActiveLabel} for ${entityName}.`}
      failed={`Couldn't turn on ${noun} for ${entityName}.`}
    />
  )

  // Bracket variant — dense header linkbox. handleClick already handles the
  // unauthenticated → /auth redirect, so a single BracketLink covers all states.
  if (variant === 'bracket') {
    // `disabled` also sets pointer-events-none, which is what keeps the
    // pre-hydration click BracketLink replays from landing on a viewer whose
    // identity is not settled.
    if (isUnsettled || (isAuthenticated && checkLoading)) {
      return <BracketLink label={bracketLabel} disabled />
    }
    return (
      <>
        <BracketLink
          ref={controlRef}
          label={hasFilter ? bracketActiveLabel : bracketLabel}
          active={hasFilter}
          onClick={handleClick}
          disabled={isMutating}
        />
        {notifyNote}
      </>
    )
  }

  // The sign-in affordance, shared by the settled-anonymous viewer it is FOR
  // and by the unsettled one, who gets the same shape inert. One branch rather
  // than two so the two states cannot drift into different buttons. The
  // handler already bails on 'pending'; withholding it as well is what makes
  // the inert arm carry no onClick at all, matching `disabled`.
  if (isUnsettled || !isAuthenticated) {
    const goToAuth = isUnsettled ? undefined : handleClick
    if (compact) {
      return (
        <Button
          variant="ghost"
          size="sm"
          onClick={goToAuth}
          disabled={isUnsettled}
          className="h-7 px-2 gap-1 text-xs"
          title={isUnsettled ? undefined : 'Sign in to get notifications'}
        >
          <Bell className="h-3.5 w-3.5" />
        </Button>
      )
    }
    return (
      <Button
        variant="outline"
        size="sm"
        onClick={goToAuth}
        disabled={isUnsettled}
        className="gap-1.5"
      >
        <Bell className="h-4 w-4" />
        <span>Notify me</span>
      </Button>
    )
  }

  if (checkLoading) {
    if (compact) {
      return (
        <Button variant="ghost" size="sm" disabled className="h-7 px-2 gap-1">
          <Loader2 className="h-3.5 w-3.5 animate-spin" />
        </Button>
      )
    }
    return (
      <Button variant="outline" size="sm" disabled className="gap-1.5">
        <Loader2 className="h-4 w-4 animate-spin" />
        <span>Notify me</span>
      </Button>
    )
  }

  const showRemove = hasFilter && isHovering
  const mutationError = quickCreate.isError || deleteFilter.isError
  const errorMessage =
    quickCreate.error?.message ||
    deleteFilter.error?.message ||
    'Failed to update notification. Please try again.'

  if (compact) {
    return (
      <div className="inline-flex flex-col items-start gap-1">
        <Button
          ref={controlRef}
          variant={hasFilter ? 'secondary' : 'ghost'}
          size="sm"
          onClick={handleClick}
          onMouseEnter={() => setIsHovering(true)}
          onMouseLeave={() => setIsHovering(false)}
          disabled={isMutating}
          className={cn(
            'h-7 px-2 gap-1 text-xs',
            showRemove && 'text-destructive hover:text-destructive'
          )}
          title={
            hasFilter
              ? `Notifications on for ${entityName}`
              : `${entityLabels[entityType]} ${entityName}`
          }
          aria-label={hasFilter ? 'Remove notification' : 'Notify me'}
        >
          {isMutating ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : hasFilter ? (
            <BellRing className="h-3.5 w-3.5" />
          ) : (
            <Bell className="h-3.5 w-3.5" />
          )}
        </Button>
        {mutationError && (
          <span className="text-xs text-destructive flex items-center gap-1" role="alert">
            <AlertCircle className="h-3 w-3 shrink-0" />
            {errorMessage}
          </span>
        )}
        {notifyNote}
      </div>
    )
  }

  return (
    <div className="inline-flex flex-col items-start gap-1">
      <Button
        ref={controlRef}
        variant={hasFilter ? (showRemove ? 'destructive' : 'secondary') : 'outline'}
        size="sm"
        onClick={handleClick}
        onMouseEnter={() => setIsHovering(true)}
        onMouseLeave={() => setIsHovering(false)}
        disabled={isMutating}
        className="gap-1.5"
      >
        {isMutating ? (
          <Loader2 className="h-4 w-4 animate-spin" />
        ) : hasFilter ? (
          <BellRing className="h-4 w-4" />
        ) : (
          <Bell className="h-4 w-4" />
        )}
        <span>
          {showRemove
            ? 'Remove notification'
            : hasFilter
              ? 'Notifications on'
              : 'Notify me'}
        </span>
      </Button>
      {mutationError && (
        <span className="text-xs text-destructive flex items-center gap-1" role="alert">
          <AlertCircle className="h-3 w-3 shrink-0" />
          {errorMessage}
        </span>
      )}
      {notifyNote}
    </div>
  )
}
