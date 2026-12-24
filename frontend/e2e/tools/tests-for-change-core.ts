import { CI_CHECKS } from './ci-checks'
import { matchesAny } from './path-globs'
import { directImportersOf, escapeRegExp, goSuiteMethods, goSuiteStarter, goTestNames, hasBuildTag, importersOf, namingAny, type SourceFile } from './source-readers'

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
  /** The text of the pull request workflow, without its comments. */
  ci: string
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
  /** Changed files no test could be picked for by name or import. */
  untested: string[]
}

const TEST_FILE = /\.(test|spec)\.(ts|tsx|mts|js|mjs)$|_test\.go$/
const SCRIPT = /\.(ts|tsx|mts|js|jsx|mjs)$/
const SPEC = /^frontend\/e2e\/(.+\.spec\.ts)$/
const UNIT_TEST = /^frontend\/(?!e2e\/.*\.spec\.).+\.test\.(ts|tsx)$/
const CODE = /^(frontend|backend)\/.*\.(go|ts|tsx|mts|js|jsx|mjs)$/
/** Data a Go package embeds or reads. */
const GO_DATA = /^backend\/(?:internal|cmd)\/.+(?<!\.go|\.md)$/
const MIGRATIONS = ['backend/db/migrations/**']
/** Holds the list every table with a users foreign key must be on. */
const USER_FK_TEST = 'backend/internal/api/handlers/admin/test_fixtures_allowlist_test.go'
const CI_WORKFLOW = '.github/workflows/ci.yml'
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
  const tests = sources.filter(s => (go ? s.path.endsWith('_test.go') && !hasBuildTag(s.text) : UNIT_TEST.test(s.path)))
  if (tests.some(t => t.path === path)) return [path]
  const stem = escapeRegExp(path.replace(/\.\w+$/, ''))
  const named = new RegExp(go ? `^${stem}(_\\w+)?_test\\.go$` : `^${stem}(\\.[\\w-]+)*\\.test\\.tsx?$`)
  const own = tests.filter(t => named.test(t.path)).map(t => t.path)
  return own.length || go ? own : directImportersOf(path, tests)
}

/**
 * One command per package for the plain tests of the given files and one per
 * suite for its methods: a -run pattern's second part filters every test the
 * first part names. `unnamed` holds the files no command covers in full.
 */
function goCommands(files: readonly string[], sources: readonly SourceFile[]): { commands: string[]; unnamed: string[] } {
  const plain = new Map<string, Set<string>>()
  const suites = new Map<string, { dir: string; starter: string; methods: Set<string> }>()
  const unnamed: string[] = []
  for (const { path, text } of sources.filter(s => files.includes(s.path))) {
    const dir = folderOf(path)
    const names = new Set(goTestNames(text))
    const siblings = sources.filter(s => s.path.endsWith('_test.go') && folderOf(s.path) === dir).map(s => s.text)
    let complete = true
    for (const [type, methods] of goSuiteMethods(text)) {
      const starter = goSuiteStarter(type, siblings)
      if (!starter) {
        complete = false
        continue
      }
      names.delete(starter)
      const key = `${dir} ${starter}`
      const suite = suites.get(key) ?? { dir, starter, methods: new Set<string>() }
      methods.forEach(m => suite.methods.add(m))
      suites.set(key, suite)
    }
    if (!complete || (!names.size && !goSuiteMethods(text).size)) unnamed.push(path)
    if (names.size) plain.set(dir, new Set([...(plain.get(dir) ?? []), ...names]))
  }
  const oneOf = (names: Iterable<string>) => `^(${[...names].sort().join('|')})$`
  const command = (dir: string, run: string) => `(cd backend && go test -run '${run}' ${shellArg(dir.replace(/^backend/, '.'))})`
  return {
    commands: [...[...plain].map(([dir, names]) => command(dir, oneOf(names))), ...[...suites.values()].map(s => command(s.dir, `^${s.starter}$/${oneOf(s.methods)}`))].sort(),
    unnamed,
  }
}

export function planTests(change: Change, map: Record<string, readonly string[]>): Plan {
  const { changed, exists, sources } = change
  const present = changed.filter(exists)
  const closest = new Map(present.filter(p => CODE.test(p) && !SPEC.test(p)).map(p => [p, closestTests(p, sources)]))
  // The planner's own test names paths as examples.
  const readable = sources.filter(s => s.path !== SPEC_MAP_TEST && !hasBuildTag(s.text))
  const readers = namingAny(changed, readable)
  const near = [...new Set([...closest.values()].flat().concat(readers))].sort()
  const steps: Step[] = []

  const unit = near.filter(p => UNIT_TEST.test(p))
  // This command's own test reads ci.yml, and a map glob can name one file, so its removal fails it.
  if (changed.some(p => p === CI_WORKFLOW || (/^(frontend|backend)\//.test(p) && !exists(p))) && !unit.includes(SPEC_MAP_TEST)) unit.push(SPEC_MAP_TEST)
  if (unit.length) steps.push({ why: 'unit tests', command: `(cd frontend && bunx vitest run ${args(unit.map(p => p.slice('frontend/'.length)))})` })
  if (changed.some(p => p.startsWith('frontend/') && SCRIPT.test(p))) {
    steps.push({ why: 'guard tests, which walk the frontend source (seconds)', command: 'bash frontend/scripts/guard-tests.sh' })
  }

  const go = near.filter(p => p.endsWith('_test.go'))
  if (changed.some(p => matchesAny(p, MIGRATIONS))) go.push(USER_FK_TEST)
  const { commands, unnamed } = goCommands(go, sources)
  for (const command of commands) steps.push({ why: 'Go tests', command })
  const selfTests = selfTestsOf(changed, exists)
  for (const test of selfTests.filter(t => !change.ci.includes(t))) steps.push({ why: 'script self-test, which CI does not run', command: `bash ${shellArg(test)}` })

  const specs = specsFor(changed.filter(p => !SPEC.test(p) || exists(p)), map, sources.filter(s => s.path.startsWith('frontend/e2e/')))
  if (specs.length) {
    steps.push({ why: 'browser specs that reach a changed path: only the ones whose flow you changed', command: `(cd frontend && bun run test:e2e ${args(specs.map(s => `e2e/${s}`))})` })
  }

  // A browser spec can stand in for a page's unit test, never for a Go test.
  const covered = (p: string) => !p.endsWith('.go') && matchesAny(p, Object.values(map).flat())
  const data = present.filter(p => GO_DATA.test(p) && !namingAny([p], readable).length)
  const untested = [...closest].filter(([p, tests]) => (tests.length ? tests.some(t => unnamed.includes(t)) : !covered(p))).map(([p]) => p)
  return { steps, onPullRequest: pullRequestChecks(changed, selfTests.some(t => change.ci.includes(t))), untested: [...untested, ...data].sort() }
}

/** The self-tests of the changed scripts: x_test.sh for x.sh. */
const selfTestsOf = (changed: readonly string[], exists: (path: string) => boolean) => [
  ...new Set(changed.filter(p => /^scripts\/.+\.sh$/.test(p)).map(p => p.replace(/(?:_test)?\.sh$/, '_test.sh')).filter(exists)),
]

function pullRequestChecks(changed: readonly string[], selfTested: boolean): string[] {
  const checks: string[] = []
  if (changed.some(p => p.startsWith('frontend/'))) checks.push('frontend types and lint')
  if (changed.some(p => p.startsWith('backend/'))) checks.push('Go build and lint')
  checks.push(...CI_CHECKS.filter(c => changed.some(p => matchesAny(p, c.globs))).map(c => c.why))
  if (selfTested) checks.push('script self-tests')
  return checks
}

export function renderPlan({ steps, onPullRequest, untested }: Plan): string {
  const lines = steps.length
    ? ['# RUN HERE: only the tests of the behaviour you changed. Pick from these; drop any that does not exercise it.', '', ...steps.flatMap(s => [`# ${s.why}`, s.command, ''])]
    : ['# RUN HERE: nothing. No test was found by name or import.', '']
  if (untested.length) lines.push('# NO TEST FOUND by name or import. Look in the same folder for one that covers your change:', ...untested.map(p => `#   ${p}`), '')
  if (onPullRequest.length) lines.push('# THE PULL REQUEST CHECKS, so do not run here:', ...onPullRequest.map(c => `#   ${c}`), '# A stale generated file fails there: if you changed its source, regenerate it and commit it first.', '')
  lines.push('# MAIN RUNS every unit, Go and browser test after the merge.')
  return lines.join('\n')
}
