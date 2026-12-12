import type { Page } from '@playwright/test'
import { describe, expect, it } from 'vitest'
import { Redactor } from './redact'
import { Pacer, poll, runSequence, StepTimeout, withDeadline, type SequenceState } from './runner'
import { StepListSchema, type Step } from './steps'
import { resolveTarget } from './targets'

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
    evaluate: async () => 0,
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
    results: [],
    saved: new Map(),
    defaultTimeoutMs,
    actionSlackMs: 50,
    pace: async () => {},
    afterFirstLoad: async () => {},
  }
}

describe('Pacer', () => {
  it('spaces page loads at least the gap apart, and lets the first one go at once', async () => {
    let clock = 1_000
    const pacer = new Pacer(200, () => clock)
    const started = Date.now()
    await pacer.wait()
    expect(Date.now() - started).toBeLessThan(50)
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
    const state = stateFor(page)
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
})
