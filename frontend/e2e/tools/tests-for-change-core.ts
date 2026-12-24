import { CI_CHECKS } from './ci-checks'
import { matchesAny } from './path-globs'
import { directImportersOf, escapeRegExp, goTestNames, importersOf, namingAny, type SourceFile } from './source-readers'

/**
 * Splits the checks of a change by where they run: the closest tests here,
 * the fast checks on the pull request, the whole suites on main. Pure: the
 * caller reads git and the file system and hands the results in.
 */

export interface Change {
  /** Repository paths the change touches, deleted ones included. */
  changed: readonly string[]
  /** Whether a repository path exists now. */
  exists: (path: string) => boolean
  /** Every test file and everything under frontend/e2e, with its text. */
  sources: readonly SourceFile[]
}

export interface Step {
  why: string
  command: string
}

export interface Plan {
  /** Tests to choose from before a push. */
  steps: Step[]
  /** What the pull request checks, so nobody runs it here. */
  onPullRequest: string[]
  /** Changed code no test here covers. */
  untested: string[]
}

const TEST_FILE = /\.(test|spec)\.(ts|tsx|mts|js|mjs)$|_test\.go$/
const SCRIPT = /\.(ts|tsx|mts|js|jsx|mjs)$/
const SPEC = /^frontend\/e2e\/(.+\.spec\.ts)$/
const UNIT_TEST = /^frontend\/(?!e2e\/.*\.spec\.).+\.test\.(ts|tsx)$/
const CODE = /^(frontend|backend)\/.*\.(go|ts|tsx|mts|js|jsx|mjs)$/
const MIGRATIONS = ['backend/db/migrations/**']
/** Holds the list every table with a users foreign key must be on. */
const USER_FK_TEST = 'backend/internal/api/handlers/admin/test_fixtures_allowlist_test.go'
const SPEC_MAP_TEST = 'frontend/e2e/tools/tests-for-change.test.ts'

/** Quotes an argument for a POSIX shell when it holds more than plain path characters. */
export function shellArg(value: string): string {
  return /^[A-Za-z0-9_./:@%+=,-]+$/.test(value) ? value : `'${value.replaceAll("'", `'\\''`)}'`
}

const args = (values: readonly string[]) => values.map(shellArg).join(' ')
const folderOf = (path: string) => path.slice(0, path.lastIndexOf('/'))

/** The specs a change calls for, as paths under frontend/e2e/. */
export function specsFor(changed: readonly string[], map: Record<string, readonly string[]>, e2e: readonly SourceFile[] = []): string[] {
  const sources = changed.filter(p => !TEST_FILE.test(p))
  const helpers = sources.filter(p => p.startsWith('frontend/e2e/helpers/'))
  const edited = [...changed, ...importersOf(helpers, e2e)].flatMap(p => SPEC.exec(p)?.[1] ?? [])
  const covering = Object.keys(map).filter(spec => sources.some(p => matchesAny(p, map[spec])))
  return [...new Set([...covering, ...edited])].sort()
}

/**
 * The test files closest to a changed file: itself when it is a test, else the
 * ones named after it, else the ones that import it. A file many tests use
 * has its own test, and the rest of its users are main's to run.
 */
export function closestTests(path: string, sources: readonly SourceFile[]): string[] {
  const go = path.endsWith('.go')
  const tests = sources.filter(s => (go ? s.path.endsWith('_test.go') : UNIT_TEST.test(s.path)))
  if (tests.some(t => t.path === path)) return [path]
  const stem = escapeRegExp(path.replace(/\.\w+$/, ''))
  const named = new RegExp(go ? `^${stem}(_\\w+)?_test\\.go$` : `^${stem}(\\.[\\w-]+)*\\.test\\.tsx?$`)
  const own = tests.filter(t => named.test(t.path)).map(t => t.path)
  return own.length || go ? own : directImportersOf(path, tests)
}

/** One command per package, naming the tests of the given files. */
function goCommands(files: readonly string[], sources: readonly SourceFile[]): string[] {
  const byDir = new Map<string, Set<string>>()
  for (const { path, text } of sources.filter(s => files.includes(s.path))) {
    const names = byDir.get(folderOf(path)) ?? new Set<string>()
    goTestNames(text).forEach(n => names.add(n))
    byDir.set(folderOf(path), names)
  }
  return [...byDir]
    .filter(([, names]) => names.size)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([dir, names]) => `(cd backend && go test -run '^(${[...names].sort().join('|')})$' ${shellArg(dir.replace(/^backend/, '.'))})`)
}

export function planTests(change: Change, map: Record<string, readonly string[]>): Plan {
  const { changed, exists, sources } = change
  const present = changed.filter(exists)
  const closest = new Map(present.filter(p => CODE.test(p) && !SPEC.test(p)).map(p => [p, closestTests(p, sources)]))
  const readers = namingAny(changed, sources)
  const near = [...new Set([...closest.values()].flat().concat(readers))].sort()
  const steps: Step[] = []

  const unit = near.filter(p => UNIT_TEST.test(p))
  // A map glob can name one file, so its removal fails the map's own test.
  if (changed.some(p => /^(frontend|backend)\//.test(p) && !exists(p)) && !unit.includes(SPEC_MAP_TEST)) unit.push(SPEC_MAP_TEST)
  if (unit.length) steps.push({ why: 'unit tests', command: `(cd frontend && bunx vitest run ${args(unit.map(p => p.slice('frontend/'.length)))})` })
  if (changed.some(p => p.startsWith('frontend/') && SCRIPT.test(p))) {
    steps.push({ why: 'guard tests, which walk the frontend source (seconds)', command: 'bash frontend/scripts/guard-tests.sh' })
  }

  const go = near.filter(p => p.endsWith('_test.go'))
  if (changed.some(p => matchesAny(p, MIGRATIONS))) go.push(USER_FK_TEST)
  for (const command of goCommands(go, sources)) steps.push({ why: 'Go tests', command })

  const specs = specsFor(changed.filter(p => !SPEC.test(p) || exists(p)), map, sources.filter(s => s.path.startsWith('frontend/e2e/')))
  if (specs.length) {
    steps.push({ why: 'browser specs that reach a changed path: only the ones whose flow you changed', command: `(cd frontend && bun run test:e2e ${args(specs.map(s => `e2e/${s}`))})` })
  }

  const covered = Object.values(map).flat()
  const untested = [...closest].filter(([p, tests]) => !tests.length && !TEST_FILE.test(p) && !matchesAny(p, covered)).map(([p]) => p)
  return { steps, onPullRequest: pullRequestChecks(changed), untested }
}

function pullRequestChecks(changed: readonly string[]): string[] {
  const checks: string[] = []
  if (changed.some(p => p.startsWith('frontend/'))) checks.push('frontend types and lint')
  if (changed.some(p => p.startsWith('backend/'))) checks.push('Go build and lint')
  checks.push(...CI_CHECKS.filter(c => changed.some(p => matchesAny(p, c.globs))).map(c => c.why))
  if (changed.some(p => p.startsWith('scripts/'))) checks.push('script self-tests')
  return checks
}

export function renderPlan({ steps, onPullRequest, untested }: Plan): string {
  const lines = steps.length
    ? ['# RUN HERE: only the tests of the behaviour you changed. Pick from these; drop any that does not exercise it.', '', ...steps.flatMap(s => [`# ${s.why}`, s.command, ''])]
    : ['# RUN HERE: nothing. No local test covers this change.', '']
  if (untested.length) lines.push('# No test is named after these, imports them or maps to them; check them by hand:', ...untested.map(p => `#   ${p}`), '')
  if (onPullRequest.length) lines.push('# THE PULL REQUEST CHECKS, so do not run here:', ...onPullRequest.map(c => `#   ${c}`), '# A stale generated file fails there: if you changed its source, regenerate it and commit it first.', '')
  lines.push('# MAIN RUNS every unit, Go and browser test after the merge.')
  return lines.join('\n')
}
