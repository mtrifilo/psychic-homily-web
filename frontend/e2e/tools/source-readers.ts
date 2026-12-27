/**
 * Finds the tests tied to a changed file: they import it, or they name it in a
 * string and read it as text.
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

/** The top-level tests of a Go file. */
export const goTestNames = (text: string): string[] => [...text.matchAll(/^func (Test\w*)\(\w+ \*testing\.T\)/gm)].map(m => m[1]).filter(n => n !== 'TestMain')

/** The testify suite methods of a Go file, by suite type. */
export function goSuiteMethods(text: string): Map<string, string[]> {
  const byType = new Map<string, string[]>()
  for (const [, type, name] of text.matchAll(/^func \(\w+ \*?(\w+)\) (Test\w*)\(\)/gm)) byType.set(type, [...(byType.get(type) ?? []), name])
  return byType
}

/** The top-level test that starts a suite type; it can live in any file of the package. */
export function goSuiteStarter(type: string, texts: readonly string[]): string | undefined {
  const starts = new RegExp(`suite\\.Run\\(\\w+, (?:new\\(${type}\\)|&${type}\\{)`)
  return texts
    .flatMap(text => text.split(/^(?=func )/m))
    .filter(body => starts.test(body))
    .flatMap(goTestNames)[0]
}

/** A file with a build tag is not compiled in by a plain `go test`. */
export const hasBuildTag = (text: string) => /^\/\/go:build /m.test(text)

/** The files that import any of the paths, directly or through each other. */
export function importersOf(paths: readonly string[], sources: readonly SourceFile[]): string[] {
  const reached = new Set(paths.map(moduleOf))
  const found: string[] = []
  const imports = sources.map(s => ({ path: s.path, name: moduleOf(s.path), targets: importsOf(s) }))
  for (let grew = true; grew; ) {
    grew = false
    for (const { path, name, targets } of imports) {
      if (reached.has(name) || !targets.some(t => reached.has(t))) continue
      reached.add(name)
      found.push(path)
      grew = true
    }
  }
  return found
}

/** The files that import the path themselves. */
export function directImportersOf(path: string, sources: readonly SourceFile[]): string[] {
  const name = moduleOf(path)
  return sources.filter(s => s.path !== path && importsOf(s).includes(name)).map(s => s.path)
}

/** A path as an import names it: no extension and no trailing /index. */
const moduleOf = (path: string) => path.replace(/\.(ts|tsx|mts|js|jsx|mjs)$/, '').replace(/\/index$/, '')

/** What a file imports relatively or through the frontend's "@/" alias. */
function importsOf({ path, text }: SourceFile): string[] {
  const folder = path.split('/').slice(0, -1)
  return [...text.matchAll(/\b(?:from|import)\s*\(?\s*['"]((?:\.|@\/)[^'"]*)['"]/g)].map(([, specifier]) => {
    const segments = specifier.startsWith('@/') ? ['frontend'] : [...folder]
    for (const part of specifier.replace(/^@\//, '').split('/')) {
      if (part === '..') segments.pop()
      else if (part !== '.' && part) segments.push(part)
    }
    return moduleOf(segments.join('/'))
  })
}
