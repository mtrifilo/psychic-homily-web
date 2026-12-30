'use client'

import { useCallback, useEffect, type RefObject } from 'react'
import { useStampFirstSaveHint } from '@/features/shows/hooks/useFirstSaveHint'
import { ControlNote, NOTE_ACTION_CLASS } from './ControlNote'
import { SavedToLibrary } from './GatedActionNote'

interface FirstSaveHintProps {
  /** The Save control's wrapper. The hint positions against it; when focus
   *  is inside the hint as it closes, focus moves to the first button or link
   *  in this wrapper, which is the Save control. */
  anchorRef: RefObject<HTMLElement | null>
  /** Which edge of the Save control the hint lines up with. */
  align: 'start' | 'end'
  /** Close the hint locally. The hint stamps the account itself. */
  onClose: () => void
  /**
   * Open the saved-shows calendar panel against the Save control. Called after
   * the hint has stamped and closed, so the panel takes focus from a hint that
   * is already gone.
   */
  onOpenCalendar: () => void
}

/**
 * The one-time note that follows a viewer's first saved show, naming where the
 * save went.
 *
 * It stamps the account as it opens, so it never opens again on any device
 * however it goes away; its own controls (Dismiss, the Library link, the
 * calendar link, Escape) stamp again, which keeps the first time.
 * The calendar link closes the hint and opens the saved-shows calendar panel
 * in its place.
 */
export function FirstSaveHint({
  anchorRef,
  align,
  onClose,
  onOpenCalendar,
}: FirstSaveHintProps) {
  const { mutate: stampOnAccount } = useStampFirstSaveHint()

  // Stamps on every mount. The hint mounts when it opens and can remount while
  // open (a list's batch key changing briefly blanks `isSaved`), which is safe
  // only because the server keeps the first stamp.
  useEffect(() => {
    stampOnAccount()
  }, [stampOnAccount])

  const close = useCallback(() => {
    stampOnAccount()
    onClose()
  }, [stampOnAccount, onClose])

  // Not the note's own dismiss, which would move focus: the panel opening in
  // the hint's place takes it, and returns it to the Save control when it
  // closes.
  const openCalendar = useCallback(() => {
    close()
    onOpenCalendar()
  }, [close, onOpenCalendar])

  return (
    <ControlNote
      anchorRef={anchorRef}
      align={align}
      onClose={close}
      testId="first-save-hint"
    >
      <div className="flex flex-1 flex-col items-start gap-0.5">
        <p><SavedToLibrary /></p>
        <button
          type="button"
          onClick={openCalendar}
          className={NOTE_ACTION_CLASS}
        >
          Add saved shows to your calendar
        </button>
      </div>
    </ControlNote>
  )
}
