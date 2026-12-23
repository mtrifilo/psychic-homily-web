import { matchesAny } from './path-globs'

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
  /** Changed pages, features and components no browser spec covers. */
  noSpec: string[]
}

const TEST_FILE = /\.(test|spec)\.(ts|tsx|mts|js|mjs)$|_test\.go$/
const SCRIPT = /\.(ts|tsx|mts|js|jsx|mjs)$/
const SPEC = /^frontend\/e2e\/(.+\.spec\.ts)$/

/** A change here can alter any unit test, and no import leads back to it. A dependency change always shows in bun.lock. */
const UNIT_WIDE = ['frontend/{vitest.config.mts,bun.lock,tsconfig.json}', 'frontend/test/**']
/** Likewise for the Go suite; a migration or a contract reaches packages by the database or a mock. */
const GO_WIDE = ['backend/{go.mod,go.sum}', 'backend/db/migrations/**', 'backend/internal/services/contracts/**', 'backend/internal/testutil/**']
const API_SURFACE = ['backend/internal/api/**', 'backend/internal/services/contracts/**', 'backend/internal/models/**']
const MOCKS = ['backend/internal/services/contracts/**', 'backend/internal/api/handlers/gen/**', 'backend/internal/api/handlers/shared/testhelpers/mocks_gen.go']
const PAGE_CODE = ['frontend/{app,components,features}/**']

/** Quotes an argument for a POSIX shell when it holds more than plain path characters. */
export function shellArg(value: string): string {
  return /^[A-Za-z0-9_./:@%+=,-]+$/.test(value) ? value : `'${value.replaceAll("'", `'\\''`)}'`
}

const args = (values: readonly string[]) => values.map(shellArg).join(' ')

/** The specs a change calls for, as paths under frontend/e2e/. */
export function specsFor(changed: readonly string[], map: Record<string, readonly string[]>): string[] {
  const sources = changed.filter(p => !TEST_FILE.test(p))
  const edited = new Set(changed.map(p => SPEC.exec(p)?.[1]))
  return Object.keys(map)
    .filter(spec => edited.has(spec) || sources.some(p => matchesAny(p, map[spec])))
    .sort()
}

/**
 * The Go packages to test: each changed package and those that import it
 * directly. Null means the whole suite: the change is one no import shows, or
 * a changed file belongs to no listed package.
 */
export function goPackagesFor(changed: readonly string[], packages: readonly GoPackage[]): string[] | null {
  if (changed.some(p => matchesAny(p, GO_WIDE))) return null
  const byDir = new Map(packages.map(p => [p.dir, p]))
  const own = new Set<string>()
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
    if (owner) own.add(owner.importPath)
    else if (path.endsWith('.go')) return null
  }
  return packages
    .filter(p => own.has(p.importPath) || p.imports.some(i => own.has(i)))
    .map(p => p.dir.replace(/^backend/, '.'))
    .sort()
}

export function planTests(change: Change, map: Record<string, readonly string[]>, shared: readonly string[]): Plan {
  const { changed, exists } = change
  const steps: Step[] = []
  const add = (why: string, command: string) => steps.push({ why, command })
  const touches = (globs: readonly string[]) => changed.some(p => matchesAny(p, globs))
  const frontend = changed.filter(p => p.startsWith('frontend/'))
  const backend = changed.filter(p => p.startsWith('backend/'))
  const code = frontend.filter(p => SCRIPT.test(p))

  if (code.length || touches(UNIT_WIDE)) {
    add('frontend types', 'cd frontend && bun run typecheck')
    add('frontend lint', 'cd frontend && bun run lint')
  }
  if (touches(UNIT_WIDE)) {
    add('every unit test: the test setup or a dependency changed', 'cd frontend && bun run test:run')
  } else {
    const related = code.filter(p => exists(p) && !SPEC.test(p)).map(p => p.slice('frontend/'.length))
    if (related.length) add('unit tests that import a changed file', `cd frontend && bunx vitest related --run ${args(related)}`)
    if (frontend.length) add('guard tests, which read the source tree and so import nothing', 'bash frontend/scripts/guard-tests.sh')
  }

  const specs = specsFor(changed, map)
  if (specs.length) add('browser specs that cover a changed path', `cd frontend && bun run test:e2e ${args(specs.map(s => `e2e/${s}`))}`)
  if (changed.some(p => !TEST_FILE.test(p) && matchesAny(p, shared))) {
    add('the @smoke browser set: nearly every page uses a changed path', 'cd frontend && bun run test:e2e --grep @smoke')
  }

  if (backend.some(p => /\.(go|mod|sum|sql)$/.test(p))) add('the whole Go build', 'cd backend && go build ./...')
  if (backend.some(p => p.endsWith('.go'))) add('Go lint', 'cd backend && golangci-lint run --config=.golangci.yml ./...')
  if (change.goPackages) {
    const packages = goPackagesFor(backend, change.goPackages)
    if (packages === null) add('every Go test: this change reaches packages no import shows', 'cd backend && go test ./...')
    else if (packages.length) add('Go tests of the changed packages and their direct importers', `cd backend && go test ${args(packages)}`)
  }
  if (touches(API_SURFACE)) add('generated API types are current', 'cd frontend && bun run api:types:check')
  if (touches(MOCKS)) add('generated mocks are current', 'cd backend && go generate ./... && git diff --exit-code -- internal/api/handlers/shared/testhelpers/mocks_gen.go')
  if (touches(['backend/db/migrations/**'])) {
    for (const check of ['timestamps', 'lock_timeout']) add(`migration ${check.replace('_', ' ')}`, `bash scripts/check_migration_${check}.sh origin/main`)
  }

  const scripts = changed.filter(p => /^scripts\/[^/]+\.sh$/.test(p))
  for (const test of new Set(scripts.map(p => (p.endsWith('_test.sh') ? p : p.replace(/\.sh$/, '_test.sh'))))) {
    if (exists(test)) add('the self-test of a changed script', `bash ${shellArg(test)}`)
  }
  if (changed.some(p => p.endsWith('.sh'))) add('shell lint', 'bash scripts/check_shell.sh')
  if (touches(['cli/**'])) add('the ph CLI', 'cd cli && bun run typecheck && bun test < /dev/null')

  const covered = Object.values(map).flat().concat(shared)
  const noSpec = changed.filter(p => matchesAny(p, PAGE_CODE) && SCRIPT.test(p) && !TEST_FILE.test(p) && !matchesAny(p, covered))
  return { steps, noSpec }
}

export function renderPlan(plan: Plan): string {
  const lines = plan.steps.length ? plan.steps.flatMap(s => [`# ${s.why}`, s.command, '']) : ['# No local test covers this change.', '']
  if (plan.noSpec.length) lines.push('# No browser spec covers these; check them by hand:', ...plan.noSpec.map(p => `#   ${p}`), '')
  return lines.join('\n')
}
