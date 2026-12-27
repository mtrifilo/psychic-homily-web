/**
 * A glob over repository paths: `**` spans directories (and `/**` matches
 * zero or more of them), `*` and `?` stay inside one segment, `{a,b}` is a
 * choice. Nothing else is special.
 */
export function globToRegExp(glob: string): RegExp {
  const cached = compiled.get(glob)
  if (cached) return cached
  const re = compile(glob)
  compiled.set(glob, re)
  return re
}

// Globs come from a few committed files, so the cache stays small.
const compiled = new Map<string, RegExp>()

function compile(glob: string): RegExp {
  let out = ''
  let i = 0
  let inChoice = false
  while (i < glob.length) {
    const c = glob[i]
    if (c === '*' && glob[i + 1] === '*') {
      const slashAfter = glob[i + 2] === '/'
      if (slashAfter) {
        out += '(?:.*/)?'
        i += 3
      } else {
        out += '.*'
        i += 2
      }
      continue
    }
    if (c === '*') out += '[^/]*'
    else if (c === '?') out += '[^/]'
    else if (c === '{' && !inChoice) {
      out += '(?:'
      inChoice = true
    } else if (c === '}' && inChoice) {
      out += ')'
      inChoice = false
    } else if (c === ',' && inChoice) out += '|'
    else out += c.replace(/[.+^$()|[\]\\]/g, '\\$&')
    i++
  }
  if (inChoice) throw new Error(`glob ${glob} has an unclosed {`)
  return new RegExp(`^${out}$`)
}

export function matchesAny(path: string, globs: readonly string[]): boolean {
  return globs.some(g => globToRegExp(g).test(path))
}
