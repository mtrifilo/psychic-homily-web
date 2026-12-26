/**
 * The commands behind cli.ts. Exit status (EXIT):
 *  0 every check passed;
 *  1 a check, step or invariant failed, or the deadline passed;
 *  2 nothing could be checked: refused (bad arguments, forbidden target, no
 *    bypass, sign-in failed, wrong admin flag) or challenged by the Vercel
 *    firewall;
 *  3 the driver itself crashed.
 */
import { existsSync, readdirSync, readFileSync, realpathSync, renameSync, writeFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { dirname, isAbsolute, join, relative, resolve } from 'node:path'
import { parseArgs } from 'node:util'
import { BYPASS_ENV, FIREWALL_CHALLENGE } from './bypass'
import { affectedEntries } from './coverage'
import { entryRoles, entrySequences, loadEntries, needsSeedValues, withSeedValues, type Entry } from './entry'
import { runEntryProcess } from './entryProcess'
import { FEATURE_MAP_PATH, renderFeatureMap } from './featureMap'
import { postMerge } from './postMerge'
import { promoteGate, renderGate } from './promoteGate'
import { Redactor } from './redact'
import { Refusal } from './refusal'
import { filesInRange } from './repo'
import { parseSeedResult } from './seedValues'
import { realShell, ShellError } from './shell'
import { runAll, type RunFacts, type RunSpec, type Theme, type ViewportWidth } from './session'
import { goMinter } from './signin'
import { parseStepList, ROLES, type Role, type Step } from './steps'
import { resolveTarget } from './targets'
import { publishProblems, TEST_PLACE_LABEL } from './testLocation'

const REPO_ROOT = resolve(__dirname, '..', '..')

export const EXIT = { pass: 0, failed: 1, unchecked: 2, crashed: 3 } as const

const USAGE = `usage:
  bun stage-verify/cli.ts shoot    --target stage|local --role R [--role R] --path /p [--path /q] --out DIR [options]
  bun stage-verify/cli.ts steps    --target stage|local --role R [--role R] --file STEPS.json --out DIR [options]
  bun stage-verify/cli.ts entry    NAME --target stage|local [--role R] [--seed-result LINE] --out DIR [options]
  bun stage-verify/cli.ts validate
  bun stage-verify/cli.ts list
  bun stage-verify/cli.ts map [--check]                     write (or check) the generated feature map page
  bun stage-verify/cli.ts affected PATH... | --range A..B   entries the changed paths call for, and uncovered paths
  bun stage-verify/cli.ts post-merge PR --out DIR [--instance a] [--wait-min 30] [--poll-s 30] [--keep-seed]
  bun stage-verify/cli.ts promote-gate A..B                 merged user-facing PRs in the range with no stage check comment
  bun stage-verify/cli.ts publish-check DIR                 refuses evidence that shows where this computer is; run before publishing
roles: ${ROLES.join(', ')}
options:
  --themes light,dark       themes to capture (default both)
  --viewports 1440,390      widths to capture (default both)
  --video                   record a video of every run
  --headed                  visible browser with WebGL (needed for /atlas)
  --timeout-ms N            per-step timeout (default 10000)
  --deadline-s N            whole-command deadline (default 540)
  --pace-ms N               minimum gap between page loads (default 1500)
  --backend-dir DIR         checkout backend/ that mints stage links (default this checkout's)
  --worktree DIR            worktree whose dispatch stack is the local target (default this checkout)
  --seed-result LINE        the "result ..." line stage-seed printed, for an entry that names {seed.<key>}`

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
  'seed-result': { type: 'string' },
  range: { type: 'string' },
  check: { type: 'boolean', default: false },
  instance: { type: 'string', default: 'a' },
  'wait-min': { type: 'string', default: '30' },
  'poll-s': { type: 'string', default: '30' },
  'keep-seed': { type: 'boolean', default: false },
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
  if (!raw?.length) throw new Refusal(`give at least one --role (${ROLES.join(', ')})`)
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
  // The widths the feature exists at bound --viewports; a feature hidden on
  // a phone is never checked there.
  const exists = entry.viewports ? widths.filter(w => entry.viewports!.includes(w)) : widths
  if (!exists.length) throw new Refusal(`${entry.name} exists only at ${entry.viewports!.join(', ')}; --viewports leaves no width`)
  return entrySequences(entry).flatMap(({ phase, roles: phaseRoles, steps, everyLayout, viewport }) =>
    phaseRoles.filter(r => chosen.includes(r)).flatMap(role =>
      everyLayout ? matrix(role, phase, steps, themes, exists) : matrix(role, phase, steps, themes.slice(0, 1), [viewport ?? exists[0]])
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
  let entry = entries.find(e => e.name === name)
  if (!entry) {
    const why = problems.find(p => p.startsWith(name))
    throw new Refusal(why ? `entry ${name} is invalid: ${why}` : `no entry named ${name}; \`list\` shows them`)
  }
  if (values['seed-result'] !== undefined) {
    try {
      entry = withSeedValues(entry, parseSeedResult(values['seed-result']))
    } catch (err) {
      throw new Refusal(`--seed-result: ${(err as Error).message}`)
    }
  } else if (needsSeedValues(entry)) {
    throw new Refusal(`${name} names values of its ${entry.seed} seed; pass --seed-result with the "result ..." line stage-seed printed`)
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
  if (entry?.seed && values['seed-result'] === undefined) {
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
      testLocation: TEST_PLACE_LABEL,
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
    // Written beside and renamed into place, so a reader (post-merge) never
    // sees a half-written file when this process is stopped mid-write.
    writeFileSync(join(outDir, 'facts.json.partial'), redactor.text(JSON.stringify(facts, null, 2)) + '\n', { mode: 0o600 })
    renameSync(join(outDir, 'facts.json.partial'), join(outDir, 'facts.json'))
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

/** The committed entries, refusing when any is invalid. */
function validEntries(): Entry[] {
  const { entries, problems } = loadEntries()
  if (problems.length) throw new Refusal(`the entries have ${problems.length} problem(s); run validate`)
  return entries
}

function mapCommand(check: boolean): number {
  const entries = validEntries()
  const page = renderFeatureMap(entries)
  const current = existsSync(FEATURE_MAP_PATH) ? readFileSync(FEATURE_MAP_PATH, 'utf8') : null
  const where = relative(REPO_ROOT, FEATURE_MAP_PATH)
  if (check) {
    if (current === page) {
      console.log(`${where} is up to date`)
      return EXIT.pass
    }
    console.error(`${where} differs from the entries; run: bun stage-verify/cli.ts map`)
    return EXIT.failed
  }
  if (current !== page) writeFileSync(FEATURE_MAP_PATH, page)
  console.log(`${current === page ? 'unchanged' : 'wrote'} ${where} (${entries.length} entries)`)
  return EXIT.pass
}

/**
 * A path as git prints it: relative to the repository root. A path that does
 * not start at frontend/ or backend/ is read against the current folder, so
 * one tab-completed from frontend/ is not silently counted as unknown.
 */
function repoPath(path: string): string {
  const clean = path.replace(/^\.\//, '')
  if (!isAbsolute(clean) && /^(frontend|backend)\//.test(clean)) return clean
  return relative(REPO_ROOT, resolve(clean))
}

function affectedCommand(positional: string[], values: Values): number {
  if (values.range && positional.length) throw new Refusal('give changed paths or --range, not both')
  const paths = values.range ? filesInRange(realShell, values.range, REPO_ROOT) : positional.map(repoPath)
  if (!paths.length) throw new Refusal(values.range ? `no commit in ${values.range} changed a path` : 'affected needs changed paths (repository-relative) or --range A..B')
  const a = affectedEntries(paths, validEntries())
  console.log(`entries to run (${a.run.length}):`)
  for (const { entry, paths: covered } of a.run) {
    console.log(`  ${entry.name}  [${entryRoles(entry).join(',')}]  seed=${entry.seed ?? 'none'}`)
    for (const p of covered) console.log(`      ${p}`)
  }
  console.log(`user-facing paths no entry covers (${a.uncovered.length}):`)
  for (const p of a.uncovered) console.log(`  ${p}`)
  console.log(`not user-facing: ${a.notUserFacing.length} path(s)`)
  return EXIT.pass
}

async function postMergeCommand(positional: string[], values: Values): Promise<number> {
  const pr = Number(positional[0])
  if (!Number.isInteger(pr) || pr <= 0 || positional.length !== 1) throw new Refusal('post-merge takes one pull request number')
  if (!process.env[BYPASS_ENV]) throw new Refusal(`${BYPASS_ENV} is not set; read it from ~/.zshrc in the same command (see the skill)`)
  const instance = values.instance
  if (!/^[a-z0-9]{1,8}$/.test(instance)) throw new Refusal('--instance is 1 to 8 lower-case letters or digits, as stage-seed takes it')
  const outDir = checkOutDir(values.out)
  const backendDir = values['backend-dir'] ?? join(REPO_ROOT, 'backend')
  const { exit } = await postMerge(
    {
      pr,
      outDir,
      instance,
      waitMinutes: intOption(values['wait-min'], 'wait-min', 0, 180),
      pollSeconds: intOption(values['poll-s'], 'poll-s', 5, 600),
      keepSeed: values['keep-seed'],
    },
    {
      shell: realShell,
      repoRoot: REPO_ROOT,
      backendDir,
      runEntry: (name, dir, seed, signal) =>
        runEntryProcess(process.execPath, [join(__dirname, 'cli.ts'), 'entry', name, '--target', 'stage', '--out', dir, '--backend-dir', backendDir, ...(seed ? ['--seed-result', seed] : [])], {
          cwd: join(REPO_ROOT, 'frontend'),
          signal,
        }),
      log: line => console.log(line),
      sleep: ms => new Promise(done => setTimeout(done, ms)),
      now: () => new Date(),
      entryTimeoutMs: 720_000,
      // Beside the machine's heavy-command lock, so every session sees it.
      lockDir: join(homedir(), '.claude'),
    }
  )
  return exit
}

function promoteGateCommand(positional: string[]): number {
  if (positional.length !== 1) throw new Refusal('promote-gate takes one range, for example origin/production..origin/main')
  console.log(renderGate(positional[0], promoteGate(realShell, positional[0], REPO_ROOT)))
  return EXIT.pass
}

/** The check post-merge makes by itself, for evidence that is published by hand. */
function publishCheckCommand(positional: string[]): number {
  if (positional.length !== 1) throw new Refusal('publish-check takes the one folder that will be published')
  const problems = publishProblems(resolve(positional[0]))
  for (const p of problems) console.error(`do not publish: ${p}`)
  if (!problems.length) console.log(`the facts name no location but the test one (${TEST_PLACE_LABEL})`)
  return problems.length ? EXIT.failed : EXIT.pass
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
    if (command === 'map') return mapCommand(values.check)
    if (command === 'affected') return affectedCommand(rest, values)
    if (command === 'post-merge') return await postMergeCommand(rest, values)
    if (command === 'promote-gate') return promoteGateCommand(rest)
    if (command === 'publish-check') return publishCheckCommand(rest)
    if (command === 'shoot' || command === 'steps' || command === 'entry') return await runCommand(command, rest, values, redactor)
    throw new Refusal(`unknown command ${command}\n${USAGE}`)
  } catch (err) {
    // Every message is redacted: an unexpected error may quote a URL or a page.
    const message = redactor.text((err as Error).message)
    // A CLI the repository commands call failing (gh, git, railway, vercel)
    // means nothing could be checked, like a refusal; any other error is a
    // driver bug.
    if (err instanceof Refusal || err instanceof ShellError || (err as { code?: string }).code?.startsWith('ERR_PARSE_ARGS')) {
      console.error(`stage-verify: refused: ${message}`)
      return EXIT.unchecked
    }
    console.error(`stage-verify: the driver crashed: ${message}`)
    return EXIT.crashed
  }
}
