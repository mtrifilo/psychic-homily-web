import { execFileSync } from 'node:child_process'
import { readdirSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { matchesAny } from './path-globs'
import { SHARED, SPEC_MAP } from './spec-map'
import { type GoPackage, goPackagesFor, planTests, renderPlan, shellArg, specsFor } from './tests-for-change-core'

const E2E = resolve(__dirname, '..')

const commands = (changed: string[], goPackages: GoPackage[] | null = null, exists: (p: string) => boolean = () => true) =>
  planTests({ changed, exists, goPackages }, SPEC_MAP, SHARED).steps.map(s => s.command)

describe('the spec map', () => {
  it('has an entry for every browser spec and none for a missing one', () => {
    const specs = readdirSync(E2E, { recursive: true, encoding: 'utf8' }).filter(f => f.endsWith('.spec.ts'))
    expect(Object.keys(SPEC_MAP).sort()).toEqual(specs.sort())
  })

  it('has no glob that matches no tracked file', () => {
    const tracked = execFileSync('git', ['ls-files', '-z', 'frontend', 'backend'], { cwd: join(E2E, '../..'), encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }).split('\0')
    const globs = [...new Set([...Object.values(SPEC_MAP).flat(), ...SHARED])]
    expect(globs.filter(glob => !tracked.some(path => matchesAny(path, [glob])))).toEqual([])
  })
})

describe('browser specs', () => {
  it.each([
    ['frontend/app/radio/[station-slug]/page.tsx', 'pages/radio.spec.ts'],
    ['frontend/app/page.tsx', 'pages/home.spec.ts'],
    ['frontend/app/shows/[slug]/page.tsx', 'pages/show-detail.spec.ts'],
    ['frontend/e2e/pages/cursor.spec.ts', 'pages/cursor.spec.ts'],
  ])('%s selects %s', (path, spec) => {
    expect(specsFor([path], SPEC_MAP)).toContain(spec)
  })

  it('a unit test selects none', () => {
    expect(specsFor(['frontend/features/radio/api.test.ts'], SPEC_MAP)).toEqual([])
  })

  it('shared code runs the smoke set, not every spec', () => {
    expect(commands(['frontend/lib/api.ts'])).toContain('cd frontend && bun run test:e2e --grep @smoke')
    expect(specsFor(['frontend/lib/api.ts'], SPEC_MAP)).toEqual([])
  })

  it('names page code no spec covers', () => {
    const plan = planTests({ changed: ['frontend/app/blog/page.tsx'], exists: () => true, goPackages: null }, SPEC_MAP, SHARED)
    expect(plan.noSpec).toEqual(['frontend/app/blog/page.tsx'])
    expect(renderPlan(plan)).toContain('#   frontend/app/blog/page.tsx')
  })
})

describe('unit tests', () => {
  it('asks vitest for the tests related to each changed file, and the guards', () => {
    const out = commands(['frontend/features/settings/sections.ts'])
    expect(out).toContain('cd frontend && bunx vitest related --run features/settings/sections.ts')
    expect(out).toContain('bash frontend/scripts/guard-tests.sh')
  })

  it('leaves out a deleted file and quotes a route folder', () => {
    const out = commands(['frontend/app/shows/[slug]/page.tsx', 'frontend/lib/gone.ts'], null, p => !p.includes('gone'))
    expect(out).toContain("cd frontend && bunx vitest related --run 'app/shows/[slug]/page.tsx'")
  })

  it('runs everything when the test setup changed', () => {
    const out = commands(['frontend/test/setup.ts', 'frontend/lib/api.ts'])
    expect(out).toContain('cd frontend && bun run test:run')
    expect(out.some(c => c.includes('vitest related'))).toBe(false)
  })
})

describe('Go packages', () => {
  const packages: GoPackage[] = [
    { importPath: 'm/a', dir: 'backend/a', imports: [] },
    { importPath: 'm/b', dir: 'backend/b', imports: ['m/a'] },
    { importPath: 'm/c', dir: 'backend/c', imports: ['m/b'] },
  ]

  it('takes the changed package and its direct importers', () => {
    expect(goPackagesFor(['backend/a/x.go'], packages)).toEqual(['./a', './b'])
  })

  it('gives a data file to the package above it', () => {
    expect(goPackagesFor(['backend/c/testdata/deep/x.json'], packages)).toEqual(['./c'])
  })

  it.each(['backend/db/migrations/1_x.up.sql', 'backend/go.mod', 'backend/internal/services/contracts/auth.go', 'backend/deleted/x.go'])('%s means the whole suite', path => {
    expect(goPackagesFor([path], packages)).toBeNull()
  })

  it('a document outside every package tests nothing', () => {
    expect(goPackagesFor(['backend/README.md'], packages)).toEqual([])
  })
})

describe('generated files and scripts', () => {
  it('checks types and mocks for a contract, and order for a migration', () => {
    const out = commands(['backend/internal/services/contracts/auth.go', 'backend/db/migrations/1_x.up.sql'], [])
    expect(out).toContain('cd frontend && bun run api:types:check')
    expect(out.some(c => c.includes('go generate'))).toBe(true)
    expect(out).toContain('bash scripts/check_migration_timestamps.sh origin/main')
  })

  it("runs a changed script's self-test when it has one", () => {
    expect(commands(['scripts/a.sh', 'scripts/b.sh'], null, p => p === 'scripts/a_test.sh')).toEqual(['bash scripts/a_test.sh', 'bash scripts/check_shell.sh'])
  })

  it('a document alone needs nothing', () => {
    expect(renderPlan(planTests({ changed: ['README.md'], exists: () => true, goPackages: null }, SPEC_MAP, SHARED))).toContain('No local test')
  })
})

it('shellArg leaves plain paths alone and quotes the rest', () => {
  expect(shellArg('a/b-c.ts')).toBe('a/b-c.ts')
  expect(shellArg("a/(x)/it's.ts")).toBe(`'a/(x)/it'\\''s.ts'`)
})
