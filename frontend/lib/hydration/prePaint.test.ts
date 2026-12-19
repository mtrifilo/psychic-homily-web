import { describe, it, expect, afterEach } from 'vitest'
import { PRE_PAINT_SCRIPT, prePaintScript } from './prePaint'
import { NAV_MODE_ATTRIBUTE, NAV_MODE_PRE_PAINT } from '@/lib/nav-mode'
import { resetNavMode, stubDocumentCookie } from '@/test/navMode'

const root = document.documentElement

afterEach(() => {
  resetNavMode()
  root.removeAttribute('data-probe')
})

describe('PRE_PAINT_SCRIPT', () => {
  it('runs the nav layout concern', () => {
    expect(PRE_PAINT_SCRIPT).toContain(NAV_MODE_PRE_PAINT)

    stubDocumentCookie('nav_mode=side')
    new Function(PRE_PAINT_SCRIPT)()

    expect(root.getAttribute(NAV_MODE_ATTRIBUTE)).toBe('side')
  })

  it('leaves the document as the server sent it when there is nothing to apply', () => {
    stubDocumentCookie('')
    new Function(PRE_PAINT_SCRIPT)()
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
  })

  // Reading document.cookie throws in a frame where cookies are blocked. The
  // script is parser-blocking in <head>: an uncaught throw there is a console
  // error on every page, and the default layout is the right result anyway.
  it('does not throw, and applies nothing, when cookies cannot be read', () => {
    stubDocumentCookie(() => {
      throw new DOMException('The operation is insecure.', 'SecurityError')
    })

    expect(() => new Function(PRE_PAINT_SCRIPT)()).not.toThrow()
    expect(root.hasAttribute(NAV_MODE_ATTRIBUTE)).toBe(false)
  })

  // One concern must not be able to stop, or leak a variable into, the next:
  // each owner writes its statements without knowing the others exist.
  it('runs a concern after one that threw, with none of its variables', () => {
    const script = prePaintScript([
      'var seen="first";throw new Error("blocked");',
      'document.documentElement.setAttribute("data-probe",typeof seen);',
    ])

    expect(() => new Function(script)()).not.toThrow()
    expect(root.getAttribute('data-probe')).toBe('undefined')
  })

  // It is written into an inline <script>: a closing tag in the payload would
  // end the element early and spill the rest into the page.
  it('cannot close its own script element', () => {
    expect(PRE_PAINT_SCRIPT.toLowerCase()).not.toContain('</script')
  })
})
