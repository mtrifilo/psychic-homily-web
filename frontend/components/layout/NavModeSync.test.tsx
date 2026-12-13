import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render } from '@testing-library/react'
import { NavModeSync } from './NavModeSync'
import { NAV_MODE_ATTRIBUTE } from '@/lib/nav-mode'
import { resetNavMode, stubDocumentCookie } from '@/test/navMode'

// A non-null user is a settled signed-in viewer (AuthProvider's contract), so
// the mock only varies the user.
let mockUser: { nav_mode?: string } | null = null
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: mockUser }),
}))

const root = document.documentElement

describe('NavModeSync', () => {
  beforeEach(() => {
    mockUser = null
    resetNavMode()
  })

  afterEach(resetNavMode)

  it('renders nothing', () => {
    const { container } = render(<NavModeSync />)
    expect(container).toBeEmptyDOMElement()
  })

  it('switches a signed-in browser with no cookie to the account side layout and remembers it', () => {
    mockUser = { nav_mode: 'side' }

    render(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })

  it('switches back to the top bar when the account says top and the cookie said side', () => {
    document.cookie = 'nav_mode=side; path=/'
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = { nav_mode: 'top' }

    render(<NavModeSync />)

    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
    expect(document.cookie).toContain('nav_mode=top')
    expect(document.cookie).not.toContain('nav_mode=side')
  })

  it('writes nothing when the account already agrees with the layout on screen', () => {
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = { nav_mode: 'side' }

    render(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).not.toContain('nav_mode')
  })

  it('leaves a signed-out visitor on the layout their cookie chose', () => {
    document.cookie = 'nav_mode=side; path=/'
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = null

    render(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })

  // "No answer" is not a choice of the top bar: a profile without the field
  // must not pull a side-layout browser back to the top bar.
  it.each([
    ['no saved mode', {}],
    ['a value outside the two modes', { nav_mode: 'compact' }],
  ])('leaves the layout alone for a profile with %s', (_what, user) => {
    document.cookie = 'nav_mode=side; path=/'
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = user

    render(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })

  it('follows the account when its saved mode changes after load (another device, a save)', () => {
    mockUser = { nav_mode: 'top' }
    const { rerender } = render(<NavModeSync />)
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)

    mockUser = { nav_mode: 'side' }
    rerender(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })

  // A control may move the layout ahead of its own save. A profile refetch
  // that still carries the old value (same mode, new object) must not undo it.
  it('does not undo a layout change when a refetch repeats the same saved mode', () => {
    mockUser = { nav_mode: 'top' }
    const { rerender } = render(<NavModeSync />)

    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = { nav_mode: 'top' }
    rerender(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
  })

  it('applies the account when a visitor signs in on this page', () => {
    const { rerender } = render(<NavModeSync />)
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)

    mockUser = { nav_mode: 'side' }
    rerender(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
  })

  // React strips the attribute the pre-paint script set when it mounts
  // <html> afresh (its recovery from a root-level hydration error). The
  // cookie still says side, and for these viewers nothing but this puts the
  // layout back.
  it.each([
    ['a signed-out visitor', null],
    ['a profile with no saved mode', {}],
  ])('gives %s the remembered side layout back, without writing the cookie', (_who, user) => {
    const writes = stubDocumentCookie('theme=dark; nav_mode=side')
    mockUser = user

    render(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(writes).toEqual([])
  })

  it.each([
    ['never chose', ''],
    ['chose the top bar', 'nav_mode=top'],
  ])('leaves a signed-out visitor who %s on the top bar', (_what, cookie) => {
    const writes = stubDocumentCookie(cookie)

    render(<NavModeSync />)

    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
    expect(writes).toEqual([])
  })

  // The account is compared with what this browser remembers, not with a
  // stripped attribute: otherwise the stale side cookie would survive, and
  // the next page load would paint the side layout before switching back.
  it('still corrects a side cookie to the account top bar when the attribute was stripped', () => {
    document.cookie = 'nav_mode=side; path=/'
    mockUser = { nav_mode: 'top' }

    render(<NavModeSync />)

    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
    expect(document.cookie).toContain('nav_mode=top')
    expect(document.cookie).not.toContain('nav_mode=side')
  })

  it('keeps the layout when the viewer signs out', () => {
    mockUser = { nav_mode: 'side' }
    const { rerender } = render(<NavModeSync />)

    mockUser = null
    rerender(<NavModeSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })
})
