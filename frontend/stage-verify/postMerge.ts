import { copyFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { affectedEntries, type Affected } from './coverage'
import { entryRoles, loadEntries, type Entry } from './entry'
import { allPassed, describeWait, releaseTag, renderComment, type EntryOutcome, type RunRecord } from './postMergeComment'
import { Redactor } from './redact'
import { Refusal } from './refusal'
import { filesOfMerge, hasCommit, mainLineSince, mergedPr, repoSlug, type MergedPr } from './repo'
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
  /**
   * How long one entry may take before it is recorded as failed and the next
   * one runs. The driver's own deadline (540 s by default) normally ends a
   * run first; this bounds a run that does not return after it.
   */
  entryTimeoutMs: number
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

type Say = (line: string) => void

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

function fetchMain(d: PostMergeDeps): void {
  d.shell('git', ['fetch', '--quiet', 'origin', 'main'], { cwd: d.repoRoot, timeoutMs: 120_000 })
}

/**
 * Polls until stage serves the merge on each side the pull request changed,
 * or the wait runs out (null).
 */
async function waitForStage(pr: MergedPr, repo: string, changed: readonly string[], o: PostMergeOptions, d: PostMergeDeps, say: Say): Promise<StageWait | null> {
  const needBackend = changed.some(p => p.startsWith('backend/'))
  const needFrontend = changed.some(p => p.startsWith('frontend/'))
  const deadline = d.now().getTime() + o.waitMinutes * 60_000
  let last = ''
  for (;;) {
    fetchMain(d)
    const candidates = mainLineSince(d.shell, pr.mergeSha, MAIN_REF, d.repoRoot)
    const wait = stageServes(d.shell, { repoRoot: d.repoRoot, backendDir: d.backendDir, repo, merge: pr.mergeSha, candidates, needBackend, needFrontend })
    const seen = describeWait(wait)
    if (seen !== last) say(`stage: ${seen || 'nothing to wait for'}`)
    last = seen
    if (wait.ready) return wait
    if (d.now().getTime() >= deadline) return null
    await d.sleep(o.pollSeconds * 1000)
  }
}

/** Seeds every scenario the entries need; a failure is kept as its Error. */
function seedScenarios(entries: readonly Entry[], o: PostMergeOptions, d: PostMergeDeps, say: Say, seeds: Map<string, string | Error>): void {
  for (const scenario of [...new Set(entries.map(e => e.seed).filter((s): s is string => s !== null))].sort()) {
    try {
      const line = seedScenario(d.shell, d.backendDir, scenario, o.instance)
      seeds.set(scenario, line)
      say(line)
    } catch (err) {
      seeds.set(scenario, err as Error)
      say((err as Error).message)
    }
  }
}

function readRuns(dir: string): RunRecord[] {
  const facts = join(dir, 'facts.json')
  if (!existsSync(facts)) return []
  return (JSON.parse(readFileSync(facts, 'utf8')) as { runs: RunRecord[] }).runs
}

/** Runs one entry and copies its evidence into publish/ under `<entry>--<file>` names. */
async function runOne(run: Affected<Entry>['run'][number], seed: string | Error | null, outDir: string, d: PostMergeDeps, say: Say): Promise<EntryOutcome> {
  const { entry, paths } = run
  const outcome: EntryOutcome = { entry, paths, exit: null, skipped: null, runs: [], published: new Map() }
  if (seed instanceof Error) {
    outcome.skipped = `seed ${entry.seed} failed`
    return outcome
  }
  const dir = join(outDir, 'entries', entry.name)
  say(`running ${entry.name} as ${entryRoles(entry).join(', ')}`)
  let timer: ReturnType<typeof setTimeout> | undefined
  const timedOut = new Promise<null>(done => {
    timer = setTimeout(() => done(null), d.entryTimeoutMs)
  })
  const exit = await Promise.race([d.runEntry(entry.name, dir, seed), timedOut])
  clearTimeout(timer)
  if (exit === null) say(`${entry.name} did not return within ${Math.round(d.entryTimeoutMs / 1000)} s; recorded as failed with the runs it finished`)
  outcome.exit = exit ?? 1
  outcome.runs = readRuns(dir)
  for (const file of [...outcome.runs.flatMap(r => r.screenshots), 'facts.json']) {
    if (!existsSync(join(dir, file))) continue
    const name = `${entry.name.replace(/\./g, '-')}--${file}`
    copyFileSync(join(dir, file), join(outDir, 'publish', name))
    outcome.published.set(file, name)
  }
  return outcome
}

export async function postMerge(o: PostMergeOptions, d: PostMergeDeps): Promise<{ exit: number; comment: string | null }> {
  const redactor = new Redactor()
  const say: Say = line => d.log(redactor.text(line))
  const pr = mergedPr(d.shell, o.pr, d.repoRoot)
  fetchMain(d)
  if (!hasCommit(d.shell, pr.mergeSha, d.repoRoot)) throw new Refusal(`merge commit ${pr.mergeSha.slice(0, 9)} is not in this clone after fetching main`)
  const changed = filesOfMerge(d.shell, pr.mergeSha, d.repoRoot)
  const { entries, problems } = loadEntries()
  if (problems.length) throw new Refusal(`the feature map has ${problems.length} problem(s); run validate`)
  const affected = affectedEntries(changed, entries)
  say(`#${pr.number} ${pr.title}`)
  say(`merge ${pr.mergeSha.slice(0, 9)}; ${changed.length} changed path(s), ${changed.length - affected.notUserFacing.length} user-facing`)
  if (changed.length === affected.notUserFacing.length) {
    say('not user-facing by the path rule: no stage check is needed')
    return { exit: 0, comment: null }
  }
  for (const r of affected.run) say(`entry ${r.entry.name} covers ${r.paths.length} changed path(s)`)
  for (const p of affected.uncovered) say(`no entry covers ${p}`)

  const repo = repoSlug(d.shell, d.repoRoot)
  const served = await waitForStage(pr, repo, changed, o, d, say)
  if (!served) {
    say(`stage did not serve ${pr.mergeSha.slice(0, 9)} within ${o.waitMinutes} minute(s); nothing was seeded or run`)
    return { exit: 2, comment: null }
  }

  mkdirSync(join(o.outDir, 'publish'), { recursive: true })
  const outcomes: EntryOutcome[] = []
  const seeds = new Map<string, string | Error>()
  try {
    seedScenarios(affected.run.map(r => r.entry), o, d, say, seeds)
    for (const run of affected.run) outcomes.push(await runOne(run, run.entry.seed ? seeds.get(run.entry.seed) ?? null : null, o.outDir, d, say))
  } finally {
    if (o.instance !== STANDING_INSTANCE && !o.keepSeed && seeds.size) {
      say(cleanInstance(d.shell, d.backendDir, o.instance) ? `cleaned instance ${o.instance}` : `clean of instance ${o.instance} FAILED; run stage-seed clean --instance ${o.instance} --confirm by hand`)
    }
  }

  const comment = renderComment({ pr, repo, date: d.now(), served, instance: o.instance, seeds, outcomes, uncovered: affected.uncovered })
  writeFileSync(join(o.outDir, 'comment.md'), comment)
  const pass = allPassed(outcomes)
  say(`${pass ? 'PASS' : 'FAIL'}: ${outcomes.filter(x => x.exit !== null).length} of ${outcomes.length} entr${outcomes.length === 1 ? 'y' : 'ies'} ran; evidence in ${o.outDir}`)
  say('Next, by hand, after reading every screenshot in publish/ (psy-stage-verify, Redaction):')
  say(`  gh release create ${releaseTag(pr.number)} --latest=false --title "PR #${pr.number} stage check" --notes "Stage check after merge for #${pr.number} (redacted)." ${join(o.outDir, 'publish')}/*`)
  say(`  gh pr comment ${pr.number} --body-file ${join(o.outDir, 'comment.md')}`)
  if (!outcomes.length) {
    say('no entry covers this change: check it by hand with shoot or steps, and add an entry that covers it')
    return { exit: 1, comment }
  }
  return { exit: pass ? 0 : 1, comment }
}
