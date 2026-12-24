// Prints the tests closest to the current change, and what the pull request and
// main run instead. The change is what the branch changed since it left the
// base (default origin/main), uncommitted and untracked files included. It runs
// nothing itself. Run each command from the repository root.
//
//   cd frontend && bun run tests:for-change [base]

import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { SPEC_MAP } from './spec-map'
import { planTests, renderPlan } from './tests-for-change-core'

/** The files planTests reads: see Change.sources. */
const SOURCES = /(?:\.test\.tsx?|_test\.go)$|^frontend\/e2e\/.*\.ts$/

const run = (command: string, args: string[], cwd: string) => execFileSync(command, args, { cwd, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 })

const [base = 'origin/main', ...extra] = process.argv.slice(2)
if (extra.length || base.startsWith('-')) {
  console.error('usage: bun run tests:for-change [base]')
  process.exit(2)
}
const root = run('git', ['rev-parse', '--show-toplevel'], process.cwd()).trim()
// -z keeps git from quoting a path that holds unusual characters.
const paths = (args: string[]) => run('git', args, root).split('\0').filter(Boolean)
const exists = (path: string) => existsSync(join(root, path))
let fork: string
try {
  fork = run('git', ['merge-base', base, 'HEAD'], root).trim()
} catch {
  // git has already said why on stderr.
  console.error(`tests:for-change: no common commit with "${base}"`)
  process.exit(1)
}
const untracked = paths(['ls-files', '--others', '--exclude-standard', '-z'])
const changed = [...new Set([...paths(['diff', '--no-renames', '--name-only', '-z', fork]), ...untracked])].sort()

const plan = planTests(
  {
    changed,
    exists,
    ci: readFileSync(join(root, '.github/workflows/ci.yml'), 'utf8').replace(/^\s*#.*$/gm, ''),
    sources: [...paths(['ls-files', '-z']), ...untracked]
      .filter(p => SOURCES.test(p) && exists(p))
      .map(path => ({ path, text: readFileSync(join(root, path), 'utf8') })),
  },
  SPEC_MAP
)
console.log(`# ${changed.length} changed file(s) since ${base}. Run from ${root}`)
console.log(`\n${renderPlan(plan)}`)
