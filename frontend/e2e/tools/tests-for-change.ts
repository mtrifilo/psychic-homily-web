// Prints the commands that test the current change: what the branch changed
// since it left the base (default origin/main), uncommitted and untracked
// files included. It runs none of them, so each can go through the machine's
// heavy-command lock. Run each from the repository root.
//
//   cd frontend && bun run tests:for-change [base]

import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { SHARED, SPEC_MAP } from './spec-map'
import { GO_LIST_FORMAT, parseGoList, planTests, renderPlan } from './tests-for-change-core'

/** The files planTests reads: see Change.sources. */
const SOURCES = /(?:\.test\.tsx?|_test\.go)$|^frontend\/e2e\/.*\.ts$|^scripts\/.*\.sh$/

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
    // -e lists a package that does not build; the build step reports why.
    goPackages: changed.some(p => p.startsWith('backend/'))
      ? parseGoList(run('go', ['list', '-e', '-f', GO_LIST_FORMAT, './...'], join(root, 'backend')), root)
      : null,
    sources: [...paths(['ls-files', '-z']), ...untracked]
      .filter(p => SOURCES.test(p) && exists(p))
      .map(path => ({ path, text: readFileSync(join(root, path), 'utf8') })),
  },
  SPEC_MAP,
  SHARED
)
console.log(`# ${changed.length} changed file(s) since ${base}. Run from ${root}`)
if (run('git', ['status', '--porcelain'], root)) console.log('# Commit first: the migration and shell checks do not see uncommitted files.')
console.log(`\n${renderPlan(plan)}`)
