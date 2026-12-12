import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, it, expect } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { PrePaintScript } from './PrePaintScript'
import { PRE_PAINT_SCRIPT } from '@/lib/hydration/prePaint'

describe('PrePaintScript', () => {
  it('renders the pre-paint script as one plain inline script', () => {
    expect(renderToStaticMarkup(<PrePaintScript />)).toBe(
      `<script id="ph-pre-paint">${PRE_PAINT_SCRIPT}</script>`
    )
  })

  // The script decides the nav layout only if it has run before the body is
  // parsed, which is a matter of where the root layout puts it. jsdom runs no
  // inline script, so the placement is read from source. Dropped from the
  // layout, a signed-out visitor who chose the side layout never gets it
  // again; moved into <body>, every side-layout page load paints the top bar
  // first.
  it('is rendered by the root layout, inside <head>', () => {
    const layout = readFileSync(resolve(__dirname, '../../app/layout.tsx'), 'utf8')
      // A commented-out element is not rendered.
      .replace(/\{\/\*[\s\S]*?\*\/\}/g, '')
    const head = layout.slice(layout.indexOf('<head>'), layout.indexOf('</head>'))

    expect(head).toContain('<PrePaintScript />')
    expect(layout.split('<PrePaintScript />')).toHaveLength(2)
  })
})
