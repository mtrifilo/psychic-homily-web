import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { CI_CHECKS, NOT_FOR_A_CHANGE } from './ci-checks'
import { matchesAny } from './path-globs'
import type { SourceFile } from './source-readers'
import { SHARED, SPEC_MAP } from './spec-map'
import { type GoPackage, goPackagesFor, parseGoList, planTests, renderPlan, shellArg, specsFor } from './tests-for-change-core'

const E2E = resolve(__dirname, '..')
const ROOT = join(E2E, '../..')

const commands = (changed: string[], goPackages: GoPackage[] | null = null, exists: (p: string) => boolean = () => true, sources: SourceFile[] = []) =>
  planTests({ changed, exists, goPackages, sources }, SPEC_MAP, SHARED).steps.map(s => s.command)

describe('the spec map', () => {
  it('has an entry for every browser spec and none for a missing one', () => {
    const specs = readdirSync(E2E, { recursive: true, encoding: 'utf8' }).filter(f => f.endsWith('.spec.ts'))
    expect(Object.keys(SPEC_MAP).sort()).toEqual(specs.sort())
  })

  it('has no glob that matches no tracked file', () => {
    const tracked = execFileSync('git', ['ls-files', '-z'], { cwd: ROOT, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }).split('\0')
    const globs = [...new Set([...Object.values(SPEC_MAP).flat(), ...SHARED, ...CI_CHECKS.flatMap(c => c.globs)])]
    expect(globs.filter(glob => !tracked.some(path => matchesAny(path, [glob])))).toEqual([])
  })
})

describe('browser specs', () => {
  it.each([
    ['frontend/app/radio/[station-slug]/page.tsx', 'pages/radio.spec.ts'],
    ['frontend/app/page.tsx', 'pages/home.spec.ts'],
    ['frontend/app/shows/[slug]/page.tsx', 'pages/show-detail.spec.ts'],
    ['frontend/e2e/pages/cursor.spec.ts', 'pages/cursor.spec.ts'],
    ['frontend/e2e/pages/not-in-the-map-yet.spec.ts', 'pages/not-in-the-map-yet.spec.ts'],
    ['frontend/proxy.ts', 'pages/private-collection-owner.spec.ts'],
    ['backend/internal/services/catalog/show.go', 'admin/pending-shows.spec.ts'],
  ])('%s selects %s', (path, spec) => {
    expect(specsFor([path], SPEC_MAP)).toContain(spec)
  })

  it('a unit test selects none', () => {
    expect(specsFor(['frontend/features/radio/api.test.ts'], SPEC_MAP)).toEqual([])
  })

  it('shared code runs the smoke set, not every spec', () => {
    expect(commands(['frontend/lib/api.ts'])).toContain('(cd frontend && bun run test:e2e --grep @smoke)')
    expect(specsFor(['frontend/lib/api.ts'], SPEC_MAP)).toEqual([])
  })

  it('names page code no spec covers', () => {
    const plan = planTests({ changed: ['frontend/app/blog/page.tsx'], exists: () => true, goPackages: null, sources: [] }, SPEC_MAP, SHARED)
    expect(plan.noSpec).toEqual(['frontend/app/blog/page.tsx'])
    expect(renderPlan(plan)).toContain('#   frontend/app/blog/page.tsx')
  })
})

describe('unit tests', () => {
  it('asks vitest for the tests related to each changed file, and the guards', () => {
    const out = commands(['frontend/features/settings/sections.ts'])
    expect(out).toContain('(cd frontend && bunx vitest related --run features/settings/sections.ts)')
    expect(out).toContain('bash frontend/scripts/guard-tests.sh')
  })

  it('leaves out a deleted file, checks the map for it and quotes a route folder', () => {
    const out = commands(['frontend/app/shows/[slug]/page.tsx', 'frontend/lib/gone.ts'], null, p => !p.includes('gone'))
    expect(out).toContain("(cd frontend && bunx vitest related --run 'app/shows/[slug]/page.tsx' e2e/tools/tests-for-change.test.ts)")
  })

  it('does not run every unit test for a new package.json script', () => {
    expect(commands(['frontend/package.json', 'frontend/lib/api.ts'])).toContain('(cd frontend && bunx vitest related --run lib/api.ts)')
  })

  it.each(['frontend/test/setup.ts', 'frontend/vitest.config.mts', 'frontend/bun.lock'])('%s leaves the whole suite to main and still tests the other files', path => {
    const plan = planTests({ changed: [path, 'frontend/lib/api.ts'], exists: () => true, goPackages: null, sources: [] }, SPEC_MAP, SHARED)
    expect(plan.steps.map(s => s.command)).toContain('(cd frontend && bunx vitest related --run lib/api.ts)')
    expect(plan.steps.map(s => s.command)).toContain('(cd frontend && bun run typecheck)')
    expect(renderPlan(plan)).toContain('can reach all of the frontend unit suite. Do not run that here')
  })
})

it.each(['frontend/test/venueFixture.ts', 'frontend/test/appTimers.test.ts'])('%s still selects the tests related to it', path => {
  expect(commands([path])).toContain(`(cd frontend && bunx vitest related --run ${path.slice('frontend/'.length)})`)
})

describe('Go packages', () => {
  const packages: GoPackage[] = [
    { importPath: 'm/a', dir: 'backend/a', imports: [] },
    { importPath: 'm/b', dir: 'backend/b', imports: ['m/a'] },
    { importPath: 'm/c', dir: 'backend/c', imports: ['m/b'] },
  ]

  it('takes the changed package and its direct importers', () => {
    expect(goPackagesFor(['backend/a/x.go'], packages)).toEqual({ packages: ['./a', './b'], wide: false })
  })

  it('gives a data file to the package above it', () => {
    expect(goPackagesFor(['backend/c/testdata/deep/x.json'], packages)).toEqual({ packages: ['./c'], wide: false })
  })

  it.each(['backend/db/migrations/1_x.up.sql', 'backend/go.mod', 'backend/internal/services/contracts/auth.go', 'backend/deleted/x.go'])('%s can reach any package', path => {
    expect(goPackagesFor([path], packages).wide).toBe(true)
  })

  it('a wide change tests only the changed packages, and a migration the user foreign key list too', () => {
    const real: GoPackage[] = [
      { importPath: 'm/db', dir: 'backend/db', imports: [] },
      { importPath: 'm/admin', dir: 'backend/internal/api/handlers/admin', imports: [] },
      { importPath: 'm/contracts', dir: 'backend/internal/services/contracts', imports: [] },
      { importPath: 'm/user', dir: 'backend/user', imports: ['m/contracts', 'm/db'] },
    ]
    expect(goPackagesFor(['backend/db/migrations/1_x.up.sql'], real).packages).toEqual(['./db', './internal/api/handlers/admin'])
    expect(goPackagesFor(['backend/internal/services/contracts/auth.go'], real).packages).toEqual(['./internal/services/contracts'])
    const plan = planTests({ changed: ['backend/db/migrations/1_x.up.sql'], exists: () => true, goPackages: real, sources: [] }, SPEC_MAP, SHARED)
    expect(plan.steps.some(s => s.command.includes('go test') && s.command.includes('./...'))).toBe(false)
    expect(renderPlan(plan)).toContain('can reach all of the Go suite. Do not run that here')
  })

  it('a wide file takes nothing away from the other changed files', () => {
    const { packages: tested, wide } = goPackagesFor(['backend/a/x.go', 'backend/db/migrations/1_x.up.sql'], packages)
    expect(tested).toEqual(['./a', './b'])
    expect(wide).toBe(true)
  })

  it('a document outside every package tests nothing', () => {
    expect(goPackagesFor(['backend/README.md'], packages)).toEqual({ packages: [], wide: false })
  })
})

describe('generated files and scripts', () => {
  it('checks types and mocks for a contract, and order for a migration', () => {
    const out = commands(['backend/internal/services/contracts/auth.go', 'backend/db/migrations/1_x.up.sql'], [])
    expect(out).toContain('(cd frontend && bun run api:types:check)')
    expect(out.some(c => c.includes('go generate'))).toBe(true)
    expect(out).toContain('bash scripts/check_migration_timestamps.sh origin/main')
  })

  it("runs a changed script's self-test when it has one", () => {
    expect(commands(['scripts/a.sh', 'scripts/b.sh'], null, p => p === 'scripts/a_test.sh')).toEqual(['bash scripts/check_shell.sh', 'bash scripts/a_test.sh'])
  })

  it('a document alone needs nothing', () => {
    expect(renderPlan(planTests({ changed: ['README.md'], exists: () => true, goPackages: null, sources: [] }, SPEC_MAP, SHARED))).toContain('No local test')
  })
})

it('shellArg leaves plain paths alone and quotes the rest', () => {
  expect(shellArg('a/b-c.ts')).toBe('a/b-c.ts')
  expect(shellArg("a/(x)/it's.ts")).toBe(`'a/(x)/it'\\''s.ts'`)
})

describe('tests that name a changed file', () => {
  const unit = { path: 'frontend/lib/nav.test.ts', text: "readFileSync(resolve(__dirname, '../app/globals.css'), 'utf8')" }
  const other = { path: 'frontend/lib/other.test.ts', text: "readFileSync('app/other/globals.css')" }
  const legal = { path: 'backend/internal/legal/legal_test.go', text: 'const p = "../../../frontend/lib/legal.ts"' }
  const cli = { path: 'cli/test/setType.test.ts', text: 'new URL("../../backend/internal/api/handlers/catalog/show.go", import.meta.url)' }
  const sources = [unit, other, legal, cli]

  it('runs the unit tests that read a stylesheet', () => {
    expect(commands(['frontend/app/globals.css'], null, undefined, sources)).toContain('(cd frontend && bunx vitest related --run app/globals.css lib/nav.test.ts)')
  })

  it('crosses from the frontend to Go and from Go to the CLI', () => {
    expect(commands(['frontend/lib/legal.ts'], null, undefined, sources)).toContain('(cd backend && go test -timeout 14m ./internal/legal)')
    expect(commands(['backend/internal/api/handlers/catalog/show.go'], [], undefined, sources)).toContain('(cd cli && bun test test/setType.test.ts < /dev/null)')
  })
})

describe('Go tests no import shows', () => {
  const packages: GoPackage[] = [
    { importPath: 'm/internal/services/x', dir: 'backend/internal/services/x', imports: [] },
    { importPath: 'm/internal/api/handlers/shared/testhelpers', dir: 'backend/internal/api/handlers/shared/testhelpers', imports: ['m/internal/services/x'] },
    { importPath: 'm/internal/api/handlers/x', dir: 'backend/internal/api/handlers/x', imports: ['m/internal/api/handlers/shared/testhelpers'] },
  ]

  it('reaches handler tests through the shared test wiring', () => {
    expect(goPackagesFor(['backend/internal/services/x/a.go'], packages).packages).toContain('./internal/api/handlers/x')
  })

  it('names the guards that walk the backend source, one by one', () => {
    const guard = { path: 'backend/internal/services/auth/mint_test.go', text: 'func TestMint(t *testing.T) {\n\tfilepath.WalkDir(root, nil)\n}' }
    expect(commands(['backend/internal/services/x/a.go'], packages, undefined, [guard])).toContain(
      "(cd backend && go test -timeout 14m -run '^(TestMint)$' ./internal/services/auth)"
    )
  })

  it('reads go list output, a package with no imports included', () => {
    expect(parseGoList('m/a\t/r/backend/a\t  \nm/b\t/r/backend/b\tm/a fmt \n', '/r')).toEqual([
      { importPath: 'm/a', dir: 'backend/a', imports: [] },
      { importPath: 'm/b', dir: 'backend/b', imports: ['m/a', 'fmt'] },
    ])
  })
})

it('a browser test helper selects the specs that import it, through other helpers too', () => {
  const e2e = [
    { path: 'frontend/e2e/helpers/a.ts', text: '' },
    { path: 'frontend/e2e/helpers/b.ts', text: "import { a } from './a'" },
    { path: 'frontend/e2e/pages/radio.spec.ts', text: "import { b } from '../helpers/b'" },
  ]
  expect(specsFor(['frontend/e2e/helpers/a.ts'], SPEC_MAP, e2e)).toEqual(['pages/radio.spec.ts'])
})

it('names backend service code no map entry covers', () => {
  const change = { changed: ['backend/internal/services/geo/geo.go'], exists: () => true, goPackages: [], sources: [] }
  expect(planTests(change, SPEC_MAP, SHARED).noSpec).toEqual(['backend/internal/services/geo/geo.go'])
})

it.each(['scripts/lib/strip.sh', 'scripts/testdata/gate/x.json', 'backend/entry.sh'])('%s runs the self-test of the script that uses it', path => {
  const sources = [
    { path: 'scripts/gate.sh', text: 'source "$dir/lib/strip.sh"' },
    { path: 'scripts/gate_test.sh', text: 'cp "$DIR/testdata/gate/x.json" . && cp "$ROOT/backend/entry.sh" .' },
  ]
  const isSelfTest = (p: string) => p === 'scripts/gate_test.sh'
  expect(commands([path], [], isSelfTest, sources)).toContain('bash scripts/gate_test.sh')
  expect(commands(['backend/other-entry.sh'], [], isSelfTest, sources)).not.toContain('bash scripts/gate_test.sh')
})

it('knows every script CI runs', () => {
  const ci = readFileSync(join(ROOT, '.github/workflows/ci.yml'), 'utf8').replace(/^\s*#.*$/gm, '')
  const scripts = [...new Set(ci.match(/scripts\/[\w./-]+\.(?:sh|ts|mjs)/g))]
  expect(scripts.length).toBeGreaterThan(10)
  const listed = CI_CHECKS.flatMap(c => [...c.command.split(' '), ...c.globs])
  const ownSelfTest = (script: string) => script.endsWith('_test.sh') && existsSync(join(ROOT, script.replace(/_test\.sh$/, '.sh')))
  expect(scripts.filter(s => !listed.includes(s) && !NOT_FOR_A_CHANGE.includes(s) && !ownSelfTest(s))).toEqual([])
})

it('the command reads committed, edited and untracked files from git', () => {
  const repo = mkdtempSync(join(tmpdir(), 'tests-for-change-'))
  const git = (...args: string[]) => execFileSync('git', ['-c', 'user.name=t', '-c', 'user.email=t', '-c', 'commit.gpgsign=false', ...args], { cwd: repo })
  try {
    git('init', '-q', '-b', 'main')
    mkdirSync(join(repo, 'frontend/lib'), { recursive: true })
    writeFileSync(join(repo, 'frontend/lib/a.ts'), '')
    git('add', '.')
    git('commit', '-qm', 'base')
    git('checkout', '-qb', 'work')
    writeFileSync(join(repo, 'frontend/lib/b.ts'), '')
    git('add', '.')
    git('commit', '-qm', 'b')
    writeFileSync(join(repo, 'frontend/lib/a.ts'), 'edited')
    writeFileSync(join(repo, 'frontend/lib/c.ts'), '')
    const out = execFileSync('bun', [join(__dirname, 'tests-for-change.ts'), 'main'], { cwd: repo, encoding: 'utf8' })
    expect(out).toContain('vitest related --run lib/a.ts lib/b.ts lib/c.ts')
    expect(out).toContain('Commit first')
  } finally {
    rmSync(repo, { recursive: true, force: true })
  }
})
