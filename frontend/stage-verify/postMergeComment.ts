import type { Entry } from './entry'
import { STAGE_CHECK_HEADING, type MainCommit, type MergedPr } from './repo'
import type { RunFacts } from './session'
import type { StageWait } from './stageServes'

/**
 * The comment post-merge writes for the pull request, in the shape the
 * orchestrator posts by hand. Its first line is the heading the promote gate
 * looks for, so this module and the gate share STAGE_CHECK_HEADING.
 */

/** A run's record in the driver's facts.json, as far as the comment needs it. */
export type RunRecord = Pick<RunFacts, 'role' | 'phase' | 'theme' | 'viewport' | 'pass' | 'screenshots' | 'steps' | 'invariants' | 'strayPlace' | 'error'>

export interface EntryOutcome {
  entry: Entry
  paths: string[]
  /** The driver's exit status; null when the entry did not run. */
  exit: number | null
  /** Why the entry did not run, when it did not. */
  skipped: string | null
  runs: RunRecord[]
  /** Published file name of each local file, for the comment's links. */
  published: Map<string, string>
}

/** The release tag the evidence goes on, one per pull request. */
export function releaseTag(pr: number): string {
  return `pr-${pr}-stage-check`
}

/** The batch merge that carried a pull request to main, in words. */
export function describeBatch(batch: MainCommit): string {
  return `${batch.pr === null ? 'a batch' : `batch #${batch.pr}`} (${batch.sha.slice(0, 9)} on main)`
}

export function describeWait(w: StageWait): string {
  return [w.backend?.detail, w.frontend?.detail].filter(Boolean).join('; ')
}

/** Whether every entry ran and passed; false when none ran. */
export function allPassed(outcomes: readonly EntryOutcome[]): boolean {
  return outcomes.length > 0 && outcomes.every(o => o.exit === 0)
}

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`
}

function roleList(roles: readonly string[]): string {
  return roles.map(r => `**${r}**`).join(', ')
}

/** The last screenshot a run named itself, else the driver's end shot. */
function mainShot(run: RunRecord): string | undefined {
  const own = run.screenshots.filter(f => !/-(end|failed-step-\d+)\.png$/.test(f))
  return own.at(-1) ?? run.screenshots.at(-1)
}

function failureReasons(run: RunRecord): string {
  const why = [
    ...run.steps.filter(s => s.status === 'fail').map(s => `step ${s.step} ${s.description}${s.detail ? `: ${s.detail}` : ''}`),
    ...run.invariants.filter(i => !i.pass).map(i => `invariant: ${i.name}`),
    run.error ?? '',
  ].filter(Boolean)
  return why.join('; ').slice(0, 400)
}

/** Light and dark main screenshots of the checks runs, one row per role and width. */
function shotTable(o: EntryOutcome, url: (file: string) => string): string[] {
  const checks = o.runs.filter(r => r.phase === 'checks')
  const rows = new Map<string, { role: string; viewport: number }>()
  for (const r of checks) rows.set(`${r.role} ${r.viewport}`, { role: r.role, viewport: r.viewport })
  if (!rows.size) return []
  const cell = (role: string, viewport: number, theme: string) => {
    const run = checks.find(r => r.role === role && r.viewport === viewport && r.theme === theme)
    const name = run && o.published.get(mainShot(run) ?? '')
    return name ? `<img src="${url(name)}" width="${viewport === 390 ? 200 : 360}">` : 'not taken'
  }
  return ['', '| | Light | Dark |', '| -- | -- | -- |', ...[...rows.values()].map(({ role, viewport }) => `| ${role}, ${viewport} | ${cell(role, viewport, 'light')} | ${cell(role, viewport, 'dark')} |`)]
}

function renderOutcome(o: EntryOutcome, url: (file: string) => string): string[] {
  const e = o.entry
  const refused = e.refusedFor.flatMap(g => g.roles)
  const out = ['', `**\`${e.name}\`**: ${e.title}. As ${roleList(e.roles)}${refused.length ? `; refused for ${roleList(refused)}` : ''}.`]
  if (o.skipped) return [...out, `- Not run: ${o.skipped}.`]
  const checks = e.checks.filter(s => s.action === 'expect').length
  out.push(`- ${o.runs.filter(r => r.pass).length} of ${plural(o.runs.length, 'run', 'runs')} passed; ${plural(checks, 'check', 'checks')} at every theme and width${e.transitions.length ? `; transitions: ${e.transitions.map(t => `\`${t.name}\``).join(', ')}` : ''}.`)
  out.push(`- Covers the changed ${o.paths.length === 1 ? 'path' : 'paths'} ${o.paths.map(p => `\`${p}\``).join(', ')}.`)
  for (const r of o.runs.filter(r => !r.pass)) out.push(`- FAIL ${r.role} ${r.phase} ${r.theme} ${r.viewport}: ${failureReasons(r)} (its screenshots are not published)`)
  out.push(...shotTable(o, url))
  for (const r of o.runs.filter(r => r.phase !== 'checks')) {
    const shots = r.screenshots.map(f => o.published.get(f)).filter((f): f is string => Boolean(f))
    out.push(`- ${r.pass ? 'PASS' : 'FAIL'} ${r.phase} as ${r.role} at ${r.viewport}${shots.length ? `: ${shots.map(f => `[${f}](${url(f)})`).join(', ')}` : ''}`)
  }
  const facts = o.published.get('facts.json')
  if (facts) out.push(`- Facts: ${url(facts)}`)
  return out
}

export interface CommentInput {
  pr: MergedPr
  /** The batch merge that brought the pull request to main; null when it was merged on its own. */
  batch: MainCommit | null
  repo: string
  date: Date
  served: StageWait
  instance: string
  seeds: Map<string, string | Error>
  outcomes: EntryOutcome[]
  uncovered: string[]
}

/**
 * The heading, what ran against which commit, one block per entry with its
 * result and what it checked, and what the run did not cover.
 */
export function renderComment(c: CommentInput): string {
  const url = (file: string) => `https://github.com/${c.repo}/releases/download/${releaseTag(c.pr.number)}/${file}`
  const runs = c.outcomes.flatMap(o => o.runs)
  const failed = runs.filter(r => !r.pass).length
  const notRun = c.outcomes.filter(o => o.exit === null).length
  const verdict = !c.outcomes.length
    ? 'No feature entry covers this change, so nothing ran.'
    : allPassed(c.outcomes) && !c.uncovered.length
      ? `Result: **PASS**. ${plural(c.outcomes.length, 'entry', 'entries')}, ${plural(runs.length, 'run', 'runs')}, every check passed.`
      : allPassed(c.outcomes)
        ? `Result: **PARTIAL**. ${plural(c.outcomes.length, 'entry', 'entries')}, ${plural(runs.length, 'run', 'runs')}, every check passed; ${plural(c.uncovered.length, 'changed user-facing path', 'changed user-facing paths')} no entry covers ${c.uncovered.length === 1 ? 'was' : 'were'} not checked by this run (listed at the end).`
        : `Result: **FAIL**. ${failed} of ${plural(runs.length, 'run', 'runs')} failed${notRun ? `; ${plural(notRun, 'entry', 'entries')} did not run` : ''}.`
  const seeded = [...c.seeds.entries()].map(([s, v]) => (v instanceof Error ? `\`${s}\` (FAILED)` : `\`${s}\``)).join(', ')
  const out: string[] = [
    STAGE_CHECK_HEADING,
    '',
    `Run on ${c.date.toISOString().slice(0, 10)} with the stage driver (\`bun stage-verify/cli.ts post-merge ${c.pr.number}\`) after merge \`${c.pr.mergeSha.slice(0, 9)}\`${c.batch ? `, which reached main in ${describeBatch(c.batch)}` : ''}. Stage: ${describeWait(c.served) || 'not checked'}.${seeded ? ` Seeded with \`stage-seed\` ${seeded}, instance \`${c.instance}\`.` : ''}`,
    '',
    verdict,
  ]
  for (const o of c.outcomes) out.push(...renderOutcome(o, url))
  out.push('', c.uncovered.length ? `Changed user-facing paths no entry covers (not checked here): ${c.uncovered.map(p => `\`${p}\``).join(', ')}.` : 'Every changed user-facing path is covered by an entry above.')
  out.push('', 'Not covered by this run: production, real devices, email, and anything the entries above do not check.')
  return out.join('\n') + '\n'
}

