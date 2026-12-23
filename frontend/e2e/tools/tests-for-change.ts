// Prints the commands that test the current change: what the branch changed
// since it left the base (default origin/main), uncommitted and untracked
// files included. It runs none of them, so each can go through the machine's
// heavy-command lock. Run each from the repository root.
//
//   cd frontend && bun run tests:for-change [base]

import { execFileSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import { join, relative } from 'node:path'
import { SHARED, SPEC_MAP } from './spec-map'
import { type GoPackage, planTests, renderPlan } from './tests-for-change-core'

const run = (command: string, args: string[], cwd: string) => execFileSync(command, args, { cwd, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 })

function goPackages(root: string): GoPackage[] {
  const format = '{{.ImportPath}}\t{{.Dir}}\t{{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}'
  // -e lists a package that does not build; the build step reports why.
  return run('go', ['list', '-e', '-f', format, './...'], join(root, 'backend'))
    .split('\n')
    .filter(Boolean)
    .map(line => {
      const [importPath, dir, imports] = line.split('\t')
      return { importPath, dir: relative(root, dir), imports: imports.split(' ').filter(Boolean) }
    })
}

const [base = 'origin/main', ...extra] = process.argv.slice(2)
if (extra.length || base.startsWith('-')) {
  console.error('usage: bun run tests:for-change [base]')
  process.exit(2)
}
const root = run('git', ['rev-parse', '--show-toplevel'], process.cwd()).trim()
// -z keeps git from quoting a path that holds unusual characters.
const paths = (args: string[]) => run('git', args, root).split('\0').filter(Boolean)
const fork = run('git', ['merge-base', base, 'HEAD'], root).trim()
const changed = [
  ...new Set([...paths(['diff', '--no-renames', '--name-only', '-z', fork]), ...paths(['ls-files', '--others', '--exclude-standard', '-z'])]),
].sort()

const plan = planTests(
  {
    changed,
    exists: path => existsSync(join(root, path)),
    goPackages: changed.some(p => p.startsWith('backend/')) ? goPackages(root) : null,
  },
  SPEC_MAP,
  SHARED
)
console.log(`# ${changed.length} changed file(s) since ${base}. Run from the repository root.\n`)
console.log(renderPlan(plan))
