import { copyFileSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { affectedEntries, type Affected } from './coverage'
import { entryRoles, loadEntries, type Entry } from './entry'
import { STOP_GRACE_MS } from './entryProcess'
import { allPassed, describeBatch, describeWait, releaseTag, renderComment, type EntryOutcome, type RunRecord } from './postMergeComment'
import { Redactor } from './redact'
import { Refusal } from './refusal'
import { filesOfMerge, hasCommit, headSha, isAncestor, mainCommitCarrying, mainLineSince, mergedPr, repoSlug } from './repo'
import { parseSeedResult, SEED_KEYS } from './seedValues'
import { ShellError, type Shell } from './shell'
import { stageServes, type StageWait } from './stageServes'
import { publishProblems } from './testLocation'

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
  /**
   * Runs one entry on stage into outDir and returns the driver's exit
   * status. It must stop the run when the signal aborts (a timeout or an
   * interrupt) and then resolve.
   */
  runEntry: (name: string, outDir: string, seedLine: string | null, signal: AbortSignal) => Promise<number>
  log: (line: string) => void
  sleep: (ms: number) => Promise<void>
  now: () => Date
  /**
   * How long one entry may take before it is recorded as failed and the next
   * one runs. The driver's own deadline (540 s by default) normally ends a
   * run first; this bounds a run that does not return after it.
   */
  entryTimeoutMs: number
  /** Where the per-instance lock file lives. */
  lockDir: string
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
  if (!Object.hasOwn(SEED_KEYS, scenario)) throw new Error(`${scenario} is not a seed scenario the driver knows`)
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

function fetchMain(d: PostMergeDeps): string | null {
  const r = d.shell('git', ['fetch', '--quiet', 'origin', 'main'], { cwd: d.repoRoot, timeoutMs: 120_000 })
  return r.code === 0 ? null : `git fetch origin main exited ${r.code}`
}

// The wait for a stopped run outlasts the SIGTERM-to-SIGKILL grace, so the
// run is normally gone before the wait gives up on it.
const ENTRY_STOP_GRACE_MS = STOP_GRACE_MS + 10_000

// A poll that fails this many times in a row (a CLI or network error) ends
// the wait; a single failure only counts as "not served yet".
const MAX_POLL_ERRORS = 5

/**
 * Polls until stage serves the commit that brought the pull request to main,
 * or a later one, on each side the pull request changed, or the wait runs out
 * (null).
 */
async function waitForStage(onMain: string, repo: string, changed: readonly string[], o: PostMergeOptions, d: PostMergeDeps, say: Say): Promise<StageWait | null> {
  const needBackend = changed.some(p => p.startsWith('backend/'))
  const needFrontend = changed.some(p => p.startsWith('frontend/'))
  const deadline = d.now().getTime() + o.waitMinutes * 60_000
  let last = ''
  let errors = 0
  for (;;) {
    let seen: string
    try {
      const fetchProblem = fetchMain(d)
      const candidates = mainLineSince(d.shell, onMain, MAIN_REF, d.repoRoot)
      const wait = stageServes(d.shell, { repoRoot: d.repoRoot, backendDir: d.backendDir, repo, candidates, needBackend, needFrontend })
      seen = [describeWait(wait), fetchProblem].filter(Boolean).join('; ')
      errors = 0
      if (wait.ready) {
        if (seen !== last) say(`stage: ${seen || 'nothing to wait for'}`)
        return wait
      }
    } catch (err) {
      // A CLI that fails, or answers with something other than JSON (an
      // expired login's banner), is a poll error, not a crash.
      if (!(err instanceof ShellError || err instanceof SyntaxError) || ++errors >= MAX_POLL_ERRORS) throw err
      seen = `could not read stage: ${(err as Error).message}`
    }
    if (seen !== last) say(`stage: ${seen}`)
    last = seen
    if (d.now().getTime() >= deadline) return null
    await d.sleep(o.pollSeconds * 1000)
  }
}

/**
 * Holds one post-merge run per seed instance: a second run would re-seed the
 * instance's rows under the first one's checks. The lock names its holder's
 * pid, so a lock left by a run that died is taken over; a lock whose holder
 * cannot be read, or might be alive, is not.
 */
function lockInstance(dir: string, instance: string): () => void {
  const path = join(dir, `stage-verify-post-merge-${instance}.lock`)
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      writeFileSync(path, String(process.pid), { flag: 'wx' })
      return () => rmSync(path, { force: true })
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== 'EEXIST') throw err
      const text = readFileSync(path, 'utf8').trim()
      const holder = Number(text)
      if (!/^\d+$/.test(text) || (holder !== process.pid && processAlive(holder))) {
        throw new Refusal(`another post-merge run (${text ? `pid ${text}` : 'starting'}) holds seed instance ${instance}; wait for it, use another --instance, or remove ${path} if no run is going`)
      }
      rmSync(path, { force: true })
    }
  }
  throw new Refusal(`could not lock seed instance ${instance}`)
}

function processAlive(pid: number): boolean {
  if (!Number.isInteger(pid) || pid <= 0) return false
  try {
    process.kill(pid, 0)
    return true
  } catch (err) {
    // EPERM: the process exists but belongs to someone else.
    return (err as NodeJS.ErrnoException).code === 'EPERM'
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

/** The runs an entry recorded; a missing or unreadable facts file is no runs (the entry is already a failure then). */
function readRuns(dir: string, say: Say): RunRecord[] {
  const facts = join(dir, 'facts.json')
  if (!existsSync(facts)) return []
  try {
    return (JSON.parse(readFileSync(facts, 'utf8')) as { runs: RunRecord[] }).runs ?? []
  } catch (err) {
    say(`could not read ${facts}: ${(err as Error).message}; counted as no runs`)
    return []
  }
}

/**
 * Runs one entry and copies its evidence into publish/ under
 * `<entry-with-dashes>--<file>` names: the facts file, and the screenshots of
 * runs that passed. A failed run's screenshots stay in entries/ only, because
 * a failed check may have stopped on a page showing what the checks exist to
 * rule out (a calendar card with its private address).
 */
async function runOne(run: Affected<Entry>['run'][number], seed: string | Error | null, outDir: string, d: PostMergeDeps, say: Say, stop: AbortController): Promise<EntryOutcome> {
  const { entry, paths } = run
  const outcome: EntryOutcome = { entry, paths, exit: null, skipped: null, runs: [], published: new Map() }
  if (seed instanceof Error) {
    outcome.skipped = `seed ${entry.seed} failed`
    return outcome
  }
  const dir = join(outDir, 'entries', entry.name)
  say(`running ${entry.name} as ${entryRoles(entry).join(', ')}`)
  // The run is stopped at the timeout, and the wait for it ends a grace
  // period later even if it does not stop, so one stuck run cannot hold the
  // others.
  let timedOut = false
  let grace: ReturnType<typeof setTimeout> | undefined
  const timer = setTimeout(() => {
    timedOut = true
    stop.abort()
  }, d.entryTimeoutMs)
  const gaveUp = new Promise<null>(done => {
    grace = setTimeout(() => done(null), d.entryTimeoutMs + ENTRY_STOP_GRACE_MS)
  })
  const exit = await Promise.race([d.runEntry(entry.name, dir, seed, stop.signal), gaveUp])
  clearTimeout(timer)
  clearTimeout(grace)
  if (timedOut || exit === null) say(`${entry.name} did not finish within ${Math.round(d.entryTimeoutMs / 1000)} s; stopped and recorded as failed with the runs it finished`)
  outcome.exit = timedOut || exit === null ? 1 : exit
  outcome.runs = readRuns(dir, say)
  for (const file of [...outcome.runs.filter(r => r.pass).flatMap(r => r.screenshots), 'facts.json']) {
    // A facts file no run could be read from is no evidence.
    if (!outcome.runs.length || !existsSync(join(dir, file))) continue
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
  // The entries, the path rule and stage-seed are read from this checkout, so
  // it must already contain the merge (an entry the merge added must run).
  const head = headSha(d.shell, d.repoRoot)
  if (!isAncestor(d.shell, pr.mergeSha, head, d.repoRoot)) throw new Refusal(`this checkout (${head.slice(0, 9)}) does not contain merge ${pr.mergeSha.slice(0, 9)}; run from a checkout at or after it (pull main first)`)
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
  if (!affected.run.length) {
    // No comment is written: a comment under the heading counts as evidence
    // at the promote gate, and nothing here was checked.
    say('no entry covers this change: check it by hand with shoot or steps, post what you saw under the heading yourself, and add an entry that covers it')
    return { exit: 1, comment: null }
  }

  const repo = repoSlug(d.shell, d.repoRoot)
  // Stage deploys main's own commits, never a merge inside a batch.
  const carrier = mainCommitCarrying(d.shell, pr.mergeSha, MAIN_REF, d.repoRoot)
  const batch = carrier.sha === pr.mergeSha ? null : carrier
  if (batch) say(`reached main in ${describeBatch(batch)}; waiting for stage to serve that or a later commit`)
  const served = await waitForStage(carrier.sha, repo, changed, o, d, say)
  if (!served) {
    say(`stage did not serve ${carrier.sha.slice(0, 9)} within ${o.waitMinutes} minute(s); nothing was seeded or run`)
    return { exit: 2, comment: null }
  }

  mkdirSync(join(o.outDir, 'publish'), { recursive: true })
  const outcomes: EntryOutcome[] = []
  const seeds = new Map<string, string | Error>()
  const release = lockInstance(d.lockDir, o.instance)
  const clean = () => {
    if (o.instance !== STANDING_INSTANCE && !o.keepSeed && seeds.size) {
      say(cleanInstance(d.shell, d.backendDir, o.instance) ? `cleaned instance ${o.instance}` : `clean of instance ${o.instance} FAILED; run stage-seed clean --instance ${o.instance} --confirm by hand`)
    }
  }
  // Interrupted mid-run (a background task stopped): stop the running entry
  // (its process gets SIGTERM, records its runs and closes its browser), clean
  // and unlock before this process exits.
  let stop = new AbortController()
  const onSignal = () => {
    stop.abort()
    clean()
    release()
    process.exit(1)
  }
  process.once('SIGINT', onSignal)
  process.once('SIGTERM', onSignal)
  try {
    seedScenarios(affected.run.map(r => r.entry), o, d, say, seeds)
    for (const run of affected.run) {
      stop = new AbortController()
      outcomes.push(await runOne(run, run.entry.seed ? seeds.get(run.entry.seed) ?? null : null, o.outDir, d, say, stop))
    }
  } finally {
    process.off('SIGINT', onSignal)
    process.off('SIGTERM', onSignal)
    clean()
    release()
  }

  const unpublishable = publishProblems(join(o.outDir, 'publish'))
  if (outcomes.some(x => x.published.size) && unpublishable.length) {
    // The comment quotes the runs' details, so it goes the way of the files.
    rmSync(join(o.outDir, 'publish'), { recursive: true, force: true })
    for (const problem of unpublishable) say(problem)
    say(`STOPPED: the evidence shows where this computer is, so there is no publish folder and no comment. Do not publish anything from ${o.outDir}; find where the page got the place and fix it in stage-verify/testLocation.ts`)
    return { exit: 1, comment: null }
  }

  const comment = renderComment({ pr, batch, repo, date: d.now(), served, instance: o.instance, seeds, outcomes, uncovered: affected.uncovered })
  writeFileSync(join(o.outDir, 'comment.md'), comment)
  const pass = allPassed(outcomes) && !affected.uncovered.length
  say(`${pass ? 'PASS' : allPassed(outcomes) ? 'PARTIAL' : 'FAIL'}: ${outcomes.filter(x => x.exit !== null).length} of ${outcomes.length} entr${outcomes.length === 1 ? 'y' : 'ies'} ran, ${affected.uncovered.length} user-facing path(s) unchecked; evidence in ${o.outDir}`)
  say('The comment (also in comment.md):')
  for (const line of comment.trimEnd().split('\n')) say(`  | ${line}`)
  say('Next, by hand: read every screenshot in publish/ and run the Redaction checks (psy-stage-verify); check any unchecked path by hand and add what you saw to comment.md; then:')
  say(`  gh release create ${releaseTag(pr.number)} --latest=false --title "PR #${pr.number} stage check" --notes "Stage check after merge for #${pr.number} (redacted)." ${join(o.outDir, 'publish')}/*`)
  say(`  gh pr comment ${pr.number} --body-file ${join(o.outDir, 'comment.md')}`)
  return { exit: pass ? 0 : 1, comment }
}
