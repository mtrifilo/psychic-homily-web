'use client'

import { useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react'
import Link from 'next/link'
import { AlertCircle } from 'lucide-react'
import type { GatedActionNoteState } from '@/lib/hooks/common/useAuthGatedAction'
import { cn } from '@/lib/utils'
import {
  ControlNote,
  NOTE_ACTION_CLASS,
  controlWithin,
  useDismissNote,
} from './ControlNote'

// How long a "done" note stays up before it closes itself.
const DONE_NOTE_MS = 6000

interface GatedActionNoteProps {
  /** `useAuthGatedAction`'s `note`. Nothing renders while it is null. */
  note: GatedActionNoteState | null
  /** The element the note is placed under. */
  anchorRef: RefObject<HTMLElement | null>
  /** Where focus returns to, when that is not the anchor. */
  focusRef?: RefObject<HTMLElement | null>
  align?: 'start' | 'end'
  /** What happened, as a full sentence. */
  done: ReactNode
  /** What did not happen, as a full sentence. */
  failed: string
}

/**
 * Tells a viewer who came back from signing in what became of the action they
 * pressed signed out. A success closes itself. A refusal stays until it is
 * closed or tried again, because the viewer may still be waiting for the page
 * to load around it.
 */
export function GatedActionNote({
  note,
  anchorRef,
  focusRef,
  align = 'start',
  done,
  failed,
}: GatedActionNoteProps) {
  // A Try again that works removes the button that was pressed. Its focus is
  // owed to the control, which can still be disabled by the request that just
  // ended, so it is paid on the first commit that finds the control usable,
  // and not at all once the viewer has put focus somewhere themselves.
  const owesFocus = useRef(false)
  useLayoutEffect(() => {
    if (!owesFocus.current) return
    const control = controlWithin((focusRef ?? anchorRef).current)
    if (control === null || control.matches(':disabled')) return
    owesFocus.current = false
    if (document.activeElement === document.body) control.focus()
  })

  if (note === null) return null

  if (note.status === 'done') {
    return (
      <ControlNote
        // Its own key, so a success that replaces a refusal is a new note with
        // its own role and its own countdown.
        key="done"
        anchorRef={anchorRef}
        focusRef={focusRef}
        align={align}
        onClose={note.close}
        closeAfterMs={DONE_NOTE_MS}
        testId="gated-action-done"
      >
        <p className="flex-1">{done}</p>
      </ControlNote>
    )
  }

  return (
    <ControlNote
      key="failed"
      anchorRef={anchorRef}
      focusRef={focusRef}
      align={align}
      onClose={note.close}
      tone="failure"
      onFocusLost={() => {
        owesFocus.current = true
      }}
      testId="gated-action-failed"
    >
      <AlertCircle
        className="mt-0.5 size-4 shrink-0 text-destructive"
        aria-hidden="true"
      />
      <div className="flex flex-1 flex-col items-start gap-0.5">
        {/* Keyed by attempt: a new element is announced again, the same
            words in the same element are not. */}
        <p key={note.attempt}>{failed}</p>
        <button
          type="button"
          // Not `disabled`, which would drop the focus that is on it.
          aria-disabled={note.isRetrying || undefined}
          onClick={() => {
            if (!note.isRetrying) note.retry()
          }}
          className={cn(
            NOTE_ACTION_CLASS,
            note.isRetrying && 'cursor-wait opacity-60'
          )}
        >
          Try again
        </button>
      </div>
    </ControlNote>
  )
}

/** The "done" sentence for both Save controls: their saves share one Library. */
export function SavedToLibrary() {
  const dismiss = useDismissNote()
  return (
    <>
      Saved. Find it in your{' '}
      <Link
        href="/library"
        onClick={dismiss}
        className="text-link underline underline-offset-2"
      >
        Library
      </Link>
      .
    </>
  )
}
