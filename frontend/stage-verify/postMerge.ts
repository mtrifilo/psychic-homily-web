import { copyFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { affectedEntries } from './coverage'
import { loadEntries, type Entry } from './entry'
import { Redactor } from './redact'
import { filesOfMerge, hasCommit, mainLineSince, mergedPr, repoSlug, STAGE_CHECK_HEADING, type MergedPr } from './repo'
import { parseSeedResult } from './seedValues'
import type { Shell } from './shell'
import { stageServes, type StageWait } from './stageServes'

/**
 * post-merge: the stage check after a user-facing pull request merges. Given
 * the pull request, it finds the merge commit and the paths it changed, picks
 * the feature entries that cover them, waits until stage serves the merge,
 * seeds the scenarios those entries need, runs each entry as its roles,
 * collects the evidence in one folder and writes the comment to post. It
 * publishes nothing and posts nothing: the release and the comment are the
 * orchestrator's explicit steps, after reading every screenshot.
 */

export interface PostMergeDeps {
  shell: Shell
  repoRoot: string
  backendDir: string
  /** Runs one entry on stage into outDir; returns the driver's exit status. */
  runEntry: (name: string, outDir: string, seedLine: string | null) => Promise<number>
  log: (line: string) => void
  sleep: (ms: number) => Promise<void>
  now: () => Date
}

export interface PostMergeOptions {
  pr: number
  outDir: string
  /** The stage-seed instance to (re)seed; `a` is the standing one. */
  instance: string
  waitMinutes: number
  pollSeconds: number
  /** Leave a non-standing instance on stage instead of cleaning it after the runs. */
  keepSeed: boolean
}

export const STANDING_INSTANCE = 'a'
const MAIN_REF = 'origin/main'

/** The release tag the evidence goes on, one per pull request. */
export function releaseTag(pr: number): string {
  return `pr-${pr}-stage-check`
}

/** A run's record in the driver's facts.json, as far as the comment needs it. */
export interface RunRecord {
  role: string
  phase: string
  theme: string
  viewport: number
  pass: boolean
  screenshots: string[]
  steps: { status: string; step: number; description: string; detail?: string }[]
  invariants: { name: string; pass: boolean; detail?: string }[]
  error?: string | null
}

export interface EntryOutcome {
  entry: Entry
  paths: string[]
  exit: number | null
  /** Why the entry did not run, when it did not. */
  skipped: string | null
  runs: RunRecord[]
  /** Published file name of each local file, for the comment's links. */
  published: Map<string, string>
}

function readRuns(dir: string): RunRecord[] {
  const facts = join(dir, 'facts.json')
  if (!existsSync(facts)) return []
  return (JSON.parse(readFileSync(facts, 'utf8')) as { runs: RunRecord[] }).runs
}

/** Seeds one scenario with --confirm and returns its confirmed result line. */
export function seedScenario(shell: Shell, backendDir: string, scenario: string, instance: string): string {
  const r = shell('go', ['run', './cmd/stage-seed', scenario, '--instance', instance, '--confirm'], { cwd: backendDir, timeoutMs: 600_000 })
  const line = r.stdout.split('\n').find(l => l.startsWith('result '))
  if (r.code !== 0 || !line) throw new Error(`stage-seed ${scenario} --instance ${instance} failed (exit ${r.code}); run it by hand from backend/ to read why`)
  parseSeedResult(line)
  return line
}

export function cleanInstance(shell: Shell, backendDir: string, instance: string): boolean {
  if (instance === STANDING_INSTANCE) throw new Error('the standing instance is never cleaned by post-merge')
  return shell('go', ['run', './cmd/stage-seed', 'clean', '--instance', instance, '--confirm'], { cwd: backendDir, timeoutMs: 600_000 }).code === 0
}

function flatName(entry: string, file: string): string {
  return `${entry.replace(/\./g, '-')}--${file}`
}

function describeWait(w: StageWait): string {
  return [w.backend?.detail, w.frontend?.detail].filter(Boolean).join('; ')
}

export async function postMerge(o: PostMergeOptions, d: PostMergeDeps): Promise<{ exit: number; comment: string | null }> {
  const redactor = new Redactor()
  const say = (line: string) => d.log(redactor.text(line))
  const pr: MergedPr = mergedPr(d.shell, o.pr, d.repoRoot)
  d.shell('git', ['fetch', '--quiet', 'origin', 'main'], { cwd: d.repoRoot, timeoutMs: 120_000 })
  if (!hasCommit(d.shell, pr.mergeSha, d.repoRoot)) throw new Error(`merge commit ${pr.mergeSha.slice(0, 9)} is not in this clone after fetching main`)
  const changed = filesOfMerge(d.shell, pr.mergeSha, d.repoRoot)
  const { entries, problems } = loadEntries()
  if (problems.length) throw new Error(`the feature map has ${problems.length} problem(s); run validate`)
  const affected = affectedEntries(changed, entries)
  say(`#${pr.number} ${pr.title}`)
  say(`merge ${pr.mergeSha.slice(0, 9)}; ${changed.length} changed path(s), ${changed.length - affected.notUserFacing.length} user-facing`)
  if (changed.length === affected.notUserFacing.length) {
    say('not user-facing by the path rule: no stage check is needed')
    return { exit: 0, comment: null }
  }
  for (const r of affected.run) say(`entry ${r.entry.name} covers ${r.paths.length} changed path(s)`)
  for (const p of affected.uncovered) say(`no entry covers ${p}`)

  // Wait for stage to serve the merge on each side the pull request changed.
  const repo = repoSlug(d.shell, d.repoRoot)
  const needBackend = changed.some(p => p.startsWith('backend/'))
  const needFrontend = changed.some(p => p.startsWith('frontend/'))
  const deadline = d.now().getTime() + o.waitMinutes * 60_000
  let wait: StageWait
  let last = ''
  for (;;) {
    d.shell('git', ['fetch', '--quiet', 'origin', 'main'], { cwd: d.repoRoot, timeoutMs: 120_000 })
    const candidates = mainLineSince(d.shell, pr.mergeSha, MAIN_REF, d.repoRoot)
    wait = stageServes(d.shell, { repoRoot: d.repoRoot, backendDir: d.backendDir, repo, merge: pr.mergeSha, candidates, needBackend, needFrontend })
    const now = describeWait(wait)
    if (now !== last) say(`stage: ${now || 'nothing to wait for'}`)
    last = now
    if (wait.ready) break
    if (d.now().getTime() >= deadline) {
      say(`stage did not serve ${pr.mergeSha.slice(0, 9)} within ${o.waitMinutes} minute(s); nothing was seeded or run`)
      return { exit: 2, comment: null }
    }
    await d.sleep(o.pollSeconds * 1000)
  }

  mkdirSync(join(o.outDir, 'publish'), { recursive: true })
  const outcomes: EntryOutcome[] = []
  const seeds = new Map<string, string | Error>()
  try {
    for (const scenario of [...new Set(affected.run.map(r => r.entry.seed).filter((s): s is string => s !== null))].sort()) {
      try {
        const line = seedScenario(d.shell, d.backendDir, scenario, o.instance)
        seeds.set(scenario, line)
        say(line)
      } catch (err) {
        seeds.set(scenario, err as Error)
        say((err as Error).message)
      }
    }
    for (const { entry, paths } of affected.run) {
      const outcome: EntryOutcome = { entry, paths, exit: null, skipped: null, runs: [], published: new Map() }
      outcomes.push(outcome)
      const seed = entry.seed ? seeds.get(entry.seed) : null
      if (seed instanceof Error) {
        outcome.skipped = `seed ${entry.seed} failed`
        continue
      }
      const dir = join(o.outDir, 'entries', entry.name)
      say(`running ${entry.name} as ${[...entry.roles, ...entry.refusedFor.flatMap(g => g.roles)].join(', ')}`)
      outcome.exit = await d.runEntry(entry.name, dir, seed ?? null)
      outcome.runs = readRuns(dir)
      for (const file of [...outcome.runs.flatMap(r => r.screenshots), 'facts.json']) {
        if (!existsSync(join(dir, file))) continue
        const name = flatName(entry.name, file)
        copyFileSync(join(dir, file), join(o.outDir, 'publish', name))
        outcome.published.set(file, name)
      }
    }
  } finally {
    if (o.instance !== STANDING_INSTANCE && !o.keepSeed && seeds.size) {
      say(cleanInstance(d.shell, d.backendDir, o.instance) ? `cleaned instance ${o.instance}` : `clean of instance ${o.instance} FAILED; run stage-seed clean --instance ${o.instance} --confirm by hand`)
    }
  }

  const comment = renderComment({ pr, repo, date: d.now(), served: wait, instance: o.instance, seeds, outcomes, uncovered: affected.uncovered })
  writeFileSync(join(o.outDir, 'comment.md'), comment)
  const ran = outcomes.filter(x => x.exit !== null)
  const pass = outcomes.length > 0 && outcomes.every(x => x.exit === 0)
  say(`${pass ? 'PASS' : 'FAIL'}: ${ran.length} of ${outcomes.length} entr${outcomes.length === 1 ? 'y' : 'ies'} ran; evidence in ${o.outDir}`)
  say('Next, by hand, after reading every screenshot in publish/ (psy-stage-verify, Redaction):')
  say(`  gh release create ${releaseTag(pr.number)} --latest=false --title "PR #${pr.number} stage check" --notes "Stage check after merge for #${pr.number} (redacted)." ${join(o.outDir, 'publish')}/*`)
  say(`  gh pr comment ${pr.number} --body-file ${join(o.outDir, 'comment.md')}`)
  if (!outcomes.length) {
    say('no entry covers this change: check it by hand with shoot or steps, and add an entry that covers it')
    return { exit: 1, comment }
  }
  return { exit: pass ? 0 : 1, comment }
}

interface CommentInput {
  pr: MergedPr
  repo: string
  date: Date
  served: StageWait
  instance: string
  seeds: Map<string, string | Error>
  outcomes: EntryOutcome[]
  uncovered: string[]
}

function roleList(roles: readonly string[]): string {
  return roles.map(r => `**${r}**`).join(', ')
}

/** The last screenshot a run named itself, else the driver's end shot. */
function mainShot(run: RunRecord): string | undefined {
  const own = run.screenshots.filter(f => !/-(end|failed-step-\d+)\.png$/.test(f))
  return own.at(-1) ?? run.screenshots.at(-1)
}

/**
 * The comment for the pull request, in the shape the orchestrator posts by
 * hand: the heading the promote gate looks for, what ran against which
 * commit, one block per entry with its result and what it checked, a light
 * and dark table of the main screenshots, and what the run did not cover.
 */
export function renderComment(c: CommentInput): string {
  const url = (file: string) => `https://github.com/${c.repo}/releases/download/${releaseTag(c.pr.number)}/${file}`
  const day = c.date.toISOString().slice(0, 10)
  const runs = c.outcomes.flatMap(o => o.runs)
  const failed = runs.filter(r => !r.pass)
  const notRun = c.outcomes.filter(o => o.exit === null)
  const verdict = !c.outcomes.length
    ? 'No feature entry covers this change, so nothing ran.'
    : failed.length || notRun.length || c.outcomes.some(o => o.exit !== 0)
      ? `Result: **FAIL**. ${failed.length} of ${runs.length} run(s) failed${notRun.length ? `; ${notRun.length} entr${notRun.length === 1 ? 'y' : 'ies'} did not run` : ''}.`
      : `Result: **PASS**. ${c.outcomes.length} entr${c.outcomes.length === 1 ? 'y' : 'ies'}, ${runs.length} run(s), every check passed.`
  const served = [c.served.backend?.detail, c.served.frontend?.detail].filter(Boolean).join('; ')
  const seeded = [...c.seeds.entries()].map(([s, v]) => (v instanceof Error ? `\`${s}\` (FAILED)` : `\`${s}\``)).join(', ')
  const out: string[] = [
    STAGE_CHECK_HEADING,
    '',
    `Run on ${day} with the stage driver (\`bun stage-verify/cli.ts post-merge ${c.pr.number}\`) after merge \`${c.pr.mergeSha.slice(0, 9)}\`. Stage: ${served || 'not checked'}.${seeded ? ` Seeded with \`stage-seed\` ${seeded}, instance \`${c.instance}\`.` : ''}`,
    '',
    verdict,
  ]
  for (const o of c.outcomes) {
    const e = o.entry
    const refused = e.refusedFor.flatMap(g => g.roles)
    out.push('', `**\`${e.name}\`**: ${e.title}. As ${roleList(e.roles)}${refused.length ? `; refused for ${roleList(refused)}` : ''}.`)
    if (o.skipped) {
      out.push(`- Not run: ${o.skipped}.`)
      continue
    }
    const checks = e.checks.filter(s => s.action === 'expect').length
    out.push(`- ${o.runs.filter(r => r.pass).length} of ${o.runs.length} run(s) passed; ${checks} check(s) at every theme and width${e.transitions.length ? `; transitions: ${e.transitions.map(t => `\`${t.name}\``).join(', ')}` : ''}.`)
    out.push(`- Covers the changed ${o.paths.length === 1 ? 'path' : 'paths'} ${o.paths.map(p => `\`${p}\``).join(', ')}.`)
    for (const r of o.runs.filter(r => !r.pass)) {
      const why = [...r.steps.filter(s => s.status === 'fail').map(s => `step ${s.step} ${s.description}${s.detail ? `: ${s.detail}` : ''}`), ...r.invariants.filter(i => !i.pass).map(i => `invariant: ${i.name}`), r.error ?? ''].filter(Boolean)
      out.push(`- FAIL ${r.role} ${r.phase} ${r.theme} ${r.viewport}: ${why.join('; ').slice(0, 400)}`)
    }
    const checksRuns = o.runs.filter(r => r.phase === 'checks')
    const rows = [...new Set(checksRuns.map(r => `${r.role}|${r.viewport}`))]
    if (rows.length) {
      out.push('', '| | Light | Dark |', '| -- | -- | -- |')
      for (const row of rows) {
        const [role, width] = row.split('|')
        const cell = (theme: string) => {
          const run = checksRuns.find(r => r.role === role && String(r.viewport) === width && r.theme === theme)
          const shot = run && mainShot(run)
          const name = shot && o.published.get(shot)
          return name ? `<img src="${url(name)}" width="${width === '390' ? 200 : 360}">` : 'not taken'
        }
        out.push(`| ${role}, ${width} | ${cell('light')} | ${cell('dark')} |`)
      }
    }
    const other = o.runs.filter(r => r.phase !== 'checks')
    for (const r of other) {
      const shots = r.screenshots.map(f => o.published.get(f)).filter((f): f is string => Boolean(f))
      out.push(`- ${r.pass ? 'PASS' : 'FAIL'} ${r.phase} as ${r.role} at ${r.viewport}: ${shots.map(f => `[${f}](${url(f)})`).join(', ')}`)
    }
    const facts = o.published.get('facts.json')
    if (facts) out.push(`- Facts: ${url(facts)}`)
  }
  out.push('', c.uncovered.length ? `Changed user-facing paths no entry covers (not checked here): ${c.uncovered.map(p => `\`${p}\``).join(', ')}.` : 'Every changed user-facing path is covered by an entry above.')
  out.push('', 'Not covered by this run: production, real devices, email, and anything the entries above do not check.')
  return out.join('\n') + '\n'
}
