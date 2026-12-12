import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import {
  chosenNavMode,
  isNavMode,
  parseNavMode,
  restoreRememberedNavMode,
  setNavMode,
  NAV_MODE_ATTRIBUTE,
  NAV_MODE_PRE_PAINT,
} from './nav-mode'
import { resetNavMode, stubDocumentCookie } from '@/test/navMode'

const root = document.documentElement

beforeEach(resetNavMode)

afterEach(() => {
  resetNavMode()
  vi.unstubAllGlobals()
})

describe('parseNavMode', () => {
  it("returns 'side' only for the explicit 'side' value", () => {
    expect(parseNavMode('side')).toBe('side')
  })

  it("returns 'top' for the explicit 'top' value", () => {
    expect(parseNavMode('top')).toBe('top')
  })

  // Anything missing, malformed, or stale must fall back to the default so a
  // bad stored value can never select the side layout (mirrors the backend
  // users.nav_mode CHECK).
  it.each([undefined, null, '', 'SIDE', 'sidebar', 'left', '1', 'true'])(
    'falls back to the top bar for %p',
    value => {
      expect(parseNavMode(value)).toBe('top')
    }
  )
})

describe('isNavMode', () => {
  it('accepts the two modes', () => {
    expect(isNavMode('top')).toBe(true)
    expect(isNavMode('side')).toBe(true)
  })

  // "No answer" must stay distinguishable from a choice of the top bar: an
  // account with no saved mode must not be read as having chosen it.
  it.each([undefined, null, '', 'SIDE', 'compact', 1])('rejects %p', value => {
    expect(isNavMode(value)).toBe(false)
  })
})

describe('chosenNavMode', () => {
  it('is the top bar when the document carries no attribute', () => {
    expect(chosenNavMode()).toBe('top')
  })

  it('is the side layout when the attribute says so', () => {
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    expect(chosenNavMode()).toBe('side')
  })

  it('reads any other attribute value as the top bar, as the CSS does', () => {
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'rail')
    expect(chosenNavMode()).toBe('top')
  })
})

// The cookie assertions are on the raw string setNavMode writes, and on the
// presence of each attribute rather than their order.
describe('setNavMode', () => {
  it('shows the side layout and remembers it in one call', () => {
    const writes = stubDocumentCookie()

    setNavMode('side')

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    expect(writes).toHaveLength(1)
    expect(writes[0]).toContain('nav_mode=side')
  })

  it('returns to the top bar by removing the attribute, and remembers that too', () => {
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    const writes = stubDocumentCookie()

    setNavMode('top')

    // Absent, not "top": the server HTML never carries the attribute, and the
    // top bar is what its absence means.
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
    expect(writes).toHaveLength(1)
    expect(writes[0]).toContain('nav_mode=top')
    expect(writes[0]).not.toContain('nav_mode=side')
  })

  it('writes the cookie with path, a one-year max-age, and SameSite=Lax', () => {
    const writes = stubDocumentCookie()

    setNavMode('side')

    expect(writes[0]).toContain('path=/')
    expect(writes[0]).toContain('max-age=31536000')
    expect(writes[0]).toContain('SameSite=Lax')
    // The pre-paint script must be able to read it.
    expect(writes[0]).not.toMatch(/httponly/i)
  })

  it('omits Secure over http (so local plain-HTTP dev can store it)', () => {
    vi.stubGlobal('location', { protocol: 'http:' })
    const writes = stubDocumentCookie()
    setNavMode('side')
    expect(writes[0]).not.toContain('Secure')
  })

  it('adds Secure over https', () => {
    vi.stubGlobal('location', { protocol: 'https:' })
    const writes = stubDocumentCookie()
    setNavMode('side')
    expect(writes[0]).toContain('; Secure')
  })
})

describe('NAV_MODE_PRE_PAINT', () => {
  // The statements are evaluated the way prePaint.ts runs them: in their own
  // function scope.
  function runWithCookie(cookie: string) {
    stubDocumentCookie(cookie)
    new Function(NAV_MODE_PRE_PAINT)()
  }

  it('selects the side layout when the cookie says side', () => {
    runWithCookie('nav_mode=side')
    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
  })

  it.each([
    ['first of several', 'nav_mode=side; theme=dark'],
    ['last of several', 'cookie_consent=1; nav_mode=side'],
    ['in the middle', 'a=1; nav_mode=side; b=2'],
    ['with no space after the separator', 'a=1;nav_mode=side'],
  ])('finds the cookie %s', (_where, cookie) => {
    runWithCookie(cookie)
    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
  })

  // The same rule as parseNavMode: only the exact value opts in.
  it.each([
    ['no cookie at all', ''],
    ['the top bar', 'nav_mode=top'],
    ['a longer value', 'nav_mode=sidebar'],
    ['another case', 'nav_mode=SIDE'],
    ['an empty value', 'nav_mode='],
    ['a cookie whose name only ends the same', 'x_nav_mode=side'],
    ['a cookie whose value only contains the pair', 'other=nav_mode=side'],
  ])('leaves the document alone for %s', (_what, cookie) => {
    runWithCookie(cookie)
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
  })

  // Two cookies of one name (different paths): the first is the one a server
  // parser returns, so it is the one that counts here.
  it('reads the first nav_mode pair when there are two', () => {
    runWithCookie('nav_mode=top; nav_mode=side')
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
  })

  it('reads back what setNavMode wrote', () => {
    const writes = stubDocumentCookie()
    setNavMode('side')
    root.removeAttribute(NAV_MODE_ATTRIBUTE)

    // A browser hands back only the name=value pair of what was written.
    runWithCookie(writes[0].split(';')[0])

    expect(chosenNavMode()).toBe('side')
  })

})

describe('restoreRememberedNavMode', () => {
  it('puts the side layout back on a document that lost it', () => {
    const writes = stubDocumentCookie('cookie_consent=1; nav_mode=side')

    restoreRememberedNavMode()

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
    // What is remembered is read, never rewritten.
    expect(writes).toEqual([])
  })

  // The pre-paint script and this are built from one pattern. Each cookie
  // string is run through both, so a change to either reader alone fails here.
  it.each([
    'nav_mode=side',
    'a=1;nav_mode=side',
    'nav_mode=top',
    'nav_mode=sidebar',
    'nav_mode=SIDE',
    'x_nav_mode=side',
    'other=nav_mode=side',
    'nav_mode=top; nav_mode=side',
    '',
  ])('reads %p exactly as the pre-paint script does', cookie => {
    stubDocumentCookie(cookie)
    new Function(NAV_MODE_PRE_PAINT)()
    const prePaint = root.getAttribute(NAV_MODE_ATTRIBUTE)
    root.removeAttribute(NAV_MODE_ATTRIBUTE)

    restoreRememberedNavMode()

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe(prePaint)
  })

  // Like the script, it only ever adds: a document already showing the side
  // layout is not pulled back by a cookie that says otherwise.
  it('never removes the attribute', () => {
    root.setAttribute(NAV_MODE_ATTRIBUTE, 'side')
    stubDocumentCookie('nav_mode=top')

    restoreRememberedNavMode()

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
  })

  it('leaves the document alone when its cookies cannot be read', () => {
    stubDocumentCookie(() => {
      throw new DOMException('The operation is insecure.', 'SecurityError')
    })

    expect(() => restoreRememberedNavMode()).not.toThrow()
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
  })
})

// jsdom loads no stylesheet, so the CSS half of the contract is read as text:
// the two variants must select on the attribute this module sets, and on the
// one value it sets it to.
describe('the nav-top / nav-side variants in globals.css', () => {
  const css = readFileSync(resolve(__dirname, '../app/globals.css'), 'utf8')

  it('selects the side layout from the attribute value setNavMode writes', () => {
    expect(css).toContain(
      `@custom-variant nav-side (&:where([${NAV_MODE_ATTRIBUTE}="side"] *));`
    )
  })

  it('treats every other document, with or without the attribute, as the top bar', () => {
    expect(css).toContain(
      `@custom-variant nav-top (&:where(:root:not([${NAV_MODE_ATTRIBUTE}="side"]) *));`
    )
  })
})
