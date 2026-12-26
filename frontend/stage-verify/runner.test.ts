import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import type { Page } from '@playwright/test'
import { describe, expect, it } from 'vitest'
import { Redactor } from './redact'
import { Pacer, poll, runSequence, StepTimeout, withDeadline, type SequenceState } from './runner'
import { StepListSchema, type Step } from './steps'
import { resolveTarget } from './targets'
import { readPageLocation } from './testLocation'

const never = <T>() => new Promise<T>(() => {})

function fakeLocator(count: number) {
  const loc = {
    count: async () => count,
    nth: () => loc,
    first: () => loc,
    filter: () => loc,
  }
  return loc
}

function fakePage(overrides: Record<string, unknown> = {}): Page {
  let url = 'https://stage.psychichomily.com/start'
  const page = {
    url: () => url,
    setUrl: (next: string) => (url = next),
    evaluate: async (fn: unknown) => (fn === readPageLocation ? { text: '', held: null } : 0),
    waitForTimeout: (ms: number) => new Promise(r => setTimeout(r, ms)),
    goBack: async () => null,
    goForward: async () => null,
    screenshot: async () => Buffer.from(''),
    getByText: () => fakeLocator(0),
    keyboard: { press: async () => {} },
    ...overrides,
  }
  return page as unknown as Page
}

function stateFor(page: Page, defaultTimeoutMs = 300): SequenceState {
  return {
    page,
    target: resolveTarget('stage', '/unused'),
    redactor: new Redactor(),
    outDir: '/nonexistent',
    prefix: 'test',
    screenshots: [],
    addressesMasked: 0,
    onStrayPlace: () => {},
    results: [],
    saved: new Map(),
    defaultTimeoutMs,
    // The slack bounds an action that never returns. It is well above how far
    // `poll` can run past its own timeout (one poll interval plus jitter), so
    // an action that fails by its own timeout reports its own error before
    // the outer deadline can fire. Same value as the driver's own slack.
    actionSlackMs: 2_000,
    gotoSettleMs: 0,
    pace: async () => {},
    afterFirstLoad: async () => {},
    pageErrors: [],
    onExpectedStatus: () => {},
    aborted: () => false,
  }
}

describe('Pacer', () => {
  it('spaces page loads at least the gap apart, and lets the first one go at once', async () => {
    let clock = 1_000
    const pacer = new Pacer(200, () => clock)
    const started = Date.now()
    await pacer.wait()
    // Well under the 150 ms the second wait sleeps: the first wait has no timer.
    expect(Date.now() - started).toBeLessThan(140)
    clock += 50
    const second = Date.now()
    await pacer.wait()
    expect(Date.now() - second).toBeGreaterThanOrEqual(140)
  })
})

const steps = (raw: unknown[]) => StepListSchema.parse(raw) as Step[]

describe('withDeadline and poll', () => {
  it('rejects work that never settles', async () => {
    await expect(withDeadline(never(), 50, 'x')).rejects.toBeInstanceOf(StepTimeout)
  })

  it('fails a check whose attempt never settles, within its timeout', async () => {
    const started = Date.now()
    const outcome = await poll(() => never(), 300)
    expect(outcome.pass).toBe(false)
    expect(Date.now() - started).toBeLessThan(2_000)
  })

  it('fails a check whose attempt throws, and passes one that becomes true', async () => {
    expect((await poll(async () => Promise.reject(new Error('boom')), 200)).pass).toBe(false)
    let n = 0
    expect((await poll(async () => ({ pass: ++n >= 3, detail: '' }), 2_000)).pass).toBe(true)
  })
})

describe('runSequence', () => {
  it('stops at an action that never resolves and skips the rest', async () => {
    const page = fakePage({ goBack: () => never() })
    // goBack never resolves, so only the outer deadline can end the step and
    // a small slack keeps the wait short.
    const state = { ...stateFor(page), actionSlackMs: 50 }
    const passed = await runSequence(
      state,
      steps([
        { action: 'back', timeoutMs: 100 },
        { action: 'expect', check: 'url', path: '/start' },
      ])
    )
    expect(passed).toBe(false)
    expect(state.results.map(r => r.status)).toEqual(['fail', 'skipped'])
    expect(state.results[0].detail).toMatch(/did not finish/)
  }, 10_000)

  it('records a failed check and goes on with the next step', async () => {
    const state = stateFor(fakePage())
    const passed = await runSequence(
      state,
      steps([
        { action: 'expect', check: 'url', path: '/elsewhere', timeoutMs: 200 },
        { action: 'expect', check: 'url', path: '/start', timeoutMs: 200 },
      ])
    )
    expect(passed).toBe(false)
    expect(state.results.map(r => r.status)).toEqual(['fail', 'pass'])
    expect(state.results[0].detail).toContain('path /start')
  })

  it('fails a check whose page call hangs instead of passing it', async () => {
    const state = stateFor(fakePage({ evaluate: () => never() }))
    const passed = await runSequence(state, steps([{ action: 'expect', check: 'scroll', y: 0, timeoutMs: 200 }]))
    expect(passed).toBe(false)
    expect(state.results[0].status).toBe('fail')
  })

  it('fails visible on a target that matches nothing', async () => {
    const state = stateFor(fakePage())
    await runSequence(state, steps([{ action: 'expect', check: 'visible', target: { text: 'Nowhere' }, timeoutMs: 200 }]))
    expect(state.results[0]).toMatchObject({ status: 'fail', detail: '0 match(es), 0 visible' })
  })

  it('fails Back when the URL does not change', async () => {
    const state = stateFor(fakePage())
    await runSequence(state, steps([{ action: 'back', timeoutMs: 200 }]))
    expect(state.results[0]).toMatchObject({ status: 'fail' })
    expect(state.results[0].detail).toMatch(/did not change/)
  })

  it('takes no screenshot when the address mask is missing', async () => {
    let shots = 0
    const page = fakePage({
      evaluate: async () => -1,
      screenshot: async () => {
        shots++
        return Buffer.from('')
      },
    })
    const state = stateFor(page)
    await runSequence(state, steps([{ action: 'screenshot', name: 'x' }]))
    expect(state.results[0].status).toBe('fail')
    expect(state.results[0].detail).toMatch(/mask is not installed/)
    expect(shots).toBe(0)
    expect(state.screenshots).toEqual([])
  })

  it.each([
    ['before the capture', ['Showing Sampleton, ZZ (from your location)'], 0],
    ['only after the capture', ['', 'Showing Sampleton, ZZ (from your location)'], 1],
  ])('keeps no screenshot of a page that names another location %s', async (_when, texts, captures) => {
    const dir = mkdtempSync(join(tmpdir(), 'stray-'))
    try {
      let reads = 0
      let shots = 0
      let strays = 0
      const page = fakePage({
        evaluate: async (fn: unknown) => (fn === readPageLocation ? { text: texts[Math.min(reads++, texts.length - 1)], held: null } : 0),
        screenshot: async ({ path }: { path: string }) => {
          shots++
          writeFileSync(path, 'png')
        },
      })
      const state = { ...stateFor(page), outDir: dir, onStrayPlace: () => void strays++ }
      expect(await runSequence(state, steps([{ action: 'screenshot', name: 'x' }]))).toBe(false)
      expect(shots).toBe(captures)
      expect(strays).toBeGreaterThan(0)
      expect(state.screenshots).toEqual([])
      expect(readdirSync(dir)).toEqual([])
      expect(JSON.stringify(state.results)).not.toContain('Sampleton')
    } finally {
      rmSync(dir, { recursive: true, force: true })
    }
  })

  it('notes another location on a page the steps only pass through', async () => {
    let strays = 0
    const texts = ['Showing Sampleton, ZZ (from your location)', 'a venue page']
    const page = fakePage({ evaluate: async (fn: unknown) => (fn === readPageLocation ? { text: texts.shift() ?? '', held: null } : 0) })
    const state = { ...stateFor(page), onStrayPlace: () => void strays++ }
    await runSequence(state, steps([{ action: 'wait', ms: 50 }, { action: 'expect', check: 'url', path: '/start' }]))
    expect(strays).toBe(1)
  })

  it('waits for the pacer before every page load', async () => {
    const order: string[] = []
    const page = fakePage({
      goto: async () => void order.push('goto'),
      waitForLoadState: async () => {},
    })
    const state = {
      ...stateFor(page),
      pace: async () => void order.push('pace'),
      afterFirstLoad: async () => void order.push('settle'),
    }
    await runSequence(state, steps([{ action: 'goto', path: '/a' }, { action: 'goto', path: '/b' }]))
    expect(order).toEqual(['pace', 'goto', 'settle', 'pace', 'goto'])
  })

  it.each([
    [404, 'pass', [404]],
    [200, 'fail', []],
  ])('a goto that expects 404 and is answered %i is a %s', async (answered, outcome, accepted) => {
    const reported: number[] = []
    const page = fakePage({ goto: async () => ({ status: () => answered }), waitForLoadState: async () => {} })
    const state = { ...stateFor(page), onExpectedStatus: (status: number) => void reported.push(status) }
    await runSequence(state, steps([{ action: 'goto', path: '/missing', status: 404 }]))
    expect(state.results[0].status).toBe(outcome)
    expect(reported).toEqual(accepted)
  })

  it.each([
    ['holds while nothing was thrown', [], true],
    ['fails on an uncaught error', ['Connection closed.'], false],
  ])('noPageErrors %s', async (_what, pageErrors, passed) => {
    const state = { ...stateFor(fakePage()), pageErrors }
    expect(await runSequence(state, [{ action: 'expect', check: 'noPageErrors', timeoutMs: 1_000 }])).toBe(passed)
    if (!passed) expect(state.results[0].detail).toContain('Connection closed.')
  })

  it('refuses a goto that would leave the target, before any navigation', async () => {
    let navigations = 0
    const state = stateFor(fakePage({ goto: async () => navigations++ }))
    // Built by hand: the schema already refuses this path.
    await runSequence(state, [{ action: 'goto', path: '/\\www.psychichomily.com/' } as Step])
    expect(state.results[0].status).toBe('fail')
    expect(navigations).toBe(0)
  })

  it('redacts details that quote an address', async () => {
    const page = fakePage()
    ;(page as unknown as { setUrl: (u: string) => void }).setUrl('https://stage.psychichomily.com/u/someone+psy-stage-user@example.com')
    const state = stateFor(page)
    await runSequence(state, steps([{ action: 'expect', check: 'url', path: '/x', timeoutMs: 100 }]))
    expect(state.results[0].detail).toContain('<address>')
    expect(state.results[0].detail).not.toContain('example.com')
  })

  it('fails a scroll check against a value saved before the page scrolled', async () => {
    const state = stateFor(fakePage({ evaluate: async () => 0 }))
    await runSequence(state, steps([
      { action: 'saveScroll', as: 'inbox' },
      { action: 'expect', check: 'scroll', equalsSaved: 'inbox', timeoutMs: 200 },
    ]))
    expect(state.results[1]).toMatchObject({ status: 'fail' })
    expect(state.results[1].detail).toMatch(/proves nothing/)
  })

  it('skips every step once the deadline has passed', async () => {
    const state = { ...stateFor(fakePage()), aborted: () => true }
    const passed = await runSequence(state, steps([{ action: 'wait', ms: 50 }, { action: 'expect', check: 'url', path: '/start' }]))
    expect(passed).toBe(false)
    expect(state.results.map(r => r.status)).toEqual(['skipped', 'skipped'])
  })

  it('never overwrites a screenshot another run already wrote', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'shots-'))
    try {
      writeFileSync(join(dir, 'test-x.png'), '')
      let shots = 0
      const page = fakePage({ screenshot: async () => void shots++ })
      const state = { ...stateFor(page), outDir: dir }
      await runSequence(state, steps([{ action: 'screenshot', name: 'x' }]))
      expect(state.results[0].detail).toMatch(/already exists/)
      // Only the failure screenshot, under its own name, was taken.
      expect(shots).toBe(1)
      expect(state.screenshots).toEqual(['test-failed-step-1.png'])
    } finally {
      rmSync(dir, { recursive: true, force: true })
    }
  })
})

describe('negative checks', () => {
  it('pass only once the absence has held, not at a passing instant', async () => {
    // Visible on every other look, as during a transition: never absent for
    // long enough.
    let looks = 0
    const flicker = { count: async () => looks++ % 2, nth: () => flicker, first: () => flicker, filter: () => flicker }
    const state = stateFor(fakePage({ getByText: () => flicker }))
    await runSequence(state, steps([
      { action: 'expect', check: 'visible', target: { text: 'Page' }, timeoutMs: 200 },
      { action: 'expect', check: 'absent', target: { text: 'Spinner' }, timeoutMs: 1_000 },
    ]))
    expect(state.results[1].status).toBe('fail')
  })

  it('pass when the absence holds', async () => {
    const state = stateFor(fakePage({ getByText: () => fakeLocator(0) }))
    const started = Date.now()
    await runSequence(state, steps([
      { action: 'expect', check: 'count', target: { text: 'Page' }, equals: 0, timeoutMs: 1_000 },
    ]))
    expect(state.results[0].status).toBe('pass')
    expect(Date.now() - started).toBeGreaterThanOrEqual(450)
  })
})
