/**
 * Finds tests tied to a changed file by something other than an import: they
 * name it in a string and read it as text, or they walk the source tree.
 */

export interface SourceFile {
  /** Repository path. */
  path: string
  text: string
}

export const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

/**
 * Whether the source holds a string that names the path: the whole path or
 * its last segments, after any leading "../" or "${dir}/".
 */
export function namesPath(text: string, path: string): boolean {
  const base = path.slice(path.lastIndexOf('/') + 1)
  if (!text.includes(base)) return false
  const literals = text.matchAll(new RegExp(`['"\`]([^'"\`\\n]*${escapeRegExp(base)})['"\`]`, 'g'))
  for (const [, literal] of literals) {
    const tail = literal.replace(/^.*\}\//, '').replace(/^(?:\.{0,2}\/)+/, '')
    if (path === tail || path.endsWith(`/${tail}`)) return true
  }
  return false
}

/** The files among `sources` that name any of the paths, the paths themselves left out. */
export function namingAny(paths: readonly string[], sources: readonly SourceFile[]): string[] {
  const changed = new Set(paths)
  return sources.filter(s => !changed.has(s.path) && paths.some(p => namesPath(s.text, p))).map(s => s.path)
}

export interface GoTreeWalk {
  /** Repository path of the test's folder. */
  dir: string
  /** The tests in the file, or null when they cannot be named one by one. */
  tests: string[] | null
}

/** Go tests that read other packages' source, so any Go change can fail them. */
export function goTreeWalks(sources: readonly SourceFile[]): GoTreeWalk[] {
  return sources
    .filter(s => /^backend\/internal\/.+_test\.go$/.test(s.path) && /filepath\.Walk(?:Dir)?\(|os\.ReadDir\((?!"\."\))/.test(s.text))
    .map(s => {
      const tests = [...s.text.matchAll(/^func (Test\w+)\(\w+ \*testing\.T\)/gm)].map(m => m[1])
      const inSuite = /^func \(\w+ \*?\w+\) Test/m.test(s.text)
      return { dir: s.path.slice(0, s.path.lastIndexOf('/')), tests: tests.length && !inSuite ? tests : null }
    })
}

/** The files that import any of the paths by a relative import, directly or through each other. */
export function importersOf(paths: readonly string[], sources: readonly SourceFile[]): string[] {
  const reached = new Set(paths)
  const imports = sources.map(s => ({ path: s.path, targets: relativeImports(s) }))
  for (let grew = true; grew; ) {
    grew = false
    for (const { path, targets } of imports) {
      if (reached.has(path) || !targets.some(t => reached.has(`${t}.ts`) || reached.has(`${t}/index.ts`) || reached.has(t))) continue
      reached.add(path)
      grew = true
    }
  }
  return [...reached].filter(p => !paths.includes(p))
}

function relativeImports({ path, text }: SourceFile): string[] {
  const folder = path.split('/').slice(0, -1)
  return [...text.matchAll(/\b(?:from|import)\s*\(?\s*['"](\.[^'"]*)['"]/g)].map(([, specifier]) => {
    const segments = [...folder]
    for (const part of specifier.split('/')) {
      if (part === '..') segments.pop()
      else if (part !== '.' && part) segments.push(part)
    }
    return segments.join('/')
  })
}
