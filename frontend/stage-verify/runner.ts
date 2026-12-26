import { existsSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import type { Locator, Page } from '@playwright/test'
import { ADDRESS_PATTERN, type Redactor } from './redact'
import { checkKind, describeStep, type ExpectStep, type Step, type TargetSpec } from './steps'
import { resolvePath, type Target } from './targets'
import { pageIsStray } from './testLocation'

type StepStatus = 'pass' | 'fail' | 'skipped'

export interface StepResult {
  step: number
  description: string
  status: StepStatus
  detail?: string
}

/** Everything one sequence of steps reads and writes. */
export interface SequenceState {
  page: Page
  target: Target
  redactor: Redactor
  outDir: string
  /** File name prefix for this run's screenshots, e.g. user-checks-light-1440. */
  prefix: string
  screenshots: string[]
  addressesMasked: number
  /** Runs when the page places the visitor anywhere but the test location. */
  onStrayPlace: () => void
  results: StepResult[]
  saved: Map<string, number>
  defaultTimeoutMs: number
  /**
   * The slack an action gets beyond its own Playwright timeout before the
   * driver gives up on it; covers calls Playwright cannot time out (evaluate).
   */
  actionSlackMs: number
  /** The longest a goto waits, after load, for the network to go quiet. */
  gotoSettleMs: number
  /** Resolves when the next page load may start (see Pacer). */
  pace: () => Promise<void>
  /** Runs once, after the sequence's first page load succeeds. */
  afterFirstLoad: () => Promise<void>
  /** Uncaught exceptions of the run so far, redacted. */
  pageErrors: string[]
  /** Runs when a goto that names a status has been answered with it. */
  onExpectedStatus: (status: number) => void
  /** True once the command's deadline has passed; every wait stops then. */
  aborted: () => boolean
}

const POLL_INTERVAL_MS = 100
const PLACE_READ_MS = 2_000
// Details are cut after redaction, never before.
const DETAIL_MAX = 300
export const GOTO_SETTLE_MS = 5_000
/**
 * A negative check (something is absent) must hold this long, capped at half
 * its timeout, before it passes: "gone" during a transition or a pending
 * mutation is not "gone".
 */
const NEGATIVE_HOLD_MS = 1_000

/**
 * Spaces page loads at least gapMs apart across a whole command. Stage
 * rate-limits bursts (its error-report tunnel answered 429 after about eight
 * loads in a minute), and a check run is not a load test.
 */
export class Pacer {
  private last = 0
  constructor(
    private readonly gapMs: number,
    private readonly now: () => number = Date.now
  ) {}

  async wait(): Promise<void> {
    const delay = this.last + this.gapMs - this.now()
    if (delay > 0) await new Promise(r => setTimeout(r, delay))
    this.last = this.now()
  }
}

export class StepTimeout extends Error {}

/** Rejects when ms passes first. The losing promise is left to settle alone. */
export function withDeadline<T>(work: Promise<T>, ms: number, what: string): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const deadline = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new StepTimeout(`${what} did not finish within ${ms} ms`)), ms)
  })
  return Promise.race([work, deadline]).finally(() => clearTimeout(timer))
}

interface Outcome {
  pass: boolean
  detail: string
}

export interface PollOptions {
  now?: () => number
  /** Stops the poll with a failure, for the command's deadline. */
  aborted?: () => boolean
  /** How long the check must keep passing before it counts as passed. */
  holdMs?: number
}

/**
 * Re-evaluates a check until it passes (and has kept passing for holdMs) or
 * timeoutMs runs out, and returns the last outcome. An attempt that throws or
 * hangs counts as a failure, never a pass, and is bounded by the time left.
 */
export async function poll(
  attempt: () => Promise<Outcome>,
  timeoutMs: number,
  { now = Date.now, aborted = () => false, holdMs = 0 }: PollOptions = {}
): Promise<Outcome> {
  const end = now() + timeoutMs
  let last: Outcome = { pass: false, detail: 'not evaluated' }
  let passingSince: number | null = null
  for (;;) {
    if (aborted()) return { pass: false, detail: 'stopped: the run deadline passed' }
    const left = Math.max(end - now(), 250)
    try {
      last = await withDeadline(attempt(), left, 'check')
    } catch (err) {
      last = { pass: false, detail: (err as Error).message }
    }
    if (last.pass) {
      passingSince ??= now()
      if (now() - passingSince >= holdMs) return last
    } else {
      passingSince = null
    }
    if (now() >= end) return last.pass ? { pass: false, detail: `${last.detail}, but it did not hold for ${holdMs} ms` } : last
    await new Promise(r => setTimeout(r, POLL_INTERVAL_MS))
  }
}

/** Builds a Playwright locator from a target spec. */
function locate(page: Page, spec: TargetSpec): Locator {
  const scope: Page | Locator = spec.within ? locate(page, spec.within) : page
  let loc: Locator
  if (spec.role !== undefined) {
    const name = spec.name ?? (spec.nameMatches !== undefined ? new RegExp(spec.nameMatches) : undefined)
    loc = scope.getByRole(spec.role, { name, exact: spec.exact })
  } else if (spec.text !== undefined) {
    loc = scope.getByText(spec.text, { exact: spec.exact })
  } else if (spec.textMatches !== undefined) {
    loc = scope.getByText(new RegExp(spec.textMatches))
  } else if (spec.label !== undefined) {
    loc = scope.getByLabel(spec.label, { exact: spec.exact })
  } else if (spec.testId !== undefined) {
    loc = scope.getByTestId(spec.testId)
  } else if (spec.css !== undefined) {
    loc = scope.locator(spec.css)
  } else {
    throw new Error('a target has no selector')
  }
  if (spec.has) loc = loc.filter({ has: locate(page, spec.has) })
  if (spec.nth !== undefined) loc = loc.nth(spec.nth)
  return loc
}

async function single(loc: Locator, what: string): Promise<Locator> {
  const n = await loc.count()
  if (n !== 1) throw new Error(`${what} matches ${n} elements; it must match exactly one (narrow it or add nth)`)
  return loc
}

/** One attempt at a check. Details are raw; runSequence redacts them. */
async function evaluateCheck(state: SequenceState, step: ExpectStep): Promise<Outcome> {
  const { page } = state
  switch (step.check) {
    case 'visible':
    case 'absent': {
      const loc = locate(page, step.target)
      const n = await loc.count()
      const visible = await loc.filter({ visible: true }).count()
      const pass = step.check === 'visible' ? visible > 0 : visible === 0
      return { pass, detail: `${n} match(es), ${visible} visible` }
    }
    case 'noPageErrors': {
      const { pageErrors } = state
      return { pass: pageErrors.length === 0, detail: `${pageErrors.length} uncaught error(s)${pageErrors.length ? `, first: ${pageErrors[0]}` : ''}` }
    }
    case 'text': {
      const actual = await (await single(locate(page, step.target), 'the target')).innerText()
      const pass =
        step.equals !== undefined
          ? actual.trim() === step.equals
          : step.contains !== undefined
            ? actual.includes(step.contains)
            : new RegExp(step.matches!).test(actual)
      return { pass, detail: `text is "${actual}"` }
    }
    case 'attribute': {
      const actual = await (await single(locate(page, step.target), 'the target')).getAttribute(step.name)
      const pass = step.missing ? actual === null : actual !== null && (step.equals !== undefined ? actual === step.equals : new RegExp(step.matches!).test(actual))
      return { pass, detail: actual === null ? `${step.name} is missing` : `${step.name}="${actual}"` }
    }
    case 'focused': {
      const loc = locate(page, step.target)
      const n = await loc.count()
      if (n === 0) return { pass: false, detail: 'the target matches nothing' }
      const pass = await loc.evaluateAll(els => els.some(el => el === document.activeElement))
      const active = await page.evaluate(() => {
        const el = document.activeElement
        if (!el) return 'nothing'
        const id = el.id ? '#' + el.id : ''
        const role = el.getAttribute('role') ? `[role=${el.getAttribute('role')}]` : ''
        return el.tagName.toLowerCase() + id + role
      })
      return { pass, detail: `focus is on ${active}` }
    }
    case 'url': {
      const url = new URL(page.url())
      const problems: string[] = []
      if (step.path !== undefined && url.pathname !== step.path) problems.push('path')
      if (step.pathMatches !== undefined && !new RegExp(step.pathMatches).test(url.pathname)) problems.push('path')
      if (step.hash !== undefined && url.hash !== step.hash) problems.push('hash')
      if (step.hashMatches !== undefined && !new RegExp(step.hashMatches).test(url.hash)) problems.push('hash')
      return { pass: problems.length === 0, detail: `path ${url.pathname}, hash "${url.hash}"` }
    }
    case 'count': {
      const n = await locate(page, step.target).count()
      const pass = step.equals !== undefined ? n === step.equals : (step.min === undefined || n >= step.min) && (step.max === undefined || n <= step.max)
      return { pass, detail: `${n} match(es)` }
    }
    case 'scroll': {
      const y = await page.evaluate(() => Math.round(window.scrollY))
      const want = step.equalsSaved !== undefined ? state.saved.get(step.equalsSaved) : step.y
      if (want === undefined) return { pass: false, detail: `no saved value ${step.equalsSaved}` }
      const tolerance = step.tolerance ?? 2
      // A page that had not scrolled when the value was saved is at the top
      // after any restore, broken or not.
      if (step.equalsSaved !== undefined && want <= tolerance) {
        return { pass: false, detail: `scrollY was ${want} when ${step.equalsSaved} was saved, so this check proves nothing; scroll further first` }
      }
      return { pass: Math.abs(y - want) <= tolerance, detail: `scrollY ${y}, expected ${want} +/- ${tolerance}` }
    }
  }
}

async function nextFrame(page: Page): Promise<void> {
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => resolve(null))))
}

// The address pattern without the global flag, for Playwright's text matching.
const ADDRESS_TEXT = new RegExp(ADDRESS_PATTERN.source)

async function refuseStrayPlace(state: SequenceState): Promise<void> {
  if (!(await pageIsStray(state.page))) return
  state.onStrayPlace()
  throw new Error("the page names a place other than the test location as the visitor's; no screenshot kept")
}

/**
 * Takes a viewport screenshot with every address covered, or none at all.
 *
 * Finite animations are finished in the page first and two frames allowed to
 * render, so nothing moves between the mask's redraw and the capture (a
 * sliding sheet would otherwise carry its text out from under the box). Then
 * the in-page mask redraws (it also covers form fields), and Playwright's own
 * mask covers every element whose text holds an address, computed at capture
 * time. A page without the in-page mask gets no screenshot, nor does one that
 * places the visitor anywhere but the test location, read before the capture
 * and again after it. An existing file
 * is never overwritten: two runs naming the same file is a bug, not evidence.
 */
export async function takeScreenshot(state: SequenceState, name: string, timeoutMs: number): Promise<void> {
  const file = `${state.prefix}-${name}.png`
  const path = join(state.outDir, file)
  if (existsSync(path)) throw new Error(`${file} already exists; two runs would share one screenshot`)
  const masked = await state.page.evaluate(async () => {
    for (const animation of document.getAnimations()) {
      const end = animation.effect?.getComputedTiming().endTime
      if (typeof end === 'number' && Number.isFinite(end)) {
        try {
          animation.finish()
        } catch {}
      }
    }
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(null))))
    const paint = (window as unknown as { __stageVerifyMask?: () => number }).__stageVerifyMask
    return paint ? paint() : -1
  })
  if (masked < 0) throw new Error('the address mask is not installed in this page; no screenshot taken')
  await refuseStrayPlace(state)
  await state.page.screenshot({
    path,
    timeout: timeoutMs,
    animations: 'disabled',
    caret: 'hide',
    mask: [state.page.getByText(ADDRESS_TEXT)],
    maskColor: '#808080',
  })
  try {
    await refuseStrayPlace(state)
  } catch (err) {
    rmSync(path, { force: true })
    throw err
  }
  state.screenshots.push(file)
  state.addressesMasked += masked
}

async function navigateHistory(page: Page, direction: 'back' | 'forward', timeoutMs: number): Promise<void> {
  const before = page.url()
  if (direction === 'back') await page.goBack({ timeout: timeoutMs, waitUntil: 'commit' })
  else await page.goForward({ timeout: timeoutMs, waitUntil: 'commit' })
  // goBack resolves null both when there is no entry and on a same-document
  // move, so the URL is the only reliable sign that history moved.
  const moved = await poll(async () => ({ pass: page.url() !== before, detail: '' }), timeoutMs)
  if (!moved.pass) throw new Error(`${direction} did not change the page's URL`)
}

async function performAction(state: SequenceState, step: Exclude<Step, ExpectStep>, timeoutMs: number): Promise<void> {
  const { page } = state
  switch (step.action) {
    case 'goto': {
      const response = await page.goto(resolvePath(state.target, step.path), { timeout: timeoutMs, waitUntil: 'load' })
      if (step.status !== undefined) {
        const answered = response?.status()
        if (answered !== step.status) throw new Error(`the page answered ${answered ?? 'nothing'}, not ${step.status}`)
        state.onExpectedStatus(step.status)
      }
      // Settling is best effort: a page that polls never goes idle. Its time
      // is outside the step's timeout (runSequence adds it to the deadline).
      await page.waitForLoadState('networkidle', { timeout: state.gotoSettleMs }).catch(() => {})
      return
    }
    case 'click':
      await locate(page, step.target).click({ timeout: timeoutMs })
      return
    case 'type':
      await locate(page, step.target).fill(step.text, { timeout: timeoutMs })
      return
    case 'press':
      if (step.target) await locate(page, step.target).press(step.key, { timeout: timeoutMs })
      else await page.keyboard.press(step.key)
      return
    case 'waitForText':
      await page.getByText(step.text).first().waitFor({ state: 'visible', timeout: timeoutMs })
      return
    case 'back':
    case 'forward':
      await navigateHistory(page, step.action, timeoutMs)
      return
    case 'scroll':
      if (step.target) await locate(page, step.target).scrollIntoViewIfNeeded({ timeout: timeoutMs })
      else if (step.to === 'top') await page.evaluate(() => window.scrollTo(0, 0))
      else if (step.to === 'bottom') await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight))
      else await page.evaluate(y => window.scrollTo(0, y), step.y!)
      await nextFrame(page)
      return
    case 'saveScroll':
      state.saved.set(step.as, await page.evaluate(() => Math.round(window.scrollY)))
      return
    case 'wait':
      await page.waitForTimeout(step.ms)
      return
    case 'screenshot':
      await takeScreenshot(state, step.name, timeoutMs)
      return
  }
}

/**
 * Looks at the page after a step, for the places no screenshot is taken of: a
 * video records them too. A page that cannot be read is left to the
 * screenshots, which refuse it.
 */
async function notePlace(state: SequenceState): Promise<void> {
  if (await withDeadline(pageIsStray(state.page), PLACE_READ_MS, 'reading the place').catch(() => false)) state.onStrayPlace()
}

/**
 * Runs steps in order. A failed check is recorded and the run goes on; a
 * failed action (the page is no longer where the steps assume) stops the run,
 * and every later step is recorded as skipped. Returns whether every step
 * passed.
 */
export async function runSequence(state: SequenceState, steps: readonly Step[]): Promise<boolean> {
  let stopped = false
  let allPassed = true
  let loaded = false
  for (const [i, step] of steps.entries()) {
    const description = state.redactor.text(describeStep(step))
    if (stopped || state.aborted()) {
      const detail = stopped ? 'an earlier action failed' : 'the run deadline passed'
      state.results.push({ step: i + 1, description, status: 'skipped', detail })
      allPassed = false
      continue
    }
    const timeoutMs = ('timeoutMs' in step && step.timeoutMs) || state.defaultTimeoutMs
    if (step.action === 'expect') {
      const holdMs = checkKind(step) === 'negative' ? Math.min(NEGATIVE_HOLD_MS, timeoutMs / 2) : 0
      const outcome = await poll(() => evaluateCheck(state, step), timeoutMs, { aborted: state.aborted, holdMs })
      const detail = state.redactor.clip(outcome.detail, DETAIL_MAX)
      state.results.push({ step: i + 1, description, status: outcome.pass ? 'pass' : 'fail', detail })
      await notePlace(state)
      if (!outcome.pass) allPassed = false
      continue
    }
    try {
      if (step.action === 'goto') await state.pace()
      const settle = step.action === 'goto' ? state.gotoSettleMs : 0
      await withDeadline(performAction(state, step, timeoutMs), timeoutMs + settle + state.actionSlackMs, describeStep(step))
      state.results.push({ step: i + 1, description, status: 'pass' })
      if (step.action === 'goto' && !loaded) {
        loaded = true
        await state.afterFirstLoad()
      }
      await notePlace(state)
    } catch (err) {
      const message = (err as Error).message.split('\n')[0]
      state.results.push({ step: i + 1, description, status: 'fail', detail: state.redactor.clip(message, DETAIL_MAX) })
      allPassed = false
      stopped = true
      // Where the page was when the action failed; best effort, masked like
      // every other screenshot.
      await withDeadline(takeScreenshot(state, `failed-step-${i + 1}`, 5_000), 7_000, 'failure screenshot').catch(() => {})
    }
  }
  return allPassed
}
