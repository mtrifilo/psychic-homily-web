import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { countVisitorAction, visitorPageOf } from './visitorActions'

const sendBeacon = vi.fn()

beforeEach(() => {
  sendBeacon.mockReset().mockReturnValue(true)
  Object.defineProperty(navigator, 'sendBeacon', {
    value: sendBeacon,
    configurable: true,
    writable: true,
  })
  window.localStorage.clear()
  window.history.replaceState(null, '', '/shows/some-band')
})

afterEach(() => {
  window.history.replaceState(null, '', '/')
})

describe('visitorPageOf', () => {
  it.each([
    ['/', 'home'],
    ['/shows/some-band', 'show'],
    ['/shows/some-band/', 'show'],
    ['/artists/some-band', 'artist'],
    ['/venues/some-room/2025', 'venue'],
    ['/releases/some-record', 'release'],
    ['/scenes/phoenix-az', 'scene'],
    ['/scenes/phoenix-az/this-week', 'scene'],
    ['/shows', 'other'],
    ['/shows/submit', 'other'],
    ['/shows/2026/12', 'other'],
    ['/festivals/some-fest', 'other'],
    ['/constructor/x', 'other'],
  ])('%s is %s', (path, page) => {
    expect(visitorPageOf(path)).toBe(page)
  })
})

describe('countVisitorAction', () => {
  it('sends the action and the kind of page, with no body and no path', () => {
    countVisitorAction('ticket_click')

    expect(sendBeacon.mock.calls).toEqual([
      ['http://localhost:8080/visitor-actions?action=ticket_click&page=show'],
    ])
  })

  it('sends nothing from a browser marked internal', () => {
    window.localStorage.setItem('ph-internal-traffic', '1')
    countVisitorAction('share')
    expect(sendBeacon).not.toHaveBeenCalled()
  })

  it('sends nothing from an automated browser', () => {
    vi.stubGlobal('navigator', { webdriver: true, sendBeacon })
    countVisitorAction('share')
    vi.unstubAllGlobals()
    expect(sendBeacon).not.toHaveBeenCalled()
  })

  it('never throws, with a beacon that fails or none at all', () => {
    sendBeacon.mockImplementation(() => {
      throw new TypeError('refused')
    })
    expect(() => countVisitorAction('share')).not.toThrow()

    Object.defineProperty(navigator, 'sendBeacon', {
      value: undefined,
      configurable: true,
    })
    expect(() => countVisitorAction('share')).not.toThrow()
  })
})
