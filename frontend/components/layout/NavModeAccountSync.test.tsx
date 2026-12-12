import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render } from '@testing-library/react'
import { NavModeAccountSync } from './NavModeAccountSync'
import { NAV_MODE_ATTRIBUTE } from '@/lib/nav-mode'
import { resetNavMode } from '@/test/navMode'

// A non-null user is a settled signed-in viewer (AuthProvider's contract), so
// the mock only varies the user.
let mockUser: { nav_mode?: string } | null = null
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: mockUser }),
}))

const root = document.documentElement

describe('NavModeAccountSync', () => {
  beforeEach(() => {
    mockUser = null
    resetNavMode()
  })

  afterEach(resetNavMode)

  it('renders nothing', () => {
    const { container } = render(<NavModeAccountSync />)
    expect(container).toBeEmptyDOMElement()
  })

  it('switches a signed-in browser with no cookie to the account side layout and remembers it', () => {
    mockUser = { nav_mode: 'side' }

    render(<NavModeAccountSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })

  it('switches back to the top bar when the account says top and the cookie said side', () => {
    document.cookie = 'nav_mode=side; path=/'
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = { nav_mode: 'top' }

    render(<NavModeAccountSync />)

    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
    expect(document.cookie).toContain('nav_mode=top')
    expect(document.cookie).not.toContain('nav_mode=side')
  })

  it('writes nothing when the account already agrees with the layout on screen', () => {
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = { nav_mode: 'side' }

    render(<NavModeAccountSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).not.toContain('nav_mode')
  })

  it('leaves a signed-out visitor on the layout their cookie chose', () => {
    document.cookie = 'nav_mode=side; path=/'
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = null

    render(<NavModeAccountSync />)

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

    render(<NavModeAccountSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })

  it('follows the account when its saved mode changes after load (another device, a save)', () => {
    mockUser = { nav_mode: 'top' }
    const { rerender } = render(<NavModeAccountSync />)
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)

    mockUser = { nav_mode: 'side' }
    rerender(<NavModeAccountSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })

  // A control may move the layout ahead of its own save. A profile refetch
  // that still carries the old value (same mode, new object) must not undo it.
  it('does not undo a layout change when a refetch repeats the same saved mode', () => {
    mockUser = { nav_mode: 'top' }
    const { rerender } = render(<NavModeAccountSync />)

    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    mockUser = { nav_mode: 'top' }
    rerender(<NavModeAccountSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
  })

  it('applies the account when a visitor signs in on this page', () => {
    const { rerender } = render(<NavModeAccountSync />)
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)

    mockUser = { nav_mode: 'side' }
    rerender(<NavModeAccountSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
  })

  it('keeps the layout when the viewer signs out', () => {
    mockUser = { nav_mode: 'side' }
    const { rerender } = render(<NavModeAccountSync />)

    mockUser = null
    rerender(<NavModeAccountSync />)

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(document.cookie).toContain('nav_mode=side')
  })
})
