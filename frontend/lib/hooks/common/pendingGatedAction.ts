import { AUTH_INTENTS, isAuthPath, type AuthIntent } from '@/lib/auth-href'
import type { AuthStatus } from '@/lib/context/AuthContext'

/**
 * The one action a signed-out viewer pressed and has not yet had finished for
 * them. `useAuthGatedAction` is the only module that records or takes one.
 *
 * It belongs to one trip through `/auth`: pressed on a page, carried while the
 * viewer signs in (off the site too, for Google), and finished on arrival at
 * the page it names, which is the one it was pressed on unless the control
 * says otherwise. `followPendingAction` watches the trip from the root layout
 * and forgets the entry at any other page, so a trip that was given up cannot
 * be finished by a later sign-in, perhaps another person's. Ending a session
 * forgets it as well.
 *
 * The entry is a REFERENCE, never a request. Reading it back answers one
 * question, "is this the action this mounted control was pressed for?", by
 * comparing it with values the control already holds. Nothing in it reaches a
 * URL, a request or the page, so an edited entry can do no more than a click
 * on a control that page already shows.
 *
 * sessionStorage, because the entry has to survive a sign-in that leaves the
 * site. A tab opened by an emailed link has none of its own, so nothing is
 * finished there. A DUPLICATED tab starts with a copy, so an entry carried
 * into one can be finished once in each. That is accepted: every action can be
 * repeated harmlessly, and a control that already shows it done sends nothing.
 */
const STORAGE_KEY = 'ph-pending-gated-action'

/** How long after the press the action may still be finished. */
export const PENDING_ACTION_WINDOW_MS = 15 * 60 * 1000

/** What a gated control acts on. */
export interface GatedActionTarget {
  entityType: string
  /** A number for most entities; a slug or username where the API takes one. */
  entityId: number | string
}

/** One gated control's action, on the page it is to be finished on. */
export interface GatedActionReference extends GatedActionTarget {
  verb: AuthIntent
  /** The pathname, without its query string or fragment. */
  path: string
}

interface StoredAction {
  verb: AuthIntent
  entityType: string
  entityId: string
  path: string
  /** The page the press was made on. */
  pressedOn: string
  /** `Date.now()` at the press. */
  at: number
  /** Whether the viewer has been on `/auth` since. */
  reachedAuth: boolean
}

/**
 * Remembers one pressed action, replacing any earlier one. Storage that cannot
 * be written costs the viewer a second click and nothing else.
 */
export function recordPendingAction(
  action: GatedActionReference,
  pressedOn: string
): void {
  const stored: StoredAction = {
    verb: action.verb,
    entityType: action.entityType,
    entityId: String(action.entityId),
    path: action.path,
    pressedOn,
    at: Date.now(),
    reachedAuth: false,
  }
  write(stored)
}

function write(stored: StoredAction): void {
  try {
    window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify(stored))
  } catch {
    // Storage unavailable: nothing to finish later.
  }
}

/**
 * Follows the trip the remembered action belongs to. Called with every page
 * the viewer settles on; what it does depends on the page and the viewer:
 *
 *   an `/auth` page          marks the entry as carried there
 *   viewer unknown           nothing, until the status settles
 *   signed out, any page     forgets it: they came back without signing in, or
 *                            went elsewhere. Except on the page of a press that
 *                            has not reached `/auth` yet, whose navigation is
 *                            still under way: a click made before hydration is
 *                            replayed, and recorded, before this first runs.
 *   signed in, at the page   nothing, if it has been to `/auth`: the control
 *   it is to be finished on  there takes it
 *   signed in, otherwise     forgets it
 */
export function followPendingAction(
  pathname: string,
  authStatus: AuthStatus
): void {
  const stored = readStoredAction()
  if (stored === null) return
  if (isAuthPath(pathname)) {
    if (!stored.reachedAuth) write({ ...stored, reachedAuth: true })
    return
  }
  if (authStatus === 'pending') return
  const isLeaving =
    authStatus === 'anonymous' &&
    !stored.reachedAuth &&
    stored.pressedOn === pathname
  const isBack =
    authStatus === 'authenticated' &&
    stored.reachedAuth &&
    stored.path === pathname
  if (!isLeaving && !isBack) clearPendingAction()
}

/** Is this the remembered action, back from `/auth`? Leaves it in place. */
export function hasPendingAction(action: GatedActionReference): boolean {
  const stored = readStoredAction()
  return (
    stored !== null &&
    stored.reachedAuth &&
    stored.verb === action.verb &&
    stored.entityType === action.entityType &&
    stored.entityId === String(action.entityId) &&
    stored.path === action.path
  )
}

/**
 * Takes the remembered action if it is this one. The entry is gone before the
 * caller learns it was there, so of any number of callers exactly one is told
 * true.
 */
export function takePendingAction(action: GatedActionReference): boolean {
  if (!hasPendingAction(action)) return false
  return clearPendingAction()
}

/**
 * Forgets the remembered action, whichever it is. Returns false when storage
 * refused, in which case the entry may still be there and must not be acted on.
 */
export function clearPendingAction(): boolean {
  try {
    window.sessionStorage.removeItem(STORAGE_KEY)
    return true
  } catch {
    return false
  }
}

/** The stored entry, or null after discarding one that is malformed or old. */
function readStoredAction(): StoredAction | null {
  let raw: string | null
  try {
    raw = window.sessionStorage.getItem(STORAGE_KEY)
  } catch {
    return null
  }
  if (raw === null) return null
  const stored = parseStoredAction(raw)
  if (stored === null) clearPendingAction()
  return stored
}

function parseStoredAction(raw: string): StoredAction | null {
  let value: unknown
  try {
    value = JSON.parse(raw)
  } catch {
    return null
  }
  if (typeof value !== 'object' || value === null) return null
  const { verb, entityType, entityId, path, pressedOn, at, reachedAuth } =
    value as Record<string, unknown>
  if (
    !(AUTH_INTENTS as readonly unknown[]).includes(verb) ||
    typeof entityType !== 'string' ||
    typeof entityId !== 'string' ||
    typeof path !== 'string' ||
    typeof pressedOn !== 'string' ||
    typeof at !== 'number' ||
    typeof reachedAuth !== 'boolean'
  ) {
    return null
  }
  // A time in the future is refused as well, or an edited entry would never
  // expire. Written so that NaN fails it.
  const age = Date.now() - at
  if (!(age >= 0 && age < PENDING_ACTION_WINDOW_MS)) return null
  return {
    verb: verb as AuthIntent,
    entityType,
    entityId,
    path,
    pressedOn,
    at,
    reachedAuth,
  }
}
