import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import ts from 'typescript'
import { describe, it, expect } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { PrePaintScript } from './PrePaintScript'
import { PRE_PAINT_SCRIPT } from '@/lib/hydration/prePaint'

/** For each `<name>` element in a TSX source, the tags around it, outermost
 *  first. Parsed, so an element inside a comment is not an element. */
function enclosingTags(source: string, name: string): string[][] {
  const file = ts.createSourceFile(
    'source.tsx',
    source,
    ts.ScriptTarget.Latest,
    false,
    ts.ScriptKind.TSX
  )
  const found: string[][] = []
  const visit = (node: ts.Node, tags: string[]) => {
    const tag = ts.isJsxSelfClosingElement(node)
      ? node.tagName.getText(file)
      : ts.isJsxElement(node)
        ? node.openingElement.tagName.getText(file)
        : undefined
    if (tag === name) found.push(tags)
    const inside = tag && ts.isJsxElement(node) ? [...tags, tag] : tags
    ts.forEachChild(node, child => visit(child, inside))
  }
  visit(file, [])
  return found
}

describe('PrePaintScript', () => {
  it('renders the pre-paint script as one plain inline script', () => {
    expect(renderToStaticMarkup(<PrePaintScript />)).toBe(
      `<script id="ph-pre-paint">${PRE_PAINT_SCRIPT}</script>`
    )
  })

  // The script decides the nav layout only if it has run before the body is
  // parsed, which is a matter of where the document puts it. jsdom runs no
  // inline script, so the placement is read from source. Dropped from the
  // document, a signed-out visitor who chose the side layout never gets it
  // again; moved into <body>, every side-layout page load paints the top bar
  // first.
  it('is rendered by the document, once, inside <head>', () => {
    const appDocument = readFileSync(resolve(__dirname, 'AppDocument.tsx'), 'utf8')
    expect(enclosingTags(appDocument, 'PrePaintScript')).toEqual([['html', 'head']])
  })

  it.each([
    ['in <head>', '<html><head><PrePaintScript /></head><body /></html>', [['html', 'head']]],
    ['in <body>', '<html><head /><body><PrePaintScript /></body></html>', [['html', 'body']]],
    ['commented out', '<html><head>{/* <PrePaintScript /> */}</head></html>', []],
    ['commented out, spaced', '<html><head>{ /* <PrePaintScript /> */ }</head></html>', []],
  ])('reads where an element %s sits', (_where, jsx, tags) => {
    expect(enclosingTags(`const page = ${jsx}`, 'PrePaintScript')).toEqual(tags)
  })
})
