import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const at = (iso: string) => vi.setSystemTime(new Date(iso))

/** jsdom marks every dispatched event untrusted, so the listener the tracker
 *  adds is called directly. */
function captureListeners() {
  const listeners = new Map<string, (event: Event) => void>()
  vi.spyOn(window, 'addEventListener').mockImplementation((type, listener) => {
    listeners.set(type, listener as (event: Event) => void)
  })
  return (type: string, isTrusted = true) =>
    listeners.get(type)?.({ type, isTrusted } as Event)
}

describe('personPresence', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.useFakeTimers()
    at('2026-12-23T22:00:00Z')
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('counts the page load as the person, until midnight UTC', async () => {
    const { personSeenToday } = await import('./personPresence')
    at('2026-12-23T23:59:59Z')
    expect(personSeenToday()).toBe(true)
    at('2026-12-24T00:00:00Z')
    expect(personSeenToday()).toBe(false)
  })

  it.each(['pointerdown', 'keydown', 'wheel'])('sees the person again on %s', async type => {
    const input = captureListeners()
    const { personSeenToday, trackPersonPresence } = await import('./personPresence')
    trackPersonPresence()
    at('2026-12-26T09:00:00Z')
    expect(personSeenToday()).toBe(false)
    input(type, false)
    expect(personSeenToday()).toBe(false)
    input(type)
    expect(personSeenToday()).toBe(true)
    at('2026-12-27T09:00:00Z')
    expect(personSeenToday()).toBe(false)
  })

  it('does not take focus or visibility for the person, and stops when told', async () => {
    const added = vi.spyOn(window, 'addEventListener')
    const removed = vi.spyOn(window, 'removeEventListener')
    const { trackPersonPresence } = await import('./personPresence')
    trackPersonPresence()()
    const types = added.mock.calls.map(([type]) => type)
    expect(types).toEqual(['pointerdown', 'keydown', 'wheel'])
    expect(removed.mock.calls.map(([type]) => type)).toEqual(types)
  })
})
