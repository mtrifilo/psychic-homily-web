import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  clearPendingAction,
  followPendingAction,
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

/** Records a press and carries it to `/auth`. */
function pressAndLeave(action = SAVE) {
  recordPendingAction(action, SAVE.path)
  followPendingAction('/auth', 'anonymous')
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

  it('stores the verb, the entity, the two pages, the time and the trip, and nothing else', () => {
    recordPendingAction(SAVE, SAVE.path)
    expect(JSON.parse(window.sessionStorage.getItem(KEY)!)).toEqual({
      verb: 'save',
      entityType: 'show',
      entityId: '7',
      path: '/shows/quiet-meridian',
      pressedOn: '/shows/quiet-meridian',
      at: Date.now(),
      reachedAuth: false,
    })
  })

  it('is taken once, and is out of storage by the time it is', () => {
    pressAndLeave()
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
    pressAndLeave()
    expect(takePendingAction({ ...SAVE, ...other })).toBe(false)
    expect(hasPendingAction(SAVE)).toBe(true)
  })

  it('keeps only the last press', () => {
    recordPendingAction(SAVE, SAVE.path)
    pressAndLeave({ ...SAVE, entityId: 8 })
    expect(takePendingAction(SAVE)).toBe(false)
    expect(takePendingAction({ ...SAVE, entityId: 8 })).toBe(true)
  })

  it('expires after 15 minutes and is removed', () => {
    pressAndLeave()
    vi.advanceTimersByTime(15 * 60 * 1000 - 1)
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
    ['no page it was pressed on', { pressedOn: undefined }],
    ['a trip that is not a boolean', { reachedAuth: 'yes' }],
    ['a time that is not a number', { at: '0' }],
    ['a time in the future', { at: 8.64e15 }],
  ])('refuses and removes an edited entry: %s', (_, edit) => {
    store(
      typeof edit === 'string'
        ? edit
        : {
            ...SAVE,
            entityId: '7',
            pressedOn: SAVE.path,
            at: Date.now(),
            reachedAuth: true,
            ...edit,
          }
    )
    expect(takePendingAction(SAVE)).toBe(false)
    expect(window.sessionStorage.getItem(KEY)).toBeNull()
  })

  it('does not hand out an entry it could not remove', () => {
    pressAndLeave()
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
    expect(() => recordPendingAction(SAVE, SAVE.path)).not.toThrow()
    expect(takePendingAction(SAVE)).toBe(false)
  })
})

describe('the trip a pending action belongs to', () => {
  const isStored = () => window.sessionStorage.getItem(KEY) !== null

  beforeEach(() => window.sessionStorage.clear())

  it('is not handed out before the viewer has been to sign in', () => {
    recordPendingAction(SAVE, SAVE.path)
    expect(takePendingAction(SAVE)).toBe(false)
    followPendingAction('/auth', 'anonymous')
    expect(takePendingAction(SAVE)).toBe(true)
  })

  it('lasts through every step under /auth, and the return', () => {
    pressAndLeave()
    followPendingAction('/auth/complete', 'pending')
    followPendingAction('/auth/complete', 'anonymous')
    followPendingAction('/auth', 'authenticated')
    followPendingAction(SAVE.path, 'pending')
    followPendingAction(SAVE.path, 'authenticated')
    expect(takePendingAction(SAVE)).toBe(true)
  })

  it('ends at the page itself for a viewer who comes back signed out', () => {
    pressAndLeave()
    followPendingAction(SAVE.path, 'pending')
    expect(isStored()).toBe(true)
    followPendingAction(SAVE.path, 'anonymous')
    expect(isStored()).toBe(false)
  })

  it.each(['anonymous', 'authenticated'] as const)(
    'ends at any other page for an %s viewer',
    authStatus => {
      pressAndLeave()
      followPendingAction('/terms', authStatus)
      expect(isStored()).toBe(false)
    }
  )

  // A click made before hydration is replayed as its control hydrates, before
  // the root layout's first effect.
  it('has not ended while the press is still on its way to /auth', () => {
    recordPendingAction(SAVE, SAVE.path)
    followPendingAction(SAVE.path, 'anonymous')
    expect(isStored()).toBe(true)
    followPendingAction('/shows', 'anonymous')
    expect(isStored()).toBe(false)
  })

  it('ends for a viewer who was signed in without it', () => {
    recordPendingAction(SAVE, SAVE.path)
    followPendingAction(SAVE.path, 'authenticated')
    expect(isStored()).toBe(false)
  })

  describe('pressed on one page to be finished on another', () => {
    it('is on its way at the first, and ends there signed out', () => {
      recordPendingAction(SAVE, '/')
      followPendingAction('/', 'anonymous')
      expect(isStored()).toBe(true)
      followPendingAction('/auth', 'anonymous')
      followPendingAction('/', 'anonymous')
      expect(isStored()).toBe(false)
    })

    it('is finished at the second, never at the first', () => {
      recordPendingAction(SAVE, '/')
      followPendingAction('/auth', 'anonymous')
      followPendingAction(SAVE.path, 'authenticated')
      expect(hasPendingAction(SAVE)).toBe(true)
      expect(hasPendingAction({ ...SAVE, path: '/' })).toBe(false)
      followPendingAction('/', 'authenticated')
      expect(isStored()).toBe(false)
    })
  })
})
