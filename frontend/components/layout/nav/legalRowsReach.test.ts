import { describe, it, expect } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'

/**
 * The Account sheet's legal rows (Cookie preferences, Privacy, Terms) are the
 * phone entry to them on routes that hide the site footer below `xl`, so every
 * route must render the BottomTabBar that hosts the sheet. That holds while:
 * - app/layout.tsx is the only layout that renders the document
 *   (`<AppDocument>`, whose file holds the `<html>` tag), so every route
 *   renders inside it;
 * - it renders `{children}` inside SiteFrame, and so does the not-found
 *   document, `app/global-not-found.tsx`;
 * - SiteFrame renders `{children}` inside AppShell;
 * - AppShell renders the BottomTabBar for every visitor (AppShell.test.tsx);
 * - the sheet renders the rows for every viewer on any pathname
 *   (BottomTabBar.test.tsx).
 * This file checks the first three over the source tree. `global-error.tsx` is
 * the one other document Next can render; it replaces the root layout on an
 * unrecoverable error and renders no chrome at all.
 */

const APP = path.resolve(__dirname, '..', '..', '..', 'app')
const LAYOUT_COMPONENTS = path.resolve(__dirname, '..')

function layoutFiles(dir: string): string[] {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) return layoutFiles(full)
    return /^(layout|template)\.tsx?$/.test(entry.name) ? [full] : []
  })
}

describe('phone reach of the Account sheet legal rows', () => {
  it('renders the document only from the root layout', () => {
    const documentLayouts = layoutFiles(APP)
      .filter(file => /<(html|AppDocument)[\s>]/.test(fs.readFileSync(file, 'utf8')))
      .map(file => path.relative(APP, file))
    expect(documentLayouts).toEqual(['layout.tsx'])
  })

  it.each([
    ['the root layout', path.join(APP, 'layout.tsx'), 'SiteFrame', '{children}'],
    ['the not-found document', path.join(APP, 'global-not-found.tsx'), 'SiteFrame', '<NotFound />'],
    ['SiteFrame', path.join(LAYOUT_COMPONENTS, 'SiteFrame.tsx'), 'AppShell', '{children}'],
  ])('%s renders its page inside the shell', (_where, file, wrapper, page) => {
    const source = fs.readFileSync(file, 'utf8')
    const wrapped = source.match(new RegExp(`<${wrapper}>([\\s\\S]*?)</${wrapper}>`))
    expect(wrapped, `${file} must wrap the page in <${wrapper}>`).not.toBeNull()
    expect(wrapped![1]).toContain(page)
  })
})
