/**
 * The commands behind cli.ts. Exit status (EXIT):
 *  0 every check passed;
 *  1 a check, step or invariant failed, or the deadline passed;
 *  2 nothing could be checked: refused (bad arguments, forbidden target, no
 *    bypass, sign-in failed, wrong admin flag) or challenged by the Vercel
 *    firewall;
 *  3 the driver itself crashed.
 */
import { existsSync, readdirSync, readFileSync, realpathSync, writeFileSync } from 'node:fs'
import { dirname, isAbsolute, join, resolve } from 'node:path'
import { parseArgs } from 'node:util'
import { BYPASS_ENV, FIREWALL_CHALLENGE } from './bypass'
import { entryRoles, entrySequences, loadEntries, type Entry } from './entry'
import { Redactor } from './redact'
import { Refusal } from './refusal'
import { runAll, type RunFacts, type RunSpec, type Theme, type ViewportWidth } from './session'
import { goMinter } from './signin'
import { parseStepList, ROLES, type Role, type Step } from './steps'
import { resolveTarget } from './targets'

const REPO_ROOT = resolve(__dirname, '..', '..')

export const EXIT = { pass: 0, failed: 1, unchecked: 2, crashed: 3 } as const

const USAGE = `usage:
  bun stage-verify/cli.ts shoot    --target stage|local --role R [--role R] --path /p [--path /q] --out DIR [options]
  bun stage-verify/cli.ts steps    --target stage|local --role R [--role R] --file STEPS.json --out DIR [options]
  bun stage-verify/cli.ts entry    NAME --target stage|local [--role R] --out DIR [options]
  bun stage-verify/cli.ts validate
  bun stage-verify/cli.ts list
roles: visitor, user, admin
options:
  --themes light,dark       themes to capture (default both)
  --viewports 1440,390      widths to capture (default both)
  --video                   record a video of every run
  --headed                  visible browser with WebGL (needed for /atlas)
  --timeout-ms N            per-step timeout (default 10000)
  --deadline-s N            whole-command deadline (default 540)
  --pace-ms N               minimum gap between page loads (default 1500)
  --backend-dir DIR         checkout backend/ that mints stage links (default this checkout's)
  --worktree DIR            worktree whose dispatch stack is the local target (default this checkout)`

const OPTIONS = {
  target: { type: 'string' },
  role: { type: 'string', multiple: true },
  path: { type: 'string', multiple: true },
  file: { type: 'string' },
  out: { type: 'string' },
  themes: { type: 'string', default: 'light,dark' },
  viewports: { type: 'string', default: '1440,390' },
  video: { type: 'boolean', default: false },
  headed: { type: 'boolean', default: false },
  'timeout-ms': { type: 'string', default: '10000' },
  // Under the ten minutes an agent's foreground command may take, so the
  // driver ends and writes its facts before the caller kills it.
  'deadline-s': { type: 'string', default: '540' },
  'pace-ms': { type: 'string', default: '1500' },
  'backend-dir': { type: 'string' },
  worktree: { type: 'string' },
  help: { type: 'boolean', default: false },
} as const

type Values = ReturnType<typeof parseArgs<{ options: typeof OPTIONS; allowPositionals: true; strict: true }>>['values']

function listOf<T extends string>(raw: string, allowed: readonly T[], what: string): T[] {
  const items = raw.split(',').map(s => s.trim()).filter(Boolean)
  const bad = items.filter(i => !allowed.includes(i as T))
  if (!items.length || bad.length) throw new Refusal(`--${what} takes ${allowed.join(',')}; got ${raw}`)
  return [...new Set(items)] as T[]
}

function intOption(raw: string, what: string, min: number, max: number): number {
  const n = Number(raw)
  if (!Number.isInteger(n) || n < min || n > max) throw new Refusal(`--${what} must be an integer from ${min} to ${max}`)
  return n
}

function roles(raw: string[] | undefined): Role[] {
  if (!raw?.length) throw new Refusal('give at least one --role (visitor, user or admin)')
  return listOf(raw.join(','), ROLES, 'role')
}

function insideGitCheckout(dir: string): string | null {
  let current = dir
  for (;;) {
    if (existsSync(join(current, '.git'))) return current
    const parent = dirname(current)
    if (parent === current) return null
    current = parent
  }
}

/**
 * The evidence folder belongs to this run alone: absolute, outside any git
 * checkout (so evidence cannot be committed by accident) and new or empty (so
 * two runs never mix their files).
 */
export function checkOutDir(raw: string | undefined): string {
  if (!raw || !isAbsolute(raw)) throw new Refusal('--out must be an absolute path to a new or empty folder')
  const out = resolve(raw)
  let existing = out
  while (!existsSync(existing)) existing = dirname(existing)
  const checkout = insideGitCheckout(realpathSync(existing))
  if (checkout) throw new Refusal(`--out is inside the git checkout ${checkout}; use your scratchpad`)
  if (existsSync(out) && readdirSync(out).length) throw new Refusal(`--out ${out} is not empty; every run gets its own folder`)
  return out
}

function slug(path: string): string {
  const s = path.replace(/[?#].*$/, '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')
  return s.slice(0, 60) || 'home'
}

interface Plan {
  specs: RunSpec[]
  entry: Entry | null
}

function matrix(role: Role, phase: string, steps: Step[], themes: Theme[], widths: ViewportWidth[]): RunSpec[] {
  return themes.flatMap(theme => widths.map(width => ({ role, phase, theme, width, steps })))
}

/**
 * Reach + checks run in every theme and width; transitions and refusals run
 * once, in the first theme, at the width they name or else the first width,
 * because they test navigation, not layout. A named width is a property of
 * the steps (they use chrome shown only there), so it wins over --viewports.
 */
export function entryPlan(entry: Entry, only: Role[] | null, themes: Theme[], widths: ViewportWidth[]): RunSpec[] {
  const allowed = entryRoles(entry)
  const chosen = only ?? allowed
  const unknown = chosen.filter(r => !allowed.includes(r))
  if (unknown.length) throw new Refusal(`${entry.name} has no runs for ${unknown.join(', ')}; it covers ${allowed.join(', ')}`)
  return entrySequences(entry).flatMap(({ phase, roles: phaseRoles, steps, everyLayout, viewport }) =>
    phaseRoles.filter(r => chosen.includes(r)).flatMap(role =>
      everyLayout ? matrix(role, phase, steps, themes, widths) : matrix(role, phase, steps, themes.slice(0, 1), [viewport ?? widths[0]])
    )
  )
}

/**
 * The phase of each --path: its position and a slug, so two paths can never
 * share file names (a slug alone drops the query and the fragment).
 */
export function shootPhases(paths: readonly string[]): string[] {
  return paths.map((path, i) => `p${i + 1}-${slug(path)}`)
}

function plan(command: string, positional: string[], values: Values, themes: Theme[], widths: ViewportWidth[]): Plan {
  if (command === 'shoot') {
    const paths = values.path ?? []
    if (!paths.length) throw new Refusal('shoot needs at least one --path')
    const phases = shootPhases(paths)
    const specs = roles(values.role).flatMap(role =>
      paths.flatMap((path, i) => {
        const parsed = parseStepList([{ action: 'goto', path }], `--path ${path}`)
        if (!parsed.steps) throw new Refusal(parsed.problems.join('\n'))
        return matrix(role, phases[i], parsed.steps, themes, widths)
      })
    )
    return { specs, entry: null }
  }
  if (command === 'steps') {
    const file = values.file
    if (!file) throw new Refusal('steps needs --file with a JSON array of steps')
    let raw: unknown
    try {
      raw = JSON.parse(readFileSync(file, 'utf8'))
    } catch (err) {
      throw new Refusal(`cannot read ${file}: ${(err as Error).message}`)
    }
    const parsed = parseStepList(raw, file)
    if (!parsed.steps) throw new Refusal(parsed.problems.join('\n'))
    const specs = roles(values.role).flatMap(role => matrix(role, 'steps', parsed.steps!, themes, widths))
    return { specs, entry: null }
  }
  // entry
  const name = positional[0]
  if (!name) throw new Refusal('entry needs a name; `list` shows them')
  const { entries, problems } = loadEntries()
  const entry = entries.find(e => e.name === name)
  if (!entry) {
    const why = problems.find(p => p.startsWith(name))
    throw new Refusal(why ? `entry ${name} is invalid: ${why}` : `no entry named ${name}; \`list\` shows them`)
  }
  const only = values.role ? roles(values.role) : null
  return { specs: entryPlan(entry, only, themes, widths), entry }
}

function summarize(runs: RunFacts[], redactor: Redactor): string {
  const lines: string[] = []
  for (const run of runs) {
    const head = `${run.pass ? 'PASS' : 'FAIL'} ${run.role} ${run.phase} ${run.theme} ${run.viewport}: ${run.steps.length} step(s), ${run.screenshots.length} screenshot(s)`
    lines.push(head + (run.error ? ` (${run.error})` : ''))
    for (const s of run.steps.filter(s => s.status !== 'pass')) {
      lines.push(`    ${s.status} #${s.step} ${s.description}${s.detail ? ' -> ' + s.detail : ''}`)
    }
    for (const i of run.invariants.filter(i => !i.pass)) lines.push(`    fail invariant: ${i.name}${i.detail ? ' -> ' + i.detail : ''}`)
    for (const r of run.rateLimited) lines.push(`    note: ${r.url} answered 429 ${r.count} time(s)`)
  }
  return redactor.text(lines.join('\n'))
}

async function runCommand(command: string, positional: string[], values: Values, redactor: Redactor): Promise<number> {
  const bypassSecret = process.env[BYPASS_ENV]
  const themes = listOf(values.themes, ['light', 'dark'] as const, 'themes')
  const widths = listOf(values.viewports, ['1440', '390'] as const, 'viewports').map(Number) as ViewportWidth[]
  const target = resolveTarget(values.target ?? '', values.worktree ?? REPO_ROOT)
  const outDir = checkOutDir(values.out)
  const { specs, entry } = plan(command, positional, values, themes, widths)
  if (entry?.seed) {
    console.error(`${entry.name} needs seed scenario "${entry.seed}" on ${target.name}; this driver does not seed, so checks may fail until it exists`)
  }
  const startedAt = new Date().toISOString()
  let latest: RunFacts[] = []
  // facts.json is rewritten after every run, so a run cut short (killed,
  // interrupted) still leaves a record of what was captured.
  const writeFacts = (runs: RunFacts[], finished: boolean, extra: { pass: boolean; firewallChallenged: boolean }) => {
    const facts = {
      tool: 'stage-verify',
      format: 1,
      command,
      target: target.name,
      origin: target.origin,
      entry: entry?.name ?? null,
      title: entry?.title ?? null,
      needsSeed: entry?.seed ?? null,
      startedAt,
      finishedAt: finished ? new Date().toISOString() : null,
      finished,
      ...extra,
      runs,
    }
    // A last pass over the whole file: anything that slipped past the
    // per-field redaction is caught here.
    writeFileSync(join(outDir, 'facts.json'), redactor.text(JSON.stringify(facts, null, 2)) + '\n', { mode: 0o600 })
  }
  const onSignal = (signal: NodeJS.Signals) => {
    writeFacts(latest, false, { pass: false, firewallChallenged: false })
    console.error(`stage-verify: stopped by ${signal}; partial facts in ${outDir}`)
    process.exit(EXIT.failed)
  }
  process.once('SIGINT', onSignal)
  process.once('SIGTERM', onSignal)
  try {
    const { runs, refused, challenged } = await runAll(specs, {
      target,
      outDir,
      redactor,
      bypassSecret,
      minter: goMinter(values['backend-dir'] ?? join(REPO_ROOT, 'backend'), redactor),
      headed: values.headed,
      video: values.video,
      stepTimeoutMs: intOption(values['timeout-ms'], 'timeout-ms', 500, 60_000),
      deadlineMs: intOption(values['deadline-s'], 'deadline-s', 30, 3_600) * 1000,
      paceMs: intOption(values['pace-ms'], 'pace-ms', 0, 10_000),
      onProgress: runs => {
        latest = runs
        writeFacts(runs, false, { pass: false, firewallChallenged: false })
      },
    })
    const pass = !refused && !challenged && runs.length > 0 && runs.every(r => r.pass)
    writeFacts(runs, true, { pass, firewallChallenged: challenged })
    console.log(summarize(runs, redactor))
    if (challenged) console.error(`stage-verify: ${FIREWALL_CHALLENGE}; the command stopped. Report it to the owner; do not change the user agent or the firewall.`)
    console.log(`${pass ? 'PASS' : 'FAIL'}: evidence in ${outDir} (facts.json and ${runs.reduce((n, r) => n + r.screenshots.length, 0)} screenshot(s))`)
    return exitCode({ pass, refused, challenged })
  } finally {
    process.off('SIGINT', onSignal)
    process.off('SIGTERM', onSignal)
  }
}

export function exitCode(r: { pass: boolean; refused: boolean; challenged: boolean }): number {
  if (r.refused || r.challenged) return EXIT.unchecked
  return r.pass ? EXIT.pass : EXIT.failed
}

function validateCommand(): number {
  const { entries, problems } = loadEntries()
  for (const p of problems) console.error(p)
  console.log(`${entries.length} valid entr${entries.length === 1 ? 'y' : 'ies'}, ${problems.length} problem(s)`)
  return problems.length ? 1 : 0
}

function listCommand(): number {
  const { entries, problems } = loadEntries()
  for (const e of entries) {
    const refusedRoles = e.refusedFor.flatMap(g => g.roles)
    const refused = refusedRoles.length ? `; refuses ${refusedRoles.join(',')}` : ''
    console.log(`${e.name}  [${e.roles.join(',')}${refused}]  seed=${e.seed ?? 'none'}  ${e.title}`)
  }
  if (problems.length) console.error(`${problems.length} problem(s); run validate`)
  return problems.length ? 1 : 0
}

export async function main(argv: string[]): Promise<number> {
  const redactor = new Redactor()
  redactor.addSecret(process.env[BYPASS_ENV])
  try {
    const { values, positionals } = parseArgs({ args: argv, options: OPTIONS, allowPositionals: true, strict: true })
    const [command, ...rest] = positionals
    if (values.help || !command) {
      console.log(USAGE)
      return command ? EXIT.pass : EXIT.unchecked
    }
    if (command === 'validate') return validateCommand()
    if (command === 'list') return listCommand()
    if (command === 'shoot' || command === 'steps' || command === 'entry') return await runCommand(command, rest, values, redactor)
    throw new Refusal(`unknown command ${command}\n${USAGE}`)
  } catch (err) {
    // Every message is redacted: an unexpected error may quote a URL or a page.
    const message = redactor.text((err as Error).message)
    if (err instanceof Refusal || (err as { code?: string }).code?.startsWith('ERR_PARSE_ARGS')) {
      console.error(`stage-verify: refused: ${message}`)
      return EXIT.unchecked
    }
    console.error(`stage-verify: the driver crashed: ${message}`)
    return EXIT.crashed
  }
}
