/**
 * Runs inside every page of an evidence context (Playwright serialises the
 * function, so it must not reference anything outside its own body). It
 * covers every email address the page shows, in text or in a form field, with
 * an opaque box, so neither screenshots nor video can carry an address.
 *
 * Boxes are fixed-position and recomputed from the text's client rectangles
 * once per frame after any DOM change, scroll, resize, input, or the start of
 * a CSS animation or transition (an animation frame callback runs before that
 * frame is painted). While any animation is running they are recomputed on
 * every frame, because an animation moves text without touching the DOM. A
 * 250 ms timer covers layout that moves without any of those. A redraw that
 * would draw the same boxes writes nothing. The boxes live in a closed shadow root, so redrawing
 * them does not wake the observer. Screenshots are viewport-sized; fixed boxes
 * would not line up on a full-page capture, which the driver never takes.
 *
 * window.__stageVerifyMask() redraws synchronously and returns how many boxes
 * it drew; the driver calls it right before each screenshot.
 */
export function installAddressMask(): void {
  const w = window as unknown as { __stageVerifyMask?: () => number }
  if (w.__stageVerifyMask) return
  const address = /[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}/g
  const single = new RegExp(address.source)
  let host: HTMLElement | null = null
  let layer: HTMLElement | null = null
  let drawn = ''
  let scheduled = false

  // The host sits in <html> after <body>, not inside the body React renders
  // into.
  const ensureLayer = (): HTMLElement | null => {
    if (host && host.isConnected && layer) return layer
    if (!document.body) return null
    host = document.createElement('stage-verify-mask')
    host.setAttribute('aria-hidden', 'true')
    host.style.cssText = 'position:fixed;inset:0;pointer-events:none;z-index:2147483647;display:block'
    const root = host.attachShadow({ mode: 'closed' })
    layer = document.createElement('div')
    root.appendChild(layer)
    drawn = ''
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
    const styles = rects()
      .filter(r => r.width > 0 && r.height > 0)
      .map(r => `left:${r.left - 3}px;top:${r.top - 3}px;width:${r.width + 6}px;height:${r.height + 6}px`)
    const key = styles.join('|')
    if (key !== drawn) {
      target.replaceChildren(
        ...styles.map(style => {
          const box = document.createElement('div')
          box.style.cssText = `position:fixed;${style};background:#808080;border-radius:2px`
          return box
        })
      )
      drawn = key
    }
    return styles.length
  }

  const animating = () => document.getAnimations().some(a => a.playState === 'running')

  const schedule = () => {
    if (scheduled) return
    scheduled = true
    requestAnimationFrame(function frame() {
      paint()
      if (animating()) requestAnimationFrame(frame)
      else scheduled = false
    })
  }

  // Observing from document start covers text parsed before the page's
  // scripts run, not only what React renders later.
  w.__stageVerifyMask = paint
  new MutationObserver(schedule).observe(document, {
    subtree: true,
    childList: true,
    characterData: true,
    attributes: true,
    attributeFilter: ['value', 'class', 'style', 'hidden', 'open', 'data-state'],
  })
  addEventListener('scroll', schedule, { capture: true, passive: true })
  addEventListener('resize', schedule)
  addEventListener('input', schedule, true)
  for (const type of ['animationstart', 'transitionrun', 'transitionstart']) addEventListener(type, schedule, true)
  setInterval(paint, 250)
  paint()
}
