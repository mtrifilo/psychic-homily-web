'use client'

import { Loader2, Pencil, X, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import type { ShowResponse } from '../types'

interface ShowActionsProps {
  show: ShowResponse
  /** Whether the current viewer is an admin. */
  isAdmin: boolean
  /** Whether the current viewer can delete the show (admin OR owner). */
  canDelete: boolean
  /** Whether the current viewer can manage status flags (admin OR owner). */
  canManageStatus: boolean
  /** Whether the inline edit form is currently open. */
  isEditing: boolean
  /** Toggle the inline edit form. */
  onToggleEdit: () => void
  /** Open the delete confirmation dialog. */
  onOpenDelete: () => void
  /** Toggle the sold-out status. */
  onToggleSoldOut: () => void
  /** Toggle the cancelled status. */
  onToggleCancelled: () => void
  /**
   * Show or hide the ticket link. Absent when there is nothing to decide: the
   * viewer is not an admin, or the approval would not change whether the page
   * links the ticket.
   */
  onToggleTicketLink?: () => void
  /** Pending state of the ticket-link mutation. */
  isTicketLinkPending: boolean
  /** Why the last ticket-link change was refused, or null. */
  ticketLinkError: string | null
  /** Pending state of the sold-out mutation. */
  isSoldOutPending: boolean
  /** Pending state of the cancelled mutation. */
  isCancelledPending: boolean
}

/**
 * ShowDetail-specific ADMIN/OWNER action cluster: edit, delete, and the
 * toggles (sold out, cancelled, and for an admin the ticket link). Moderation chrome only:
 * the public verbs are the header's THIS SHOW row (ShowActionRows) and the
 * provenance line's [Report issue].
 *
 * Returned as sibling groups (edit/delete, the toggles, then the ticket link's
 * address when there is one to decide on) so the CALLER lays them out. The
 * show header's ADMIN row sets the buttons on one wrapping line after its
 * label; at a narrow width the toggles wrap under edit/delete as a group.
 */
export function ShowActions({
  show,
  isAdmin,
  canDelete,
  canManageStatus,
  isEditing,
  onToggleEdit,
  onOpenDelete,
  onToggleSoldOut,
  onToggleCancelled,
  onToggleTicketLink,
  isTicketLinkPending,
  ticketLinkError,
  isSoldOutPending,
  isCancelledPending,
}: ShowActionsProps) {
  // ShowDetail's canModerateShow gate decides whether this cluster mounts
  // at all; the per-control props below select WHICH controls render inside
  // it. Two of them (canDelete, canManageStatus) currently equal the mount
  // gate, so their guards are belt-and-braces for the day they diverge. The
  // Edit button's isAdmin gate is DELIBERATELY narrower than the drawer's
  // admin-or-owner rule: this button is moderation chrome, and a non-admin
  // owner reaches the same drawer through the provenance line's [Edit]
  // (user decision on the Wave 1C byline).
  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        {isAdmin && (
          <Button
            variant={isEditing ? 'secondary' : 'outline'}
            size="sm"
            onClick={onToggleEdit}
          >
            {isEditing ? (
              <>
                <X className="h-4 w-4 mr-2" />
                Cancel
              </>
            ) : (
              <>
                <Pencil className="h-4 w-4 mr-2" />
                Edit
              </>
            )}
          </Button>
        )}

        {canDelete && (
          <Button
            variant="outline"
            size="sm"
            onClick={onOpenDelete}
            className="text-destructive hover:text-destructive hover:bg-destructive/10"
          >
            <Trash2 className="h-4 w-4 mr-2" />
            Delete
          </Button>
        )}
      </div>

      {/* Status Flag Buttons (Admin or Submitter) */}
      {canManageStatus && (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant={show.is_sold_out ? 'secondary' : 'outline'}
            size="sm"
            onClick={onToggleSoldOut}
            disabled={isSoldOutPending}
            className={
              show.is_sold_out
                ? 'bg-orange-100 text-orange-800 hover:bg-orange-200 dark:bg-orange-900/30 dark:text-orange-400 dark:hover:bg-orange-900/50'
                : ''
            }
          >
            {isSoldOutPending ? (
              <Loader2 className="h-4 w-4 mr-2 animate-spin" />
            ) : null}
            {show.is_sold_out ? 'Unmark Sold Out' : 'Mark Sold Out'}
          </Button>
          <Button
            variant={show.is_cancelled ? 'secondary' : 'outline'}
            size="sm"
            onClick={onToggleCancelled}
            disabled={isCancelledPending}
            className={
              show.is_cancelled
                ? 'bg-destructive/10 text-destructive hover:bg-destructive/20'
                : ''
            }
          >
            {isCancelledPending ? (
              <Loader2 className="h-4 w-4 mr-2 animate-spin" />
            ) : null}
            {show.is_cancelled ? 'Unmark Cancelled' : 'Mark Cancelled'}
          </Button>
          {onToggleTicketLink && (
            <Button
              variant={show.show_ticket_link ? 'secondary' : 'outline'}
              size="sm"
              onClick={onToggleTicketLink}
              disabled={isTicketLinkPending}
            >
              {isTicketLinkPending ? (
                <Loader2 className="h-4 w-4 mr-2 animate-spin" />
              ) : null}
              {show.show_ticket_link ? 'Hide Ticket Link' : 'Show Ticket Link'}
            </Button>
          )}
        </div>
      )}

      {/* The approval covers this exact address, and the page itself prints only
          the vendor's name, so the address is spelled out where it is approved. */}
      {(onToggleTicketLink || ticketLinkError) && (
        <div className="w-full text-xs text-muted-foreground">
          {onToggleTicketLink && (
            <p className="break-all">Ticket link: {show.ticket_url}</p>
          )}
          {ticketLinkError && (
            <p role="alert" className="mt-1 text-destructive">
              {ticketLinkError}
            </p>
          )}
        </div>
      )}
    </>
  )
}
