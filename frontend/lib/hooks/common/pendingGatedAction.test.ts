import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  PENDING_ACTION_WINDOW_MS,
  clearPendingAction,
  hasPendingAction,
  recordPendingAction,
  takePendingAction,
  type GatedActionReference,
} from './pendingGatedAction'

const KEY = 'ph-pending-gated-action'
const SAVE: GatedActionReference = {
  verb: 'save',
  entityType: 'show',
  entityId: 7,
  path: '/shows/quiet-meridian',
}

function store(value: unknown) {
  window.sessionStorage.setItem(
    KEY,
    typeof value === 'string' ? value : JSON.stringify(value)
  )
}

describe('pendingGatedAction', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    window.sessionStorage.clear()
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('stores the verb, the entity, the path and the time, and nothing else', () => {
    recordPendingAction(SAVE)
    expect(JSON.parse(window.sessionStorage.getItem(KEY)!)).toEqual({
      verb: 'save',
      entityType: 'show',
      entityId: '7',
      path: '/shows/quiet-meridian',
      at: Date.now(),
    })
  })

  it('is taken once, and is out of storage by the time it is', () => {
    recordPendingAction(SAVE)
    expect(takePendingAction(SAVE)).toBe(true)
    expect(window.sessionStorage.getItem(KEY)).toBeNull()
    expect(takePendingAction(SAVE)).toBe(false)
  })

  it.each([
    ['another verb', { verb: 'follow' }],
    ['another entity type', { entityType: 'release' }],
    ['another entity', { entityId: 8 }],
    ['another page', { path: '/shows' }],
  ] as const)('leaves the entry for its own control when asked for %s', (_, other) => {
    recordPendingAction(SAVE)
    expect(takePendingAction({ ...SAVE, ...other })).toBe(false)
    expect(hasPendingAction(SAVE)).toBe(true)
  })

  it('keeps only the last press', () => {
    recordPendingAction(SAVE)
    recordPendingAction({ ...SAVE, entityId: 8 })
    expect(takePendingAction(SAVE)).toBe(false)
    expect(takePendingAction({ ...SAVE, entityId: 8 })).toBe(true)
  })

  it('expires at the end of the window and is removed', () => {
    recordPendingAction(SAVE)
    vi.advanceTimersByTime(PENDING_ACTION_WINDOW_MS - 1)
    expect(hasPendingAction(SAVE)).toBe(true)
    vi.advanceTimersByTime(1)
    expect(hasPendingAction(SAVE)).toBe(false)
    expect(window.sessionStorage.getItem(KEY)).toBeNull()
  })

  it.each([
    ['not JSON', '{'],
    ['null', 'null'],
    ['an array', '[]'],
    ['a verb no control has', { verb: 'delete' }],
    ['an object for the entity', { entityId: { id: 7 } }],
    ['no time', { at: undefined }],
    ['a time that is not a number', { at: '0' }],
    ['a time in the future', { at: 8.64e15 }],
  ])('refuses and removes an edited entry: %s', (_, edit) => {
    store(
      typeof edit === 'string'
        ? edit
        : { ...SAVE, entityId: '7', at: Date.now(), ...edit }
    )
    expect(takePendingAction(SAVE)).toBe(false)
    expect(window.sessionStorage.getItem(KEY)).toBeNull()
  })

  it('does not hand out an entry it could not remove', () => {
    recordPendingAction(SAVE)
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('denied')
    })
    expect(clearPendingAction()).toBe(false)
    expect(takePendingAction(SAVE)).toBe(false)
  })

  it('does nothing where storage is unavailable', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('denied')
    })
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('denied')
    })
    expect(() => recordPendingAction(SAVE)).not.toThrow()
    expect(takePendingAction(SAVE)).toBe(false)
  })
})
