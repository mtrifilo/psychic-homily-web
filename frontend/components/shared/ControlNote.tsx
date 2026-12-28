'use client'

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  type ReactNode,
  type RefObject,
} from 'react'
import { X } from 'lucide-react'
import {
  autoUpdate,
  flip,
  offset,
  shift,
  useFloating,
} from '@floating-ui/react-dom'
import { bottomTabBarHeight } from '@/components/layout/nav/bottomTabBarHeight'
import { useDismissTimer } from '@/lib/hooks/common/useDismissTimer'
import { cn } from '@/lib/utils'

// Minimum distance between the note and either edge of the viewport. The
// note's max width below (100vw - 2rem) is this gutter on both sides.
const VIEWPORT_GUTTER_PX = 16

/** The words-as-a-control register every action inside a note uses. */
export const NOTE_ACTION_CLASS =
  'rounded-sm text-left text-link underline underline-offset-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'

const DismissNoteContext = createContext<() => void>(() => {})

/**
 * Closes the note this is rendered in, returning focus to its control. For a
 * link or button inside the note that is done with it.
 */
export function useDismissNote(): () => void {
  return useContext(DismissNoteContext)
}

interface ControlNoteProps {
  /** The element the note is placed under. */
  anchorRef: RefObject<HTMLElement | null>
  /** Which edge of the anchor the note lines up with. */
  align: 'start' | 'end'
  /** Close the note. Also called when it closes itself. */
  onClose: () => void
  /**
   * Where focus goes when it was inside the note as the note closed: this
   * element if it is a button or a link, else the first one within it.
   * Defaults to `anchorRef`.
   */
  focusRef?: RefObject<HTMLElement | null>
  /** `failure` is announced at once and drawn in the destructive border. */
  tone?: 'default' | 'failure'
  /**
   * Close by itself after this long. The wait starts over once neither the
   * pointer nor focus is in the note, so it never closes under someone using
   * it.
   */
  closeAfterMs?: number
  /**
   * Called as the note is removed by something other than its own dismiss
   * while focus is inside it, which drops the focus to `<body>`.
   */
  onFocusLost?: () => void
  testId: string
  children: ReactNode
}

/** The control `focusRef` names: itself if a button or link, else its first. */
export function controlWithin(
  element: HTMLElement | null
): HTMLElement | null {
  if (element === null || element.matches('button, a')) return element
  return element.querySelector<HTMLElement>('button, a')
}

/**
 * A small note that says what a control just did.
 *
 * Rendered in place, right after its control, so it is the next stop in tab
 * and reading order; `position: fixed` (anchored by floating-ui) is what lets
 * it overlay what follows without pushing a dense row apart and without being
 * cut off by an `overflow-hidden` or scrolling ancestor. It is not a
 * dismissable layer: a menu or popover opened near it keeps its own Escape and
 * outside clicks.
 */
export function ControlNote({
  anchorRef,
  align,
  onClose,
  focusRef = anchorRef,
  tone = 'default',
  closeAfterMs,
  onFocusLost,
  testId,
  children,
}: ControlNoteProps) {
  const {
    floatingStyles,
    isPositioned,
    placement,
    refs: { setReference, setFloating, floating: noteRef },
  } = useFloating({
    strategy: 'fixed',
    placement: align === 'start' ? 'bottom-start' : 'bottom-end',
    // flip moves it above the control when there is no room below, counting
    // the fixed mobile tab bar as unavailable space; it keeps the requested
    // edge. shift keeps it inside the viewport gutter.
    middleware: [
      offset(8),
      flip(() => ({
        padding: {
          top: VIEWPORT_GUTTER_PX,
          right: VIEWPORT_GUTTER_PX,
          left: VIEWPORT_GUTTER_PX,
          bottom: VIEWPORT_GUTTER_PX + bottomTabBarHeight(),
        },
        flipAlignment: false,
      })),
      shift({ padding: VIEWPORT_GUTTER_PX }),
    ],
    whileElementsMounted: autoUpdate,
  })

  useLayoutEffect(() => {
    setReference(anchorRef.current)
  }, [setReference, anchorRef])

  const dismiss = useCallback(() => {
    const focusWasInside =
      noteRef.current?.contains(document.activeElement) ?? false
    onClose()
    // The focused control is about to unmount; without this the keyboard
    // user's place in the page drops to <body>.
    if (focusWasInside) controlWithin(focusRef.current)?.focus()
  }, [focusRef, onClose, noteRef])

  // A layout effect's cleanup runs before the element leaves the document, so
  // it can still tell where the focus was.
  const reportFocusLost = useEffectEvent(() => onFocusLost?.())
  useLayoutEffect(() => {
    const note = noteRef.current
    return () => {
      if (note?.contains(document.activeElement)) reportFocusLost()
    }
  }, [noteRef])

  // Bubble phase on purpose: a Radix menu or popover handles its Escape in the
  // capture phase and marks it defaultPrevented, so an Escape that closed one
  // of those is not read as dismissing this note.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented) dismiss()
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [dismiss])

  const { schedule, cancel } = useDismissTimer(dismiss, closeAfterMs ?? 0)
  const isPointerInside = useRef(false)
  const startClosing = useCallback(() => {
    if (closeAfterMs === undefined || isPointerInside.current) return
    if (noteRef.current?.contains(document.activeElement)) return
    schedule()
  }, [closeAfterMs, schedule, noteRef])
  useEffect(() => {
    startClosing()
    return cancel
  }, [startClosing, cancel])

  return (
    <div
      ref={setFloating}
      role={tone === 'failure' ? 'alert' : 'status'}
      data-testid={testId}
      data-placement={placement}
      onPointerEnter={() => {
        isPointerInside.current = true
        cancel()
      }}
      onPointerLeave={() => {
        isPointerInside.current = false
        startClosing()
      }}
      onFocus={cancel}
      onBlur={startClosing}
      style={{
        ...floatingStyles,
        // Hidden until placed, so it never flashes at the viewport origin.
        visibility: isPositioned ? undefined : 'hidden',
      }}
      className={cn(
        'z-50 flex w-[300px] max-w-[calc(100vw-2rem)] items-start gap-3 rounded-md border bg-popover px-3 py-2.5 text-left font-sans text-sm normal-case leading-snug tracking-normal whitespace-normal text-popover-foreground shadow-md',
        tone === 'failure' ? 'border-destructive' : 'border-border'
      )}
    >
      <DismissNoteContext.Provider value={dismiss}>
        {children}
      </DismissNoteContext.Provider>
      <button
        type="button"
        onClick={dismiss}
        aria-label="Dismiss"
        className="-mr-1 mt-0.5 shrink-0 rounded-sm text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <X className="h-3.5 w-3.5" aria-hidden="true" />
      </button>
    </div>
  )
}
