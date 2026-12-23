import { CI_CHECKS } from './ci-checks'
import { matchesAny } from './path-globs'
import { escapeRegExp, goTreeWalks, importersOf, namingAny, type SourceFile } from './source-readers'

/**
 * Turns the paths a change touches into the commands that test it. Pure: the
 * caller reads git, the file system and `go list` and hands the results in.
 */

export interface Change {
  /** Repository paths the change touches, deleted ones included. */
  changed: readonly string[]
  /** Whether a repository path exists now. */
  exists: (path: string) => boolean
  /** Null when no backend file changed, so nothing needed listing. */
  goPackages: readonly GoPackage[] | null
  /** Every test file, everything under frontend/e2e and every script, with its text. */
  sources: readonly SourceFile[]
}

export interface GoPackage {
  importPath: string
  /** Repository path of the package's folder, for example backend/internal/auth. */
  dir: string
  /** Every package it imports, from its tests as well. */
  imports: readonly string[]
}

export interface Step {
  why: string
  command: string
}

export interface Plan {
  steps: Step[]
  /** Changed page, API and service code no map entry names. */
  noSpec: string[]
  /** Suites the change can reach in full. They run on main after the merge, not here. */
  mainOnly: string[]
}

/** One package per line: import path, folder and imports, tab-separated. */
export const GO_LIST_FORMAT = '{{.ImportPath}}\t{{.Dir}}\t{{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}'

export function parseGoList(output: string, root: string): GoPackage[] {
  return output
    .split('\n')
    .filter(Boolean)
    .map(line => {
      const [importPath, dir, imports] = line.split('\t')
      return { importPath, dir: dir.slice(root.length + 1), imports: imports.split(' ').filter(Boolean) }
    })
}

const TEST_FILE = /\.(test|spec)\.(ts|tsx|mts|js|mjs)$|_test\.go$/
const SCRIPT = /\.(ts|tsx|mts|js|jsx|mjs)$/
const SPEC = /^frontend\/e2e\/(.+\.spec\.ts)$/

/** A change here can alter any unit test, and no import leads back to it. A dependency change always shows in bun.lock. */
const UNIT_WIDE = ['frontend/{vitest.config.mts,bun.lock,tsconfig.json}', 'frontend/test/**']
/** Likewise for the Go suite; a migration or a contract reaches packages by the database or a mock. */
const GO_WIDE = ['backend/{go.mod,go.sum}', 'backend/db/migrations/**', 'backend/internal/services/contracts/**', 'backend/internal/testutil/**']
/** A `vitest related` run that names one of these reruns the whole suite. */
const VITEST_RERUNS_ALL = ['frontend/{package.json,vitest.config.mts,tsconfig.json}', 'frontend/test/{setup,appRouterLink}.ts']
/** CI's limit: the catalog package can pass Go's 10 minute default. */
const GO_TEST = 'go test -timeout 14m'
const MIGRATIONS = ['backend/db/migrations/**']
/** Holds the list every table with a users foreign key must be on. */
const USER_FK_TEST_DIR = 'backend/internal/api/handlers/admin'
const PAGE_CODE = ['frontend/{app,components,features}/**', 'backend/internal/{api,services}/**']
/** Handler tests build the real services through this package, so its importers test every service. */
const GO_TEST_WIRING = '/internal/api/handlers/shared/testhelpers'
const FRONTEND_TEST = /^frontend\/(?!e2e\/.*\.spec\.).+\.test\.(ts|tsx)$/
const SPEC_MAP_TEST = 'frontend/e2e/tools/tests-for-change.test.ts'

/** Quotes an argument for a POSIX shell when it holds more than plain path characters. */
export function shellArg(value: string): string {
  return /^[A-Za-z0-9_./:@%+=,-]+$/.test(value) ? value : `'${value.replaceAll("'", `'\\''`)}'`
}

const args = (values: readonly string[]) => values.map(shellArg).join(' ')

const goDir = (dir: string) => dir.replace(/^backend/, '.')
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
 * The Go packages to test: each changed package, those that import it
 * directly, and those that reach it through the shared test wiring. `wide`
 * means the change can reach any package: it is one no import shows, or a
 * changed file belongs to no listed package. A wide file adds only its own
 * package, because its importers are nearly the whole suite, which is main's to run.
 */
export function goPackagesFor(changed: readonly string[], packages: readonly GoPackage[]): { packages: string[]; wide: boolean } {
  let wide = changed.some(p => matchesAny(p, GO_WIDE))
  const byDir = new Map(packages.map(p => [p.dir, p]))
  const own = new Set<string>()
  const wideOnly = new Set<string>()
  for (const path of changed) {
    // A template or test data file belongs to the nearest package above it.
    let dir = path
    let owner: GoPackage | undefined
    while (!owner && dir.includes('/')) {
      dir = dir.slice(0, dir.lastIndexOf('/'))
      owner = byDir.get(dir)
      // A Go file's package is its own folder, so a miss is a deleted package.
      if (path.endsWith('.go')) break
    }
    if (owner) (matchesAny(path, GO_WIDE) ? wideOnly : own).add(owner.importPath)
    else if (path.endsWith('.go')) wide = true
  }
  const admin = byDir.get(USER_FK_TEST_DIR)
  if (admin && changed.some(p => matchesAny(p, MIGRATIONS))) wideOnly.add(admin.importPath)
  const near = packages.filter(p => own.has(p.importPath) || p.imports.some(i => own.has(i)))
  const wiring = near.find(p => p.importPath.endsWith(GO_TEST_WIRING))
  const reached = packages.filter(p => near.includes(p) || wideOnly.has(p.importPath) || (wiring && p.imports.includes(wiring.importPath)))
  return { packages: reached.map(p => goDir(p.dir)).sort(), wide }
}

/** Go tests that read a changed file as text, whichever part of the repository it is in. */
const goReaders = ({ changed, sources }: Pick<Change, 'changed' | 'sources'>) =>
  namingAny(changed, sources.filter(s => s.path.endsWith('_test.go')))

export function planTests(change: Change, map: Record<string, readonly string[]>, shared: readonly string[]): Plan {
  const steps = [...frontendSteps(change), ...browserSteps(change, map, shared), ...goSteps(change), ...cliSteps(change), ...checkSteps(change)]
  const unique = steps.filter((step, i) => steps.findIndex(s => s.command === step.command) === i)
  const covered = Object.values(map).flat().concat(shared)
  const noSpec = change.changed.filter(
    p => matchesAny(p, PAGE_CODE) && /\.(go|ts|tsx|mts|js|jsx|mjs)$/.test(p) && !TEST_FILE.test(p) && !matchesAny(p, covered)
  )
  const mainOnly = [
    ...(change.changed.some(p => matchesAny(p, UNIT_WIDE)) ? ['the frontend unit suite'] : []),
    ...(change.goPackages && goPackagesFor(change.changed.filter(p => p.startsWith('backend/')), change.goPackages).wide ? ['the Go suite'] : []),
  ]
  return { steps: unique, noSpec, mainOnly }
}

function frontendSteps({ changed, exists, sources }: Change): Step[] {
  const steps: Step[] = []
  const frontend = changed.filter(p => p.startsWith('frontend/'))
  const everyUnitTest = changed.some(p => matchesAny(p, UNIT_WIDE))
  if (everyUnitTest || frontend.some(p => SCRIPT.test(p) || p.endsWith('.json'))) {
    steps.push({ why: 'frontend types', command: '(cd frontend && bun run typecheck)' })
  }
  if (everyUnitTest || frontend.some(p => SCRIPT.test(p))) steps.push({ why: 'frontend lint', command: '(cd frontend && bun run lint)' })

  const related = new Set(frontend.filter(p => exists(p) && !matchesAny(p, VITEST_RERUNS_ALL) && !SPEC.test(p) && (SCRIPT.test(p) || /\.(json|css)$/.test(p))))
  for (const test of namingAny(changed, sources.filter(s => FRONTEND_TEST.test(s.path)))) related.add(test)
  // A map glob can name one backend file, so its removal fails the map's own test.
  if (changed.some(p => /^(frontend|backend)\//.test(p) && !exists(p))) related.add(SPEC_MAP_TEST)
  if (related.size) {
    const files = [...related].sort().map(p => p.slice('frontend/'.length))
    steps.push({ why: 'unit tests that import or read a changed file', command: `(cd frontend && bunx vitest related --run ${args(files)})` })
  }
  if (frontend.length) steps.push({ why: 'guard tests, which walk the frontend source', command: 'bash frontend/scripts/guard-tests.sh' })
  return steps
}

function browserSteps({ changed, exists, sources }: Change, map: Record<string, readonly string[]>, shared: readonly string[]): Step[] {
  const steps: Step[] = []
  const specs = specsFor(changed.filter(p => !SPEC.test(p) || exists(p)), map, sources.filter(s => s.path.startsWith('frontend/e2e/')))
  if (specs.length) {
    steps.push({ why: 'browser specs that cover a changed path', command: `(cd frontend && bun run test:e2e ${args(specs.map(s => `e2e/${s}`))})` })
  }
  if (changed.some(p => !TEST_FILE.test(p) && matchesAny(p, shared))) {
    steps.push({ why: 'the @smoke browser set: nearly every page uses a changed path', command: '(cd frontend && bun run test:e2e --grep @smoke)' })
  }
  return steps
}

function goSteps(change: Change): Step[] {
  const { changed, goPackages, sources } = change
  const steps: Step[] = []
  const backend = changed.filter(p => p.startsWith('backend/'))
  const goChanged = backend.some(p => p.endsWith('.go'))
  if (backend.some(p => /\.(go|mod|sum|sql)$/.test(p))) steps.push({ why: 'the whole Go build', command: '(cd backend && go build ./...)' })
  if (goChanged || backend.includes('backend/.golangci.yml')) {
    steps.push({ why: 'Go lint', command: '(cd backend && golangci-lint run --config=.golangci.yml ./...)' })
  }

  const own = goPackages ? goPackagesFor(backend, goPackages).packages : []
  const packages = new Set([...own, ...goReaders(change).map(p => goDir(folderOf(p)))])
  const walks = goChanged ? goTreeWalks(sources) : []
  for (const walk of walks) if (!walk.tests) packages.add(goDir(walk.dir))
  if (packages.size) {
    steps.push({
      why: 'Go tests of the changed packages, of those that use them and of those that read a changed file',
      command: `(cd backend && ${GO_TEST} ${args([...packages].sort())})`,
    })
  }
  const guards = walks.filter(w => w.tests && !packages.has(goDir(w.dir)))
  if (guards.length) {
    const names = [...new Set(guards.flatMap(w => w.tests ?? []))].sort()
    const dirs = [...new Set(guards.map(w => goDir(w.dir)))].sort()
    steps.push({ why: 'Go guard tests, which walk the backend source', command: `(cd backend && ${GO_TEST} -run '^(${names.join('|')})$' ${args(dirs)})` })
  }
  return steps
}

function cliSteps({ changed, sources }: Change): Step[] {
  // A change inside cli/ runs its whole suite (see CI_CHECKS).
  if (changed.some(p => p.startsWith('cli/'))) return []
  const readers = namingAny(changed, sources.filter(s => /^cli\/.+\.test\.ts$/.test(s.path)))
  if (!readers.length) return []
  return [{ why: 'ph CLI tests that read a changed file', command: `(cd cli && bun test ${args(readers.map(p => p.slice('cli/'.length)))} < /dev/null)` }]
}

function checkSteps({ changed, exists, sources }: Change): Step[] {
  const steps: Step[] = CI_CHECKS.filter(c => changed.some(p => matchesAny(p, c.globs))).map(({ why, command }) => ({ why, command }))
  const named = changed.map(p => new RegExp(`/${escapeRegExp(/^scripts\/(testdata\/[^/]+)\//.exec(p)?.[1] ?? p.slice(p.lastIndexOf('/') + 1))}(?![\\w.-])`))
  const scripts = sources.filter(s => /^scripts\/.+\.sh$/.test(s.path) && named.some(n => n.test(s.text))).map(s => s.path)
  // A gate that sources a changed file is tested by the gate's own self-test.
  const tests = [...changed, ...scripts].filter(p => /^scripts\/.+\.sh$/.test(p)).map(p => (p.endsWith('_test.sh') ? p : p.replace(/\.sh$/, '_test.sh')))
  for (const test of new Set(tests)) {
    if (exists(test)) steps.push({ why: 'the self-test of a script that is or uses a changed file', command: `bash ${shellArg(test)}` })
  }
  return steps
}

export function renderPlan(plan: Plan): string {
  const lines = plan.steps.length ? plan.steps.flatMap(s => [`# ${s.why}`, s.command, '']) : ['# No local test covers this change.', '']
  if (plan.mainOnly.length) lines.push(`# This change can reach all of ${plan.mainOnly.join(' and ')}. Do not run that here: it runs on main after the merge. Watch it there.`, '')
  if (plan.noSpec.length) lines.push('# No spec map entry names these; check them by hand:', ...plan.noSpec.map(p => `#   ${p}`), '')
  return lines.join('\n')
}
