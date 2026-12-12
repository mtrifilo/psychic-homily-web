import { join } from 'node:path'
import type { Locator, Page } from '@playwright/test'
import type { Redactor } from './redact'
import { describeStep, type ExpectStep, type Step, type TargetSpec } from './steps'
import { resolvePath, type Target } from './targets'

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
  results: StepResult[]
  saved: Map<string, number>
  defaultTimeoutMs: number
  /**
   * The slack an action gets beyond its own Playwright timeout before the
   * driver gives up on it; covers calls Playwright cannot time out (evaluate).
   */
  actionSlackMs: number
  /** Resolves when the next page load may start (see Pacer). */
  pace: () => Promise<void>
  /** Runs once, after the sequence's first page load succeeds. */
  afterFirstLoad: () => Promise<void>
}

const POLL_INTERVAL_MS = 100
// Details are cut after redaction, never before.
const DETAIL_MAX = 300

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

/**
 * Re-evaluates a check until it passes or timeoutMs runs out, and returns the
 * last outcome. An attempt that throws or hangs counts as a failure, never a
 * pass, and is bounded by the time left.
 */
export async function poll(attempt: () => Promise<Outcome>, timeoutMs: number, now: () => number = Date.now): Promise<Outcome> {
  const end = now() + timeoutMs
  let last: Outcome = { pass: false, detail: 'not evaluated' }
  for (;;) {
    const left = Math.max(end - now(), 250)
    try {
      last = await withDeadline(attempt(), left, 'check')
    } catch (err) {
      last = { pass: false, detail: (err as Error).message }
    }
    if (last.pass || now() >= end) return last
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
      return { pass: Math.abs(y - want) <= tolerance, detail: `scrollY ${y}, expected ${want} +/- ${tolerance}` }
    }
  }
}

async function nextFrame(page: Page): Promise<void> {
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => resolve(null))))
}

/**
 * Takes a viewport screenshot after redrawing the address mask. A page without
 * the mask gets no screenshot: evidence is never saved unredacted.
 */
export async function takeScreenshot(state: SequenceState, name: string, timeoutMs: number): Promise<void> {
  const masked = await state.page.evaluate(() => {
    const paint = (window as unknown as { __stageVerifyMask?: () => number }).__stageVerifyMask
    return paint ? paint() : -1
  })
  if (masked < 0) throw new Error('the address mask is not installed in this page; no screenshot taken')
  const file = `${state.prefix}-${name}.png`
  await state.page.screenshot({ path: join(state.outDir, file), timeout: timeoutMs, animations: 'disabled', caret: 'hide' })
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
    case 'goto':
      await page.goto(resolvePath(state.target, step.path), { timeout: timeoutMs, waitUntil: 'load' })
      // Settling is best effort: a page that polls never goes idle.
      await page.waitForLoadState('networkidle', { timeout: Math.min(timeoutMs, 5_000) }).catch(() => {})
      return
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
    if (stopped) {
      state.results.push({ step: i + 1, description, status: 'skipped', detail: 'an earlier action failed' })
      allPassed = false
      continue
    }
    const timeoutMs = ('timeoutMs' in step && step.timeoutMs) || state.defaultTimeoutMs
    if (step.action === 'expect') {
      const outcome = await poll(() => evaluateCheck(state, step), timeoutMs)
      const detail = state.redactor.clip(outcome.detail, DETAIL_MAX)
      state.results.push({ step: i + 1, description, status: outcome.pass ? 'pass' : 'fail', detail })
      if (!outcome.pass) allPassed = false
      continue
    }
    try {
      if (step.action === 'goto') await state.pace()
      await withDeadline(performAction(state, step, timeoutMs), timeoutMs + state.actionSlackMs, describeStep(step))
      state.results.push({ step: i + 1, description, status: 'pass' })
      if (step.action === 'goto' && !loaded) {
        loaded = true
        await state.afterFirstLoad()
      }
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
