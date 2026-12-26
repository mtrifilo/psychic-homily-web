import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { CI_CHECKS, NOT_FOR_A_CHANGE } from './ci-checks'
import { matchesAny } from './path-globs'
import type { SourceFile } from './source-readers'
import { SPEC_MAP } from './spec-map'
import { closestTests, planTests, renderPlan, shellArg, specsFor } from './tests-for-change-core'

const E2E = resolve(__dirname, '..')
const ROOT = join(E2E, '../..')

describe('the spec map', () => {
  it('has an entry for every browser spec and none for a missing one', () => {
    const specs = readdirSync(E2E, { recursive: true, encoding: 'utf8' }).filter(f => f.endsWith('.spec.ts'))
    expect(Object.keys(SPEC_MAP).sort()).toEqual(specs.sort())
  })

  it('has no glob that matches no tracked file', () => {
    const tracked = execFileSync('git', ['ls-files', '-z'], { cwd: ROOT, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }).split('\0')
    const globs = [...new Set([...Object.values(SPEC_MAP).flat(), ...CI_CHECKS.flatMap(c => c.globs)])]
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
})

const plan = (changed: string[], sources: SourceFile[] = [], exists: (p: string) => boolean = () => true) => planTests({ changed, exists, sources, ci: 'run: bash scripts/a_test.sh' }, SPEC_MAP)
const commands = (...params: Parameters<typeof plan>) => plan(...params).steps.map(s => s.command)
const file = (path: string, text = ''): SourceFile => ({ path, text })

describe('the closest unit tests', () => {
  const own = file('frontend/lib/nav.test.ts', "import { nav } from './nav'")
  const variant = file('frontend/lib/nav.mobile.test.tsx')
  const user = file('frontend/features/x/Bar.test.tsx', "import { nav } from '@/lib/nav'")

  it('are the ones named after the file, not every user of it', () => {
    expect(closestTests('frontend/lib/nav.ts', [own, variant, user])).toEqual([own.path, variant.path])
  })

  it('are the ones that import it when none is named after it', () => {
    expect(closestTests('frontend/lib/nav.ts', [user])).toEqual([user.path])
    expect(closestTests('frontend/lib/navigation.ts', [own, user])).toEqual([])
  })

  it('are a changed test itself', () => {
    expect(closestTests(own.path, [own, user])).toEqual([own.path])
  })

  it('run by path, with a route folder quoted, beside the guards', () => {
    const page = file('frontend/app/shows/[slug]/page.test.tsx')
    const out = commands(['frontend/app/shows/[slug]/page.tsx'], [page])
    expect(out).toContain("(cd frontend && bunx vitest run 'app/shows/[slug]/page.test.tsx')")
    expect(out).toContain('bash frontend/scripts/guard-tests.sh')
  })

  it('include the test of this command for a change to the workflow it reads', () => {
    expect(commands(['.github/workflows/ci.yml'])).toEqual(['(cd frontend && bunx vitest run e2e/tools/tests-for-change.test.ts)'])
  })

  it('include the spec map check for a deleted file', () => {
    expect(commands(['frontend/lib/gone.ts'], [], () => false)).toContain('(cd frontend && bunx vitest run e2e/tools/tests-for-change.test.ts)')
  })
})

describe('Go tests', () => {
  const own = file('backend/a/show_test.go', 'func TestMain(m *testing.M) {}\nfunc TestShow(t *testing.T) {\n}\nfunc (s *Suite) TestInner() {}\nfunc TestShowSuite(t *testing.T) {')
  const more = file('backend/a/show_merge_test.go', 'func TestShowMerge(t *testing.T) {')
  const other = file('backend/a/label_test.go', 'func TestLabel(t *testing.T) {')

  it('are named one by one from the files named after the changed one', () => {
    expect(commands(['backend/a/show.go'], [own, more, other])).toEqual(["(cd backend && go test -run '^(TestShow|TestShowMerge|TestShowSuite)$' ./a)"])
  })

  it('of a suite run through the test that starts it, in whichever file that is', () => {
    const starter = file('backend/a/label_test.go', 'func TestLabelSuite(t *testing.T) {\n\tif testing.Short() {\n\t}\n\tsuite.Run(t, new(LabelSuite))\n}\nfunc TestOther(t *testing.T) {\n\tsuite.Run(t, new(OtherSuite))\n}')
    const methods = file('backend/a/label_roster_test.go', 'func (s *LabelSuite) TestB() {}\nfunc (s *LabelSuite) TestA() {}\nfunc TestPlain(t *testing.T) {}')
    expect(commands(['backend/a/label_roster.go'], [starter, methods])).toEqual([
      "(cd backend && go test -run '^(TestPlain)$' ./a)",
      "(cd backend && go test -run '^TestLabelSuite$/^(TestA|TestB)$' ./a)",
    ])
    expect(plan(['backend/a/label_roster_test.go'], [methods]).untested).toEqual(['backend/a/label_roster_test.go'])
  })

  it('leave out a file with a build tag', () => {
    const tagged = file('backend/a/show_test.go', '//go:build snapshot\n\nfunc TestShow(t *testing.T) {}')
    expect(plan(['backend/a/show.go'], [tagged])).toMatchObject({ steps: [], untested: ['backend/a/show.go'] })
  })

  it('include the user foreign key list for a migration', () => {
    const list = file('backend/internal/api/handlers/admin/test_fixtures_allowlist_test.go', 'func TestAllowlist(t *testing.T) {')
    expect(commands(['backend/db/migrations/1_x.up.sql'], [list, own])).toEqual(["(cd backend && go test -run '^(TestAllowlist)$' ./internal/api/handlers/admin)"])
  })
})

describe('tests that name a changed file', () => {
  const unit = file('frontend/lib/nav.test.ts', "readFileSync(resolve(__dirname, '../app/globals.css'), 'utf8')")
  const other = file('frontend/lib/other.test.ts', "readFileSync('app/other/globals.css')")
  const legal = file('backend/internal/legal/legal_test.go', 'const p = "../../../frontend/lib/legal.ts"\nfunc TestLegal(t *testing.T) {')

  it('run for a stylesheet and across the language border', () => {
    expect(commands(['frontend/app/globals.css'], [unit, other])).toContain('(cd frontend && bunx vitest run lib/nav.test.ts)')
    expect(commands(['frontend/lib/legal.ts'], [legal])).toContain("(cd backend && go test -run '^(TestLegal)$' ./internal/legal)")
  })
})

describe('what does not run here', () => {
  it.each([
    ['frontend/lib/api.ts', 'frontend types and lint'],
    ['backend/a/show.go', 'Go build and lint'],
    ['backend/internal/services/contracts/auth.go', 'generated mocks are current'],
    ['backend/db/migrations/1_x.up.sql', 'migration order'],
    ['cli/src/a.ts', 'the ph CLI'],
    ['scripts/a.sh', 'script self-tests'],
    ['scripts/a_test.sh', 'script self-tests'],
  ])('%s leaves "%s" to the pull request', (path, check) => {
    expect(plan([path]).onPullRequest).toContain(check)
  })

  it('no change prints a whole suite, a type check, a lint or a build', () => {
    const wide = ['frontend/test/setup.ts', 'frontend/bun.lock', 'frontend/lib/api.ts', 'backend/go.mod', 'backend/internal/services/contracts/auth.go', 'backend/db/migrations/1_x.up.sql', 'backend/internal/testutil/postgres.go']
    expect(commands(wide).filter(c => /typecheck|lint|go build|generate|\.\/\.\.\.|test:run|@smoke/.test(c))).toEqual([])
  })

  it('a document needs nothing here, though the test of this command names one', () => {
    const own = file('frontend/e2e/tools/tests-for-change.test.ts', "'README.md'")
    expect(renderPlan(plan(['README.md'], [own]))).toContain('RUN HERE: nothing')
  })
})

it('runs a script self-test here only when CI does not', () => {
  expect(commands(['scripts/a.sh'])).toEqual([])
  expect(plan(['scripts/b.sh'])).toMatchObject({ steps: [{ command: 'bash scripts/b_test.sh' }], onPullRequest: ['shell lint'] })
})

it('names Go code a browser spec covers, and embedded data, when no Go test is found', () => {
  const paths = ['backend/internal/services/catalog/show.go', 'backend/internal/services/geo/data/cities.tsv']
  const own = file('frontend/e2e/tools/tests-for-change.test.ts', paths.map(p => `'${p}'`).join())
  expect(plan(paths, [own]).untested).toEqual(paths)
})

it('names changed code that no test covers', () => {
  const geo = plan(['backend/internal/services/geo/geo.go', 'frontend/app/blog/page.tsx'])
  expect(geo.untested).toEqual(['backend/internal/services/geo/geo.go', 'frontend/app/blog/page.tsx'])
  expect(renderPlan(geo)).toContain('#   frontend/app/blog/page.tsx')
})

it('shellArg leaves plain paths alone and quotes the rest', () => {
  expect(shellArg('a/b-c.ts')).toBe('a/b-c.ts')
  expect(shellArg("a/(x)/it's.ts")).toBe(`'a/(x)/it'\\''s.ts'`)
})

it('a browser test helper selects the specs that import it, through other helpers too', () => {
  const e2e = [
    { path: 'frontend/e2e/helpers/a.ts', text: '' },
    { path: 'frontend/e2e/helpers/b.ts', text: "import { a } from './a'" },
    { path: 'frontend/e2e/pages/radio.spec.ts', text: "import { b } from '../helpers/b'" },
  ]
  expect(specsFor(['frontend/e2e/helpers/a.ts'], SPEC_MAP, e2e)).toEqual(['pages/radio.spec.ts'])
})

it('knows every script CI runs', () => {
  const ci = readFileSync(join(ROOT, '.github/workflows/ci.yml'), 'utf8').replace(/^\s*#.*$/gm, '')
  const scripts = [...new Set(ci.match(/scripts\/[\w./-]+\.(?:sh|ts|mjs)/g))]
  expect(scripts.length).toBeGreaterThan(10)
  const listed = CI_CHECKS.flatMap(c => [...(c.scripts ?? []), ...c.globs])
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
    mkdirSync(join(repo, '.github/workflows'), { recursive: true })
    writeFileSync(join(repo, '.github/workflows/ci.yml'), '')
    git('add', '.')
    git('commit', '-qm', 'base')
    git('checkout', '-qb', 'work')
    writeFileSync(join(repo, 'frontend/lib/b.test.ts'), '')
    git('add', '.')
    git('commit', '-qm', 'b')
    writeFileSync(join(repo, 'frontend/lib/a.ts'), 'edited')
    writeFileSync(join(repo, 'frontend/lib/c.test.ts'), "import { a } from './a'")
    const out = execFileSync('bun', [join(__dirname, 'tests-for-change.ts'), 'main'], { cwd: repo, encoding: 'utf8' })
    expect(out).toContain('3 changed file(s)')
    expect(out).toContain('vitest run lib/b.test.ts lib/c.test.ts')
  } finally {
    rmSync(repo, { recursive: true, force: true })
  }
})
