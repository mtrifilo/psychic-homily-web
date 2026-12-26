import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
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
import { hasStrayPlace, isGeoRequest, publishProblems, TEST_PLACE } from './testLocation'

const affordanceText = (city: string, state: string) => {
  const { container, unmount } = render(<GeoDefaultAffordance city={{ city, state }} onChange={() => {}} />)
  const text = container.textContent ?? ''
  unmount()
  return text
}

describe('hasStrayPlace', () => {
  // Rendered with the app's own component, so a change of its wording fails
  // here instead of blinding the guard.
  it('reads the line the app renders', () => {
    expect(hasStrayPlace(affordanceText(TEST_PLACE.city, TEST_PLACE.state))).toBe(false)
    expect(hasStrayPlace(affordanceText('Sampleton', 'ZZ'))).toBe(true)
  })

  it('is not satisfied by one good line beside a bad one, or by other wording', () => {
    const good = affordanceText(TEST_PLACE.city, TEST_PLACE.state)
    expect(hasStrayPlace(`${good}\n${affordanceText('Sampleton', 'ZZ')}`)).toBe(true)
    expect(hasStrayPlace('Shows near Sampleton\nFROM YOUR  LOCATION')).toBe(true)
    expect(hasStrayPlace('Upcoming shows in Sampleton, ZZ')).toBe(false)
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
      expect(options).toMatchObject({ timezoneId: 'America/Phoenix', serviceWorkers: 'block' })
      expect(answers).toHaveLength(1)
      // The app's own validator accepts the answer, and no coordinates come
      // with it, so the app cannot fall back to a nearest city.
      expect(toGeoLocation(JSON.parse(answers[0]).geo)).toEqual(TEST_PLACE)
    }
    expect(contexts[1].pinnedBeforePage).toBe(true)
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
  const facts = (name: string, run: object) => writeFileSync(join(dir, name), JSON.stringify({ runs: [run] }, null, 2))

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
