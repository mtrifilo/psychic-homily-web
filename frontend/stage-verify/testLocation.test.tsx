import { existsSync, mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { chromium } from '@playwright/test'
import { render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { GeoDefaultAffordance } from '@/components/filters/GeoDefaultAffordance'
import { toGeoLocation } from '@/lib/geo-client'
import { main } from './commands'
import { Redactor } from './redact'
import { runAll, type SessionOptions } from './session'
import type { Target } from './targets'
import { hasStrayPlace, isGeoRequest, isStrayPage, publishProblems, readPageLocation, TEST_PLACE, TEST_PLACE_LABEL } from './testLocation'

const affordanceText = (city: string, state: string) => {
  const { container, unmount } = render(<GeoDefaultAffordance city={{ city, state }} onChange={() => {}} />)
  const text = container.textContent ?? ''
  unmount()
  return text
}

describe('hasStrayPlace', () => {
  // Rendered with the city filters' own component, so a change of its wording
  // fails here instead of blinding the guard. The venue directory's line below
  // is a copy of VenueList's.
  it('reads the line the app renders', () => {
    expect(hasStrayPlace(affordanceText(TEST_PLACE.city, TEST_PLACE.state))).toBe(false)
    expect(hasStrayPlace(affordanceText('Sampleton', 'ZZ'))).toBe(true)
  })

  it('reads the venue directory\'s wording', () => {
    expect(hasStrayPlace(`Showing ${TEST_PLACE_LABEL} from your location · change`)).toBe(false)
    expect(hasStrayPlace('Showing Sampleton, ZZ from your location · change')).toBe(true)
  })

  it('reads the test line the same wherever a facts file cuts it, and never a wrong one as good', () => {
    const cut = (text: string, max: number) => new Redactor().clip(text, max)
    const good = affordanceText(TEST_PLACE.city, TEST_PLACE.state)
    for (let max = 1; max <= good.length; max++) expect(hasStrayPlace(cut(good, max)), `cut at ${max}`).toBe(false)
    expect(hasStrayPlace(cut(affordanceText('Sampleton', 'ZZ'), 'Showing Sampleton, ZZ (from your location'.length))).toBe(true)
  })

  it('is not satisfied by one good line beside a bad one, or by other wording', () => {
    const good = affordanceText(TEST_PLACE.city, TEST_PLACE.state)
    expect(hasStrayPlace(`${good}\n${affordanceText('Sampleton', 'ZZ')}`)).toBe(true)
    expect(hasStrayPlace('Shows near Sampleton\nFROM YOUR  LOCATION')).toBe(true)
    expect(hasStrayPlace('Upcoming shows in Sampleton, ZZ')).toBe(false)
  })
})

describe('isStrayPage', () => {
  const held = (geo: unknown) => JSON.stringify({ geo })

  it('reads the answer the app holds, for surfaces that name a place without the line', () => {
    const text = 'Near Sampleton'
    expect(isStrayPage({ text, held: held({ city: 'Sampleton', state: 'ZZ' }) })).toBe(true)
    expect(isStrayPage({ text, held: '{"geo": {"ci' })).toBe(true)
    expect(isStrayPage({ text: '', held: held(TEST_PLACE) })).toBe(false)
    expect(isStrayPage({ text: '', held: held(null) })).toBe(false)
    expect(isStrayPage({ text: '', held: null })).toBe(false)
  })
})

describe('the driver contexts', () => {
  afterEach(() => vi.restoreAllMocks())

  it('answers the location read with the test place, and only that read', () => {
    expect(isGeoRequest(new URL('https://stage.psychichomily.com/api/geo'))).toBe(true)
    expect(isGeoRequest(new URL('https://stage.psychichomily.com/api/geo/?x=1'))).toBe(true)
    expect(isGeoRequest(new URL('https://stage.psychichomily.com/api/geometry'))).toBe(false)
    expect(isGeoRequest(new URL('https://stage.api.psychichomily.com/shows/cities'))).toBe(false)
  })

  it('are all at the test location before any page opens: the session one and the evidence one', async () => {
    const out = mkdtempSync(join(tmpdir(), 'pinned-'))
    const contexts: { options: Record<string, unknown>; answers: string[]; pinnedBeforePage: boolean | null }[] = []
    const newContext = async (options: Record<string, unknown>) => {
      const seen: (typeof contexts)[number] = { options, answers: [], pinnedBeforePage: null }
      contexts.push(seen)
      return {
        on: () => {},
        addInitScript: async () => {},
        storageState: async () => ({ cookies: [], origins: [] }),
        close: async () => {},
        route: async (matches: (url: URL) => boolean, handler: (route: unknown) => Promise<void>) => {
          if (!matches(new URL('http://localhost:3999/api/geo'))) return
          await handler({ fulfill: async ({ body }: { body: string }) => void seen.answers.push(body) })
        },
        newPage: async () => {
          seen.pinnedBeforePage = seen.answers.length > 0
          throw new Error('no page in this test')
        },
      }
    }
    vi.spyOn(chromium, 'launch').mockResolvedValue({ newContext, close: async () => {} } as never)
    const target: Target = { name: 'local', origin: 'http://localhost:3999', apiBase: 'http://localhost:3998', signInAvailable: false }
    const opts: SessionOptions = {
      target, outDir: out, redactor: new Redactor(), bypassSecret: undefined, minter: (() => {}) as never,
      headed: false, video: false, stepTimeoutMs: 500, deadlineMs: 30_000, paceMs: 0,
    }
    try {
      await runAll([{ role: 'visitor', phase: 'p1', theme: 'light', width: 1440, steps: [{ action: 'goto', path: '/shows' }] }], opts)
    } finally {
      rmSync(out, { recursive: true, force: true })
    }
    expect(contexts).toHaveLength(2)
    for (const { options, answers } of contexts) {
      expect(options).toMatchObject({ timezoneId: 'America/Phoenix', locale: 'en-US', serviceWorkers: 'block' })
      expect(answers).toHaveLength(1)
      // The app's own validator accepts the answer, and no coordinates come
      // with it, so the app cannot fall back to a nearest city.
      expect(toGeoLocation(JSON.parse(answers[0]).geo)).toEqual(TEST_PLACE)
    }
    expect(contexts[1].pinnedBeforePage).toBe(true)
  })
})

describe('a run on a page that is elsewhere', () => {
  afterEach(() => vi.restoreAllMocks())

  const STRAY = JSON.stringify({ geo: { city: 'Sampleton', state: 'ZZ' } })
  const GOOD = JSON.stringify({ geo: TEST_PLACE })

  /** Runs one goto with video against a fake page and returns its facts and the files left. */
  async function runAgainst(held: string, landmarkText: string) {
    const out = mkdtempSync(join(tmpdir(), 'stray-run-'))
    const recording = join(out, 'recording.tmp')
    writeFileSync(recording, 'video')
    const page = {
      on: () => {},
      mainFrame: () => null,
      goto: async () => null,
      waitForLoadState: async () => {},
      url: () => 'http://localhost:3999/labels/x',
      title: async () => 'x',
      locator: () => ({ count: async () => 1 }),
      getByText: () => ({}),
      screenshot: async ({ path }: { path: string }) => writeFileSync(path, 'png'),
      video: () => ({ path: async () => recording }),
      evaluate: async (fn: unknown) => {
        if (fn === readPageLocation) return { text: '', held }
        if (String(fn).includes('labelledby')) return [{ role: 'main', name: '', visible: true, text: landmarkText }]
        return 0
      },
    }
    const context = {
      on: () => {}, route: async () => {}, addInitScript: async () => {}, close: async () => {},
      storageState: async () => ({ cookies: [], origins: [] }), newPage: async () => page,
    }
    vi.spyOn(chromium, 'launch').mockResolvedValue({ newContext: async () => context, close: async () => {} } as never)
    const target: Target = { name: 'local', origin: 'http://localhost:3999', apiBase: 'http://localhost:3998', signInAvailable: false }
    try {
      const { runs } = await runAll([{ role: 'visitor', phase: 'p1', theme: 'light', width: 1440, steps: [{ action: 'goto', path: '/labels/x' }] }], {
        target, outDir: out, redactor: new Redactor(), bypassSecret: undefined, minter: (() => {}) as never,
        headed: false, video: true, stepTimeoutMs: 500, deadlineMs: 30_000, paceMs: 0,
      })
      return { run: runs[0], files: readdirSync(out), recordingLeft: existsSync(recording) }
    } finally {
      rmSync(out, { recursive: true, force: true })
    }
  }
  const invariant = (run: { invariants: { name: string; pass: boolean }[] }) =>
    run.invariants.find(i => i.name === 'the page placed the visitor nowhere but the test location')?.pass

  it.each([
    ['the app holds another place', STRAY, ''],
    ['only a landmark names another place', GOOD, 'Showing Sampleton, ZZ (from your location)'],
  ])('flags the run, fails it and keeps no video when %s', async (_what, held, landmarkText) => {
    const { run, files } = await runAgainst(held, landmarkText)
    expect(run).toMatchObject({ strayPlace: true, pass: false, video: null })
    expect(invariant(run)).toBe(false)
    expect(files.filter(f => f.endsWith('.webm'))).toEqual([])
  })

  it('keeps the video of a page at the test location', async () => {
    const { run, files, recordingLeft } = await runAgainst(GOOD, '')
    expect(run).toMatchObject({ strayPlace: false, video: 'visitor-p1-light-1440.webm' })
    expect(invariant(run)).toBe(true)
    expect(files).toContain('visitor-p1-light-1440.webm')
    expect(recordingLeft).toBe(false)
  })
})

describe('publish-check', () => {
  let dir: string
  beforeEach(() => {
    dir = mkdtempSync(join(tmpdir(), 'publish-'))
  })
  afterEach(() => {
    vi.restoreAllMocks()
    rmSync(dir, { recursive: true, force: true })
  })
  const facts = (name: string, run: object, testLocation: string | undefined = TEST_PLACE_LABEL) =>
    writeFileSync(join(dir, name), JSON.stringify({ testLocation, runs: [{ strayPlace: false, ...run }] }, null, 2))

  it('accepts evidence at the test location', () => {
    facts('facts.json', { strayPlace: false, landmarks: [{ text: affordanceText(TEST_PLACE.city, TEST_PLACE.state) }] })
    expect(publishProblems(dir)).toEqual([])
  })

  it('stops on a line that names another place, on a flagged run and on a folder with no facts', () => {
    expect(publishProblems(dir)).toHaveLength(1)
    facts('facts.json', { strayPlace: false })
    facts('a--facts.json', { landmarks: [{ text: affordanceText('Sampleton', 'ZZ') }] })
    facts('b--facts.json', { strayPlace: true })
    const problems = publishProblems(dir)
    expect(problems.map(p => p.split(':')[0]).sort()).toEqual(['a--facts.json', 'b--facts.json'])
    expect(problems.join()).not.toContain('Sampleton')
  })

  it('stops on evidence that was not made at the test location, and on a file it cannot read', () => {
    writeFileSync(join(dir, 'old--facts.json'), JSON.stringify({ runs: [{ landmarks: [{ text: 'Near Sampleton' }] }] }))
    writeFileSync(join(dir, 'cut--facts.json'), '{"testLocation": "')
    facts('other--facts.json', {}, 'Sampleton, ZZ')
    expect(publishProblems(dir)).toHaveLength(3)
    expect(publishProblems(dir).join()).not.toContain('Sampleton')
  })

  it('stops on a file no run recorded, and on facts with no run', () => {
    facts('facts.json', { screenshots: ['a.png'], video: 'a.webm' })
    facts('x--facts.json', { screenshots: ['b.png'] })
    for (const f of ['a.png', 'a.webm', 'x--b.png']) writeFileSync(join(dir, f), '')
    expect(publishProblems(dir)).toEqual([])
    for (const f of ['b.png', 'old.webm', 'facts-old.json']) writeFileSync(join(dir, f), '')
    mkdirSync(join(dir, 'older'))
    expect(publishProblems(dir).map(p => p.split(':')[0]).sort()).toEqual(['b.png', 'facts-old.json', 'old.webm', 'older'])
    writeFileSync(join(dir, 'facts.json'), JSON.stringify({ testLocation: TEST_PLACE_LABEL, runs: [] }))
    expect(publishProblems(dir)).toEqual(['facts.json: it records no run'])
  })

  it('does not count the phrase in what a step was told to look for', () => {
    facts('facts.json', { steps: [{ description: 'wait for text "from your location"', status: 'pass' }] })
    expect(publishProblems(dir)).toEqual([])
    facts('facts.json', { steps: [{ description: 'x', status: 'fail', detail: 'text is "Showing Sampleton, ZZ (from your location)"' }] })
    expect(publishProblems(dir)).toHaveLength(1)
  })

  it('is a command whose exit status says so', async () => {
    vi.spyOn(console, 'log').mockImplementation(() => {})
    vi.spyOn(console, 'error').mockImplementation(() => {})
    facts('facts.json', { strayPlace: false })
    expect(await main(['publish-check', dir])).toBe(0)
    facts('facts.json', { landmarks: [{ text: affordanceText('Sampleton', 'ZZ') }] })
    expect(await main(['publish-check', dir])).toBe(1)
    expect(await main(['publish-check'])).toBe(2)
  })
})
