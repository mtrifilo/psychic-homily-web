'use client'

import {
  useCallback,
  useEffect,
  useEffectEvent,
  useRef,
  useState,
  type RefObject,
} from 'react'
import { usePathname, useRouter } from 'next/navigation'
import { bottomTabBarHeight } from '@/components/layout/nav/bottomTabBarHeight'
import { useAuthContext } from '@/lib/context/AuthContext'
import {
  buildAuthHref,
  buildGatedAuthHref,
  currentLocationReturnTo,
  type AuthIntent,
} from '@/lib/auth-href'
import {
  clearPendingAction,
  hasPendingAction,
  recordPendingAction,
  takePendingAction,
  type GatedActionReference,
  type GatedActionTarget,
} from './pendingGatedAction'

/**
 * How long a returning viewer's action waits for the control to learn its own
 * state. Past it the action runs anyway, so a state read that failed does not
 * swallow the press.
 */
const STATE_WAIT_MS = 4000

/**
 * The two ways into `/auth` a turned-away viewer can be offered. Both return
 * them to the same place; only `createAccountHref` names the intent, so only
 * it opens on Create account.
 */
export interface AuthGateHrefs {
  signInHref: string
  createAccountHref: string
  /**
   * Remembers the action so it is finished on return. Call it as the viewer
   * follows either href, never when the choice is merely offered: a viewer who
   * cancels has not asked for the action.
   */
  rememberAction: () => void
}

/**
 * How a control finishes, once, the action a signed-out viewer pressed it for.
 *
 * A gated control is usually a toggle, so finishing is NOT a repeated click: a
 * viewer who signs in to an account that already saved the show must keep it.
 */
export interface GatedReplay {
  /** What the control acts on. With the verb, all that is ever stored. */
  target: GatedActionTarget
  /** Whether `isDone` is an answer yet and the control can act. */
  isReady: boolean
  /** Whether the viewer already has what the press asked for. */
  isDone: boolean
  /**
   * Does the thing, in the one direction the press asked for. Never called
   * while `isDone` is true. It can be called while the control's state is
   * unknown, so the request behind it must be harmless to repeat. Rejects when
   * the server refuses.
   *
   * Resolves to 'shown' when the control has already put the outcome in front
   * of the viewer (an open dialog, its own message), which leaves nothing for
   * a note to say. A control whose action opens a dialog opens it here and
   * submits nothing.
   */
  run: () => Promise<unknown> | 'shown'
  /**
   * The control, or a wrapper around it. A control that is not displayed does
   * not claim the action, so a page that renders one per layout finishes it on
   * the one the viewer can see.
   */
  anchorRef?: RefObject<HTMLElement | null>
  /**
   * The page to come back to and finish on, as a pathname, when it is not the
   * one the control is on. For a list whose signed-in version may not show the
   * entity: the page named must render a control for the same action.
   */
  returnPath?: string
  /** What the note hangs from, when that is not `anchorRef`. */
  noteAnchorRef?: RefObject<HTMLElement | null>
}

/** What to tell a returning viewer about the action that was finished. */
export interface GatedActionNoteState {
  status: 'done' | 'failed'
  /** Counts the refusals, so a repeated one can be announced again. */
  attempt: number
  isRetrying: boolean
  retry: () => void
  close: () => void
}

export interface AuthGatedAction {
  /**
   * The sign-in href for the viewer's current location, naming no intent, so
   * it opens on Sign in. Event-time only, for the reason
   * `currentLocationReturnTo` gives.
   */
  buildSignInHrefForHere: () => string
  /** The gated handler. Assignable straight to `onClick`. */
  onClick: (event?: {
    preventDefault: () => void
    stopPropagation: () => void
  }) => void
  /**
   * Set after a returning viewer's action was finished or refused, until it is
   * closed. Render it with `<GatedActionNote>`.
   */
  note: GatedActionNoteState | null
}

/**
 * One owner for the three-state branch every auth-gated control runs:
 *
 *   pending       do nothing; the viewer's identity is not known, and the
 *                 sign-in redirect cannot tell "no session" from "profile in
 *                 flight", so acting on it sends a signed-in viewer to the
 *                 sign-in form
 *   anonymous     remember the action, then route to `/auth` with the
 *                 canonical returnTo (or `returnPath`) and `intent`, which opens the page on
 *                 Create account
 *   authenticated run `action`
 *
 * The handler is half the rule. A control that only guards the click still
 * renders actionable and is silently inert, so the caller must also render it
 * disabled while `authStatus === 'pending'`.
 *
 * The handler suppresses the event's default and propagation before it
 * branches, because every control in this class sits inside a linkbox or a
 * card that would otherwise navigate underneath it.
 *
 * `onAnonymous` is for a control that surfaces sign-in as a dialog rather than
 * a navigation. It receives both hrefs, built from the same returnTo the
 * default push carries, so a dialog that offers Sign in and Create account as
 * separate choices can put each on its own button.
 *
 * ## Finishing the action on return
 *
 * The remembered action runs at most once: on the first arrival back from
 * `/auth` at the page it was pressed on, or at `returnPath` when the control
 * names one, for a viewer who is settled `authenticated`, within
 * PENDING_ACTION_WINDOW_MS. It runs for whichever account signed in, as a click
 * would. Four facts hold that up:
 *
 *   - It is claimed by `takePendingAction`, which removes it before `run` is
 *     called. A second effect run, a remount and a second control for the same
 *     entity all find nothing.
 *   - The claim is scheduled by an effect, and a page kept mounted but hidden
 *     after a navigation has no live effects, so it cannot claim anything.
 *   - `<PendingActionTrip>` forgets it at any other page, and on the page
 *     itself if the viewer comes back still signed out.
 *   - A signed-in press on the SAME control drops it. A press on another
 *     control leaves it: a viewer who came back to save a show and follows its
 *     venue first still wants the show saved.
 */
export function useAuthGatedAction(
  intent: AuthIntent,
  action: () => void,
  replay: GatedReplay,
  onAnonymous?: (hrefs: AuthGateHrefs) => void
): AuthGatedAction {
  const router = useRouter()
  const pathname = usePathname()
  const { authStatus, user } = useAuthContext()
  const { entityType, entityId } = replay.target
  const { isReady } = replay
  const reference: GatedActionReference = {
    verb: intent,
    entityType,
    entityId,
    path: pathname,
  }

  const [outcome, setOutcome] = useState<{
    status: 'done' | 'failed'
    attempt: number
    /** The account it happened for; no other viewer is shown it. */
    viewerId: string | undefined
  } | null>(null)
  const [isRetrying, setIsRetrying] = useState(false)
  // Set synchronously, because two clicks can land before a disabled Try again
  // paints.
  const isRunning = useRef(false)
  // Counts the viewer's own presses here. An outcome that settles after one
  // describes a state they have already changed.
  const presses = useRef(0)

  const finish = async () => {
    if (isRunning.current) return
    isRunning.current = true
    const viewerId = user?.id
    const pressesAtStart = presses.current
    const isSuperseded = () => presses.current !== pressesAtStart
    try {
      const result = replay.isDone ? 'done' : await replay.run()
      if (isSuperseded()) return
      setOutcome(
        result === 'shown' ? null : { status: 'done', attempt: 0, viewerId }
      )
    } catch {
      if (isSuperseded()) return
      setOutcome(previous => ({
        status: 'failed',
        attempt: (previous?.attempt ?? 0) + 1,
        viewerId,
      }))
    } finally {
      isRunning.current = false
      setIsRetrying(false)
    }
  }

  const finishPendingAction = useEffectEvent(() => {
    const control = replay.anchorRef?.current ?? null
    if (control && !isDisplayed(control)) return
    if (!takePendingAction(reference)) return
    if (control) makeRoomForNote(control, replay.noteAnchorRef?.current ?? control)
    void finish()
  })
  const isActionPending = useEffectEvent(() => hasPendingAction(reference))

  useEffect(() => {
    if (authStatus !== 'authenticated' || !isActionPending()) return
    const timer = setTimeout(
      () => finishPendingAction(),
      isReady ? 0 : STATE_WAIT_MS
    )
    return () => clearTimeout(timer)
  }, [authStatus, isReady, pathname, intent, entityType, entityId])

  const buildSignInHrefForHere = useCallback(
    () => buildAuthHref(currentLocationReturnTo(pathname)),
    [pathname]
  )

  // Deliberately not memoized: every caller passes a fresh inline `action`, so
  // a `useCallback` here could never hit its cache, and nothing downstream is
  // memoized on this identity.
  const onClick = (event?: {
    preventDefault: () => void
    stopPropagation: () => void
  }) => {
    event?.preventDefault()
    event?.stopPropagation()

    if (authStatus === 'pending') return

    if (authStatus === 'anonymous') {
      const { returnPath } = replay
      const rememberAction = () =>
        recordPendingAction(
          { ...reference, path: returnPath ?? pathname },
          pathname
        )
      const returnTo = returnPath ?? currentLocationReturnTo(pathname)
      const createAccountHref = buildGatedAuthHref(returnTo, intent)
      if (onAnonymous) {
        onAnonymous({
          signInHref: buildAuthHref(returnTo),
          createAccountHref,
          rememberAction,
        })
      } else {
        rememberAction()
        router.push(createAccountHref)
      }
      return
    }

    if (hasPendingAction(reference)) clearPendingAction()
    presses.current += 1
    setOutcome(null)
    action()
  }

  const note: GatedActionNoteState | null =
    outcome !== null &&
    authStatus === 'authenticated' &&
    outcome.viewerId === user?.id
      ? {
          status: outcome.status,
          attempt: outcome.attempt,
          isRetrying,
          retry: () => {
            setIsRetrying(true)
            void finish()
          },
          close: () => setOutcome(null),
        }
      : null

  return { buildSignInHrefForHere, onClick, note }
}

/** Is the element laid out? A browser without the check answers yes. */
function isDisplayed(element: HTMLElement): boolean {
  return element.checkVisibility?.() ?? true
}

/**
 * Room for the tallest note under its anchor, with slack for a row that opens
 * beneath the control once the action is done (the alert choices after a
 * follow).
 */
const NOTE_ROOM_PX = 160

/**
 * Scrolls so that the control is in view with room for its note below. Signing
 * in lands the viewer at the top of the page, so an outcome further down would
 * go unseen, and a note with no room below is drawn above, over other content.
 */
function makeRoomForNote(control: HTMLElement, noteAnchor: HTMLElement): void {
  const { top } = control.getBoundingClientRect()
  const { bottom } = noteAnchor.getBoundingClientRect()
  const usableHeight = window.innerHeight - bottomTabBarHeight()
  if (top >= 0 && bottom + NOTE_ROOM_PX <= usableHeight) return
  control.scrollIntoView({ block: 'center' })
}
