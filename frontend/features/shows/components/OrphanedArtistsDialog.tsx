'use client'

import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Loader2, Trash2, UserX } from 'lucide-react'
import { apiRequest, API_ENDPOINTS } from '@/lib/api'
import { createInvalidateQueries } from '@/lib/queryClient'
import type { OrphanedArtist } from '../types'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { getErrorStatus } from '@/lib/errors'

const GENERIC_DELETE_FAILURE =
  'Failed to delete some artists. They may have been associated with other shows.'

/**
 * Explain a failed delete.
 *
 * The generic line is a guess, and for one refusal it is the WRONG guess: the
 * API refuses a non-admin delete of an artist other people have engaged with,
 * and answers 403 with a message naming that reason and the remedy (ask an
 * admin). Overwriting it with "may have been associated with other shows" sends
 * the reader to look at a bill that has nothing to do with it. Only 403 is
 * passed through, because it is the one status whose body is written for this
 * reader rather than for an operator.
 */
function deleteFailureMessage(err: unknown): string {
  const status = getErrorStatus(err)
  const message = err instanceof Error ? err.message.trim() : ''
  return status === 403 && message ? message : GENERIC_DELETE_FAILURE
}

interface OrphanedArtistsDialogProps {
  open: boolean
  artists: OrphanedArtist[]
  /** The question is settled: the artists are deleted, or stay as they are. */
  onClose: () => void
}

export function OrphanedArtistsDialog({
  open,
  artists,
  onClose,
}: OrphanedArtistsDialogProps) {
  const queryClient = useQueryClient()
  const [isDeleting, setIsDeleting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // Which of these artists this dialog has already deleted. Needed because a
  // partial failure leaves the dialog open with the whole list still on screen:
  // without it, a second click re-issues DELETE for rows that are already gone,
  // and their 404s replace the real reason with the generic line.
  const [deletedIds, setDeletedIds] = useState<ReadonlySet<number>>(
    () => new Set()
  )

  // Closing discards the failure, or it would still be on screen if this
  // instance opens again for other artists.
  const close = () => {
    setError(null)
    onClose()
  }

  // Dismissing leaves the artists as they are, like Keep All, and like that
  // button it has to wait for a delete in flight, which may still be refused.
  const handleOpenChange = (nextOpen: boolean) => {
    if (!nextOpen && !isDeleting) close()
  }

  const handleDelete = async () => {
    setIsDeleting(true)
    setError(null)

    const pending = artists.filter(artist => !deletedIds.has(artist.id))

    try {
      // allSettled, not all: one refusal must not hide what happened to the
      // others. A non-admin delete is now refused with 403 for any artist other
      // people have engaged with, so a mixed result is a routine outcome rather
      // than an edge case, and the deletes that DID commit have to be recorded.
      const results = await Promise.allSettled(
        pending.map(artist =>
          apiRequest(API_ENDPOINTS.ARTISTS.DELETE(artist.id), {
            method: 'DELETE',
          })
        )
      )

      const deleted = pending.filter((_, i) => results[i].status === 'fulfilled')
      const firstFailure = results.find(r => r.status === 'rejected')

      if (deleted.length > 0) {
        setDeletedIds(previous => {
          const next = new Set(previous)
          for (const artist of deleted) next.add(artist.id)
          return next
        })
        // A cached artist search would still offer the deleted id.
        void createInvalidateQueries(queryClient).artists()
      }

      if (!firstFailure) {
        close()
        return
      }
      setError(deleteFailureMessage(firstFailure.reason))
    } finally {
      setIsDeleting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <UserX className="h-5 w-5 text-muted-foreground" />
            Orphaned Artists Found
          </DialogTitle>
          <DialogDescription>
            The following artists are no longer associated with any shows.
            Would you like to delete them?
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-2 py-4">
          <ul className="space-y-2">
            {artists.map(artist => (
              <li
                key={artist.id}
                className="flex items-center gap-2 rounded-md border border-border/50 bg-muted/30 px-3 py-2 text-sm"
              >
                <span className="font-medium">{artist.name}</span>
              </li>
            ))}
          </ul>

          {error && (
            <div className="rounded-md bg-destructive/10 p-3 text-sm text-destructive">
              {error}
            </div>
          )}
        </div>

        <DialogFooter className="gap-2 sm:gap-0">
          <Button
            variant="outline"
            onClick={close}
            disabled={isDeleting}
          >
            Keep All
          </Button>
          <Button
            variant="destructive"
            onClick={handleDelete}
            disabled={isDeleting}
          >
            {isDeleting ? (
              <>
                <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                Deleting...
              </>
            ) : (
              <>
                <Trash2 className="mr-2 h-4 w-4" />
                Delete {artists.length === 1 ? 'Artist' : 'Artists'}
              </>
            )}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
