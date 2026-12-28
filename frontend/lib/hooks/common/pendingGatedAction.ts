import { AUTH_INTENTS, type AuthIntent } from '@/lib/auth-href'

/**
 * The one action a signed-out viewer pressed and has not yet had finished for
 * them. `useAuthGatedAction` is the only module that records or takes one;
 * ending a session clears it.
 *
 * The entry is a REFERENCE, never a request. Reading it back answers one
 * question, "is this the action this mounted control was pressed for?", by
 * comparing it with values the control already holds. Nothing in it reaches a
 * URL, a request or the page, so an edited entry can do no more than a click
 * on a control that page already shows.
 *
 * sessionStorage, because the entry has to survive a sign-in that leaves the
 * site and must not be seen by another tab. A sign-in finished in a different
 * tab (an emailed link) therefore finishes nothing there.
 */
const STORAGE_KEY = 'ph-pending-gated-action'

/**
 * How long after the press the action may still be finished. The slowest
 * sign-in is an emailed link, which lives 15 minutes from when it is asked
 * for; this leaves room to choose it and come back.
 */
export const PENDING_ACTION_WINDOW_MS = 30 * 60 * 1000

/** What a gated control acts on. */
export interface GatedActionTarget {
  entityType: string
  /** A number for most entities; a slug or username where the API takes one. */
  entityId: number | string
}

/** One gated control's action, on the page it was pressed on. */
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
  /** `Date.now()` at the press. */
  at: number
}

/**
 * Remembers one pressed action, replacing any earlier one. Storage that cannot
 * be written costs the viewer a second click and nothing else.
 */
export function recordPendingAction(action: GatedActionReference): void {
  const stored: StoredAction = {
    verb: action.verb,
    entityType: action.entityType,
    entityId: String(action.entityId),
    path: action.path,
    at: Date.now(),
  }
  try {
    window.sessionStorage.setItem(STORAGE_KEY, JSON.stringify(stored))
  } catch {
    // Storage unavailable: nothing to finish later.
  }
}

/** Is the remembered action this one? Leaves it in place. */
export function hasPendingAction(action: GatedActionReference): boolean {
  const stored = readStoredAction()
  return (
    stored !== null &&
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
  const { verb, entityType, entityId, path, at } = value as Record<
    string,
    unknown
  >
  if (
    !(AUTH_INTENTS as readonly unknown[]).includes(verb) ||
    typeof entityType !== 'string' ||
    typeof entityId !== 'string' ||
    typeof path !== 'string' ||
    typeof at !== 'number'
  ) {
    return null
  }
  // A time in the future is refused as well, or an edited entry would never
  // expire. Written so that NaN fails it.
  const age = Date.now() - at
  if (!(age >= 0 && age < PENDING_ACTION_WINDOW_MS)) return null
  return { verb: verb as AuthIntent, entityType, entityId, path, at }
}
