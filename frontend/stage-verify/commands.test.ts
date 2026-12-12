import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { checkOutDir, entryPlan, EXIT, exitCode, main, shootPhases } from './commands'
import { loadEntries } from './entry'
import { Refusal } from './refusal'

const HERE = __dirname

describe('checkOutDir', () => {
  let scratch: string
  beforeEach(() => {
    scratch = mkdtempSync(join(tmpdir(), 'out-'))
  })
  afterEach(() => rmSync(scratch, { recursive: true, force: true }))

  it('accepts a new folder and an empty one outside any checkout', () => {
    expect(checkOutDir(join(scratch, 'run-1'))).toBe(join(scratch, 'run-1'))
    mkdirSync(join(scratch, 'empty'))
    expect(checkOutDir(join(scratch, 'empty'))).toBe(join(scratch, 'empty'))
  })

  it('refuses a relative path, a folder with files and a folder inside a checkout', () => {
    expect(() => checkOutDir('evidence')).toThrow(Refusal)
    expect(() => checkOutDir(undefined)).toThrow(Refusal)
    writeFileSync(join(scratch, 'facts.json'), '{}')
    expect(() => checkOutDir(scratch)).toThrow(/not empty/)
    expect(() => checkOutDir(join(HERE, 'evidence-here'))).toThrow(/inside the git checkout/)
  })
})

describe('entryPlan', () => {
  const admin = loadEntries().entries.find(e => e.name === 'admin.console')!

  it('runs checks in every theme and width, refusals once', () => {
    const specs = entryPlan(admin, null, ['light', 'dark'], [1440, 390])
    expect(specs.map(s => `${s.role}/${s.phase}/${s.theme}/${s.width}`)).toEqual([
      'admin/checks/light/1440',
      'admin/checks/light/390',
      'admin/checks/dark/1440',
      'admin/checks/dark/390',
      'user/refused/light/1440',
      'visitor/refused/light/1440',
    ])
  })

  it('narrows to the asked role and refuses one the entry does not cover', () => {
    expect(entryPlan(admin, ['user'], ['light'], [1440]).map(s => s.phase)).toEqual(['refused'])
    const venue = loadEntries().entries.find(e => e.name === 'venues.venue-page')!
    expect(() => entryPlan(venue, ['admin'], ['light'], [1440])).toThrow(Refusal)
  })

  it('runs a transition at the width it names, whatever --viewports lists first', () => {
    const alert = loadEntries().entries.find(e => e.name === 'notifications.venue-alert')!
    // One transition names 1440 and the other 390; neither follows --viewports.
    for (const widths of [[390], [1440]] as const) {
      const transitions = entryPlan(alert, null, ['dark', 'light'], [...widths]).filter(s => s.phase.startsWith('transition'))
      expect(transitions.map(s => `${s.theme}/${s.width}`)).toEqual(['dark/1440', 'dark/390'])
    }
  })
})

describe('shootPhases', () => {
  it('gives every path its own phase, so no two runs share a file name', () => {
    const phases = shootPhases(['/shows?city=phoenix', '/shows?city=tucson', '/', '/home', '/a-b', '/a/b', '/shows?city=phoenix'])
    expect(new Set(phases).size).toBe(phases.length)
    expect(phases[0]).toBe('p1-shows')
    expect(phases.every(p => /^[a-z0-9-]+$/.test(p))).toBe(true)
  })
})

describe('exitCode', () => {
  it('tells a failed check from a run that could check nothing', () => {
    expect(exitCode({ pass: true, refused: false, challenged: false })).toBe(EXIT.pass)
    expect(exitCode({ pass: false, refused: false, challenged: false })).toBe(EXIT.failed)
    expect(exitCode({ pass: false, refused: true, challenged: false })).toBe(EXIT.unchecked)
    expect(exitCode({ pass: false, refused: false, challenged: true })).toBe(EXIT.unchecked)
  })
})

describe('main', () => {
  let errors: string[]
  beforeEach(() => {
    errors = []
    vi.spyOn(console, 'error').mockImplementation((...args) => void errors.push(args.join(' ')))
    vi.spyOn(console, 'log').mockImplementation(() => {})
  })
  afterEach(() => vi.restoreAllMocks())

  it.each([
    ['production as a target', ['shoot', '--target', 'https://www.psychichomily.com', '--role', 'visitor', '--path', '/', '--out', '/tmp/sv-x']],
    ['an unknown target', ['shoot', '--target', 'prod', '--role', 'visitor', '--path', '/', '--out', '/tmp/sv-x']],
    ['an unknown role', ['shoot', '--target', 'stage', '--role', 'owner', '--path', '/', '--out', '/tmp/sv-x']],
    ['a path off the target', ['shoot', '--target', 'stage', '--role', 'visitor', '--path', '//www.psychichomily.com/', '--out', '/tmp/sv-x']],
    ['an unknown flag', ['shoot', '--target', 'stage', '--header', 'x']],
    ['an unknown command', ['open', '--target', 'stage']],
    ['an unknown entry', ['entry', 'nope.nope', '--target', 'stage', '--out', '/tmp/sv-x']],
  ])('exits 2 for %s before opening a browser', async (_, argv) => {
    expect(await main(argv)).toBe(2)
    expect(errors.join('\n')).toMatch(/refused/)
  })

  it('validates the committed entries', async () => {
    expect(await main(['validate'])).toBe(0)
  })
})
