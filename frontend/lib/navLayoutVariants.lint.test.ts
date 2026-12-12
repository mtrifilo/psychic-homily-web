import { describe, it, expect } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'

/**
 * Source guard for the nav layout variants (app/globals.css).
 *
 * `nav-top:` and `nav-side:` follow the layout a browser CHOSE, which holds at
 * every width. The chosen layout is on screen only from `xl`: below that the
 * bottom tab bar is the nav in both. A class that uses either variant without
 * a breakpoint of `xl` or wider therefore restyles phones and tablets for
 * everyone who chose that layout, and nothing else would catch it: the layout
 * tests pin the two navs' own classes, not every use of the variants.
 *
 * Scans app/, components/, features/ and lib/ (.ts and .tsx, tests excluded)
 * and app/globals.css as raw text, comments included, so an example in a
 * comment has to be right as well.
 */

const FRONTEND = path.resolve(__dirname, '..')

// Breakpoints at which the chosen desktop layout is on screen.
const DESKTOP = ['xl', '2xl']

/** Class tokens that use a nav layout variant with no desktop breakpoint. */
function unguardedUses(source: string): string[] {
  const tokens = source.match(/[^\s'"`]+/g) ?? []
  return tokens.filter(token => {
    const parts = token.split(':')
    const variants = parts.slice(0, -1)
    // A variant with nothing after it is prose naming the variant, not a use.
    const isUse = /^[a-z[-]/.test(parts.at(-1) ?? '')
    const usesLayout = variants.includes('nav-top') || variants.includes('nav-side')
    return isUse && usesLayout && !variants.some(v => DESKTOP.includes(v))
  })
}

const sourceFiles = [
  'app/globals.css',
  ...['app', 'components', 'features', 'lib']
    .flatMap(dir =>
      fs
        .readdirSync(path.join(FRONTEND, dir), { recursive: true, encoding: 'utf8' })
        .map(f => path.join(dir, f).split(path.sep).join('/'))
    )
    .filter(f => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f)),
]

describe('nav layout variants carry a desktop breakpoint', () => {
  it('finds a use without one, and passes the guarded forms', () => {
    expect(unguardedUses('hidden nav-side:flex')).toEqual(['nav-side:flex'])
    expect(unguardedUses('className="md:nav-top:hidden"')).toEqual(['md:nav-top:hidden'])
    expect(unguardedUses('nav-side:left-[var(--sidebar-width)]')).toHaveLength(1)
    expect(unguardedUses('hidden xl:nav-side:flex 2xl:nav-top:block')).toEqual([])
    expect(unguardedUses('hover:xl:nav-top:underline')).toEqual([])
    // Prose that names a variant without using it.
    expect(unguardedUses('the `nav-top` / `nav-side` variants; `nav-side:` alone')).toEqual([])
  })

  it('sees the two navs that switch on the layout', () => {
    const used = sourceFiles.filter(file =>
      /nav-(top|side):/.test(fs.readFileSync(path.join(FRONTEND, file), 'utf8'))
    )
    expect(used).toEqual(
      expect.arrayContaining([
        'components/layout/Sidebar.tsx',
        'components/layout/nav/PrimaryNav.tsx',
      ])
    )
  })

  it('has no use below the desktop breakpoint anywhere in the app', () => {
    const offenders = sourceFiles.flatMap(file =>
      unguardedUses(fs.readFileSync(path.join(FRONTEND, file), 'utf8')).map(
        token => `${file}: ${token}`
      )
    )
    expect(offenders).toEqual([])
  })
})
