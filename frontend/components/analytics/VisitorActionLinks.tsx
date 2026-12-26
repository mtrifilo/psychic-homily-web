'use client'

import { useEffect } from 'react'
import {
  countVisitorAction,
  visitorActionOfLink,
} from '@/lib/analytics/visitorActions'

const MIDDLE_BUTTON = 1

function countLinkClick(event: MouseEvent): void {
  // `auxclick` is also the right button's, which opens a menu and no link.
  if (event.type === 'auxclick' && event.button !== MIDDLE_BUTTON) return
  if (!(event.target instanceof Element)) return
  const link = event.target.closest<HTMLAnchorElement>('a[href]')
  const action = link && visitorActionOfLink(link)
  if (action) countVisitorAction(action)
}

/**
 * Counts clicks on the site's counted links (see lib/analytics/visitorActions),
 * wherever they render, contributors' own text included. Mounted once, in
 * AppDocument, which every page and the not-found page render.
 *
 * `click` covers the primary button with or without a modifier key, and the
 * keyboard; `auxclick` covers the middle button. A click fires one of the two,
 * never both. Two kinds of click are missed: "Open in new tab" from the
 * browser's menu, which fires neither, and a click before this has hydrated,
 * when a link already works. Captured and passive, so no handler on the page can hide a
 * click from it and it cannot change one.
 */
export default function VisitorActionLinks() {
  useEffect(() => {
    const options = { capture: true, passive: true }
    document.addEventListener('click', countLinkClick, options)
    document.addEventListener('auxclick', countLinkClick, options)
    return () => {
      document.removeEventListener('click', countLinkClick, options)
      document.removeEventListener('auxclick', countLinkClick, options)
    }
  }, [])
  return null
}
