/**
 * Runs inside every page of an evidence context (Playwright serialises the
 * function, so it must not reference anything outside its own body). It
 * covers every email address the page shows, in text or in a form field, with
 * an opaque box, so neither screenshots nor video can carry an address.
 *
 * Boxes are fixed-position and recomputed from the text's client rectangles on
 * every DOM change, scroll, resize and input, in the same frame as the change
 * (a mutation observer callback and scroll events both run before the next
 * paint), and on a 250 ms timer for layout that moves without either. The
 * boxes live in a closed shadow root, so redrawing them does not wake the
 * observer. Screenshots are viewport-sized; fixed boxes would not line up on
 * a full-page capture, which the driver therefore never takes.
 *
 * window.__stageVerifyMask() redraws synchronously and returns how many boxes
 * it drew; the driver calls it right before each screenshot.
 */
export function installAddressMask(): void {
  const w = window as unknown as { __stageVerifyMask?: () => number }
  if (w.__stageVerifyMask) return
  const address = /[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}/g
  const single = /[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}/
  let host: HTMLElement | null = null
  let layer: HTMLElement | null = null

  // The host is a child of <html> after <body>, outside the tree React
  // hydrates, so adding it mid-parse cannot cause a hydration mismatch.
  const ensureLayer = (): HTMLElement | null => {
    if (host && host.isConnected && layer) return layer
    if (!document.body) return null
    host = document.createElement('stage-verify-mask')
    host.setAttribute('aria-hidden', 'true')
    host.style.cssText = 'position:fixed;inset:0;pointer-events:none;z-index:2147483647;display:block'
    const root = host.attachShadow({ mode: 'closed' })
    layer = document.createElement('div')
    root.appendChild(layer)
    document.documentElement.appendChild(host)
    return layer
  }

  const rects = (): DOMRect[] => {
    const out: DOMRect[] = []
    if (!document.body) return out
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const text = node.nodeValue
      if (!text || text.indexOf('@') < 0) continue
      address.lastIndex = 0
      for (let m = address.exec(text); m; m = address.exec(text)) {
        const range = document.createRange()
        range.setStart(node, m.index)
        range.setEnd(node, m.index + m[0].length)
        for (const r of Array.from(range.getClientRects())) out.push(r)
      }
    }
    for (const el of Array.from(document.querySelectorAll('input, textarea'))) {
      const field = el as HTMLInputElement
      if (single.test(field.value || '') || single.test(field.placeholder || '')) out.push(field.getBoundingClientRect())
    }
    return out
  }

  const paint = (): number => {
    const target = ensureLayer()
    if (!target) return 0
    const boxes = rects()
      .filter(r => r.width > 0 && r.height > 0)
      .map(r => {
        const box = document.createElement('div')
        box.style.cssText = `position:fixed;left:${r.left - 3}px;top:${r.top - 3}px;width:${r.width + 6}px;height:${r.height + 6}px;background:#808080;border-radius:2px`
        return box
      })
    target.replaceChildren(...boxes)
    return boxes.length
  }

  // Observing from document start covers text parsed before the page's
  // scripts run, not only what React renders later.
  w.__stageVerifyMask = paint
  new MutationObserver(() => paint()).observe(document, {
    subtree: true,
    childList: true,
    characterData: true,
    attributes: true,
    attributeFilter: ['value', 'class', 'style', 'hidden', 'open'],
  })
  addEventListener('scroll', () => paint(), { capture: true, passive: true })
  addEventListener('resize', () => paint())
  addEventListener('input', () => paint(), true)
  setInterval(paint, 250)
  paint()
}
