/**
 * Which changed paths a person on stage could notice, and which feature
 * entries to run for them. Paths are repository-relative with "/" separators
 * (what git prints).
 *
 * A pull request is user-facing when at least one path it changes is: it
 * changes frontend pages, features, shared components or shared hooks and
 * utilities, or a backend
 * response or email. The rule is data (USER_FACING) so the generated feature
 * map prints exactly the rule the commands apply.
 */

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

export interface UserFacingRule {
  /** A path is user-facing when it matches one of these... */
  include: { glob: string; why: string }[]
  /** ...and none of these. */
  exclude: { glob: string; why: string }[]
  /** Paths deliberately not counted, for the record; the rule ignores this list. */
  leftOut: { paths: string; why: string }[]
}

export const USER_FACING: UserFacingRule = {
  include: [
    { glob: 'frontend/app/**', why: 'pages, layouts, route handlers and the global stylesheet' },
    { glob: 'frontend/features/**', why: 'feature components, hooks and copy' },
    { glob: 'frontend/components/**', why: 'shared components' },
    { glob: 'frontend/lib/**', why: 'shared hooks, utilities and API clients the pages and features run' },
    { glob: 'backend/internal/api/handlers/**', why: 'request handlers build every response' },
    { glob: 'backend/internal/api/routes/**', why: 'which endpoints exist and who may call them' },
    { glob: 'backend/internal/services/contracts/**', why: 'the response and service types handlers return' },
    { glob: 'backend/internal/services/notification/**', why: 'every alert and digest email (templates, subjects, links) and the inbox rows the notifications API returns' },
    { glob: 'backend/internal/services/auth/email_outbox.go', why: 'account emails (verification, sign-in, calendar steps)' },
  ],
  exclude: [
    { glob: '**/*.{test,spec}.{ts,tsx,mts,js,mjs}', why: 'tests' },
    { glob: '**/*_test.go', why: 'tests' },
    { glob: '**/{__tests__,__mocks__,testhelpers,testdata}/**', why: 'test helpers and data' },
    { glob: 'frontend/lib/**/testing/**', why: 'test helpers' },
    { glob: '**/{*.testutil,*.fixtures,test-helpers}.{ts,tsx}', why: 'test helpers' },
    { glob: '**/*Fixtures.{ts,tsx}', why: 'test fixtures' },
    { glob: '**/{mocks_gen,gen_mocks}.go', why: 'generated mocks' },
    { glob: '**/*.stories.{ts,tsx}', why: 'stories' },
    { glob: 'frontend/lib/sitemap-{monitor,prerender}/**', why: 'command-line checks run by the build or by hand; no page imports them' },
    { glob: 'frontend/lib/data-cache-budget/{check,cli,stamp}.ts', why: 'the build\'s data cache budget check; no page imports them' },
  ],
  leftOut: [
    { paths: 'frontend/types/api.d.ts', why: 'generated from the backend\'s API; the handler and contract paths of the same change already count, and counting it too would list it as uncovered on every such pull request' },
    { paths: 'frontend/{proxy.ts,next.config.ts,content/**,public/**}', why: 'redirects, build config, blog content and static files' },
    { paths: 'backend/internal/services/** (other than contracts, notification and the auth email outbox)', why: 'business logic behind the handlers, sweeps and enrichment; too broad to mean "a response changed"' },
    { paths: 'backend/{internal/models,db/migrations,cmd}/**', why: 'storage and command-line tools' },
    { paths: 'frontend/{stage-verify,e2e,e2e-hydration,scripts,test}/**, docs, CI, ios/, .claude/', why: 'tooling, tests and documents' },
  ],
}

export function isUserFacing(path: string, rule: UserFacingRule = USER_FACING): boolean {
  return matchesAny(path, rule.include.map(r => r.glob)) && !matchesAny(path, rule.exclude.map(r => r.glob))
}

/** What an entry needs for this computation: its name and the globs it covers. */
export interface Covering {
  name: string
  covers: readonly string[]
}

export interface Affected<E extends Covering> {
  /** Entries to run, each with the user-facing changed paths it covers. */
  run: { entry: E; paths: string[] }[]
  /** User-facing changed paths no entry covers. */
  uncovered: string[]
  /** Changed paths the rule does not count. */
  notUserFacing: string[]
}

/**
 * Splits changed paths into the entries they call for and the user-facing
 * paths nothing covers. Only user-facing paths select entries: a change to a
 * test or a tool runs nothing, even when an entry's glob would match it. A
 * path two entries cover runs both.
 */
export function affectedEntries<E extends Covering>(changed: readonly string[], entries: readonly E[]): Affected<E> {
  const paths = [...new Set(changed.map(p => p.trim()).filter(Boolean))].sort()
  const facing = paths.filter(p => isUserFacing(p))
  const notUserFacing = paths.filter(p => !isUserFacing(p))
  const run = entries
    .map(entry => ({ entry, paths: facing.filter(p => matchesAny(p, entry.covers)) }))
    .filter(r => r.paths.length > 0)
  const covered = new Set(run.flatMap(r => r.paths))
  return { run, uncovered: facing.filter(p => !covered.has(p)), notUserFacing }
}
